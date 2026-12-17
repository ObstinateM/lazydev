package tui_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// noRestart makes a choice without bringing it to what runs. Most tests are about
// the choice itself, and those of the switch are apart.
var noRestart = api.SwitchOptions{NoRestart: true}

// setMode changes a mode as another client does.
func (s *shop) setMode(mode string, services ...string) {
	s.t.Helper()
	result, err := s.client.SetMode(s.t.Context(), s.workspace().ID, api.ModeRequest{Services: services, Mode: mode, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) > 0 {
		s.t.Fatal(err, result.Failures)
	}
}

// billing returns two services: orders uses the address of billing.
func billing(t *testing.T) (services, local string) {
	port := testkit.FreePort(t)
	return fmt.Sprintf(`  orders:
    command: sleep 1000
    depends_on: [billing]
    env: { BILLING_URL: "${billing.url}/v1", LEVEL: debug }
  billing:
    command: %q
    port: %d
    remotes:
      integration: https://billing.int.example.com
      staging: https://billing.staging.example.com
`, testkit.Helper(t, "listen", port), port), fmt.Sprintf("http://localhost:%d", port)
}

func TestChooseAModeInTheMenu(t *testing.T) {
	services, local := billing(t)
	shop := newShop(t, services)
	shop.up()
	screen := shop.open(120, 35)
	screen.ExpectLine("● orders", "local")
	screen.ExpectLine("● billing", "local", ":")
	screen.ExpectLine("Mode: m", "Keybindings: ?")

	screen.Press("j", "m")
	screen.Expect("Mode of billing")
	screen.ExpectLine("* local", local)
	screen.ExpectLine("  integration", "https://billing.int.example.com")
	screen.ExpectLine("  staging", "https://billing.staging.example.com")
	screen.ExpectLine("  off", "nothing runs")
	screen.Press("esc")
	screen.ExpectNo("Mode of billing")

	screen.Press("m", "j", "enter")
	screen.ExpectLine("◇ billing", "integration")
	screen.ExpectNo("Switching billing to integration...")
	screen.ExpectLine("● orders", "local")
	screen.ExpectNo("outdated")
	screen.ExpectLine("shop", "1/1")
	if now := shop.service("billing"); now.Mode != "integration" || now.State != api.StateRemote {
		t.Errorf("billing is %s in the mode %s", now.State, now.Mode)
	}

	// The menu opens on the current mode, so this is the one after it.
	screen.Press("m")
	screen.ExpectLine("* integration", "https://billing.int.example.com")
	screen.Press("j", "j")
	screen.ExpectLine("orders", "BILLING_URL has no value", "stays as is")
	screen.Press("enter")
	screen.ExpectLine("– billing", "off")
	screen.Expect("Switching billing to off failed", "orders: still runs with its old configuration")
	screen.Press("esc")
	screen.ExpectLine("● orders", "local", "outdated")
	screen.ExpectLine("shop", "2 warnings")
}

func TestGoBackToTheModesOfTheFile(t *testing.T) {
	shop := newShop(t, `  orders: { command: sleep 1000, remotes: { int: https://a.b } }
  billing: { command: sleep 1000, mode: int, remotes: { int: https://a.b } }
`)
	screen := shop.open(120, 35)
	screen.ExpectLine("◇ billing", "int")
	shop.setMode("int", "orders")
	shop.setMode("off", "billing")
	screen.ExpectLine("◇ orders", "int")
	screen.ExpectLine("– billing", "off")

	screen.Press("j", "m")
	screen.Expect("─── Back to the file")
	screen.ExpectLine("billing to int")
	screen.ExpectLine("every service of shop")
	screen.Press(">", "k", "enter")
	screen.ExpectLine("◇ billing", "int")
	screen.ExpectLine("◇ orders", "int")

	shop.setMode("off", "billing")
	screen.ExpectLine("– billing", "off")
	screen.Press("m", ">", "enter")
	screen.ExpectLine("○ orders", "local")
	screen.ExpectLine("◇ billing", "int")
}

func TestServiceThatIsElsewhere(t *testing.T) {
	services, _ := billing(t)
	shop := newShop(t, services)
	shop.setMode("integration", "billing")
	screen := shop.open(120, 35)
	screen.Press("j", "space")
	screen.ExpectLine("Disabled: billing is remote, m chooses another mode")
	screen.Press("r")
	screen.ExpectLine("Disabled: billing is remote, m chooses another mode")
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("State", "◇ remote")
	screen.ExpectLine("Mode", "integration, and local in the file")
	screen.ExpectLine("Address", "https://billing.int.example.com")

	shop.setMode("off", "billing")
	screen.ExpectLine("State", "– off")
	screen.ExpectLine("Address", "-")
	screen.Press("space")
	screen.ExpectLine("Disabled: billing is off, m chooses another mode")
	shop.setMode("", "billing")
	screen.ExpectLine("Mode", "local")
	screen.ExpectNo("in the file")
}

// The file may have changed since the menu was opened.
func TestModeThatLeftTheFile(t *testing.T) {
	services, _ := billing(t)
	shop := newShop(t, services)
	screen := shop.open(120, 35)
	screen.Press("j", "m", "j")
	shop.write(twoServices + "  billing: { command: sleep 1000 }\n")
	screen.Press("enter")
	screen.Expect("Switching billing to integration failed", `billing has no mode "integration"`)
}

func TestConfigTab(t *testing.T) {
	services, local := billing(t)
	shop := newShop(t, services+`  plain: { command: sleep 1000 }
  odd:
    command: sleep 1000
    env: { EMPTY: "", LINES_OF_TEXT: "one\ntwo\tthree", A_NAME_THAT_IS_FAR_TOO_LONG_FOR_ANY_COLUMN_OF_THIS_TAB: here }
`)
	screen := shop.open(120, 35)
	screen.Press("0", "]", "esc")
	screen.ExpectLine("BILLING_URL", local+"/v1")
	screen.ExpectLine("from ${billing.url}/v1")
	screen.ExpectLine("LEVEL", "debug")
	screen.ExpectNo("from debug", "until a restart")

	// Another client changes the mode: the tab follows, and tells what the
	// process has.
	shop.up("orders")
	screen.ExpectLine("● orders")
	shop.setMode("integration", "billing")
	screen.ExpectLine("BILLING_URL", "https://billing.int.example.com/v1")
	screen.ExpectLine("runs with " + local + "/v1 until a restart")
	screen.Press("r")
	screen.ExpectNo("until a restart")
	screen.ExpectLine("BILLING_URL", "https://billing.int.example.com/v1")

	shop.setMode("off", "billing")
	screen.ExpectLine("BILLING_URL", "no value: billing is off")
	screen.Press("j")
	if strings.Contains(screen.Text(), "BILLING_URL") {
		t.Errorf("the variables of another service are shown:\n%s", screen.Text())
	}
	screen.Expect("No variables")
	screen.Press("j", "j")
	screen.ExpectLine("EMPTY", `""`)
	screen.ExpectLine("LINES_OF_TEXT", `"one\ntwo\tthree"`)
	screen.ExpectLine("A_NAME_THAT_IS_FAR_TOO_LONG_FOR_ANY_COLUMN_OF_THIS_TAB")
	screen.ExpectLine("here")
	checkFrames(t, screen)
	screen.Resize(50, 12)
	screen.Press("0", "+")
	screen.ExpectLine("EMPTY", `""`)
	checkFrames(t, screen)
}

func TestSkippedTaskSaysWhy(t *testing.T) {
	shop := newShop(t, `  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate: { type: task, command: touch migrated, depends_on: [db] }
  db: { command: sleep 1000, mode: int, remotes: { int: "postgres://db.int.example.com:5432/orders" } }
`)
	const reason = "db is remote (int), and the task has no allow_remote: true"
	screen := shop.open(120, 35)
	screen.Press("R")
	screen.ExpectLine("● orders")
	screen.ExpectLine("shop", "1/1")

	screen.Press("[", "0", "]", "]", "esc")
	screen.ExpectLine("» migrate", "skipped: db is remote (int)")
	screen.ExpectLine("State", "» skipped")
	screen.ExpectLine("Skipped", reason)
	screen.Press("space")
	screen.Expect("Starting migrate failed", "migrate: not started, because db is remote (int)")
	screen.Press("esc")
	if testkit.Read(filepath.Join(shop.dir, "migrated")) != "" {
		t.Error("the task ran")
	}
}

func TestOutdatedServiceAndWarnings(t *testing.T) {
	shop := newShop(t, fmt.Sprintf(`  orders: { command: sleep 1000, env: { URL: "${billing.url}" } }
  billing: { command: sleep 1000, port: %d, remotes: { int: https://a.b } }
`, testkit.FreePort(t)))
	shop.up("orders")
	screen := shop.open(120, 35)
	screen.ExpectLine("● shop", "1/2, 1 warning")
	screen.Press("1")
	const warning = "orders uses ${billing.url}, and billing does not run"
	screen.ExpectLine("Warning", warning)

	shop.setMode("int", "billing")
	screen.ExpectNo("warning", warning)
	screen.Press("2", "0", "]", "]")
	screen.ExpectLine("Outdated", "URL changed since its start, r restarts it")
}

// In a narrow panel, local gives way to what matters more. The other modes
// stay.
func TestModesInANarrowPanel(t *testing.T) {
	shop := newShop(t, `  orders-and-invoices: { command: sleep 1000, depends_on: [db] }
  db: { command: sleep 1000, ready: { command: exit 1 } }
  billing-and-more: { command: sleep 1000, remotes: { integration: https://a.b } }
`)
	shop.setMode("integration", "billing-and-more")
	screen := shop.open(80, 24)
	screen.ExpectLine("◇ billing-an… integration")
	screen.ExpectLine("○ orders-and-invoices")
	screen.ExpectLine("○ db", "local")
	screen.Press("space")
	screen.ExpectLine("◌ orders-and-in…", "needs db")
	screen.ExpectLine("◔ db", "starting")
	checkFrames(t, screen)
	screen.Press("m")
	screen.ExpectLine("* local", "runs here")
	screen.Press("esc")
	screen.Resize(50, 12)
	screen.ExpectLine("◌ order…", "needs…")
	checkFrames(t, screen)
}
