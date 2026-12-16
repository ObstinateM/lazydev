package daemon_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func started(ws api.Workspace, file string) bool {
	_, err := os.Stat(beside(ws, file))
	return err == nil
}

func TestATaskIsSkippedWhenItsDatabaseIsRemote(t *testing.T) {
	for name, task := range map[string]string{
		"it depends on":       `depends_on: [db]`,
		"whose address":       `env: { DB: "${db.url}" }`,
		"behind another task": `depends_on: [schema]`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := testkit.Daemon(t, "")
			port := testkit.FreePort(t)
			ws := open(t, c, fmt.Sprintf(`services:
  orders: { command: sleep 1000, depends_on: [migrate, db] }
  migrate: { type: task, command: touch migrated, %s }
  schema: { type: task, command: touch created, depends_on: [db] }
  db: { command: %q, port: %d, remotes: { int: "postgres://db.example.com:5432/shop" } }
`, task, testkit.Helper(t, "listen", port), port))

			const reason = "db is remote (int), and the task has no allow_remote: true"
			now := setMode(t, c, ws, "int", "db")
			migrate := service(t, now, "migrate")
			if migrate.State != api.StateSkipped || migrate.Skipped != reason || !migrate.Ready {
				t.Errorf("unexpected task before the start: %+v", migrate)
			}
			if now = mustUp(t, c, ws); states(now) != "orders=running migrate=skipped schema=skipped db=remote" {
				t.Errorf("states are %s", states(now))
			}
			if now = restart(t, c, ws); states(now) != "orders=running migrate=skipped schema=skipped db=remote" {
				t.Errorf("states after a restart are %s", states(now))
			}
			// The answer about one service says what was left out.
			if now = mustUp(t, c, ws, "orders"); service(t, now, "migrate").Skipped != reason {
				t.Errorf("the answer hides the skipped task: %s", states(now))
			}
			if orders := service(t, now, "orders"); len(orders.Missing) != 0 {
				t.Errorf("orders misses %v", orders.Missing)
			}

			want := []api.Failure{{Service: "migrate", Message: "not started, because " + reason}}
			for _, action := range []func(context.Context, string, ...string) (api.ActionResult, error){c.Up, c.Restart} {
				result, err := action(t.Context(), ws.ID, "migrate")
				if err != nil || !slices.Equal(result.Failures, want) {
					t.Errorf("asked by name: %+v, %v", result.Failures, err)
				}
			}
			if started(ws, "migrated") || started(ws, "created") {
				t.Fatal("a task ran against the remote")
			}

			// Back on this machine, it runs.
			setMode(t, c, ws, "local", "db")
			if migrate := service(t, mustUp(t, c, ws, "migrate"), "migrate"); migrate.Skipped != "" {
				t.Errorf("still skipped: %+v", migrate)
			}
			waitFile(t, ws, "migrated", "")
		})
	}
}

func TestATaskMayBeAllowedToUseARemote(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate: { type: task, command: echo $DB > seen, allow_remote: true, depends_on: [db], env: { DB: "${db.host}" } }
  seed: { type: task, command: touch seeded, depends_on: [migrate] }
  db: { command: sleep 1000, mode: int, remotes: { int: "postgres://db.example.com:5432/shop" } }
`)
	// The permission is for one task, not for those that come after it.
	now := mustUp(t, c, ws)
	if states(now) != "orders=running migrate=done seed=skipped db=remote" {
		t.Errorf("states are %s", states(now))
	}
	waitFile(t, ws, "seen", "db.example.com")
	if started(ws, "seeded") {
		t.Error("the other task ran against the remote")
	}
}

// Only what a task itself uses counts: orders runs here, whatever it talks to.
func TestATaskRunsWhenTheRemoteIsNotItsOwn(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  check: { type: task, command: "true", depends_on: [orders, cache] }
  orders: { command: sleep 1000, depends_on: [billing] }
  billing: { command: sleep 1000, mode: int, remotes: { int: https://a.b } }
  cache: { command: sleep 1000, mode: off }
`)
	if now := mustUp(t, c, ws); states(now) != "check=done orders=running billing=remote cache=off" {
		t.Errorf("states are %s", states(now))
	}
}

// What only a skipped task needs has nothing to do either, and what else
// would stop it does not matter.
func TestASkippedTaskNeedsNothing(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  migrate:
    type: task
    command: "true"
    depends_on: [db, tunnel]
    env: { TUNNEL: "${tunnel.url}", CACHE: "${cache.url}" }
  tunnel: { command: sleep 1000, port: %d }
  cache: { command: sleep 1000, port: 6379, mode: off }
  db: { command: sleep 1000, mode: int, remotes: { int: https://a.b } }
  web: { command: sleep 1000 }
`, testkit.FreePort(t)))
	now := mustUp(t, c, ws)
	if states(now) != "migrate=skipped tunnel=stopped cache=off db=remote web=running" || len(now.Warnings) != 0 {
		t.Errorf("states are %s, with the warnings %q", states(now), now.Warnings)
	}
	result, err := c.Up(t.Context(), ws.ID, "migrate")
	if err != nil || states(result.Workspace) != "migrate=skipped" {
		t.Errorf("states are %s, %v", states(result.Workspace), err)
	}
}

// The migration of one database says nothing about another one.
func TestATaskRunsAgainForAnotherDatabase(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate:
    type: task
    command: echo $DB >> seen
    allow_remote: true
    depends_on: [db]
    env: { DB: "${db.host}" }
  db: { command: %q, port: %d, mode: int, remotes: { int: "postgres://db.example.com:5432/shop" } }
`, testkit.Helper(t, "listen", port), port))
	mustUp(t, c, ws, "orders")
	restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "db.example.com")
	setMode(t, c, ws, "local", "db")
	restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "db.example.com\nlocalhost")
	restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "db.example.com\nlocalhost")
}

// What still waits has received nothing. It goes on with the new addresses,
// and a task that must not run any more leaves the queue.
func TestWhatWaitsFollowsAChangeOfMode(t *testing.T) {
	c, h := testkit.Daemon(t, "", func(options *daemon.Options) { options.RestartDelay = time.Hour })
	ws := open(t, c, `services:
  web: { command: sleep 1000, depends_on: [orders] }
  orders: { command: "echo $DB > seen; sleep 1000", depends_on: [migrate, db], env: { DB: "${db.url}" } }
  migrate: { type: task, command: touch migrated, depends_on: [db] }
  other: { command: "echo $KEPT > kept; sleep 1000", depends_on: [db], env: { KEPT: "${billing.url}" } }
  fill: { type: task, command: touch filled, depends_on: [cache], env: { DB: "${db.url}" } }
  cache: { command: sleep 1000, ready: { command: test -e warm } }
  retry: { command: "case $DB in https*) sleep 1000;; esac; exit 1", restart: on-failure, env: { DB: "${db.url}" } }
  billing: { command: sleep 1000, port: 3002, mode: off }
  db: { command: sleep 1000, port: 5432, ready: { command: "false" }, remotes: { int: https://db.example.com } }
`)
	if _, failure := post(t, h, ws, "up", `{"wait_ms": 0}`); failure != nil {
		t.Fatal(failure)
	}
	testkit.WaitFor(t, "retry to fail once", func() bool {
		return service(t, current(t, c, ws), "retry").State == api.StateRestarting
	})
	now := setMode(t, c, ws, "int", "db")
	for _, name := range []string{"migrate", "fill"} {
		if task := service(t, now, name); task.State != api.StateSkipped {
			t.Errorf("%s is %s", name, task.State)
		}
	}
	testkit.Write(t, beside(ws, "warm"), "")
	waitFile(t, ws, "seen", "https://db.example.com")
	testkit.WaitFor(t, "everything to run", func() bool {
		now = current(t, c, ws)
		return states(now) == "web=running orders=running migrate=skipped other=failed fill=skipped cache=running retry=running billing=off db=remote"
	})
	if started(ws, "migrated") || started(ws, "filled") {
		t.Error("a task ran")
	}
}
