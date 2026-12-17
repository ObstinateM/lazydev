package daemon_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestResetOfARunningDatabase(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, fmt.Sprintf(`services:
  web: { command: sleep 1000, depends_on: [load] }
  load: { command: echo run >> load, type: task, depends_on: [orders] }
  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate: { command: echo run >> migrate, type: task, depends_on: [db] }
  never: { command: echo run >> never, type: task, depends_on: [db] }
  other: { command: echo run >> other, type: task, depends_on: [cache] }
  db: %s
  cache: %s
`, keeper(", data: /a"), keeper(", data: /a")))
	if _, err := c.Up(t.Context(), ws.ID, "web", "other"); err != nil {
		t.Fatal(err)
	}
	running := "web=running load=done orders=running migrate=done never=stopped other=done db=running cache=running"
	before := waitStates(t, c, ws, running)
	in(t, c, ws, "db", "echo more >> /a/runs")
	in(t, c, ws, "cache", "echo more >> /a/runs")

	result, err := c.Reset(t.Context(), ws.ID, "db")
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("reset: %+v, %v", result, err)
	}
	after := waitStates(t, c, ws, running)
	if got := in(t, c, ws, "db", "cat /a/runs"); got != "run" {
		t.Errorf("the data after the reset is %q", got)
	}
	if got := in(t, c, ws, "cache", "cat /a/runs"); got != "run\nmore" {
		t.Errorf("the reset of db changed the data of cache: %q", got)
	}
	// What filled the database runs again, and only that.
	waitFile(t, ws, "migrate", "run\nrun")
	waitFile(t, ws, "load", "run\nrun")
	waitFile(t, ws, "other", "run")
	waitFile(t, ws, "never", "")
	for _, name := range []string{"web", "orders"} {
		if *service(t, before, name).PID != *service(t, after, name).PID {
			t.Errorf("the reset restarted %s", name)
		}
	}
}

func TestResetOfAStoppedDatabase(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+keeper(", data: /a")+`
  migrate: { command: echo run >> migrate, type: task, depends_on: [db] }
  orders: { command: sleep 1000, depends_on: [migrate] }
`)
	// There is nothing to remove yet, which is what was asked for.
	if result, err := c.Reset(t.Context(), ws.ID, "db"); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	up(t, c, ws, "db=running migrate=done orders=running")
	down(t, c, ws, "db")
	if result, err := c.Reset(t.Context(), ws.ID, "db"); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	waitStates(t, c, ws, "db=stopped migrate=stopped orders=running")
	if left := volumes(t, h); len(left) != 0 {
		t.Errorf("volumes = %v", left)
	}
	// The migration is needed again, although nobody asks for it by name.
	if _, err := c.Up(t.Context(), ws.ID, "orders"); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "db=running migrate=done orders=running")
	waitFile(t, ws, "migrate", "run\nrun")
}

func TestResetRefusals(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services: { db: { image: x, data: /a }, cache: { image: x }, web: { command: sleep 1000 },
  far: { image: x, data: /a, mode: int, remotes: { int: https://example.com } }, away: { image: x, data: /a, mode: "off" } }
`)
	for name, want := range map[string]string{
		"far":   "far is remote (int), and LazyDev only empties a database that runs on this machine",
		"away":  "away is off, and LazyDev only empties a database that runs on this machine",
		"cache": `service "cache" has no data`,
		"web":   `service "web" has no data`,
		"nope":  `no service named "nope"`,
	} {
		if _, err := c.Reset(t.Context(), ws.ID, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("reset %s: %v, want %q", name, err, want)
		}
	}
	// A forgotten name must not mean all of them.
	for _, body := range []string{"{}", `{"services":["db","cache"]}`} {
		if _, failure := post(t, h, ws, "reset", body); failure == nil || failure.Code != api.CodeBadRequest {
			t.Errorf("reset with %s: %v", body, failure)
		}
	}
	testkit.Write(t, ws.File, "services: { db: { image: x, data: a } }\n")
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: beside(ws, "")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reset(t.Context(), ws.ID, "db"); errorCode(err) != api.CodeInvalidWorkspace {
		t.Errorf("reset with an invalid file: %v", err)
	}
}
