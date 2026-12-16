package daemon_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestTaskIsReadyWhenItSucceeds(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  migrate: { command: %q, type: task }
  orders: { command: sleep 1000, depends_on: [migrate] }
`, gated("go", "exit $(cat go)")))
	startNow(t, h, ws)
	now := waitStates(t, c, ws, "migrate=running orders=waiting")
	if migrate := service(t, now, "migrate"); migrate.Ready || migrate.Type != api.TypeTask || service(t, now, "orders").Type != api.TypeService {
		t.Errorf("%+v", now.Services)
	}
	testkit.Write(t, beside(ws, "go"), "9")
	now = waitStates(t, c, ws, "migrate=failed orders=failed")
	if migrate := service(t, now, "migrate"); *migrate.ExitCode != 9 || migrate.Error != "" {
		t.Errorf("%+v", migrate)
	}
	if got := service(t, now, "orders").Error; got != "not started, because migrate failed" {
		t.Errorf("error = %q", got)
	}

	testkit.Write(t, beside(ws, "go"), "0")
	if result, err := c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	now = waitStates(t, c, ws, "migrate=done orders=running")
	if migrate := service(t, now, "migrate"); !migrate.Ready || migrate.PID != nil || *migrate.ExitCode != 0 {
		t.Errorf("%+v", migrate)
	}
}

func TestWhenATaskRunsAgain(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  migrate: { command: echo run >> runs, type: task }
  orders: { command: sleep 1000, depends_on: [migrate] }
`)
	count := 0
	for _, step := range []struct {
		name string
		do   func() (api.ActionResult, error)
		runs int
	}{
		{"up", func() (api.ActionResult, error) { return c.Up(t.Context(), ws.ID) }, 1},
		{"restart orders", func() (api.ActionResult, error) { return c.Restart(t.Context(), ws.ID, "orders") }, 0},
		{"down orders", func() (api.ActionResult, error) { return c.Down(t.Context(), ws.ID, "orders") }, 0},
		{"up orders", func() (api.ActionResult, error) { return c.Up(t.Context(), ws.ID, "orders") }, 0},
		{"up again", func() (api.ActionResult, error) { return c.Up(t.Context(), ws.ID) }, 1},
		{"up migrate", func() (api.ActionResult, error) { return c.Up(t.Context(), ws.ID, "migrate") }, 1},
		{"restart", func() (api.ActionResult, error) { return c.Restart(t.Context(), ws.ID) }, 1},
		{"down", func() (api.ActionResult, error) { return c.Down(t.Context(), ws.ID) }, 0},
		{"up orders after down", func() (api.ActionResult, error) { return c.Up(t.Context(), ws.ID, "orders") }, 1},
	} {
		result, err := step.do()
		if err != nil || len(result.Failures) != 0 {
			t.Fatalf("%s: %+v, %v", step.name, result, err)
		}
		count += step.runs
		if got := runs(ws); got != count {
			t.Fatalf("after %s the task ran %d times, want %d", step.name, got, count)
		}
	}
	waitStates(t, c, ws, "migrate=done orders=running")
}

// The task succeeded long ago, which says nothing about the database today.
func TestWhatATaskNeedsIsNeededAfterIt(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate: { command: echo run >> runs, type: task, depends_on: [db] }
  db: { command: %q, ready: { log: up } }
`, gated("go", "rm go; echo up; sleep 1000")))
	touch(t, ws, "go")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "orders=running migrate=done db=running")
	if _, err := c.Down(t.Context(), ws.ID, "db", "orders"); err != nil {
		t.Fatal(err)
	}
	startNow(t, h, ws, "orders")
	now := waitStates(t, c, ws, "orders=waiting migrate=done db=starting")
	if missing := service(t, now, "orders").Missing; !slices.Equal(missing, []string{"db"}) {
		t.Errorf("missing = %v", missing)
	}
	touch(t, ws, "go")
	waitStates(t, c, ws, "orders=running migrate=done db=running")
	if got := runs(ws); got != 1 {
		t.Errorf("the task ran %d times, want once", got)
	}
}

func TestRunningServiceDoesNotMissATaskThatRunsAgain(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  migrate: { command: "[ ! -e again ] || sleep 1000", type: task }
  orders: { command: sleep 1000, depends_on: [migrate] }
`)
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	touch(t, ws, "again")
	if _, err := c.Up(t.Context(), ws.ID, "migrate"); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "migrate=running orders=running")
	if missing := service(t, now, "orders").Missing; len(missing) != 0 {
		t.Errorf("missing = %v", missing)
	}
}
