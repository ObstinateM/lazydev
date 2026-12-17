package daemon_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// await waits for longer than the test has, so that an answer that does not come
// early is a failure.
func await(t *testing.T, c *client.Client, ws api.Workspace, services ...string) api.ActionResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testkit.Patience)
	defer cancel()
	result, err := c.Await(ctx, ws.ID, time.Hour, services...)
	if err != nil {
		t.Error(err)
	}
	return result
}

// steps gives commands that wait until the test allows them to go on.
func steps(t *testing.T) (until func(name string) string, allow func(name string)) {
	dir := testkit.Dir(t)
	file := func(name string) string { return filepath.Join(dir, name) }
	return func(name string) string { return "until [ -e " + file(name) + " ]; do sleep 0.02; done" },
		func(name string) { testkit.Write(t, file(name), "") }
}

func TestAwaitAnswersOnceEverythingIsReady(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, "")
	until, allow := steps(t)
	ws := open(t, c, fmt.Sprintf(`services:
  db: { command: "%s; echo open; sleep 1000", ready: { log: open } }
  migrate: { command: "%s", type: task, depends_on: [db] }
  web: { command: sleep 1000, depends_on: [migrate] }
  mail: { command: sleep 1000, mode: "off" }
`, until("db"), until("migrate")))
	startNow(t, h, ws)
	answers := make(chan api.ActionResult, 1)
	go func() { answers <- await(t, c, ws) }()
	for _, step := range []string{"db", "migrate"} {
		select {
		case early := <-answers:
			t.Fatalf("an answer before %s: %+v", step, early)
		default:
		}
		allow(step)
	}
	result := <-answers
	if len(result.Failures) != 0 || !service(t, result.Workspace, "web").Ready || service(t, result.Workspace, "migrate").State != api.StateDone {
		t.Errorf("%+v", result)
	}
}

func TestAwaitFailsEarly(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, "")
	until, allow := steps(t)
	ws := open(t, c, fmt.Sprintf(`services:
  slow: { command: sleep 1000, ready: { log: never } }
  orders: { command: "printf '\\033[31mno database\\033[0m\\n' >&2; %s; echo bye >&2; exit 3" }
  web: { command: sleep 1000, depends_on: [orders], ready: { log: never } }
`, until("crash")))
	startNow(t, h, ws)
	allow("crash")
	result := await(t, c, ws)
	at := slices.IndexFunc(result.Failures, func(f api.Failure) bool { return f.Service == "orders" })
	if at < 0 {
		t.Fatalf("orders did not fail: %+v", result.Failures)
	}
	orders := result.Failures[at]
	if orders.Code != api.FailureFailed || orders.Message != "ended with exit code 3" || !slices.Equal(orders.Logs, []string{"no database", "bye"}) {
		t.Errorf("failure = %+v", orders)
	}
	if slow := service(t, result.Workspace, "slow"); slow.State != api.StateStarting {
		t.Errorf("slow is %s", slow.State)
	}
}

// Nothing tells when a service without a check is ready, so the answer comes once
// it lasts.
func TestAwaitSeesACrashRightAfterTheStart(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, "")
	until, allow := steps(t)
	ws := open(t, c, fmt.Sprintf("services: { web: { command: \"%s; echo no port; exit 1\" }, tool: { command: 'true' } }\n", until("crash")))
	startNow(t, h, ws)
	allow("crash")
	result := await(t, c, ws)
	if len(result.Failures) != 1 || result.Failures[0].Service != "web" || !slices.Equal(result.Failures[0].Logs, []string{"no port"}) {
		t.Errorf("failures = %+v", result.Failures)
	}
}

func TestAwaitSaysWhatIsNotReadyInTime(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, "", slowRestarts) // the worker stays between two runs
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  api: { command: echo building; sleep 1000, port: %d }
  web: { command: sleep 1000, depends_on: [api] }
  worker: { command: echo down; exit 1, restart: on-failure }
  fine: { command: sleep 1000 }
`, port))
	startNow(t, h, ws)
	waitState(t, c, ws.ID, "worker", api.StateRestarting)
	result, err := c.Await(t.Context(), ws.ID, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]api.Failure{}
	for _, failure := range result.Failures {
		got[failure.Service] = failure
		if failure.Code != api.FailureNotReady {
			t.Errorf("code of %s = %s", failure.Service, failure.Code)
		}
	}
	for name, want := range map[string]string{
		"api": fmt.Sprintf("port %d does not answer", port), "web": "waits for api", "worker": "ended with exit code 1",
	} {
		if !strings.Contains(got[name].Message, want) {
			t.Errorf("%s: got %+v, want %q", name, got[name], want)
		}
	}
	if len(got) != 3 || !slices.Equal(got["api"].Logs, []string{"building"}) || len(got["web"].Logs) != 0 {
		t.Errorf("failures = %+v", result.Failures)
	}
	if _, err := c.Await(t.Context(), ws.ID, time.Second, "nope"); errorCode(err) != api.CodeServiceNotFound {
		t.Errorf("an unknown service: %v", err)
	}
}

func TestAwaitEndsWhenSomebodyStopsTheService(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { web: { command: sleep 1000, ready: { log: never } } }\n")
	startNow(t, h, ws)
	answers := make(chan api.ActionResult, 1)
	go func() { answers <- await(t, c, ws, "web") }()
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	if result := <-answers; len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "stopped") {
		t.Errorf("failures = %+v", result.Failures)
	}
}
