package daemon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// gated returns a command that does something only once a file exists.
func gated(file, command string) string {
	return fmt.Sprintf("until [ -e %s ]; do sleep 0.02; done; %s", file, command)
}

// touch creates a file next to the workspace file.
func touch(t *testing.T, ws api.Workspace, name string) {
	t.Helper()
	testkit.Write(t, beside(ws, name), "")
}

func beside(ws api.Workspace, name string) string { return filepath.Join(filepath.Dir(ws.File), name) }

// post sends an action with the exact body, and returns its answer whether it
// worked or not.
func post(t *testing.T, h home.Home, ws api.Workspace, action, body string) (api.ActionResult, *api.Error) {
	t.Helper()
	answer := testkit.Request(t, h, "POST", "/v1/workspaces/"+ws.ID+"/"+action, body)
	defer answer.Close()
	var result struct {
		api.ActionResult
		Error *api.Error `json:"error"`
	}
	if err := json.NewDecoder(answer).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result.ActionResult, result.Error
}

// waitFile waits until a service has written exactly this.
func waitFile(t *testing.T, ws api.Workspace, name, want string) {
	t.Helper()
	got := ""
	for deadline := time.Now().Add(testkit.Patience); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got = testkit.Read(beside(ws, name)); got == want {
			return
		}
	}
	t.Fatalf("%s contains %q, want %q", name, got, want)
}

// startNow asks for a start and does not wait for the services.
func startNow(t *testing.T, h home.Home, ws api.Workspace, services ...string) api.ActionResult {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"services": services, "wait_ms": 0})
	result, failure := post(t, h, ws, "up", string(body))
	if failure != nil {
		t.Fatal(failure)
	}
	return result
}

// reasons has the failures of an answer, each one as "service: message".
func reasons(result api.ActionResult) []string {
	all := make([]string, len(result.Failures))
	for i, failure := range result.Failures {
		all[i] = failure.Service + ": " + failure.Message
	}
	return all
}

func states(ws api.Workspace) string {
	all := make([]string, len(ws.Services))
	for i, s := range ws.Services {
		all[i] = s.Name + "=" + string(s.State)
	}
	return strings.Join(all, " ")
}

func current(t *testing.T, c *client.Client, ws api.Workspace) api.Workspace {
	t.Helper()
	now, err := c.Workspace(t.Context(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	return now
}

func waitStates(t *testing.T, c *client.Client, ws api.Workspace, want string) api.Workspace {
	t.Helper()
	now := ws
	deadline := time.Now().Add(testkit.Patience)
	for time.Now().Before(deadline) {
		if now = current(t, c, ws); states(now) == want {
			return now
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("states are %s, want %s", states(now), want)
	return now
}

// chain is a database that answers once the file "go" exists, a service that
// needs it, another one that needs the first, and one on its own.
func chain(t *testing.T) string {
	port := testkit.FreePort(t)
	return fmt.Sprintf(`services:
  web: { command: "echo web >> started; sleep 1000", depends_on: [orders] }
  orders: { command: "echo orders >> started; sleep 1000", depends_on: [db] }
  db: { command: %q, port: %d }
  other: { command: sleep 1000 }
`, "echo db >> started; "+gated("go", testkit.Helper(t, "listen", port)), port)
}

// waitChain waits until the database of the chain runs, and the rest waits. The
// command may write its file just before the daemon has its process id.
func waitChain(t *testing.T, c *client.Client, ws api.Workspace) api.Workspace {
	t.Helper()
	testkit.WaitFor(t, "the database to run", func() bool {
		return testkit.Read(beside(ws, "started")) != "" && service(t, current(t, c, ws), "db").PID != nil
	})
	return waitStates(t, c, ws, "web=waiting orders=waiting db=starting other=running")
}

func TestServicesWaitForWhatTheyNeed(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, chain(t))
	startNow(t, h, ws)

	now := waitChain(t, c, ws)
	web, orders, db := service(t, now, "web"), service(t, now, "orders"), service(t, now, "db")
	if !slices.Equal(web.Missing, []string{"orders"}) || !slices.Equal(orders.Missing, []string{"db"}) || len(db.Missing) != 0 {
		t.Errorf("missing: %v, %v and %v", web.Missing, orders.Missing, db.Missing)
	}
	if web.PID != nil || orders.PID != nil || web.Ready || db.Ready || db.PID == nil {
		t.Errorf("unexpected services: %+v", now.Services)
	}
	testkit.WaitFor(t, "the reason", func() bool {
		return strings.Contains(service(t, current(t, c, ws), "db").NotReady, fmt.Sprintf("port %d does not answer", *db.Port))
	})

	opened := time.Now()
	touch(t, ws, "go")
	now = waitStates(t, c, ws, "web=running orders=running db=running other=running")
	for _, s := range now.Services {
		if !s.Ready || len(s.Missing) != 0 || s.NotReady != "" {
			t.Errorf("%s runs and is not ready: %+v", s.Name, s)
		}
		if s.Name != "db" && s.Name != "other" && s.StartedAt.Before(opened) {
			t.Errorf("%s started before the database answered", s.Name)
		}
	}
	// Orders has no check, so web starts at once after it, and their shells may
	// write to the file in any order. The dates of the daemon tell the order.
	if first, second := service(t, now, "orders").StartedAt, service(t, now, "web").StartedAt; !first.Before(*second) {
		t.Errorf("orders started at %s, and web at %s", first, second)
	}
}

func TestIndependentServicesStartTogether(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	// Each one is ready only if the other one was started.
	ws := open(t, c, `services:
  a: { command: "touch a; sleep 1000", ready: { command: test -e b } }
  b: { command: "touch b; sleep 1000", ready: { command: test -e a } }
`)
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "a=running b=running")
}

func TestStartingOneServiceStartsWhatItNeeds(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, chain(t))
	touch(t, ws, "go")
	result, err := c.Up(t.Context(), ws.ID, "orders")
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	if got := states(result.Workspace); !strings.HasPrefix(got, "orders=") || !strings.Contains(got, " db=") || len(result.Workspace.Services) != 2 {
		t.Errorf("the answer shows %s, want orders and db", got)
	}
	now := waitStates(t, c, ws, "web=stopped orders=running db=running other=stopped")

	// A restart leaves what runs alone, and brings back what does not.
	db := *service(t, now, "db").PID
	if _, err := c.Restart(t.Context(), ws.ID, "orders"); err != nil {
		t.Fatal(err)
	}
	now = waitStates(t, c, ws, "web=stopped orders=running db=running other=stopped")
	if *service(t, now, "db").PID != db {
		t.Error("restarting orders replaced the database")
	}
	if _, err := c.Down(t.Context(), ws.ID, "db"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Restart(t.Context(), ws.ID, "orders"); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "web=stopped orders=running db=running other=stopped")
}

// The first service of the chain resists, so a stop in another order would
// show.
func reverseChain(t *testing.T) string {
	return fmt.Sprintf(`services:
  db:
    command: trap 'kill -0 $(cat web.pid) 2>/dev/null && echo early > verdict || echo last > verdict; exit' TERM; while :; do sleep 0.02; done
  orders: { command: sleep 1000, depends_on: [db] }
  web: { command: %q, depends_on: [orders], ready: { command: test -s web.pid } }
`, testkit.Helper(t, "stubborn", "web.pid"))
}

func TestStopsInTheReverseOrder(t *testing.T) {
	for name, stop := range map[string]func(*client.Client, api.Workspace) error{
		"down":        func(c *client.Client, ws api.Workspace) error { _, err := c.Down(t.Context(), ws.ID); return err },
		"daemon stop": func(c *client.Client, _ api.Workspace) error { return c.StopDaemon(t.Context()) },
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := testkit.Daemon(t, "")
			ws := open(t, c, reverseChain(t))
			if _, err := c.Up(t.Context(), ws.ID); err != nil {
				t.Fatal(err)
			}
			waitStates(t, c, ws, "db=running orders=running web=running")
			// The order is the one of the start, whatever the file says now.
			testkit.Write(t, ws.File, "services: { db: { command: run } }\n")
			if _, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)}); err != nil {
				t.Fatal(err)
			}
			if err := stop(c, ws); err != nil {
				t.Fatal(err)
			}
			if got := testkit.Read(beside(ws, "verdict")); got != "last" {
				t.Errorf("the database stopped %q", got)
			}
		})
	}
}

func TestFailureOfADependency(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  web: { command: touch web; sleep 1000, depends_on: [orders] }
  orders: { command: touch orders; sleep 1000, depends_on: [db] }
  db: { command: "[ -e fixed ] || exit 3; %s", port: %d }
  other: { command: sleep 1000 }
`, testkit.Helper(t, "listen", port), port))
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"web: not started, because orders failed",
		"orders: not started, because db failed",
		"db: ended with exit code 3 before it was ready",
	}
	if !slices.Equal(reasons(result), want) {
		t.Errorf("failures = %+v\nwant %+v", result.Failures, want)
	}
	if got := states(result.Workspace); got != "web=failed orders=failed db=failed other=running" {
		t.Errorf("states are %s", got)
	}
	if code := service(t, result.Workspace, "db").ExitCode; code == nil || *code != 3 {
		t.Errorf("exit code = %v", code)
	}

	touch(t, ws, "fixed")
	if result, err = c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	waitStates(t, c, ws, "web=running orders=running db=running other=running")
}

func TestDependencyThatIsNotReadyInTime(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  db: { command: echo $$ > pid; sleep 1000, port: %d, ready: { timeout: 1s } }
  orders: { command: touch orders; sleep 1000, depends_on: [db] }
`, port))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "db=failed orders=failed")
	if got, want := service(t, now, "db").Error, fmt.Sprintf("not ready after 1s: port %d does not answer", port); got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	if pid, _ := strconv.Atoi(testkit.Read(beside(ws, "pid"))); pid == 0 || testkit.Exists(pid) {
		t.Errorf("process %d was not stopped", pid)
	}
	if testkit.Read(beside(ws, "orders")) != "" || service(t, now, "orders").Error != "not started, because db failed" {
		t.Errorf("unexpected dependent: %+v", service(t, now, "orders"))
	}
}

func TestLossOfADependencyLater(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  db: { command: "echo $$ > pid; while [ ! -e crash ]; do sleep 0.02; done; rm crash; exit 4" }
  orders: { command: sleep 1000, depends_on: [db] }
`)
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	pid := *service(t, result.Workspace, "orders").PID
	touch(t, ws, "crash")
	orders := service(t, waitStates(t, c, ws, "db=failed orders=running"), "orders")
	if *orders.PID != pid || !slices.Equal(orders.Missing, []string{"db"}) {
		t.Errorf("orders must keep running and say what it lost: %+v", orders)
	}
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	orders = service(t, waitStates(t, c, ws, "db=running orders=running"), "orders")
	if *orders.PID != pid || len(orders.Missing) != 0 {
		t.Errorf("orders must be the same and miss nothing: %+v", orders)
	}
}

func TestDownInterruptsAStart(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, chain(t))
	startNow(t, h, ws)
	waitChain(t, c, ws)
	if result, err := c.Down(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 ||
		states(result.Workspace) != "web=stopped orders=stopped db=stopped other=stopped" {
		t.Fatalf("%+v, %v", result, err)
	}
	if left, _ := os.ReadDir(h.Runs()); len(left) != 0 {
		t.Errorf("processes are still recorded: %v", left)
	}
	if got := testkit.Read(beside(ws, "started")); got != "db" {
		t.Errorf("started %q, want db only", got)
	}
}

func TestDownInterruptsAReadyCommand(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf("services: { a: { command: sleep 1000, ready: { command: %q } } }\n",
		testkit.Helper(t, "stubborn", "pid")))
	startNow(t, h, ws)
	testkit.WaitFor(t, "the command to run", func() bool { return testkit.Read(beside(ws, "pid")) != "" })
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	if pid, _ := strconv.Atoi(testkit.Read(beside(ws, "pid"))); testkit.Exists(pid) {
		t.Error("the command is still there")
	}
	if left, _ := os.ReadDir(h.Runs()); len(left) != 0 {
		t.Errorf("processes are still recorded: %v", left)
	}
}

func TestDownOfSomeServicesDuringAStart(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, chain(t))
	startNow(t, h, ws)
	waitChain(t, c, ws)
	if _, err := c.Down(t.Context(), ws.ID, "web"); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "web=stopped orders=waiting db=starting other=running")
	if _, err := c.Down(t.Context(), ws.ID, "db"); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "web=stopped orders=failed db=stopped other=running")
	if got := service(t, now, "orders").Error; got != "not started, because db was stopped" {
		t.Errorf("error = %q", got)
	}
}

func TestRestartOfADependencyDuringAStart(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, chain(t))
	startNow(t, h, ws)
	before := service(t, waitChain(t, c, ws), "db")
	if _, failure := post(t, h, ws, "restart", `{"services": ["db"], "wait_ms": 0}`); failure != nil {
		t.Fatal(failure)
	}
	testkit.WaitFor(t, "another process", func() bool {
		db := service(t, current(t, c, ws), "db")
		return db.PID != nil && *db.PID != *before.PID
	})
	touch(t, ws, "go")
	waitStates(t, c, ws, "web=running orders=running db=running other=running")
	// Each one started once more. Orders and web may write in any order.
	testkit.WaitFor(t, "the four starts", func() bool {
		lines := strings.Fields(testkit.Read(beside(ws, "started")))
		slices.Sort(lines)
		return slices.Equal(lines, []string{"db", "db", "orders", "web"})
	})
}

func TestDaemonStopInterruptsAStart(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, chain(t))
	// This request would wait for a very long time.
	answer := make(chan *api.Error)
	go func() {
		_, failure := post(t, h, ws, "up", `{"wait_ms": 3600000}`)
		answer <- failure
	}()
	db := service(t, waitChain(t, c, ws), "db")
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	if failure := <-answer; failure == nil || failure.Code != api.CodeStopping {
		t.Errorf("the start answered %+v", failure)
	}
	if testkit.Exists(*db.PID) || testkit.Read(beside(ws, "started")) != "db" {
		t.Errorf("something was left or started: %q", testkit.Read(beside(ws, "started")))
	}
}

func TestAnswerOfAStart(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	content := fmt.Sprintf("services: { a: { command: %q, port: %d } }\n",
		gated("go", "[ -e fail ] && exit 6; "+testkit.Helper(t, "listen", port)), port)

	t.Run("without a wait", func(t *testing.T) {
		ws := open(t, c, content)
		if got := startNow(t, h, ws); len(got.Failures) != 0 || got.Workspace.Services[0].State != api.StateStarting {
			t.Errorf("%+v", got)
		}
		c.Down(t.Context(), ws.ID)
	})
	t.Run("by default", func(t *testing.T) {
		ws := open(t, c, content)
		if got, err := c.Up(t.Context(), ws.ID); err != nil || len(got.Failures) != 0 || got.Workspace.Services[0].State != api.StateStarting {
			t.Errorf("%+v, %v", got, err)
		}
		c.Down(t.Context(), ws.ID)
	})
	for name, want := range map[string]api.State{"go": api.StateRunning, "fail": api.StateFailed} {
		t.Run("with a long wait, "+name, func(t *testing.T) {
			ws := open(t, c, content)
			answer := make(chan api.ActionResult)
			go func() {
				result, _ := post(t, h, ws, "up", `{"wait_ms": 3600000}`)
				answer <- result
			}()
			waitStates(t, c, ws, "a=starting")
			touch(t, ws, name)
			touch(t, ws, "go")
			got := <-answer
			if got.Workspace.Services[0].State != want || (len(got.Failures) == 1) != (want == api.StateFailed) {
				t.Errorf("%+v", got)
			}
			c.Down(t.Context(), ws.ID)
		})
	}
}

// Many requests at once must leave the services in the state that the last one
// asked for, with one process each.
func TestRequestsInAHurry(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  db: { command: %q, port: %d }
  task: { command: exit 0, type: task, depends_on: [db] }
  orders: { command: sleep 1000, depends_on: [task] }
  web: { command: sleep 1000, depends_on: [orders, db] }
`, testkit.Helper(t, "listen", port), port))

	var all sync.WaitGroup
	for i := range 6 {
		all.Go(func() {
			for j := range 6 {
				var err error
				switch (i + j) % 4 {
				case 0:
					_, err = c.Up(t.Context(), ws.ID)
				case 1:
					_, err = c.Down(t.Context(), ws.ID)
				case 2:
					_, err = c.Restart(t.Context(), ws.ID, "orders")
				case 3:
					_, err = c.Down(t.Context(), ws.ID, "db")
				}
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()

	for range 5 {
		startNow(t, h, ws)
		if _, err := c.Down(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
		if got := states(current(t, c, ws)); got != "db=stopped task=stopped orders=stopped web=stopped" {
			t.Fatalf("after down: %s", got)
		}
		if left, _ := os.ReadDir(h.Runs()); len(left) != 0 {
			t.Fatalf("after down, processes are still recorded: %v", left)
		}
		if result, err := c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
			t.Fatalf("%+v, %v", result, err)
		}
		waitStates(t, c, ws, "db=running task=done orders=running web=running")
	}
	if left, _ := os.ReadDir(h.Runs()); len(left) != 3 {
		t.Errorf("%d recorded processes, want 3", len(left))
	}
}

// A start that waits has no process to keep, so it follows the edited file.
// With the old content, the two services would wait for each other.
func TestUpDuringAWaitTakesTheNewContentOfTheFile(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  a: { command: "echo old >> started; sleep 1000", depends_on: [b] }
  b: { command: sleep 1000, port: %d }
`, testkit.FreePort(t)))
	startNow(t, h, ws)
	waitStates(t, c, ws, "a=waiting b=starting")
	testkit.Write(t, ws.File, `services:
  a: { command: "echo new >> started; sleep 1000" }
  b: { command: sleep 1000, depends_on: [a] }
`)
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)}); err != nil {
		t.Fatal(err)
	}
	if result, err := c.Restart(t.Context(), ws.ID, "b"); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	waitStates(t, c, ws, "a=running b=running")
	waitFile(t, ws, "started", "new")
}

// Each service keeps the needs it was started with, so after an edit of the
// file the needs of those that run can form a cycle.
func TestDownWhenTheFileTurnedAround(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000, depends_on: [b] }, b: { command: sleep 1000 } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, ws.File, "services: { a: { command: sleep 1000 }, b: { command: sleep 1000, depends_on: [a] } }\n")
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Restart(t.Context(), ws.ID, "b"); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "a=running b=running")
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "a=stopped b=stopped")
}

func TestCrashOfADependencyWhileAnotherOneStarts(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  db: { command: "until [ -e crash ]; do sleep 0.02; done; exit 4" }
  cache: { command: sleep 1000, ready: { log: never } }
  orders: { command: touch orders, depends_on: [db, cache] }
`)
	startNow(t, h, ws)
	now := waitStates(t, c, ws, "db=running cache=starting orders=waiting")
	if missing := service(t, now, "orders").Missing; !slices.Equal(missing, []string{"cache"}) {
		t.Errorf("missing = %v", missing)
	}
	touch(t, ws, "crash")
	now = waitStates(t, c, ws, "db=failed cache=starting orders=failed")
	if got := service(t, now, "orders").Error; got != "not started, because db failed" {
		t.Errorf("error = %q", got)
	}
}

// On Linux, a child that is about to run its command still holds what the
// daemon had open. This must not make a free port look taken.
func TestFreePortsAreFreeWhileOthersStart(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	const count = 12
	var services strings.Builder
	want := make([]string, count)
	for i := range count {
		port := testkit.FreePort(t)
		fmt.Fprintf(&services, "  s%d: { command: %q, port: %d }\n", i, testkit.Helper(t, "listen", port), port)
		want[i] = fmt.Sprintf("s%d=running", i)
	}
	ws := open(t, c, "services:\n"+services.String())
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil || len(result.Failures) > 0 {
		t.Fatal(err, result.Failures)
	}
	waitStates(t, c, ws, strings.Join(want, " "))
}
