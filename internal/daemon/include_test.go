package daemon_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// team is a folder with several workspace files, and their daemon.
type team struct {
	t      *testing.T
	client *client.Client
	home   home.Home
	dir    string
}

func newTeam(t *testing.T, dir string, files map[string]string) *team {
	t.Helper()
	c, h := testkit.Daemon(t, dir)
	team := &team{t: t, client: c, home: h, dir: testkit.Dir(t)}
	for name, content := range files {
		team.write(name, content)
	}
	return team
}

func (m *team) write(name, content string) {
	m.t.Helper()
	testkit.Write(m.t, filepath.Join(m.dir, name+".yaml"), content)
}

// open reads a file of the folder. It may have mistakes when it is known.
func (m *team) open(name string) api.Workspace {
	m.t.Helper()
	ws, err := m.client.Open(m.t.Context(), api.OpenRequest{Dir: m.dir, File: name + ".yaml"})
	if err != nil {
		m.t.Fatal(err)
	}
	return ws
}

func (m *team) up(name string, services ...string) api.Workspace {
	m.t.Helper()
	return mustUp(m.t, m.client, m.open(name), services...)
}

// down stops services, and returns what was left for others.
func (m *team) down(name string, services ...string) []api.Kept {
	m.t.Helper()
	result, err := m.client.Down(m.t.Context(), m.open(name).ID, services...)
	if err != nil || len(result.Failures) != 0 {
		m.t.Fatalf("down: %+v, %v", result.Failures, err)
	}
	return result.Kept
}

// expect compares the state of every service, with the names of the workspaces
// that it runs for.
func (m *team) expect(name, want string) api.Workspace {
	m.t.Helper()
	ws := m.open(name)
	if got := usage(ws); got != want {
		m.t.Fatalf("%s is %s\nwant %s", name, got, want)
	}
	return ws
}

func usage(ws api.Workspace) string {
	all := make([]string, len(ws.Services))
	for i, s := range ws.Services {
		all[i] = s.Name + "=" + string(s.State)
		if len(s.UsedBy) > 0 {
			all[i] += "(" + workspaceNames(s.UsedBy) + ")"
		}
	}
	return strings.Join(all, " ")
}

func workspaceNames(all []api.WorkspaceRef) string {
	names := make([]string, len(all))
	for i, ws := range all {
		names[i] = ws.Name
	}
	return strings.Join(names, " ")
}

func (m *team) pid(name, service string) int {
	m.t.Helper()
	for _, s := range m.open(name).Services {
		if s.Name == service && s.PID != nil {
			return *s.PID
		}
	}
	m.t.Fatalf("%s of %s has no process", service, name)
	return 0
}

// two are workspaces that share a database.
func two() map[string]string {
	return map[string]string{
		"data": "services: { db: { command: sleep 1000 } }\n",
		"shop": "include: [data.yaml]\nservices: { web: { command: sleep 1000, depends_on: [db] } }\n",
		"blog": "include: [data.yaml]\nservices: { site: { command: sleep 1000, depends_on: [db] } }\n",
	}
}

func TestOneInstanceRunsForTwoWorkspaces(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	m.expect("shop", "web=running(shop) db=running(shop)")
	pid := m.pid("shop", "db")

	// It is up, and blog has nothing to do with it yet.
	blog := m.expect("blog", "site=stopped db=running(shop)")
	if up, total := blog.Count(); up != 0 || total != 2 || blog.Active() {
		t.Errorf("blog counts %d/%d, active: %v", up, total, blog.Active())
	}

	m.up("blog")
	blog = m.expect("blog", "site=running(blog) db=running(blog shop)")
	if m.pid("blog", "db") != pid {
		t.Error("blog has another instance")
	}
	if db := service(t, blog, "db"); db.Origin != "data" || db.File != filepath.Join(m.dir, "data.yaml") ||
		db.ID != service(t, m.open("shop"), "db").ID || workspaceNames(db.SharedWith) != "shop" {
		t.Errorf("unexpected shared service: %+v", db)
	}
	if len(blog.Includes) != 1 || blog.Includes[0].Name != "data" || blog.Includes[0].File != filepath.Join(m.dir, "data.yaml") {
		t.Errorf("includes = %+v", blog.Includes)
	}

	kept := m.down("shop")
	if len(kept) != 1 || kept[0].Service != "db" || workspaceNames(kept[0].UsedBy) != "blog" || !strings.Contains(kept[0].Message, "workspace blog uses it") {
		t.Errorf("kept = %+v", kept)
	}
	shop := m.expect("shop", "web=stopped db=running(blog)")
	if shop.Active() || m.pid("blog", "db") != pid {
		t.Errorf("shop is active: %v, or db has another process", shop.Active())
	}
	// Once more: what runs for blog only is nothing to tell any more.
	if kept := m.down("shop"); len(kept) != 0 {
		t.Errorf("kept = %+v", kept)
	}

	if kept := m.down("blog"); len(kept) != 0 {
		t.Errorf("kept = %+v", kept)
	}
	m.expect("blog", "site=stopped db=stopped")
	if testkit.Exists(pid) {
		t.Error("the shared service still runs")
	}
}

// The file that defines the service is a workspace too.
func TestAnIncludedFileIsAWorkspaceToo(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("data")
	m.up("shop")
	m.down("data")
	m.expect("data", "db=running(shop)")
	m.down("shop")
	m.expect("data", "db=stopped")
}

func TestDownOfANamedServiceThatAnotherWorkspaceUses(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	m.up("blog")
	kept := m.down("shop", "db")
	if len(kept) != 1 || kept[0].Service != "db" || workspaceNames(kept[0].UsedBy) != "blog" {
		t.Errorf("kept = %+v", kept)
	}
	m.expect("shop", "web=running(shop) db=running(blog)")
	// The last one that uses it stops it, and shop said that it does not.
	m.down("blog", "db")
	m.expect("shop", "web=running(shop) db=stopped")

	// A request that names it always gets an answer about it.
	m.up("blog", "db")
	m.down("shop")
	if kept := m.down("shop", "db"); len(kept) != 1 {
		t.Errorf("kept = %+v", kept)
	}
}

func TestDownAllStopsWhatIsShared(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	m.up("blog")
	results, err := m.client.DownAll(t.Context())
	if err != nil || len(results) != 2 {
		t.Fatalf("%+v, %v", results, err)
	}
	for _, result := range results {
		if len(result.Workspace.Services) != 2 || len(result.Failures) != 0 || len(result.Kept) != 0 {
			t.Errorf("unexpected result: %+v", result)
		}
	}
	m.expect("shop", "web=stopped db=stopped")
	m.expect("blog", "site=stopped db=stopped")
}

func TestRestartOfASharedService(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	m.up("blog")
	db, web, site := m.pid("shop", "db"), m.pid("shop", "web"), m.pid("blog", "site")

	// The whole workspace leaves it to the other one, like a stop then a start.
	result, err := m.client.Restart(t.Context(), m.open("shop").ID)
	if err != nil || len(result.Failures) != 0 || len(result.Kept) != 1 || !strings.Contains(result.Kept[0].Message, "lazydev restart db") {
		t.Errorf("%+v, %v", result, err)
	}
	if m.pid("shop", "db") != db || m.pid("shop", "web") == web {
		t.Error("the restart of shop must only leave db alone")
	}

	// By its name, it restarts for both.
	if result := restart(t, m.client, m.open("shop"), "db"); *service(t, result, "db").PID == db {
		t.Error("db did not restart")
	}
	m.expect("blog", "site=running(blog) db=running(blog shop)")
	if m.pid("blog", "site") != site {
		t.Error("the restart of db touched a service of blog")
	}
}

// After a crash, those that still run count on the return of the service.
func TestCrashOfASharedService(t *testing.T) {
	files := two()
	files["data"] = "services: { db: { command: \"until [ -e stop ]; do sleep 0.02; done; rm stop; exit 1\" } }\n"
	files["tool"] = "include: [data.yaml]\nservices: { once: { command: \"true\", type: task, depends_on: [db] } }\n"
	m := newTeam(t, "", files)
	m.up("shop")
	m.up("blog")
	m.up("tool")
	m.expect("tool", "once=done(tool) db=running(blog shop tool)")

	testkit.Write(t, filepath.Join(m.dir, "stop"), "")
	testkit.WaitFor(t, "db to fail", func() bool { return service(t, m.open("shop"), "db").State == api.StateFailed })
	// Nothing of tool is left, so it needs nothing any more.
	m.expect("shop", "web=running(shop) db=failed(blog shop)")
	m.expect("tool", "once=done db=failed(blog shop)")
	m.up("shop", "db")
	m.expect("tool", "once=done db=running(blog shop)")
	m.down("shop")
	m.expect("blog", "site=running(blog) db=running(blog)")
	m.down("blog")
	m.expect("blog", "site=stopped db=stopped")
}

func TestForgetAWorkspaceWhoseServiceRunsForAnother(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	m.open("blog")
	if _, err := m.client.Forget(t.Context(), api.OpenRequest{Dir: m.dir, File: "blog.yaml"}); err != nil {
		t.Errorf("blog does not run: %v", err)
	}
	if db := service(t, m.open("shop"), "db"); len(db.SharedWith) != 0 {
		t.Errorf("blog is forgotten, and still shown: %+v", db.SharedWith)
	}
	m.up("blog")
	m.down("blog", "site")
	if _, err := m.client.Forget(t.Context(), api.OpenRequest{Dir: m.dir, File: "blog.yaml"}); err == nil {
		t.Error("blog uses db, so it still runs")
	}
}

// A name that two workspaces of the list have is not enough to find one.
func TestWhoUsesAServiceWhenTwoWorkspacesHaveItsName(t *testing.T) {
	m := newTeam(t, "", two())
	m.write("old/blog", "services: { site: { command: sleep 1000 } }\n")
	m.open("old/blog")
	m.up("blog")
	expect := func(want string) {
		t.Helper()
		if kept := m.down("shop", "db"); len(kept) != 1 || !strings.Contains(kept[0].Message, want) {
			t.Errorf("kept = %+v, want %s", kept, want)
		}
	}
	expect("because the workspace blog (" + filepath.Join(m.dir, "blog.yaml") + ") uses it.")
	if _, err := m.client.Forget(t.Context(), api.OpenRequest{Dir: m.dir, File: "old/blog.yaml"}); err != nil {
		t.Fatal(err)
	}
	expect("because the workspace blog uses it.")
}

// An edit never stops anything, so a workspace can stop what it started.
func TestAFileThatLosesItsInclude(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	m.up("blog")
	m.write("shop", "services: { web: { command: sleep 1000 } }\n")
	m.expect("shop", "web=running(shop) db=running(blog shop)")
	if kept := m.down("blog"); len(kept) != 1 || workspaceNames(kept[0].UsedBy) != "shop" {
		t.Errorf("kept = %+v", kept)
	}
	m.down("shop")
	m.expect("shop", "web=stopped")
	m.expect("blog", "site=stopped db=stopped")

	// A workspace that did not use it does not show it any more.
	m.up("blog")
	m.write("shop", "include: [data.yaml]\nservices: { web: { command: sleep 1000 } }\n")
	m.expect("shop", "web=stopped db=running(blog)")
	m.write("shop", "services: { web: { command: sleep 1000 } }\n")
	m.expect("shop", "web=stopped")
}

// Moving a service to a file of its own makes another service of it.
func TestAServiceThatMovesToAnotherFile(t *testing.T) {
	m := newTeam(t, "", nil)
	port := testkit.FreePort(t)
	db := fmt.Sprintf("{ db: { command: %q, port: %d } }\n", testkit.Helper(t, "listen", port), port)
	m.write("shop", "services: "+db)
	m.up("shop")
	old := m.pid("shop", "db")

	m.write("data", "services: "+db)
	m.write("shop", "include: [data.yaml]\n")
	ws := m.expect("shop", "db=stopped db=running(shop)")
	result, err := m.client.Up(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "the service shop/db") {
		t.Errorf("%+v, %v", result.Failures, err)
	}
	restart(t, m.client, ws, "db")
	m.expect("shop", "db=running(shop)")
	if testkit.Exists(old) {
		t.Error("the one before still runs")
	}
}

// remotes are workspaces that want their shared service in different places.
func remotes(t *testing.T) (files map[string]string, port int) {
	port = testkit.FreePort(t)
	return map[string]string{
		"data": fmt.Sprintf("services: { db: { command: %q, port: %d, remotes: { int: https://db.example.com } } }\n",
			testkit.Helper(t, "listen", port), port),
		"shop": "include: [data.yaml]\nservices: { web: { command: \"echo $DB > web; sleep 1000\", depends_on: [db], env: { DB: \"${db.url}\" } } }\n",
		"blog": "include: [data.yaml]\nservices: { site: { command: \"echo $DB > site; sleep 1000\", depends_on: [db], env: { DB: \"${db.url}\" } } }\n",
	}, port
}

func TestAWorkspaceThatStartsTakesWhatRuns(t *testing.T) {
	files, port := remotes(t)
	m := newTeam(t, "", files)
	shop := m.up("shop")
	blog := setMode(t, m.client, m.open("blog"), "")
	result, err := m.client.SetMode(t.Context(), blog.ID, api.ModeRequest{Services: []string{"db"}, Mode: "int", SwitchOptions: noRestart})
	if err != nil || len(result.Kept) != 1 || !strings.Contains(result.Kept[0].Message, "workspace shop uses it") {
		t.Errorf("%+v, %v", result.Kept, err)
	}

	blog = m.up("blog")
	waitFile(t, blog, "site", fmt.Sprintf("http://localhost:%d", port))
	db := service(t, blog, "db")
	if db.Mode != "local" || db.WantedMode != "int" || db.State != api.StateRunning {
		t.Errorf("unexpected service: %+v", db)
	}
	if len(blog.Warnings) != 1 || !strings.Contains(blog.Warnings[0], "db is local here too, because the workspace shop uses it. Its mode int applies once it has stopped") {
		t.Errorf("warnings = %q", blog.Warnings)
	}

	// The stop of shop changes nothing for blog.
	m.down("shop")
	blog = m.expect("blog", "site=running(blog) db=running(blog)")
	if db := service(t, blog, "db"); db.Mode != "local" || len(db.Outdated) != 0 || len(service(t, blog, "site").Outdated) != 0 {
		t.Errorf("unexpected services: %+v", blog.Services)
	}
	// Nobody else needs it now, so the same choice moves it.
	blog = setMode(t, m.client, blog, "int", "db")
	if got := usage(blog); got != "site=running(blog) db=remote" || testkit.Exists(*service(t, shop, "db").PID) {
		t.Errorf("blog is %s", got)
	}
	m.down("blog")
	waitFile(t, m.up("blog"), "site", "https://db.example.com")
}

// The choice of one workspace never takes a service from another one.
func TestAModeDoesNotStopWhatAnotherWorkspaceUses(t *testing.T) {
	files, _ := remotes(t)
	m := newTeam(t, "", files)
	m.up("shop")
	m.up("blog")
	pid := m.pid("shop", "db")
	for _, mode := range []string{"int", "off"} {
		result, err := m.client.SetMode(t.Context(), m.open("blog").ID, api.ModeRequest{Services: []string{"db"}, Mode: mode, SwitchOptions: noRestart})
		if err != nil || len(result.Failures) != 0 || len(result.Kept) != 1 || workspaceNames(result.Kept[0].UsedBy) != "shop" {
			t.Errorf("%+v, %v", result, err)
		}
		if blog := m.expect("blog", "site=running(blog) db=running(blog shop)"); len(service(t, blog, "site").Outdated) != 0 {
			t.Errorf("site is outdated: %+v", blog.Services)
		}
	}
	if shop := m.open("shop"); m.pid("shop", "db") != pid || len(shop.Warnings) != 0 || len(service(t, shop, "web").Outdated) != 0 {
		t.Errorf("the choice of blog changed shop: %+v", shop)
	}
	// Without it, blog is free to use another address.
	m.down("blog", "db")
	if blog := setMode(t, m.client, m.open("blog"), "int", "db"); usage(blog) != "site=running(blog) db=remote" {
		t.Errorf("blog is %s", usage(blog))
	}
	restart(t, m.client, m.open("blog"))
	waitFile(t, m.open("blog"), "site", "https://db.example.com")
	m.expect("shop", "web=running(shop) db=running(shop)")
	if m.pid("shop", "db") != pid {
		t.Error("the restart of blog touched the service of shop")
	}
}

// What another workspace starts changes nothing for one that runs.
func TestAWorkspaceThatRunsKeepsItsRemote(t *testing.T) {
	files, port := remotes(t)
	m := newTeam(t, "", files)
	setMode(t, m.client, m.open("shop"), "int", "db")
	shop := m.up("shop")
	waitFile(t, shop, "web", "https://db.example.com")
	waitFile(t, m.up("blog"), "site", fmt.Sprintf("http://localhost:%d", port))

	shop = m.expect("shop", "web=running(shop) db=remote")
	if len(shop.Warnings) != 0 || len(service(t, shop, "web").Outdated) != 0 {
		t.Errorf("shop changed: %+v", shop)
	}
	restart(t, m.client, shop)
	waitFile(t, shop, "web", "https://db.example.com")
	m.expect("blog", "site=running(blog) db=running(blog)")
	m.down("shop")
	m.expect("blog", "site=running(blog) db=running(blog)")
}

// A shared service that receives an address can only have one value for it.
func TestASharedServiceKeepsTheValuesOfItsStart(t *testing.T) {
	port := testkit.FreePort(t)
	m := newTeam(t, "", map[string]string{
		"data": fmt.Sprintf(`services:
  api: { command: "echo $DB >> api; sleep 1000", depends_on: [db], env: { DB: "${db.url}" } }
  db: { command: %q, port: %d, remotes: { int: https://db.example.com } }
`, testkit.Helper(t, "listen", port), port),
		"shop": "include: [data.yaml]\n",
		"blog": "include: [data.yaml]\n",
	})
	setMode(t, m.client, m.open("shop"), "int", "db")
	m.up("shop")
	blog := m.up("blog")
	waitFile(t, blog, "api", "https://db.example.com")
	api := service(t, m.open("blog"), "api")
	if warnings := m.open("blog").Warnings; len(api.Outdated) != 0 || len(warnings) != 1 ||
		!strings.Contains(warnings[0], "api runs as the workspace shop started it, with another DB than here. To restart it as here, for all: lazydev restart api") {
		t.Errorf("outdated = %v, warnings = %q", api.Outdated, warnings)
	}
	restart(t, m.client, m.open("blog"), "api")
	waitFile(t, blog, "api", fmt.Sprintf("https://db.example.com\nhttp://localhost:%d", port))
	if warnings := m.open("shop").Warnings; len(warnings) != 1 || !strings.Contains(warnings[0], "api runs as the workspace blog started it") {
		t.Errorf("warnings of shop = %q", warnings)
	}
	if warnings := m.open("blog").Warnings; len(warnings) != 0 {
		t.Errorf("warnings of blog = %q", warnings)
	}

	// A change of the file is one for everybody.
	m.write("data", strings.Replace(testkit.Read(filepath.Join(m.dir, "data.yaml")), "sleep 1000", "sleep 2000", 1)+"\n")
	for _, name := range []string{"shop", "blog"} {
		if api := service(t, m.open(name), "api"); !slices.Equal(api.Outdated, []string{"command"}) {
			t.Errorf("outdated in %s = %v", name, api.Outdated)
		}
	}
}

// tasks are workspaces that share a database with its migration, and each one
// has a task of its own.
func tasks(t *testing.T) (files map[string]string, port int) {
	port = testkit.FreePort(t)
	return map[string]string{
		"data": fmt.Sprintf(`services:
  db: { command: %q, port: %d, remotes: { int: "postgres://db.example.com:5432/x" } }
  migrate: { type: task, command: "echo $DB >> migrate", depends_on: [db], env: { DB: "${db.host}" } }
`, testkit.Helper(t, "listen", port), port),
		"shop": "include: [data.yaml]\nservices: { web: { command: sleep 1000, depends_on: [migrate] } }\n",
		"blog": `include: [data.yaml]
services:
  site: { command: sleep 1000, depends_on: [seed] }
  seed: { type: task, command: "echo $DB >> seed", depends_on: [migrate], env: { DB: "${db.host}" } }
`,
	}, port
}

// No task runs against something remote, whatever the file that defines it and
// the workspace that starts it.
func TestTasksAcrossWorkspacesNeverUseARemote(t *testing.T) {
	files, _ := tasks(t)
	m := newTeam(t, "", files)
	setMode(t, m.client, m.open("blog"), "int", "db")
	blog := m.up("blog")
	if got := usage(blog); got != "site=running(blog) seed=skipped db=remote migrate=skipped" {
		t.Errorf("blog is %s", got)
	}
	shop := m.up("shop")
	if got := usage(shop); got != "web=running(shop) db=running(shop) migrate=done(shop)" {
		t.Errorf("shop is %s", got)
	}
	// Blog has nothing to do with the local database.
	m.expect("blog", "site=running(blog) seed=skipped db=remote migrate=skipped")
	restart(t, m.client, m.open("blog"))
	for _, name := range []string{"migrate", "seed"} {
		result, err := m.client.Up(t.Context(), blog.ID, name)
		if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "db is remote (int)") {
			t.Errorf("%s: %+v, %v", name, result.Failures, err)
		}
	}
	waitFile(t, shop, "migrate", "localhost")

	// Started again, blog takes the local database, and so do its tasks. The
	// migration has been done for shop.
	m.down("blog")
	blog = m.up("blog")
	if got := usage(blog); got != "site=running(blog) seed=done(blog) db=running(blog shop) migrate=done(blog shop)" {
		t.Errorf("blog is %s", got)
	}
	waitFile(t, blog, "seed", "localhost")
	waitFile(t, blog, "migrate", "localhost")

	// The database stays for blog, which still wants the remote. A task that runs
	// again keeps the local address.
	m.down("shop")
	mustUp(t, m.client, blog, "migrate", "seed")
	waitFile(t, blog, "migrate", "localhost\nlocalhost")
	waitFile(t, blog, "seed", "localhost\nlocalhost")
}

// The start of a second workspace leaves the data of the first one alone.
func TestASharedTaskDoesNotRunAgainForAnotherWorkspace(t *testing.T) {
	files, _ := tasks(t)
	m := newTeam(t, "", files)
	shop := m.up("shop")
	m.up("blog")
	m.down("shop")
	m.up("shop")
	waitFile(t, shop, "migrate", "localhost")
	m.up("shop", "migrate")
	waitFile(t, shop, "migrate", "localhost\nlocalhost")
	// Its success is forgotten with the last workspace that needed it.
	m.down("shop")
	m.down("blog")
	m.up("blog")
	waitFile(t, shop, "migrate", "localhost\nlocalhost\nlocalhost")
}

// What waits for something on behalf of one workspace does not follow another.
func TestWhatWaitsForAnotherWorkspaceStaysAsItIs(t *testing.T) {
	port, cache := testkit.FreePort(t), testkit.FreePort(t)
	m := newTeam(t, "", map[string]string{
		"data": fmt.Sprintf(`services:
  api: { command: "echo $CACHE >> api; sleep 1000", depends_on: [db], env: { CACHE: "${cache.host}" } }
  db: { command: %q, port: %d, ready: { command: test -e open } }
  cache: { command: %q, port: %d, remotes: { int: https://cache.example.com } }
`, testkit.Helper(t, "listen", port), port, testkit.Helper(t, "listen", cache), cache),
		"shop": "include: [data.yaml]\n",
		"blog": "include: [data.yaml]\nservices: { site: { command: sleep 1000, depends_on: [api] } }\n",
	})
	shop := startNow(t, m.home, m.open("shop"), "api").Workspace
	m.expect("blog", "site=stopped api=waiting(shop) db=starting(shop) cache=stopped")
	setMode(t, m.client, m.open("blog"), "int", "cache")
	startNow(t, m.home, m.open("blog"), "site")
	setMode(t, m.client, m.open("blog"), "off", "cache")
	setMode(t, m.client, m.open("blog"), "int", "cache")
	if api := service(t, m.open("shop"), "api"); len(api.Outdated) != 0 || api.State != "waiting" {
		t.Errorf("unexpected service of shop: %+v", api)
	}

	// The workspace that started it leaves, and what it needs stays for blog.
	m.down("shop")
	m.expect("blog", "site=waiting(blog) api=waiting(blog) db=starting(blog) cache=remote")
	testkit.Write(t, filepath.Join(m.dir, "open"), "")
	testkit.WaitFor(t, "blog to run", func() bool {
		return usage(m.open("blog")) == "site=running(blog) api=running(blog) db=running(blog) cache=remote"
	})
	waitFile(t, shop, "api", "localhost")
}

func TestResetOfASharedDatabase(t *testing.T) {
	t.Parallel()
	m := newTeam(t, testkit.Docker(t), map[string]string{
		"data": "services: { db: " + keeper(", data: /a") + " }\n",
		"shop": "include: [data.yaml]\nservices: { load: { type: task, command: echo run >> load, depends_on: [db] }, web: { command: sleep 1000, depends_on: [load] } }\n",
		"blog": "include: [data.yaml]\nservices: { fill: { type: task, command: echo run >> fill, depends_on: [db] } }\n",
	})
	shop, blog := m.up("shop"), m.up("blog")
	waitStates(t, m.client, shop, "load=done web=running db=running")
	waitStates(t, m.client, blog, "fill=done db=running")
	if got := volumes(t, m.home); len(got) != 1 {
		t.Errorf("the two workspaces have the volumes %v", got)
	}
	in(t, m.client, shop, "db", "echo more >> /a/runs")

	_, err := m.client.Reset(t.Context(), shop.ID, "db")
	if errorCode(err) != api.CodeBadRequest || !strings.Contains(err.Error(), "db keeps its data, because the workspace blog uses it too") {
		t.Errorf("the reset gives %v", err)
	}
	if got := in(t, m.client, shop, "db", "cat /a/runs"); got != "run\nmore" {
		t.Errorf("the data is %q", got)
	}

	// Blog still has its task done, and no process: its work is gone as well.
	m.down("blog", "db")
	if result, err := m.client.Reset(t.Context(), shop.ID, "db"); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	waitStates(t, m.client, shop, "load=done web=running db=running")
	waitFile(t, shop, "load", "run\nrun")
	m.expect("blog", "fill=stopped db=running(shop)")
	if got := in(t, m.client, shop, "db", "cat /a/runs"); got != "run" {
		t.Errorf("the data after the reset is %q", got)
	}
	// Nothing else keeps it up.
	m.down("shop")
	m.expect("blog", "fill=stopped db=stopped")
}

// A change in an included file is seen without a command.
func TestChangesOfAnIncludedFileAreSeen(t *testing.T) {
	m := newTeam(t, "", two())
	m.up("shop")
	list := func() api.Workspace {
		t.Helper()
		all, err := m.client.Workspaces(t.Context())
		if err != nil || len(all) != 1 {
			t.Fatalf("%+v, %v", all, err)
		}
		return all[0]
	}
	m.write("data", "services: { db: { command: sleep 2000 }, cache: { command: sleep 1000 } }\n")
	if got := list(); usage(got) != "web=running(shop) db=running(shop) cache=stopped" || !slices.Equal(service(t, got, "db").Outdated, []string{"command"}) {
		t.Errorf("shop is %s, %+v", usage(got), got.Services)
	}

	// The last valid version stays, and the error says where the mistake is.
	m.write("data", "services: { db: { comand: sleep 1000 } }\n")
	broken := list()
	want := fmt.Sprintf("%[1]s/data.yaml:1:19: unknown key \"comand\" in service \"db\"", m.dir)
	route := fmt.Sprintf("\n  included by %s/shop.yaml:1:11", m.dir)
	if usage(broken) != "web=running(shop) db=running(shop) cache=stopped" || !strings.Contains(broken.Error, want) || !strings.HasSuffix(broken.Error, route) {
		t.Errorf("shop is %s, with the error %q", usage(broken), broken.Error)
	}
	_, err := m.client.Up(t.Context(), broken.ID)
	if errorCode(err) != api.CodeInvalidWorkspace {
		t.Fatalf("up gives %v", err)
	}
	problem := err.(*api.Error).Problems[0]
	if place := (api.Place{File: filepath.Join(m.dir, "shop.yaml"), Line: 1, Column: 11}); problem.File != filepath.Join(m.dir, "data.yaml") ||
		problem.Line != 1 || !slices.Equal(problem.IncludedBy, []api.Place{place}) {
		t.Errorf("unexpected problem: %+v", problem)
	}

	// The second file does not exist yet.
	m.write("data", "include: [more/cache.yaml]\nservices: { db: { command: sleep 1000 } }\n")
	if got := list(); !strings.Contains(got.Error, "data.yaml:1:11: cannot include "+filepath.Join(m.dir, "more/cache.yaml")+": there is no such file") {
		t.Errorf("error = %q", got.Error)
	}
	m.write("more/cache", "services: { cache: { command: sleep 1000 } }\n")
	if got := list(); got.Error != "" || usage(got) != "web=running(shop) db=running(shop) cache=stopped" {
		t.Errorf("shop is %s, with the error %q", usage(got), got.Error)
	}
}

// The events of a workspace follow what the others do with its services.
func TestEventsTellWhoUsesAService(t *testing.T) {
	files := two()
	files["data"] = "services: { db: { command: sleep 1000, configs: { debug: { env: { LEVEL: debug } } } } }\n"
	m := newTeam(t, "", files)
	m.up("shop")
	shop := m.open("shop")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	events, err := m.client.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	wait := func(what string, arrived func(ws api.Workspace) bool) {
		t.Helper()
		for {
			event, err := events.Next()
			if err != nil {
				t.Fatalf("no event with %s: %v", what, err)
			}
			if event.Workspace != nil && event.Workspace.ID == shop.ID && arrived(*event.Workspace) {
				return
			}
		}
	}
	used := func(want string) {
		t.Helper()
		wait(want, func(ws api.Workspace) bool { return usage(ws) == want })
	}
	sharedWith := func(want string) {
		t.Helper()
		wait("db shared with "+want, func(ws api.Workspace) bool {
			return workspaceNames(service(t, ws, "db").SharedWith) == want
		})
	}
	used("web=running(shop) db=running(shop)")
	m.open("blog")
	sharedWith("blog")
	m.up("blog")
	used("web=running(shop) db=running(blog shop)")
	m.down("blog")
	used("web=running(shop) db=running(shop)")
	if _, err := m.client.Forget(t.Context(), api.OpenRequest{Dir: m.dir, File: "blog.yaml"}); err != nil {
		t.Fatal(err)
	}
	sharedWith("")

	// The choices of who started a service say what is outdated for all.
	m.up("blog")
	m.down("shop", "db")
	m.up("shop", "db")
	restart(t, m.client, m.open("blog"), "db")
	m.config("blog", "debug", "db")
	wait("db outdated", func(ws api.Workspace) bool { return slices.Equal(service(t, ws, "db").Outdated, []string{"LEVEL"}) })
}

// Two workspaces start and stop at the same time. Whoever has started always
// finds the shared service up, and nothing is left at the end.
func TestSharedServiceUnderConcurrentUse(t *testing.T) {
	m := newTeam(t, "", two())
	var all sync.WaitGroup
	for _, name := range []string{"shop", "blog"} {
		ws := m.open(name)
		all.Go(func() {
			for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
				result, err := m.client.Up(t.Context(), ws.ID)
				if err != nil || len(result.Failures) != 0 {
					t.Errorf("up of %s: %+v, %v", name, result.Failures, err)
					return
				}
				if now, err := m.client.Workspace(t.Context(), ws.ID, "db"); err != nil || now.Services[0].State != api.StateRunning || !now.Uses(now.Services[0]) {
					t.Errorf("%s runs without its database: %+v, %v", name, now.Services, err)
					return
				}
				if result, err := m.client.Down(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
					t.Errorf("down of %s: %+v, %v", name, result.Failures, err)
					return
				}
			}
		})
	}
	all.Wait()
	m.expect("shop", "web=stopped db=stopped")
}

// A start during a stop gives the service the choices of who starts it.
func TestStartDuringTheStopOfAnotherWorkspace(t *testing.T) {
	files := two()
	ignored := filepath.Join(testkit.Dir(t), "ignored")
	files["data"] = fmt.Sprintf("services: { db: { command: \"trap 'touch %s; sleep 0.3; exit' TERM; sleep 1000 & wait\" } }\n", ignored)
	m := newTeam(t, "", files)
	shop := m.up("shop")
	done := make(chan error, 1)
	go func() {
		_, err := m.client.Down(t.Context(), shop.ID)
		done <- err
	}()
	testkit.WaitFor(t, "db to stop", func() bool { return service(t, m.open("shop"), "db").State == api.StateStopping })
	blog := m.up("blog")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m.expect("blog", "site=running(blog) db=running(blog)")
	if by := service(t, blog, "db").StartedBy; by == nil || by.Name != "blog" {
		t.Errorf("db was started by %+v", by)
	}
}

// When two workspaces start together, the service counts for both, whoever comes
// first. Otherwise the stop of one would take it from the other.
func TestTwoWorkspacesThatStartTogether(t *testing.T) {
	m := newTeam(t, "", two())
	names := []string{"shop", "blog"}
	ids := map[string]string{}
	for _, name := range names {
		ids[name] = m.open(name).ID
	}
	together := func(act func(id string) (api.ActionResult, error)) {
		t.Helper()
		var all sync.WaitGroup
		for _, name := range names {
			all.Go(func() {
				if result, err := act(ids[name]); err != nil || len(result.Failures) != 0 {
					t.Errorf("%s: %+v, %v", name, result.Failures, err)
				}
			})
		}
		all.Wait()
	}
	for range 30 {
		together(func(id string) (api.ActionResult, error) { return m.client.Up(t.Context(), id) })
		m.expect("shop", "web=running(shop) db=running(blog shop)")
		together(func(id string) (api.ActionResult, error) { return m.client.Down(t.Context(), id) })
		m.expect("shop", "web=stopped db=stopped")
	}
}
