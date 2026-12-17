package e2e

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// answer is what an action prints with --json.
type answer struct {
	Workspace string
	Services  []struct {
		Name, State, Mode, URL string
		Ready                  bool
	}
	Steps    []api.Step
	Failures []api.Failure
	Error    *api.Error
}

// act runs a command with --json and returns its answer and its exit code.
func (term *terminal) act(args ...string) (answer, int) {
	term.t.Helper()
	stdout, stderr, code := term.run(append(args, "--json")...)
	var got answer
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || stderr != "" {
		term.t.Fatalf("lazydev %s: %v\n%s%s", strings.Join(args, " "), err, stdout, stderr)
	}
	return got, code
}

func (a answer) ready() string {
	var names []string
	for _, s := range a.Services {
		if s.Ready {
			names = append(names, s.Name)
		}
	}
	return strings.Join(names, " ")
}

func TestUpWait(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	marks := testkit.Dir(t)
	testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"), fmt.Sprintf(`name: shop
services:
  db: { command: "sleep 0.3; echo open; sleep 1000", ready: { log: open } }
  migrate: { command: "sleep 0.1; date > %s/migrated", type: task, depends_on: [db] }
  orders: { command: "sleep 2.5; echo up; sleep 1000", ready: { log: up }, depends_on: [migrate] }
`, marks))

	// The plain start gives up after 2 seconds, and this one does not.
	got, code := term.act("up", "--wait")
	if code != 0 || got.Error != nil || len(got.Failures) != 0 || got.ready() != "db migrate orders" {
		t.Errorf("code %d, %+v", code, got)
	}
	// Once everything is up, there is nothing to wait for. The task runs again.
	if out, stderr, code := term.run("up", "orders", "--timeout", "1m"); code != 0 || stderr != "" || !strings.Contains(out, "running") {
		t.Errorf("code %d\n%s%s", code, out, stderr)
	}
	if got, code := term.act("restart", "db", "--wait"); code != 0 || got.ready() != "db" {
		t.Errorf("restart: code %d, %+v", code, got)
	}
}

func TestUpWaitSaysWhyAServiceFailed(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `name: shop
services:
  slow: { command: sleep 1000, ready: { log: never } }
  orders: { command: "echo starting; sleep 0.3; echo 'Error: BILLING_URL is required' >&2; exit 1" }
  web: { command: sleep 1000, depends_on: [orders], ready: { log: never } }
`)
	got, code := term.act("up", "--wait")
	at := slices.IndexFunc(got.Failures, func(f api.Failure) bool { return f.Service == "orders" })
	if code != 4 || got.Error == nil || got.Error.Code != "service_failed" || at < 0 {
		t.Fatalf("code %d, %+v", code, got)
	}
	orders := got.Failures[at]
	if orders.Message != "ended with exit code 1" || !slices.Equal(orders.Logs, []string{"starting", "Error: BILLING_URL is required"}) ||
		got.Error.Hint != "To read more: lazydev logs orders" {
		t.Errorf("%+v, %+v", orders, *got.Error)
	}

	out, stderr, code := term.run("up", "--wait")
	if code != 4 || !strings.Contains(out, "failed") || !strings.Contains(stderr, "orders: ended with exit code 1\n  | starting\n  | Error: BILLING_URL is required\n") {
		t.Errorf("code %d\n%s%s", code, out, stderr)
	}
}

func TestUpWaitHasALimit(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	term := newTerminal(t, fmt.Sprintf(`name: shop
services:
  orders: { command: echo building; sleep 1000, port: %d }
  web: { command: sleep 1000, depends_on: [orders] }
`, port))
	got, code := term.act("up", "--wait", "--timeout", "300ms")
	if code != 5 || got.Error == nil || got.Error.Code != "timeout" || len(got.Failures) != 2 || got.Failures[0].Code != api.FailureNotReady ||
		!strings.Contains(got.Failures[0].Message, fmt.Sprintf("port %d does not answer", port)) || !slices.Equal(got.Failures[0].Logs, []string{"building"}) {
		t.Errorf("code %d, %+v", code, got)
	}
	if state := term.status()["orders"].State; state != api.StateStarting {
		t.Errorf("orders is %s", state)
	}
	term.fails(2, "up", "--wait", "--timeout", "soon")
}

// The same flags wait for the end of a switch.
func TestSwitchWait(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `name: shop
services:
  billing:
    command: "sleep 2.5; echo up; sleep 1000"
    ready: { log: up }
    port: 3002
    mode: int
    remotes: { int: https://billing.int.example.com }
  orders:
    command: "echo at $BILLING_URL; [ -z \"$CRASH\" ] || exit 7; sleep 1000"
    env: { BILLING_URL: "${billing.url}" }
    configs: { broken: { env: { CRASH: 1 } } }
`)
	term.must("up", "--wait")
	got, code := term.act("mode", "billing", "local", "--wait")
	if code != 0 || got.Error != nil || got.ready() != "billing orders" {
		t.Errorf("code %d, %+v", code, got)
	}
	if len(got.Steps) != 2 || got.Steps[0].Service != "billing" || got.Steps[1].Service != "orders" || got.Steps[1].Action != api.StepRestarted {
		t.Errorf("steps = %+v", got.Steps)
	}
	if logs := term.must("logs", "orders"); !strings.Contains(logs, "at http://localhost:3002") {
		t.Errorf("logs:\n%s", logs)
	}
	got, code = term.act("config", "orders", "broken", "--wait")
	if code != 4 || len(got.Failures) != 1 || got.Failures[0].Service != "orders" || got.Failures[0].Message != "ended with exit code 7" {
		t.Errorf("code %d, %+v", code, got)
	}
}

// A start that lacks a variable is refused before anything starts: the file or
// the terminal must change, not a service.
func TestUpWaitWithoutAVariable(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `name: shop
services:
  db: { command: sleep 1000 }
  orders: { command: sleep 1000, depends_on: [db], env: { TOKEN: "${env.LAZY_TOKEN_16}" } }
`)
	failure := term.fails(3, "up", "--wait")
	if failure.Error.Code != "missing_variable" || len(failure.Error.Problems) != 1 || failure.Error.Problems[0].Line != 4 ||
		!strings.Contains(failure.Error.Hint, "${env.LAZY_TOKEN_16:-value}") {
		t.Errorf("%+v", failure.Error)
	}
	if state := term.status()["db"].State; state != api.StateStopped {
		t.Errorf("db is %s", state)
	}
	term.env = []string{"LAZY_TOKEN_16=x"}
	if got, code := term.act("up", "--wait"); code != 0 || got.ready() != "db orders" {
		t.Errorf("code %d, %+v", code, got)
	}
}
