package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// setConfig changes a config as another client does.
func (s *shop) setConfig(config string, services ...string) {
	s.t.Helper()
	result, err := s.client.SetConfig(s.t.Context(), s.workspace().ID, api.ConfigRequest{Services: services, Config: config, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) > 0 {
		s.t.Fatal(err, result.Failures)
	}
}

const ordersWithConfigs = `  orders:
    command: sleep 1000
    env: { LOG_LEVEL: info, PAYMENTS: real }
    configs:
      debug: { command: sleep 2000, env: { LOG_LEVEL: debug } }
      mock-payments: { env: { PAYMENTS: null, MOCK: "1" }, depends_on: [web] }
      nothing: {}
  web: { command: sleep 1000 }
`

func TestChooseAConfigInTheMenu(t *testing.T) {
	shop := newShop(t, ordersWithConfigs)
	shop.up()
	screen := shop.open(120, 35)
	screen.ExpectLine("● orders", "local")
	screen.ExpectLine("Mode: m", "Config: c", "Keybindings: ?")

	screen.Press("c")
	screen.Expect("Config of orders")
	screen.ExpectLine("* default", "without any config")
	screen.ExpectLine("  debug", "changes command, LOG_LEVEL")
	screen.ExpectLine("  mock-payments", "changes depends_on, MOCK, PAYMENTS")
	screen.ExpectLine("  nothing", "changes nothing")
	screen.Press("j", "enter")
	screen.ExpectNo("Switching orders to debug...")
	screen.ExpectLine("● orders", "local +debug")
	screen.ExpectNo("outdated")
	if command := shop.service("orders").Command; command != "sleep 2000" {
		t.Errorf("the service runs %q", command)
	}

	// The menu opens on the current config.
	screen.Press("c")
	screen.ExpectLine("* debug")
	screen.Press("k", "enter")
	screen.ExpectNo("+debug")
	testkit.WaitFor(t, "the base to be back", func() bool { return shop.service("orders").Command == "sleep 1000" })
}

func TestGoBackToTheConfigsOfTheFile(t *testing.T) {
	const services = `  orders: { command: sleep 1000, config: debug, configs: { debug: {}, mock: {} } }
  web: { command: sleep 1000, configs: { trace: {} } }
`
	shop := newShop(t, services)
	screen := shop.open(120, 35)
	screen.ExpectLine("○ web")
	screen.ExpectNo("+")
	shop.setConfig("default", "orders")
	shop.setConfig("trace", "web")
	// The one of the file is the normal one, whatever its name.
	screen.ExpectLine("○ orders", "local +default")
	screen.ExpectLine("○ web", "local +trace")

	screen.Press("c")
	screen.Expect("─── Back to the file")
	screen.ExpectLine("orders to debug")
	screen.Press(">", "k", "enter")
	screen.ExpectNo("+default")
	screen.ExpectLine("○ web", "local +trace")
	screen.Press("c", ">", "enter")
	screen.ExpectNo("+trace")
}

func TestServiceWithoutConfigs(t *testing.T) {
	screen := newShop(t, ordersWithConfigs).open(120, 35)
	screen.ExpectLine("Mode: m", "Config: c", "Keybindings: ?")
	screen.Press("j")
	screen.ExpectNo("Config: c")
	screen.Press("c")
	screen.ExpectLine("Disabled: web has no configs, add them under configs in the file")
}

func TestConfigThatLeftTheFile(t *testing.T) {
	shop := newShop(t, ordersWithConfigs)
	screen := shop.open(120, 35)
	screen.Press("c", "j")
	shop.write(strings.Replace(ordersWithConfigs, "debug: {", "trace: {", 1))
	screen.Press("enter")
	screen.Expect("Switching orders to debug failed", `orders has no config "debug"`)
	screen.Press("esc")

	shop.write(ordersWithConfigs)
	shop.setConfig("debug", "orders")
	screen.ExpectLine("○ orders", "+debug")
	shop.write(strings.Replace(ordersWithConfigs, "debug: {", "trace: {", 1))
	shop.workspace()
	screen.ExpectNo("+debug")
	screen.ExpectLine("shop", "1 warning")
	screen.Press("1")
	screen.Expect("the config debug that was chosen for orders")
}

func TestConfigTabSaysWhereValuesComeFrom(t *testing.T) {
	shop := newShop(t, ordersWithConfigs+"  plain: { command: sleep 1000, env: { LEVEL: high } }\n")
	shop.up("orders")
	screen := shop.open(120, 35)
	screen.Press("0", "]", "esc")
	screen.ExpectLine("Config", "default")
	screen.ExpectLine("command", "default", "sleep 1000")
	screen.ExpectLine("LOG_LEVEL", "default", "info")
	screen.ExpectNo("until a restart", "depends_on")

	shop.setConfig("debug", "orders")
	screen.ExpectLine("Config", "debug, and default in the file")
	screen.ExpectLine("command", "debug", "sleep 2000")
	screen.ExpectLine("runs with sleep 1000 until a restart")
	screen.ExpectLine("LOG_LEVEL", "debug", "debug")
	screen.ExpectLine("runs with info until a restart")
	screen.ExpectLine("PAYMENTS", "default", "real")

	shop.setConfig("mock-payments", "orders")
	screen.ExpectLine("command", "default", "sleep 1000")
	screen.ExpectLine("depends_on", "mock-payments", "web")
	screen.ExpectLine("runs without it until a restart")
	screen.ExpectNo(`runs with ""`)
	screen.ExpectLine("MOCK", "mock-payments", "1")
	screen.ExpectLine("PAYMENTS", "mock-payments", "removed")
	screen.ExpectLine("runs with real until a restart")
	checkFrames(t, screen)
	screen.Press("r")
	screen.ExpectNo("until a restart")
	screen.ExpectLine("PAYMENTS", "mock-payments", "removed")

	// Without configs, there is nothing to tell apart.
	screen.Press("j")
	screen.Expect("No variables")
	screen.ExpectNo("LOG_LEVEL", "depends_on")
	screen.Press("j")
	screen.ExpectLine("│LEVEL  high")
	screen.ExpectNo("command", "default")
	screen.Press("k", "k")
	screen.Resize(50, 12)
	screen.Press("0", "+")
	screen.ExpectLine("depends_on", "mock-", "web")
	checkFrames(t, screen)
	screen.Press("_")
	checkFrames(t, screen)
}

func TestInfoTabShowsTheConfig(t *testing.T) {
	shop := newShop(t, ordersWithConfigs)
	shop.setConfig("debug", "orders")
	screen := shop.open(120, 35)
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("Config", "debug, and default in the file")
	screen.Press("j")
	screen.ExpectNo("Config  ")
}

// In a narrow panel, the config stays when local gives way, and the detail
// stays readable next to it.
func TestConfigsInANarrowPanel(t *testing.T) {
	port := testkit.FreePort(t)
	shop := newShop(t, fmt.Sprintf(`  orders:
    command: %q
    port: %d
    env: { A: "1" }
    configs: { debug: { env: { A: "2" } }, mock-payments-and-more: { env: { A: "3" } } }
  billing-and-more: { command: sleep 1000, remotes: { integration: https://a.b }, configs: { debug: {} } }
`, testkit.Helper(t, "listen", port), port))
	shop.setConfig("debug", "orders", "billing-and-more")
	shop.up()
	screen := shop.open(80, 24)
	screen.ExpectLine("● orders", "+debug", fmt.Sprintf(":%d", port))
	screen.ExpectLine("● billing-and-", "+debug")
	checkFrames(t, screen)

	shop.setConfig("mock-payments-and-more", "orders")
	screen.ExpectLine("● orders", "+moc", "outda")
	checkFrames(t, screen)
	shop.setMode("integration", "billing-and-more")
	screen.ExpectLine("◇ billing-an… integration")
	checkFrames(t, screen)

	screen.Resize(50, 12)
	screen.ExpectLine("│● ord… +mock-p…│")
	checkFrames(t, screen)
	screen.Resize(200, 35)
	screen.ExpectLine("● orders", "local +mock-payments-and-more", "outdated")
	screen.ExpectLine("◇ billing-and-more", "integration +debug")
	checkFrames(t, screen)
}

func TestConfigsAreAlignedInANarrowPanel(t *testing.T) {
	shop := newShop(t, `  web: { command: sleep 1000, configs: { debug: {} } }
  payments-mock: { command: sleep 1000, configs: { debug: {} } }
`)
	shop.setConfig("debug", "web", "payments-mock")
	screen := shop.open(80, 24)
	screen.ExpectLine("○ web           +debug")
	screen.ExpectLine("○ payments-mock +debug")
	checkFrames(t, screen)
}
