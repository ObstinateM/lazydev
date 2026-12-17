package daemon_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// sharedSeed has a database with a seed in a file that two workspaces include.
// Each one has a task that needs the data.
func sharedSeed(command string) map[string]string {
	return map[string]string{
		"data": "services: { db: " + seeded(command, "") + " }\n",
		"shop": "include: [data.yaml]\nservices: { load: { type: task, command: echo run >> load, depends_on: [db] } }\n",
		"blog": "include: [data.yaml]\nservices: { fill: { type: task, command: echo run >> fill, depends_on: [db] } }\n",
	}
}

func TestOneSeedForTwoWorkspaces(t *testing.T) {
	t.Parallel()
	m := newTeam(t, testkit.Docker(t), sharedSeed(count+"; while [ ! -e go ]; do sleep 0.02; done"))
	shop := startNow(t, m.home, m.open("shop")).Workspace
	testkit.WaitFor(t, "the seed to begin", func() bool { return runs(shop) == 1 })

	// The other one joins, leaves, and joins again: it waits for the same seed.
	for range 2 {
		startNow(t, m.home, m.open("blog"))
		m.expect("blog", "fill=waiting(blog) db=seeding(blog shop)")
		m.down("blog")
		m.expect("shop", "load=waiting(shop) db=seeding(shop)")
	}
	blog := startNow(t, m.home, m.open("blog")).Workspace

	// Who started the database leaves, and the seed goes on for the other one.
	m.down("shop")
	m.expect("blog", "fill=waiting(blog) db=seeding(blog)")
	testkit.Write(t, filepath.Join(m.dir, "go"), "")
	waitStates(t, m.client, blog, "fill=done db=running")
	expectRuns(t, blog, "after the first one left", 1)
	if got := seedOf(t, m.client, blog, "db"); done(got) != "true" {
		t.Errorf("the seed is %+v", got)
	}

	// The data is the same one for all, also at a later start.
	m.down("blog")
	m.up("shop")
	waitStates(t, m.client, shop, "load=done db=running")
	expectRuns(t, shop, "after a start by the other one", 1)
	if got := volumes(t, m.home); len(got) != 1 {
		t.Errorf("the two workspaces have the volumes %v", got)
	}
}

func TestSeedByHandOfASharedDatabase(t *testing.T) {
	t.Parallel()
	files := sharedSeed(count)
	withSeed := files["data"]
	files["data"] = "services: { db: " + image(idle, `, data: /a, ready: { command: "true" }`) + " }\n"
	m := newTeam(t, testkit.Docker(t), files)
	m.up("blog")
	m.down("blog")
	m.write("data", withSeed)

	refused := func(again bool) {
		t.Helper()
		_, err := m.client.Seed(t.Context(), m.open("shop").ID, "db", again)
		if errorCode(err) != api.CodeBadRequest || !strings.Contains(err.Error(), "db keeps its data as it is, because the workspace blog uses it too. Stop it there first") {
			t.Errorf("the seed gives %v", err)
		}
	}
	// The data was there before the seed, so nothing ran by itself.
	blog := m.up("blog")
	waitState(t, m.client, blog.ID, "db", api.StateRunning)
	if got := seedWarnings(current(t, m.client, blog)); len(got) != 1 || !strings.HasSuffix(got[0], "To run it on this data: lazydev db seed db") {
		t.Errorf("the warnings of blog alone are %q", got)
	}
	refused(false) // shop does not even run
	shop := m.up("shop")
	if got := seedWarnings(current(t, m.client, shop)); len(got) != 1 || !strings.HasSuffix(got[0], "once no other workspace uses it: lazydev db seed db") {
		t.Errorf("the warnings of shop are %q", got)
	}
	refused(false)
	refused(true)
	expectRuns(t, shop, "after the refusals", 0)

	m.down("blog")
	mustSeed(t, m.client, shop, "db", false)
	expectRuns(t, shop, "once shop is alone", 1)
}

// The seed belongs to the start of the database, and so do the addresses that it
// gets. What a workspace chose that only joins does not count.
func TestSharedSeedFollowsTheModesOfItsStarter(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	for _, test := range []struct {
		name, more, starter, other, want string
	}{
		{"the starter is local", "", "shop", "blog", fmt.Sprintf("http://localhost:%d", port)},
		{"the starter is remote", "", "blog", "shop", ""},
		{"the starter may use a remote", ", allow_remote: true", "blog", "shop", "https://api.example.com"},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTeam(t, testkit.Docker(t), map[string]string{
				"data": fmt.Sprintf("services:\n  db: %s\n  api: { command: sleep 1000, port: %d, remotes: { int: https://api.example.com } }\n",
					strings.Replace(seeded("echo $API >> seen; while [ ! -e go ]; do sleep 0.02; done", ""), "seed: {", `seed: { env: { API: "${api.url}" }`+test.more+",", 1), port),
				"shop": "include: [data.yaml]\n",
				"blog": "include: [data.yaml]\n",
			})
			setMode(t, m.client, m.open("blog"), "int", "api")
			starter := startNow(t, m.home, m.open(test.starter), "db").Workspace
			if test.want != "" {
				waitFile(t, starter, "seen", test.want)
			}
			other := startNow(t, m.home, m.open(test.other), "db").Workspace
			testkit.Write(t, filepath.Join(m.dir, "go"), "")
			testkit.WaitFor(t, "the database to run", func() bool { return service(t, current(t, m.client, other), "db").Ready })
			for _, ws := range []api.Workspace{starter, other} {
				got := seedOf(t, m.client, ws, "db")
				if (done(got) == "true") != (test.want != "") || (got.Skipped == "") != (test.want != "") {
					t.Errorf("the seed for %s is %+v", ws.Name, got)
				}
			}
			if test.want != "" {
				waitFile(t, starter, "seen", test.want)
			} else if content := testkit.Read(filepath.Join(m.dir, "seen")); content != "" {
				t.Errorf("a seed ran with %q", content)
			}
			m.down(test.other)
			m.down(test.starter)
		})
	}
}
