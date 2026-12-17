package daemon_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// seeded writes a database whose seed runs a line of shell next to the file.
func seeded(command, more string) string {
	return image(idle, fmt.Sprintf(`, data: /a, ready: { command: "true" }, seed: { command: %q }%s`, command, more))
}

// count is a seed that leaves a trace of each run.
const count = "echo run >> runs"

// expectRuns checks a number that is final, because the database is open.
func expectRuns(t *testing.T, ws api.Workspace, when string, want int) {
	t.Helper()
	if got := runs(ws); got != want {
		t.Fatalf("%s, the seed ran %d times in all, want %d", when, got, want)
	}
}

// seedOf returns what the daemon says of the seed of a database.
func seedOf(t *testing.T, c *client.Client, ws api.Workspace, name string) api.Seed {
	t.Helper()
	seed := service(t, current(t, c, ws), name).Seed
	if seed == nil {
		t.Fatalf("%s has no seed", name)
	}
	return *seed
}

func done(seed api.Seed) string {
	if seed.Done == nil {
		return "unknown"
	}
	return strconv.FormatBool(*seed.Done)
}

func seedWarnings(ws api.Workspace) (found []string) {
	for _, warning := range ws.Warnings {
		if strings.Contains(warning, "seed") {
			found = append(found, warning)
		}
	}
	return found
}

func mustSeed(t *testing.T, c *client.Client, ws api.Workspace, name string, again bool) {
	t.Helper()
	succeeds(t)(c.Seed(t.Context(), ws.ID, name, again))
}

func TestSeedFillsANewDatabase(t *testing.T) {
	t.Setenv("FROM_THE_TERMINAL", "inherited")
	c, h := testkit.Daemon(t, testkit.Docker(t))
	port := testkit.FreePort(t)
	content := `name: shop
shell: env FROM_THE_SHELL=prefixed
services:
  web: { command: sleep 1000, depends_on: [db] }
  db: ` + image("nc -lk -p 5432 -e echo hello", fmt.Sprintf(`, port: %d, container_port: 5432, data: /a, seed: {
    path: scripts,
    command: 'echo "$FROM_THE_TERMINAL $FROM_THE_SHELL $URL"; echo oops >&2; echo run >> ../runs; until [ -e ../go ]; do sleep 0.02; done; echo filled',
    env: { URL: "db://${db.host}:${db.port}" } }`, port)) + "\n"
	ws := open(t, c, content)
	if got := seedOf(t, c, ws, "db"); got.Path != beside(ws, "scripts") || done(got) != "unknown" {
		t.Errorf("seed before the start: %+v", got)
	}
	if err := os.Mkdir(beside(ws, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}

	startNow(t, h, ws)
	now := waitStates(t, c, ws, "web=waiting db=seeding")
	db, web := service(t, now, "db"), service(t, now, "web")
	if db.Ready || db.Container == "" || done(*db.Seed) != "false" || strings.Join(web.Missing, " ") != "db" {
		t.Errorf("while the seed runs: %+v and %+v", db, web)
	}
	// A second request leaves the seed alone.
	startNow(t, h, ws)
	testkit.WaitFor(t, "the seed to begin", func() bool { return runs(ws) > 0 })
	touch(t, ws, "go")
	now = waitStates(t, c, ws, "web=running db=running")
	if db := service(t, now, "db"); !db.Ready || done(*db.Seed) != "true" || db.Seed.Skipped != "" || len(seedWarnings(now)) != 0 {
		t.Errorf("after the seed: %+v, %+v, %v", db, db.Seed, now.Warnings)
	}
	expectRuns(t, ws, "after the first start", 1)

	// The two outputs of a command come apart.
	var said []api.LogLine
	for _, line := range logs(t, c, ws, api.LogQuery{Services: []string{"db"}}).Lines {
		if line.Source == api.LogSourceSeed {
			said = append(said, line)
		}
	}
	want := fmt.Sprintf("inherited prefixed db://localhost:%d", port)
	if text := texts(said); !strings.HasPrefix(text, "[start]\n") || !strings.HasSuffix(text, "\nfilled\n[end ended with exit code 0]") ||
		!strings.Contains(text, "\noops\n") || !strings.Contains(text, "\n"+want+"\n") {
		t.Errorf("logs of the seed:\n%s", text)
	}
	if said[0].Run == logs(t, c, ws, api.LogQuery{Services: []string{"db"}}).Lines[0].Run {
		t.Error("the seed and the database share a run")
	}

	// The next starts have nothing to fill, whatever the command became.
	down(t, c, ws)
	up(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after a second start", 1)
	ws = reopen(t, c, ws, strings.ReplaceAll(content, "filled", "changed"))
	if db := service(t, ws, "db"); len(db.Outdated) != 0 {
		t.Errorf("the database does not need a restart for its seed: %v", db.Outdated)
	}
	restart(t, c, ws)
	now = waitStates(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after a change of the seed", 1)
	if got := service(t, now, "db"); done(*got.Seed) != "true" || len(seedWarnings(now)) != 0 {
		t.Errorf("after a change of the seed: %+v, %v", got.Seed, now.Warnings)
	}

	// New data is filled again, with a reset or without LazyDev.
	succeeds(t)(c.Reset(t.Context(), ws.ID, "db"))
	waitStates(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after a reset", 2)
	down(t, c, ws)
	if got := seedOf(t, c, ws, "db"); done(got) != "unknown" {
		t.Errorf("nothing is known of the data of a stopped database: %+v", got)
	}
	testkit.RunDocker(t, "volume", "rm", volumes(t, h)[0])
	up(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after docker volume rm", 3)
	succeeds(t)(c.Down(t.Context(), ws.ID))
	succeeds(t)(c.Reset(t.Context(), ws.ID, "db"))
	waitStates(t, c, ws, "web=stopped db=stopped")
	up(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after a reset of the stopped database", 4)
}

// The data was there first, so it may matter.
func TestSeedLeavesTheDataOfBeforeAlone(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+image(idle, `, data: /a`)+"\n")
	up(t, c, ws, "db=running")
	ws = reopen(t, c, ws, "services:\n  db: "+seeded(count, "")+"\n")
	restart(t, c, ws)
	now := waitStates(t, c, ws, "db=running")
	expectRuns(t, ws, "after the seed was added", 0)
	seed := *service(t, now, "db").Seed
	if warnings := seedWarnings(now); done(seed) != "false" || seed.Skipped == "" ||
		len(warnings) != 1 || !strings.Contains(warnings[0], "lazydev db seed db") {
		t.Errorf("seed %+v with the warnings %q", seed, warnings)
	}

	// Once is enough for the warning, and the reason stays.
	restart(t, c, ws)
	now = waitStates(t, c, ws, "db=running")
	expectRuns(t, ws, "after another start", 0)
	if seed := *service(t, now, "db").Seed; done(seed) != "false" || seed.Skipped == "" || len(seedWarnings(now)) != 0 {
		t.Errorf("seed %+v with the warnings %q", seed, now.Warnings)
	}

	mustSeed(t, c, ws, "db", false)
	expectRuns(t, ws, "by hand", 1)
	if seed := seedOf(t, c, ws, "db"); done(seed) != "true" || seed.Skipped != "" {
		t.Errorf("after the seed by hand: %+v", seed)
	}
	if _, err := c.Seed(t.Context(), ws.ID, "db", false); errorCode(err) != api.CodeAlreadySeeded {
		t.Errorf("a second seed: %v", err)
	}
	restart(t, c, ws)
	if seed := *service(t, waitStates(t, c, ws, "db=running"), "db").Seed; done(seed) != "true" {
		t.Errorf("the seed by hand is forgotten: %+v", seed)
	}
	if _, err := c.Seed(t.Context(), ws.ID, "db", false); errorCode(err) != api.CodeAlreadySeeded {
		t.Errorf("a second seed after a restart: %v", err)
	}
	expectRuns(t, ws, "after the refusals", 1)
	mustSeed(t, c, ws, "db", true)
	expectRuns(t, ws, "by hand again", 2)
}

// Without its records, LazyDev knows nothing of the volumes that it created.
func TestSeedAfterTheHomeIsGone(t *testing.T) {
	t.Parallel()
	dir := testkit.Docker(t)
	var ws api.Workspace
	t.Run("first", func(t *testing.T) {
		c, _ := testkit.Daemon(t, dir)
		// The test that has the folder is over before the end of this one.
		folder, err := os.MkdirTemp(dir, "shop")
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, filepath.Join(folder, "lazydev.yaml"), "services:\n  db: "+seeded(count, "")+"\n")
		if ws, err = c.Open(t.Context(), api.OpenRequest{Dir: folder}); err != nil {
			t.Fatal(err)
		}
		up(t, c, ws, "db=running")
		expectRuns(t, ws, "after the first start", 1)
	})
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "shop") {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	c, _ := testkit.Daemon(t, dir)
	reopen(t, c, ws, "")
	now := up(t, c, ws, "db=running")
	expectRuns(t, ws, "without the home", 1)
	if len(seedWarnings(now)) != 1 {
		t.Errorf("warnings = %q", now.Warnings)
	}
}

func TestSeedWithTwoFolders(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	write := func(data, command string) string {
		return "services:\n  db: " + strings.Replace(seeded(command, ""), "data: /a", "data: "+data, 1) + "\n"
	}
	remove := func(folder string) {
		t.Helper()
		for _, name := range volumes(t, h) {
			if testkit.RunDocker(t, "volume", "inspect", "--format", `{{index .Labels "lazydev.path"}}`, name) == folder {
				testkit.RunDocker(t, "volume", "rm", name)
				return
			}
		}
		t.Fatalf("no volume for %s", folder)
	}
	shop := open(t, c, write("/a", count+"; exit 1"))
	tryUp := func(want string) {
		t.Helper()
		if _, err := c.Up(t.Context(), shop.ID); err != nil {
			t.Fatal(err)
		}
		waitStates(t, c, shop, want)
	}
	tryUp("db=failed")
	expectRuns(t, shop, "with a seed that fails", 1)

	// Only a seed has used /a, and LazyDev creates /b now. Both are new.
	reopen(t, c, shop, write("[/a, /b]", count+"; exit 1"))
	tryUp("db=failed")
	expectRuns(t, shop, "with a second folder", 2)
	remove("/b")
	reopen(t, c, shop, write("[/a, /b]", count))
	tryUp("db=running")
	expectRuns(t, shop, "after the removal of one new folder", 3)

	// Half of the data is enough to matter.
	for _, folder := range []string{"/a", "/b"} {
		down(t, c, shop)
		remove(folder)
		tryUp("db=running")
		expectRuns(t, shop, "after the removal of "+folder, 3)
	}
	down(t, c, shop)
	reopen(t, c, shop, write("[/a, /b, /c]", count))
	tryUp("db=running")
	expectRuns(t, shop, "with a third folder", 3)
	down(t, c, shop)
	remove("/a")
	remove("/b")
	remove("/c")
	tryUp("db=running")
	expectRuns(t, shop, "after the removal of everything", 4)
}

func TestSeedThatFails(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	write := func(command string) string {
		return "services:\n  web: { command: sleep 1000, depends_on: [db] }\n  db: " + seeded(command, ", restart: on-failure") + "\n"
	}
	ws := open(t, c, write(count+`; for i in $(seq 1 30); do echo "line $i"; done; printf '\033[31mno table\033[0m orders' >&2; exit 3`))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "web=failed db=failed")
	db := service(t, now, "db")
	for _, want := range []string{"the seed failed with exit code 3", "\n    line 30\n    no table orders\n", "lazydev db reset db --yes"} {
		if !strings.Contains(db.Error, want) {
			t.Errorf("the error misses %q:\n%s", want, db.Error)
		}
	}
	if strings.Contains(db.Error, "line 10\n") || db.Container != "" || db.Ready || done(*db.Seed) != "false" || db.Seed.Error == "" {
		t.Errorf("%+v, %+v", db, db.Seed)
	}
	if web := service(t, now, "web"); web.Error != "not started, because db failed" {
		t.Errorf("web: %s", web.Error)
	}
	// Neither the restart after a failure nor anything else runs it again.
	expectRuns(t, ws, "after a failure", 1)
	lines := logs(t, c, ws, api.LogQuery{Services: []string{"db"}}).Lines
	if said := texts(lines); !strings.Contains(said, "[end ended with exit code 3]") || !strings.HasSuffix(said, "[end stopped, the seed failed with exit code 3]") {
		t.Errorf("logs:\n%s", said)
	}

	// The next start tries again.
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the second seed", func() bool { return runs(ws) == 2 })
	waitStates(t, c, ws, "web=failed db=failed")

	// The shell says which command is missing, and LazyDev what to do about it.
	reopen(t, c, ws, write("echo checking; no-such-command"))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the missing command", func() bool {
		said := service(t, current(t, c, ws), "db").Error
		return strings.Contains(said, "the seed failed with exit code 127:\n    checking\n") &&
			strings.Contains(said, "no-such-command") && strings.Contains(said, "shell: mise exec --")
	})
	reopen(t, c, ws, strings.Replace(write(count), "seed: {", "seed: { path: nowhere,", 1))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the missing folder", func() bool {
		return strings.Contains(service(t, current(t, c, ws), "db").Error, "the seed did not start:\n    the folder "+beside(ws, "nowhere")+" does not exist")
	})

	reopen(t, c, ws, write(count))
	up(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after the fix", 3)
	if seed := seedOf(t, c, ws, "db"); done(seed) != "true" || seed.Error != "" {
		t.Errorf("after the fix: %+v", seed)
	}
	if records, _ := os.ReadDir(h.Runs()); len(records) != 2+1 {
		t.Errorf("records of the services that run: %v", records)
	}
}

// The seed has a child that resists, as a script in Node.js may have.
func TestStopDuringASeed(t *testing.T) {
	for name, stop := range map[string]func(t *testing.T, c *client.Client, ws api.Workspace){
		"down":    func(t *testing.T, c *client.Client, ws api.Workspace) { down(t, c, ws) },
		"restart": func(t *testing.T, c *client.Client, ws api.Workspace) { down(t, c, ws, "db") },
		"remote":  func(t *testing.T, c *client.Client, ws api.Workspace) { setMode(t, c, ws, "int", "db") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, h := testkit.Daemon(t, testkit.Docker(t))
			child := filepath.Join(testkit.Dir(t), "child")
			ws := open(t, c, "services:\n  db: "+seeded(
				count+"; [ -e go ] || { "+testkit.Helper(t, "escape", child)+"; }", `, remotes: { int: "postgres://db.int.example.com" }`)+"\n")
			startNow(t, h, ws)
			waitStates(t, c, ws, "db=seeding")
			testkit.WaitFor(t, "the child", func() bool { return testkit.Read(child) != "" })
			stop(t, c, ws)
			pid, _ := strconv.Atoi(testkit.Read(child))
			if testkit.Exists(pid) {
				t.Error("the child of the seed is still there")
			}
			if records, _ := os.ReadDir(h.Runs()); len(records) != 0 {
				t.Errorf("records left behind: %v", records)
			}
			lines := logs(t, c, ws, api.LogQuery{}).Lines
			if said := texts(lines); !strings.HasSuffix(said, "[end stopped]\n[end stopped]") {
				t.Errorf("logs:\n%s", said)
			}
			// It counts as not done.
			setMode(t, c, ws, "local", "db")
			touch(t, ws, "go")
			up(t, c, ws, "db=running")
			expectRuns(t, ws, "after the stop", 2)
		})
	}
}

// The exit code says nothing when a person stopped the seed.
func TestSeedThatEndsWellWhenItIsStopped(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+seeded("trap 'exit 0' TERM; "+count+"; [ -e go ] || while :; do sleep 0.02; done", "")+"\n")
	startNow(t, h, ws)
	testkit.WaitFor(t, "the seed to begin", func() bool { return runs(ws) == 1 })
	down(t, c, ws)
	touch(t, ws, "go")
	up(t, c, ws, "db=running")
	expectRuns(t, ws, "after the stop", 2)
}

func TestDatabaseThatEndsDuringItsSeed(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	child := filepath.Join(testkit.Dir(t), "child")
	ws := open(t, c, "services:\n  db: "+seeded(count+"; [ -e go ] || { "+testkit.Helper(t, "stubborn", child)+"; }", "")+"\n")
	startNow(t, h, ws)
	testkit.WaitFor(t, "the seed to begin", func() bool { return testkit.Read(child) != "" })
	testkit.RunDocker(t, "kill", service(t, current(t, c, ws), "db").Container)
	db := service(t, waitStates(t, c, ws, "db=failed"), "db")
	if *db.ExitCode != 137 || db.Error != "ended with exit code 137 before it was ready" || done(*db.Seed) != "false" {
		t.Errorf("%+v, %+v", db, db.Seed)
	}
	pid, _ := strconv.Atoi(testkit.Read(child))
	if testkit.Exists(pid) {
		t.Error("the seed outlived its database")
	}
	touch(t, ws, "go")
	up(t, c, ws, "db=running")
	expectRuns(t, ws, "after the next start", 2)
}

// No Docker is needed to show that nothing runs.
func TestNoSeedForADatabaseThatIsElsewhere(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  web: { command: sleep 1000, depends_on: [db] }
  db:
    image: postgres:18
    port: 5432
    data: /a
    mode: int
    remotes: { int: "postgres://db.example.com:5432/shop" }
    seed: { command: touch ran, allow_remote: true, env: { DB: "${db.url}" } }
`)
	for mode, want := range map[string]string{"int": "db is remote (int)", "off": "db is off"} {
		setMode(t, c, ws, mode, "db")
		mustUp(t, c, ws, "web")
		restart(t, c, ws)
		for _, action := range []func(context.Context, string, ...string) (api.ActionResult, error){c.Up, c.Restart} {
			if _, err := action(t.Context(), ws.ID, "db"); err != nil {
				t.Fatal(err)
			}
		}
		for _, again := range []bool{false, true} {
			_, err := c.Seed(t.Context(), ws.ID, "db", again)
			if errorCode(err) != api.CodeBadRequest || !strings.Contains(err.Error(), want+", and LazyDev only seeds a database that runs on this machine") {
				t.Errorf("seed by hand: %v", err)
			}
		}
		if now := service(t, current(t, c, ws), "db"); now.Seed == nil || done(*now.Seed) != "unknown" || now.Container != "" {
			t.Errorf("%s: %+v", mode, now)
		}
	}
	if started(ws, "ran") {
		t.Fatal("the seed ran")
	}
}

// The seed of a local database may still send something to a shared one.
func TestSeedThatUsesARemote(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	port := testkit.FreePort(t)
	write := func(more string) string {
		seed := fmt.Sprintf(`seed: { command: "echo run $URL >> runs", env: { URL: "${billing.url}" }%s }`, more)
		return fmt.Sprintf("services:\n  billing: { command: sleep 1000, port: %d, remotes: { int: https://billing.example.com } }\n  db: %s\n",
			port, strings.Replace(seeded("x", ""), `seed: { command: "x" }`, seed, 1))
	}
	ws := open(t, c, write(""))
	setMode(t, c, ws, "int", "billing")
	now := up(t, c, ws, "billing=remote db=running")
	const reason = "billing is remote (int), and the seed has no allow_remote: true"
	// To run it by hand would be refused too, so the warning does not say so.
	if seed := service(t, now, "db").Seed; started(ws, "runs") || seed.Skipped != reason ||
		strings.Join(seedWarnings(now), "|") != "the seed of db did not run: "+reason {
		t.Errorf("%+v, %q", seed, now.Warnings)
	}
	if _, err := c.Seed(t.Context(), ws.ID, "db", true); errorCode(err) != api.CodeBadRequest || !strings.Contains(err.Error(), reason) {
		t.Errorf("by hand: %v", err)
	}

	// The database was open to the others meanwhile, so its data may matter.
	setMode(t, c, ws, "local", "billing")
	restart(t, c, ws, "db")
	waitState(t, c, ws.ID, "db", api.StateRunning)
	if started(ws, "runs") {
		t.Fatal("the seed ran on data that others may have written")
	}
	mustSeed(t, c, ws, "db", false)
	waitFile(t, ws, "runs", fmt.Sprintf("run http://localhost:%d", port))

	// With the permission, it runs. Without an address, nothing starts.
	reopen(t, c, ws, write(", allow_remote: true"))
	down(t, c, ws)
	succeeds(t)(c.Reset(t.Context(), ws.ID, "db"))
	setMode(t, c, ws, "off", "billing")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	if got := service(t, waitStates(t, c, ws, "billing=off db=failed"), "db").Error; !strings.Contains(got, "the seed cannot run: URL has no value, because billing is off") {
		t.Errorf("error = %s", got)
	}
	setMode(t, c, ws, "int", "billing")
	up(t, c, ws, "billing=remote db=running")
	waitFile(t, ws, "runs", fmt.Sprintf("run http://localhost:%d\nrun https://billing.example.com", port))
}

// A database that others used without its seed has data that may matter, also
// when no seed ever succeeded.
func TestSeedThatLeftTheFileForAWhile(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	with := func(command string) string { return "services:\n  db: " + seeded(command, "") + "\n" }
	ws := open(t, c, with(count+"; exit 1"))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "db=failed")
	reopen(t, c, ws, "services:\n  db: "+image(idle, `, data: /a`)+"\n")
	up(t, c, ws, "db=running")
	if service(t, current(t, c, ws), "db").Seed != nil {
		t.Error("the seed is still there")
	}
	reopen(t, c, ws, with(count))
	restart(t, c, ws)
	waitStates(t, c, ws, "db=running")
	expectRuns(t, ws, "once the seed is back", 1)
}

// A seed whose success cannot be written down would run again later, on data
// that others have changed since. So nobody else gets the database.
func TestSeedThatCannotBeRemembered(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  web: { command: sleep 1000, depends_on: [db] }\n  db: "+seeded(count+"; "+gated("go", "true"), "")+"\n")
	startNow(t, h, ws)
	testkit.WaitFor(t, "the seed to begin", func() bool { return runs(ws) == 1 })
	if err := os.Chmod(h.Seeds(), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(h.Seeds(), 0o700)
	touch(t, ws, "go")
	now := waitStates(t, c, ws, "web=failed db=failed")
	if got := service(t, now, "db").Error; !strings.Contains(got, "the seed succeeded, but LazyDev cannot remember it") {
		t.Errorf("error = %s", got)
	}
	if err := os.Chmod(h.Seeds(), 0o700); err != nil {
		t.Fatal(err)
	}
	up(t, c, ws, "web=running db=running")
	expectRuns(t, ws, "after the repair", 2)
}

// An unreadable record is no proof that the data is new.
func TestSeedWithABrokenRecord(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+seeded(count+"; [ -e go ]", "")+"\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "db=failed")
	records, err := filepath.Glob(filepath.Join(h.Seeds(), "*"))
	if err != nil || len(records) != 1 {
		t.Fatalf("records = %v, %v", records, err)
	}
	testkit.Write(t, records[0], testkit.Read(records[0])[:10])
	touch(t, ws, "go")
	up(t, c, ws, "db=running")
	expectRuns(t, ws, "with a broken record", 1)
}

// The record says that the data is new, but it is about another volume: the user
// put a backup in its place, or uses another Docker now.
func TestSeedOfAVolumeThatTookThePlaceOfAnother(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+seeded(count+"; [ -e go ]", "")+"\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "db=failed")
	name := volumes(t, h)[0]
	create := []string{"volume", "create"}
	for _, label := range []string{"lazydev.home", "lazydev.service", "lazydev.name", "lazydev.path"} {
		create = append(create, "--label", label+"="+testkit.RunDocker(t, "volume", "inspect", "--format", `{{index .Labels "`+label+`"}}`, name))
	}
	testkit.RunDocker(t, "volume", "rm", name)
	testkit.RunDocker(t, append(create, name)...)
	touch(t, ws, "go")
	now := up(t, c, ws, "db=running")
	expectRuns(t, ws, "with another volume", 1)
	if len(seedWarnings(now)) != 1 {
		t.Errorf("warnings = %q", now.Warnings)
	}
}

func TestSeedByHandWhileOthersUseTheDatabase(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, `services:
  web: { command: sleep 1000, depends_on: [db] }
  later: { command: sleep 1000, depends_on: [db] }
  db: `+seeded(count+"; "+gated("go", "cat result 2>/dev/null; [ ! -e result ]"), "")+"\n")
	touch(t, ws, "go")
	if _, err := c.Up(t.Context(), ws.ID, "web"); err != nil {
		t.Fatal(err)
	}
	before := waitStates(t, c, ws, "web=running later=stopped db=running")
	if err := os.Remove(beside(ws, "go")); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, beside(ws, "result"), "duplicate key")

	type answer struct {
		result api.ActionResult
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		result, err := c.Seed(t.Context(), ws.ID, "db", true)
		answered <- answer{result, err}
	}()
	now := waitStates(t, c, ws, "web=running later=stopped db=seeding")
	if web := service(t, now, "web"); len(web.Missing) != 0 {
		t.Errorf("web did not lose its database, and misses %v", web.Missing)
	}
	if _, err := c.Seed(t.Context(), ws.ID, "db", true); errorCode(err) != api.CodeBadRequest || !strings.Contains(err.Error(), "already runs") {
		t.Errorf("two seeds at once: %v", err)
	}
	startNow(t, h, ws, "later")
	waitStates(t, c, ws, "web=running later=waiting db=seeding")
	touch(t, ws, "go")
	got := <-answered
	if got.err != nil || len(got.result.Failures) != 1 || got.result.Failures[0].Service != "db" ||
		!strings.Contains(got.result.Failures[0].Message, "the seed failed with exit code 1:\n    duplicate key") {
		t.Errorf("%+v, %v", got.result.Failures, got.err)
	}
	// Those that use the database keep it, and nothing forgets the first seed.
	after := waitStates(t, c, ws, "web=running later=running db=running")
	if *service(t, before, "web").PID != *service(t, after, "web").PID ||
		service(t, before, "db").StartedAt.Compare(*service(t, after, "db").StartedAt) != 0 {
		t.Error("the failure of the seed restarted something")
	}
	if seed := service(t, after, "db").Seed; done(*seed) != "true" || !strings.Contains(seed.Error, "duplicate key") {
		t.Errorf("seed = %+v", seed)
	}
	restart(t, c, ws, "db")
	waitState(t, c, ws.ID, "db", api.StateRunning)
	expectRuns(t, ws, "after a restart", 2)
}

func TestStopDuringASeedByHand(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+seeded(count+"; "+gated("go", "true"), "")+"\n")
	touch(t, ws, "go")
	up(t, c, ws, "db=running")
	if err := os.Remove(beside(ws, "go")); err != nil {
		t.Fatal(err)
	}
	answered := make(chan api.ActionResult, 1)
	go func() {
		result, _ := c.Seed(t.Context(), ws.ID, "db", true)
		answered <- result
	}()
	testkit.WaitFor(t, "the second seed", func() bool { return runs(ws) == 2 })
	down(t, c, ws)
	if got := (<-answered).Failures; len(got) != 1 || !strings.Contains(got[0].Message, "stopped before its end") {
		t.Errorf("failures = %+v", got)
	}
	// The first seed still counts.
	up(t, c, ws, "db=running")
	expectRuns(t, ws, "after the next start", 2)
}

// The seed belongs to the daemon, like everything that it starts.
func TestClientThatLeavesDuringASeed(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+seeded(count+"; "+gated("go", "true"), "")+"\n")
	touch(t, ws, "go")
	up(t, c, ws, "db=running")
	if err := os.Remove(beside(ws, "go")); err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	left := make(chan error, 1)
	go func() {
		_, err := c.Seed(ctx, ws.ID, "db", true)
		left <- err
	}()
	testkit.WaitFor(t, "the second seed", func() bool { return runs(ws) == 2 })
	leave()
	if err := <-left; err == nil {
		t.Error("the client did not leave")
	}
	if state := service(t, current(t, c, ws), "db").State; state != api.StateSeeding {
		t.Errorf("db is %s once the client left", state)
	}
	touch(t, ws, "go")
	waitStates(t, c, ws, "db=running")
	said := texts(logs(t, c, ws, api.LogQuery{}).Lines)
	if count := strings.Count(said, "[end ended with exit code 0]"); count != 2 {
		t.Errorf("%d seeds ended well:\n%s", count, said)
	}
}

func TestSeedRefusals(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	t.Setenv("STEPS", testkit.Dir(t))
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  db: { image: x, data: /a, seed: { command: touch ran } }
  bare: { image: x, data: /a }
  web: { command: sleep 1000 }
`)
	refused := func(name, want string, code api.ErrorCode) {
		t.Helper()
		if _, err := c.Seed(t.Context(), ws.ID, name, true); errorCode(err) != code || !strings.Contains(err.Error(), want) {
			t.Errorf("seed %q: %v, want %q", name, err, want)
		}
	}
	refused("db", "db does not run, and its seed needs it. Start it first: lazydev up db", api.CodeBadRequest)
	refused("bare", `service "bare" has no seed in the workspace file`, api.CodeBadRequest)
	refused("web", `service "web" has no seed in the workspace file`, api.CodeBadRequest)
	refused("nope", `no service named "nope"`, api.CodeServiceNotFound)
	refused("", "a seed needs the name of one database", api.CodeBadRequest)
	startNow(t, h, ws, "db")
	waitNotReady(t, c, ws, "db", "downloading")
	refused("db", "db is not ready yet", api.CodeBadRequest)
	down(t, c, ws)
	testkit.Write(t, ws.File, "services: { db: { image: x, data: a } }\n")
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: beside(ws, "")}); err != nil {
		t.Fatal(err)
	}
	refused("db", "", api.CodeInvalidWorkspace)
	if started(ws, "ran") {
		t.Error("the seed ran")
	}
}

// The address of the seed comes from the file, and the database still has the
// old one.
func TestSeedByHandOfAnOutdatedDatabase(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	write := func(port int) string {
		return "services:\n  db: " + seeded(count, fmt.Sprintf(", port: %d", port)) + "\n"
	}
	ws := open(t, c, write(testkit.FreePort(t)))
	up(t, c, ws, "db=running")
	reopen(t, c, ws, write(testkit.FreePort(t)))
	if _, err := c.Seed(t.Context(), ws.ID, "db", true); errorCode(err) != api.CodeBadRequest ||
		!strings.Contains(err.Error(), "db started before a change of port, container_port. Restart it first: lazydev restart db") {
		t.Errorf("%v", err)
	}
	expectRuns(t, ws, "after the refusal", 1)
}

// What the seed prints may have secrets, and the log of the daemon is read by
// others when something goes wrong.
func TestSeedStaysOutOfTheLogOfTheDaemon(t *testing.T) {
	var log strings.Builder
	dir := testkit.Docker(t)
	t.Run("daemon", func(t *testing.T) {
		c, _ := testkit.Daemon(t, dir, func(options *daemon.Options) { options.Log = slog.New(slog.NewTextHandler(&log, nil)) })
		ws := open(t, c, "services:\n  db: "+seeded("echo my-secret; exit 3", "")+"\n")
		if _, err := c.Up(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
		waitStates(t, c, ws, "db=failed")
	})
	if said := log.String(); strings.Contains(said, "my-secret") || !strings.Contains(said, "the seed failed with exit code 3") {
		t.Errorf("log of the daemon:\n%s", said)
	}
}
