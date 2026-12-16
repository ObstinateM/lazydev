package daemon_test

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestUpAndDown(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: 'echo \"$GREETING from $PWD\"; sleep 1000', env: { GREETING: hello } } }\n")

	result, err := c.Up(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("up: %+v, %v", result, err)
	}
	a := service(t, result.Workspace, "a")
	if a.State != api.StateRunning || a.PID == nil || !testkit.Exists(*a.PID) || a.StartedAt == nil || a.ExitCode != nil {
		t.Fatalf("unexpected service after up: %+v", a)
	}
	// The place of the output belongs to the output package. This only checks
	// that what a service prints is kept.
	testkit.WaitFor(t, "the output of the service", func() bool {
		files, _ := filepath.Glob(filepath.Join(h.Logs(), "*"))
		return len(files) == 1 && testkit.Read(files[0]) == "hello from "+filepath.Dir(ws.File)
	})

	result, err = c.Down(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("down: %+v, %v", result, err)
	}
	stopped := service(t, result.Workspace, "a")
	if stopped.State != api.StateStopped || stopped.PID != nil || stopped.StoppedAt == nil || stopped.ExitCode == nil || *stopped.ExitCode != 143 {
		t.Errorf("unexpected service after down: %+v", stopped)
	}
	if testkit.Exists(*a.PID) {
		t.Error("the process is still there after down")
	}
	if records, _ := os.ReadDir(h.Runs()); len(records) != 0 {
		t.Errorf("records left behind: %v", records)
	}
}

func TestActionsOnNamedServices(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 }, b: { command: sleep 1000 } }\n")

	result, err := c.Up(t.Context(), ws.ID, "b")
	if err != nil || len(result.Workspace.Services) != 1 || result.Workspace.Services[0].Name != "b" {
		t.Fatalf("up b: %+v, %v", result, err)
	}
	now, _ := c.Workspace(t.Context(), ws.ID)
	if service(t, now, "a").State != api.StateStopped || service(t, now, "b").State != api.StateRunning {
		t.Errorf("only b should run: %+v", now.Services)
	}

	_, err = c.Up(t.Context(), ws.ID, "a", "nope")
	if errorCode(err) != api.CodeServiceNotFound || !strings.Contains(err.Error(), "nope") || !strings.Contains(err.Error(), "a, b") {
		t.Errorf("got %v, want an error with the unknown name and the known ones", err)
	}
	if now, _ := c.Workspace(t.Context(), ws.ID, "a"); now.Services[0].State != api.StateStopped {
		t.Error("a started although the request was refused")
	}
}

func TestUpKeepsARunningServiceAndRestartReplacesIt(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 }, b: { command: sleep 1000 } }\n")

	pid := func(result api.ActionResult, err error) int {
		t.Helper()
		if err != nil || len(result.Failures) != 0 {
			t.Fatalf("%+v, %v", result, err)
		}
		return *service(t, result.Workspace, "a").PID
	}
	first := pid(c.Up(t.Context(), ws.ID, "a"))
	if again := pid(c.Up(t.Context(), ws.ID, "a")); again != first {
		t.Errorf("a second up replaced process %d by %d", first, again)
	}
	if second := pid(c.Restart(t.Context(), ws.ID)); second == first || testkit.Exists(first) {
		t.Errorf("restart kept process %d", first)
	}
	waitState(t, c, ws.ID, "b", api.StateRunning)
}

func TestConcurrentUpsStartOneProcess(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 } }\n")
	pids := make(chan int)
	for range 8 {
		go func() {
			result, err := c.Up(t.Context(), ws.ID)
			if err != nil || len(result.Failures) != 0 {
				t.Errorf("%+v, %v", result, err)
				pids <- 0
				return
			}
			pids <- *result.Workspace.Services[0].PID
		}()
	}
	first := <-pids
	for range 7 {
		if pid := <-pids; pid != first {
			t.Errorf("two processes: %d and %d", first, pid)
		}
	}
}

func TestDownStopsTheWholeTree(t *testing.T) {
	for _, helper := range []string{"stubborn", "escape"} {
		t.Run(helper, func(t *testing.T) {
			c, _ := testkit.Daemon(t, "")
			file := filepath.Join(testkit.Dir(t), "pid")
			// The shell stays as the parent, so the helper is not the leader.
			command := testkit.Helper(t, helper, file)
			ws := open(t, c, fmt.Sprintf("services: { a: { command: %q } }\n", "("+command+"); true"))
			result, err := c.Up(t.Context(), ws.ID)
			if err != nil {
				t.Fatal(err)
			}
			testkit.WaitFor(t, "the child to start", func() bool { return testkit.Read(file) != "" })
			child, _ := strconv.Atoi(testkit.Read(file))

			began := time.Now()
			if _, err := c.Down(t.Context(), ws.ID); err != nil {
				t.Fatal(err)
			}
			if elapsed := time.Since(began); elapsed < testkit.StopGrace {
				t.Errorf("force was used after %s, before the delay", elapsed)
			}
			testkit.WaitFor(t, "the child to disappear", func() bool { return !testkit.Exists(child) })
			if testkit.Exists(*result.Workspace.Services[0].PID) {
				t.Error("the leader is still there")
			}
		})
	}
}

func TestServiceThatEndsByItself(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { good: { command: exit 0 }, bad: { command: exit 7 }, killed: { command: 'kill -9 $$' } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		state api.State
		code  int
	}{"good": {api.StateExited, 0}, "bad": {api.StateFailed, 7}, "killed": {api.StateFailed, 137}} {
		got := waitState(t, c, ws.ID, name, want.state)
		if got.ExitCode == nil || *got.ExitCode != want.code || got.PID != nil || got.StoppedAt == nil {
			t.Errorf("%s: %+v, want code %d", name, got, want.code)
		}
	}
}

func TestChildrenOfADeadServiceAreStopped(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	file := filepath.Join(testkit.Dir(t), "pid")
	ws := open(t, c, fmt.Sprintf("services: { a: { command: %q } }\n", testkit.Helper(t, "orphan", file)))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	a := waitState(t, c, ws.ID, "a", api.StateFailed)
	if *a.ExitCode != 3 {
		t.Errorf("exit code = %d, want the one of the leader", *a.ExitCode)
	}
	child, _ := strconv.Atoi(testkit.Read(file))
	testkit.WaitFor(t, "the orphan to disappear", func() bool { return !testkit.Exists(child) })
}

func TestMissingFolder(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: run, path: nowhere }, b: { command: sleep 1000 } }\n")
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Failures) != 1 || result.Failures[0].Service != "a" || !strings.Contains(result.Failures[0].Message, "nowhere does not exist") {
		t.Errorf("failures = %+v", result.Failures)
	}
	a := service(t, result.Workspace, "a")
	if a.State != api.StateFailed || a.Error != result.Failures[0].Message {
		t.Errorf("the failure is not kept in the state: %+v", a)
	}
	if service(t, result.Workspace, "b").State != api.StateRunning {
		t.Error("the other service did not start")
	}
}

func TestPortTakenByAnotherProcess(t *testing.T) {
	// This test process holds the port.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf("services: { a: { command: sleep 1000, port: %d } }\n", port))
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 1 {
		t.Fatalf("%+v, %v", result, err)
	}
	message := result.Failures[0].Message
	program, _ := os.Executable()
	for _, want := range []string{strconv.Itoa(port), strconv.Itoa(os.Getpid()), filepath.Base(program)} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want it to contain %q", message, want)
		}
	}
	if a := service(t, result.Workspace, "a"); a.State != api.StateFailed || a.PID != nil {
		t.Errorf("unexpected service: %+v", a)
	}
}

func TestPortTakenByAnotherService(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	command := testkit.Helper(t, "listen", port)
	content := fmt.Sprintf("name: shop\nservices: { a: { command: %q, port: %d } }\n", command, port)
	first := open(t, c, content)
	if _, err := c.Up(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the port to be used", func() bool {
		conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			conn.Close()
		}
		return err == nil
	})

	second := open(t, c, content)
	result, err := c.Up(t.Context(), second.ID)
	if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "service shop/a") {
		t.Fatalf("want a failure that names the service, got %+v, %v", result, err)
	}

	// The port is free again as soon as the first one is down.
	if _, err := c.Down(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if result, err := c.Up(t.Context(), second.ID); err != nil || len(result.Failures) != 0 {
		t.Errorf("%+v, %v", result, err)
	}
}

func TestInputStaysOpen(t *testing.T) {
	// Several dev servers leave as soon as their standard input ends.
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: 'cat; exit 9' } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got, _ := c.Workspace(t.Context(), ws.ID); got.Services[0].State != api.StateRunning {
		t.Errorf("the service read the end of its input: %+v", got.Services[0])
	}
}
