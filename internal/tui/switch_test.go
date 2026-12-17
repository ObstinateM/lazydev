package tui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// slowBilling is ready once a file exists. Only billing needs mock.
func slowBilling(t *testing.T) string {
	return fmt.Sprintf(`  web: { command: sleep 1000, on_change: none, env: { BILLING: "${billing.url}" } }
  orders: { command: sleep 1000, depends_on: [billing], env: { BILLING: "${billing.url}" } }
  billing:
    command: sleep 1000
    port: %d
    ready: { command: test -e go }
    depends_on: [mock]
    remotes: { int: https://billing.int }
  mock: { command: sleep 1000 }
  mail: { command: sleep 1000 }
`, testkit.FreePort(t))
}

func (s *shop) goOn() {
	s.t.Helper()
	testkit.Write(s.t, filepath.Join(s.dir, "go"), "")
}

// The menu says what would happen, and the rows follow it.
func TestSwitchInTheMenu(t *testing.T) {
	shop := newShop(t, slowBilling(t))
	shop.goOn()
	shop.up()
	before := shop.service("mail")
	screen := shop.open(120, 35)
	screen.Press("j", "j", "m")
	screen.Expect("Mode of billing", "─── What this does")
	screen.ExpectLine("Nothing changes")
	screen.Press("j")
	screen.ExpectLine("orders", "BILLING changes", "restarts")
	screen.ExpectLine("web", "BILLING changes", "needs a restart")
	screen.ExpectLine("billing", "local to int", "stops")
	screen.ExpectLine("mock", "stops, nothing needs it")
	screen.Press("enter")
	screen.ExpectLine("◇ billing", "int")
	screen.ExpectLine("○ mock")
	screen.ExpectLine("● web", "local", "outdated")
	screen.ExpectNo("Switching billing")

	// On the way back, what runs goes on until billing is ready.
	if err := os.Remove(filepath.Join(shop.dir, "go")); err != nil {
		t.Fatal(err)
	}
	orders := shop.service("orders")
	screen.Press("m", "k")
	screen.ExpectLine("billing", "int to local", "starts")
	screen.ExpectLine("mock", "starts")
	screen.Press("enter")
	screen.ExpectLine("◔ billing", "starting")
	screen.ExpectLine("● orders", "restarts soon")
	screen.ExpectLine("Switching billing to local...")
	if now := shop.service("orders"); *now.PID != *orders.PID || now.Next != api.NextRestart {
		t.Errorf("orders did not wait: %+v", now)
	}
	shop.goOn()
	screen.ExpectNo("Switching billing", "restarts soon", "failed")
	screen.ExpectLine("● billing", "local")
	screen.ExpectLine("● orders", "local")
	if after := shop.service("mail"); *after.PID != *before.PID {
		t.Error("mail restarted")
	}
	checkFrames(t, screen)
}

// One popup says what failed, at the end.
func TestSwitchThatFails(t *testing.T) {
	shop := newShop(t, fmt.Sprintf(`  orders: { command: sleep 1000, depends_on: [billing], env: { BILLING: "${billing.url}" } }
  billing: { command: exit 3, port: %d, mode: int, remotes: { int: https://billing.int } }
`, testkit.FreePort(t)))
	shop.up()
	screen := shop.open(120, 35)
	screen.Press("j", "m", "k", "enter")
	screen.Expect("Switching billing to local failed.",
		"orders: still runs with its old configuration, because billing",
		"billing: ended with exit code 3 before it was ready")
	screen.Press("esc")
	screen.ExpectNo("failed.")
	screen.ExpectLine("● orders", "outdated")
	screen.ExpectLine("✗ billing", "exit 3")
	screen.ExpectLine("shop", "1 warning")
}

// The user replaces an action with another one, so nothing failed.
func TestStopRightAfterAStart(t *testing.T) {
	shop := newShop(t, `  slow: { command: sleep 1000, ready: { command: "false" } }`+"\n")
	screen := shop.open(120, 35)
	screen.Press("space")
	screen.ExpectLine("◔ slow")
	screen.Press("space")
	screen.ExpectLine("○ slow")
	screen.ExpectNo("Starting slow", "Stopping slow")
	screen.ExpectNo("Error", "failed", "another request")
}

func TestSwitchWithAnInvalidFile(t *testing.T) {
	services := slowBilling(t)
	shop := newShop(t, services)
	shop.goOn()
	shop.up()
	before := shop.service("orders")
	screen := shop.open(120, 35)
	shop.write(services + "  broken: { comand: x }\n")
	screen.Press("j", "j", "m", "j", "enter")
	// The popup breaks the message at its width, so this looks for single words.
	screen.Expect("Switching billing to int failed.", `"comand"`, `"broken"`)
	screen.Press("esc")
	screen.ExpectLine("● billing", "local")
	if after := shop.service("orders"); *after.PID != *before.PID {
		t.Error("orders restarted")
	}
}
