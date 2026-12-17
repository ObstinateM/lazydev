package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const withConfigs = `services:
  orders:
    command: echo "$LEVEL" > seen; sleep 1000
    env: { LEVEL: info }
    configs:
      debug: { env: { LEVEL: debug } }
      mock-payments: { env: { PAYMENTS: mock }, depends_on: [web] }
  web: { command: sleep 1000 }
`

func TestConfigFromTheCommandLine(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, withConfigs)
	term.must("up")
	term.expectFile("seen", "info")
	if got := row(t, term.must("status"), "orders"); !strings.HasPrefix(got, "local default running") {
		t.Errorf("orders is shown as %s", got)
	}
	out := term.must("config")
	if got := row(t, out, "orders"); got != "default - debug, mock-payments" {
		t.Errorf("configs of orders: %s", got)
	}
	if got := row(t, out, "web"); got != "- - -" {
		t.Errorf("configs of web: %s", got)
	}

	out = term.must("config", "orders", "debug", "--no-restart")
	if got := row(t, out, "orders"); !strings.HasPrefix(got, "local debug running, outdated") {
		t.Errorf("orders is shown as %s", got)
	}
	if want := "orders: started before a change of LEVEL. To apply it: lazydev restart orders"; !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
	if out = term.must("config", "orders", "debug"); !strings.Contains(out, "\norders: restarted, for LEVEL\n") {
		t.Errorf("the restart is not shown:\n%s", out)
	}
	term.expectFile("seen", "debug")

	// The choice outlives the daemon.
	term.must("daemon", "stop")
	if got := row(t, term.must("config"), "orders"); got != "debug LEVEL default, mock-payments" {
		t.Errorf("after a restart of the daemon: %s", got)
	}
	out = term.must("config", "orders")
	for _, want := range []string{"\n  default         -\n", "\n* debug           LEVEL\n", "\n  mock-payments   depends_on, PAYMENTS\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	term.must("config", "orders", "--default")
	if orders := term.status()["orders"]; orders.Config != "default" || orders.State != api.StateStopped {
		t.Errorf("unexpected service after --default: %+v", orders)
	}
	term.must("config", "orders", "mock-payments")
	term.must("config", "--default")
	if orders := term.status()["orders"]; orders.Config != "default" {
		t.Errorf("unexpected service after --default for all: %+v", orders)
	}

	for want, args := range map[string][]string{
		`orders has no config "prod", it has: default, debug, mock-payments`: {"config", "orders", "prod"},
		`no service named "order"`: {"config", "order", "debug"},
		"not both":                 {"config", "orders", "debug", "--default"},
	} {
		if _, stderr, code := term.run(args...); code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("lazydev %v gives code %d, %s", args, code, stderr)
		}
	}
}

// The table keeps its usual columns for a file without configs.
func TestStatusWithoutConfigs(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "services: { web: { command: sleep 1000 } }\n")
	if out := term.must("status"); strings.Contains(out, "CONFIG") || row(t, out, "web") != "local stopped - - -" {
		t.Errorf("unexpected output:\n%s", out)
	}
	if out := term.must("config", "web"); !strings.Contains(out, "* default") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestConfigThatLeftTheFile(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, withConfigs)
	term.must("config", "orders", "debug")
	testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"), strings.Replace(withConfigs, "debug: {", "trace: {", 1))
	const want = "warning: the config debug that was chosen for orders is not in the file any more, so its default applies: default"
	for _, command := range []string{"status", "config", "up"} {
		if out := term.must(command); !strings.Contains(out, want) {
			t.Errorf("%s misses %q:\n%s", command, want, out)
		}
	}
	term.expectFile("seen", "info")
}

func TestMistakeInAConfig(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, strings.Replace(withConfigs, "[web]", "[wbe]", 1))
	_, stderr, code := term.run("up")
	want := `lazydev.yaml:7:62: config "mock-payments" of service "orders" depends on "wbe", which does not exist. The services are: orders, web`
	if code != 3 || !strings.Contains(stderr, want) {
		t.Errorf("code %d, %s\nwant %s", code, stderr, want)
	}
}
