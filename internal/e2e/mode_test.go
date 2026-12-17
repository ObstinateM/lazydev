package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// row returns the cells of a service in what a command printed.
func row(t *testing.T, out, service string) string {
	t.Helper()
	for line := range strings.Lines(out) {
		if cells := strings.Fields(line); len(cells) > 0 && cells[0] == service {
			return strings.Join(cells[1:], " ")
		}
	}
	t.Errorf("no line for %s in:\n%s", service, out)
	return ""
}

func TestModeFromTheCommandLine(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	term := newTerminal(t, fmt.Sprintf(`services:
  orders:
    command: echo "$BILLING_URL" > seen; sleep 1000
    depends_on: [billing]
    env: { BILLING_URL: "${billing.url}" }
  billing:
    command: %q
    port: %d
    remotes: { integration: https://billing.int.example.com }
`, testkit.Helper(t, "listen", port), port))
	local := fmt.Sprintf("http://localhost:%d", port)

	term.must("up")
	term.expectFile("seen", local)
	if got, want := row(t, term.must("mode"), "billing"), "local "+local+" integration, off"; got != want {
		t.Errorf("modes of billing: %s, want %s", got, want)
	}

	out := term.must("mode", "billing", "integration", "--no-restart")
	if got := row(t, out, "billing"); got != "integration remote - - -" {
		t.Errorf("billing is shown as %s", got)
	}
	if got := row(t, out, "orders"); !strings.HasPrefix(got, "local running, outdated") {
		t.Errorf("orders is shown as %s", got)
	}
	if want := "orders: started before a change of BILLING_URL. To apply it: lazydev restart orders"; !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
	if out = term.must("mode", "billing", "integration"); !strings.Contains(out, "\norders: restarted, for BILLING_URL\n") {
		t.Errorf("the restart is not shown:\n%s", out)
	}
	term.expectFile("seen", "https://billing.int.example.com")

	// The choice outlives the daemon.
	term.must("daemon", "stop")
	out = term.must("mode", "billing")
	if got := row(t, out, "billing"); got != "integration https://billing.int.example.com local, off" || strings.Contains(out, "orders") {
		t.Errorf("after a restart of the daemon:\n%s", out)
	}
	term.must("mode", "billing", "off")
	stdout, stderr, code := term.run("up", "orders")
	if want := "orders: BILLING_URL has no value, because billing is off"; code != 4 || !strings.Contains(stderr, want) {
		t.Errorf("code %d, %s", code, stderr)
	}
	if got := row(t, stdout, "orders"); !strings.HasPrefix(got, "local failed") {
		t.Errorf("orders is shown as %s", got)
	}

	term.must("mode", "--default")
	if services := term.status(); services["billing"].Mode != "local" || services["billing"].State != api.StateStopped {
		t.Errorf("unexpected service after --default: %+v", services["billing"])
	}

	for name, args := range map[string][]string{
		`billing has no mode "prod", it has: local, integration, off`: {"mode", "billing", "prod"},
		`no service named "biling"`:                                   {"mode", "biling", "off"},
		"not both":                                                    {"mode", "billing", "off", "--default"},
	} {
		if _, stderr, code := term.run(args...); code != 2 || !strings.Contains(stderr, name) {
			t.Errorf("lazydev %v gives code %d, %s", args, code, stderr)
		}
	}
}

// A migration must never change a deployed database by accident.
func TestTaskWithARemoteDatabase(t *testing.T) {
	t.Parallel()
	file := func(more string) string {
		return fmt.Sprintf(`services:
  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate:
    type: task
    command: echo "$DATABASE_URL" >> migrated
    depends_on: [orders-db]
    env: { DATABASE_URL: "${orders-db.url}" }%s
  orders-db:
    command: sleep 1000
    remotes: { integration: "postgres://db.int.example.com:5432/orders" }
`, more)
	}
	term := newTerminal(t, file(""))
	const reason = "because orders-db is remote (integration), and the task has no allow_remote: true"
	expect := func(out string) {
		t.Helper()
		if row(t, out, "migrate") != "local skipped - - -" || !strings.HasPrefix(row(t, out, "orders"), "local running") ||
			strings.Count(out, "migrate: skipped, "+reason) != 1 {
			t.Errorf("unexpected output:\n%s", out)
		}
	}
	term.must("mode", "orders-db", "integration")
	expect(term.must("up"))
	expect(term.must("status"))
	expect(term.must("restart", "orders"))

	stdout, stderr, code := term.run("up", "migrate")
	if code != 4 || stderr != "migrate: not started, "+reason+"\n" || strings.Contains(stdout, reason) {
		t.Errorf("code %d, %s\n%s", code, stderr, stdout)
	}
	if content := testkit.Read(filepath.Join(term.dir, "migrated")); content != "" {
		t.Fatalf("the migration ran against %s", content)
	}

	testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"), file("\n    allow_remote: true"))
	term.must("up", "migrate")
	term.expectFile("migrated", "postgres://db.int.example.com:5432/orders")
}

// Nothing must suggest that the data of a remote database can be destroyed.
func TestResetOfADatabaseThatIsElsewhere(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `name: shop
services:
  orders-db: { image: postgres:18, data: /a, remotes: { int: "postgres://db.int.example.com" } }
`)
	for mode, want := range map[string]string{"int": "orders-db is remote (int), and LazyDev only empties", "off": "orders-db is off, and LazyDev only empties"} {
		term.must("mode", "orders-db", mode)
		for _, args := range [][]string{{"db", "reset", "orders-db"}, {"db", "reset", "orders-db", "--yes"}} {
			stdout, stderr, code := term.run(args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, want) || strings.Contains(stderr, "--yes") {
				t.Errorf("%s: %v: code %d\n%s%s", mode, args, code, stdout, stderr)
			}
		}
	}
}
