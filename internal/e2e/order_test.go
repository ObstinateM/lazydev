package e2e

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func (term *terminal) waitFor(service string, state api.State) api.Service {
	term.t.Helper()
	var got api.Service
	testkit.WaitFor(term.t, fmt.Sprintf("%s to be %s", service, state), func() bool {
		got = term.status()[service]
		return got.State == state
	})
	return got
}

func expect(t *testing.T, output string, wants ...string) {
	t.Helper()
	// The columns of the table are as wide as their content.
	output = strings.Join(strings.Fields(output), " ")
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("missing %q in:\n%s", want, output)
		}
	}
}

func TestStartInOrder(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	term := newTerminal(t, fmt.Sprintf(`services:
  web: { command: sleep 1000, depends_on: [migrate, db] }
  migrate: { command: exit 0, type: task, depends_on: [db] }
  db: { command: %q, port: %d }
`, "until [ -e go ]; do sleep 0.02; done; "+testkit.Helper(t, "listen", port), port))

	// The database is not ready, so the command must give the terminal back.
	expect(t, term.must("up"), "web local waiting for db, migrate", "migrate local waiting for db", "db local starting",
		fmt.Sprintf("db: not ready yet, port %d does not answer", port), "goes on in the background")
	testkit.Write(t, filepath.Join(term.dir, "go"), "")
	term.waitFor("web", api.StateRunning)
	expect(t, term.must("status"), "web local running", "migrate local done", "db local running")

	term.must("down", "db")
	expect(t, term.must("status"), "web local running without db", "migrate local done", "db local stopped")
	if out := term.must("up", "web"); strings.Contains(out, "background") {
		t.Errorf("nothing is left to wait for:\n%s", out)
	}
	expect(t, term.must("status"), "web local running", "db local running")
}

func TestFailedDependency(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, fmt.Sprintf(`services:
  web: { command: sleep 1000, depends_on: [db] }
  db: { command: exit 3, port: %d }
  loop: { command: exit 4, restart: on-failure }
`, testkit.FreePort(t)))
	stdout, stderr, code := term.run("up", "web")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	expect(t, stdout, "web local failed", "db local failed")
	expect(t, stderr, "web: not started, because db failed", "db: ended with exit code 3 before it was ready")
	expect(t, term.must("status"), "web: not started, because db failed", "db: ended with exit code 3 before it was ready")

	term.run("up", "loop")
	term.waitFor("loop", api.StateRestarting)
	expect(t, term.must("status", "loop"), "loop local restarting", "loop: ended with exit code 4, restart ")
}

func TestCycleInTheFile(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  web: { command: run, depends_on: [orders] }
  orders: { command: run, depends_on: [billing] }
  billing: { command: run, depends_on: [web] }
`)
	_, stderr, code := term.run("up")
	want := filepath.Join(term.dir, "lazydev.yaml") + ":4:41: depends_on makes a cycle: web needs orders, orders needs billing, billing needs web"
	if code != 1 || !strings.Contains(stderr, want) {
		t.Errorf("code %d, %s\nwant %s", code, stderr, want)
	}
}

// The command of a check is a process like another one: it must not outlive a
// daemon that crashes.
func TestCrashOfTheDaemonDuringAStart(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, fmt.Sprintf(`services:
  db: { command: echo $$ > db.pid; exec sleep 1000, ready: { command: %q } }
  web: { command: touch web, depends_on: [db] }
`, testkit.Helper(t, "stubborn", "check.pid")))
	term.must("up")
	pid := func(name string) int {
		path := filepath.Join(term.dir, name)
		testkit.WaitFor(t, name, func() bool { return testkit.Read(path) != "" })
		pid, _ := strconv.Atoi(testkit.Read(path))
		return pid
	}
	check, db := pid("check.pid"), pid("db.pid")
	kill(t, term.daemonPID())
	if !testkit.Exists(check) || !testkit.Exists(db) {
		t.Fatal("the processes did not outlive the daemon, so this test checks nothing")
	}
	for name, service := range term.status() {
		if service.State != api.StateStopped {
			t.Errorf("%s is %s after the crash", name, service.State)
		}
	}
	testkit.WaitFor(t, "the leftovers to disappear", func() bool { return !testkit.Exists(check) && !testkit.Exists(db) })
	if testkit.Read(filepath.Join(term.dir, "web")) != "" {
		t.Error("web started without its database")
	}
}
