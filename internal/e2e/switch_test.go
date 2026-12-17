package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// The promise of the tool: only the services that use billing restart.
func TestSwitchFromTheCommandLine(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	term := newTerminal(t, fmt.Sprintf(`name: shop
services:
  web: { command: sleep 1000, on_change: none, files: [{ target: env.json, set: { billing: "${billing.url}" } }] }
  orders: { command: sleep 1000, depends_on: [billing], env: { BILLING_URL: "${billing.url}" } }
  billing:
    command: %q
    port: %d
    depends_on: [mock]
    remotes: { integration: https://billing.int.example.com }
  mock: { command: sleep 1000 }
  mail: { command: sleep 1000 }
`, testkit.Helper(t, "listen", port), port))
	term.must("up")
	testkit.WaitFor(t, "billing to be ready", func() bool { return term.status()["orders"].State == api.StateRunning })
	before := term.status()

	out := term.must("mode", "billing", "integration")
	const steps = `
orders: restarted, for BILLING_URL
web: updated, wrote env.json while it runs
billing: stopped, because it is remote (integration) now
mock: stopped, because nothing needs it any more. To keep it: lazydev up mock
`
	if !strings.HasSuffix(out, steps) {
		t.Errorf("the output is\n%s\nwant at its end\n%s", out, steps)
	}
	after := term.status()
	for _, name := range []string{"web", "mail"} {
		if *after[name].PID != *before[name].PID || !after[name].StartedAt.Equal(*before[name].StartedAt) {
			t.Errorf("%s has another process", name)
		}
	}
	if *after["orders"].PID == *before["orders"].PID || after["billing"].State != api.StateRemote || after["mock"].State != api.StateStopped {
		t.Errorf("unexpected services: %+v", after)
	}
	if got := testkit.Read(filepath.Join(term.dir, "env.json")); !strings.Contains(got, "https://billing.int.example.com") {
		t.Errorf("the file of web is %s", got)
	}
}

func TestSwitchThatFailsFromTheCommandLine(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, fmt.Sprintf(`services:
  orders: { command: sleep 1000, depends_on: [billing], env: { BILLING_URL: "${billing.url}" } }
  billing: { command: "test -e go && exec sleep 1000", port: %d, mode: int, ready: { command: "true" }, remotes: { int: https://billing.int } }
`, testkit.FreePort(t)))
	term.must("up")
	before := *term.status()["orders"].PID
	stdout, stderr, code := term.run("mode", "billing", "local")
	if code != 1 || !strings.HasPrefix(stderr, "orders: still runs with its old configuration, because billing failed\nbilling: ended with exit code 1") ||
		!strings.Contains(stdout, "warning: orders still runs with its old configuration, because billing failed. To try again: lazydev restart orders") {
		t.Errorf("code %d\n%s\n%s", code, stdout, stderr)
	}
	if after := term.status()["orders"]; *after.PID != before {
		t.Errorf("orders restarted: %+v", after)
	}

	testkit.Write(t, filepath.Join(term.dir, "go"), "")
	if out := term.must("mode", "billing", "local"); !strings.Contains(out, "\norders: restarted, for BILLING_URL\n") {
		t.Errorf("the second try gives\n%s", out)
	}
}

// The command gives the terminal back, and the switch goes on.
func TestSwitchInTheBackground(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, fmt.Sprintf(`services:
  orders: { command: sleep 1000, depends_on: [billing], env: { BILLING_URL: "${billing.url}" } }
  billing: { command: sleep 1000, port: %d, mode: int, ready: { command: test -e go }, remotes: { int: https://billing.int } }
`, testkit.FreePort(t)))
	term.must("up")
	out := term.must("mode", "billing", "local")
	if !strings.Contains(out, "The switch goes on in the background") || !strings.HasPrefix(row(t, out, "orders"), "local running, restarts soon") {
		t.Errorf("unexpected output:\n%s", out)
	}
	testkit.Write(t, filepath.Join(term.dir, "go"), "")
	testkit.WaitFor(t, "the end of the switch", func() bool {
		orders := term.status()["orders"]
		return orders.Next == "" && len(orders.Outdated) == 0 && orders.State == api.StateRunning
	})
	if err := os.Remove(filepath.Join(term.dir, "go")); err != nil {
		t.Fatal(err)
	}
}
