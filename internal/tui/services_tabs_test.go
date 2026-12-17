package tui_test

import (
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// mixed has a service of each kind, and one that infra moves each way.
const mixed = `  orders: { command: sleep 1000 }
  db: { image: postgres:18, data: /data }
  idp: { command: sleep 1000, infra: true }
  cache: { image: redis:8, infra: false }
  migrate: { command: exit 0, type: task }
`

func TestServicesTabs(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	screen := newShop(t, mixed).open(120, 35)
	screen.Expect("[1]─Workspaces", "[2]─Apps - Infra - Tasks", "[0]─Logs - Config - Info")
	screen.ExpectNo("Databases")
	shows := func(here, elsewhere string) {
		t.Helper()
		for name := range strings.FieldsSeq(here) {
			screen.ExpectLine("○ " + name)
		}
		for name := range strings.FieldsSeq(elsewhere) {
			screen.ExpectNo("○ " + name)
		}
	}
	shows("orders cache", "db idp migrate")
	screen.ExpectLine("≡ All")
	screen.Expect("2 of 3")

	// The tabs go round, each one with its own selection.
	screen.Press("]")
	shows("db idp", "orders cache migrate")
	screen.ExpectNo("≡ All")
	screen.ExpectLine("Start/stop: <space>", "Empty: D")
	screen.Press("j")
	screen.Expect("2 of 2")
	// idp keeps no data.
	screen.ExpectNo("Empty: D")
	screen.Press("]")
	shows("migrate", "orders db idp")
	screen.Press("]")
	shows("orders cache", "db idp migrate")
	screen.Expect("2 of 3")
	screen.Press("[")
	shows("migrate", "orders db")
	screen.Press("[")
	screen.Expect("2 of 2")

	// A click on a title shows its tab, and gives the focus to the panel.
	screen.Press("0")
	screen.Click("Apps")
	shows("orders cache", "db idp migrate")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Errorf("the click gives the focus to %q", got)
	}
	screen.Click("Tasks")
	shows("migrate", "orders db idp")

	// 1 and 2 are the only panels of the left.
	screen.Press("3")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Errorf("3 gives the focus to %q", got)
	}
}

// In the main panel, and from a panel without tabs, [ and ] are for Logs,
// Config and Info.
func TestBracketsOfTheFocusedPanel(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	screen := newShop(t, mixed).open(120, 35)
	screen.Expect("No logs yet")
	screen.Press("0", "]", "]")
	screen.ExpectLine("Process id")
	screen.ExpectLine("○ orders")
	screen.Press("[")
	screen.Expect("No variables")
	// The main panel keeps its tab when the focus comes back.
	screen.Press("esc", "j")
	screen.Expect("No variables", "cache only gets those")

	// Workspaces has nothing but its Info, and the tabs of Services stay.
	screen.Press("1", "]")
	screen.ExpectLine("Services", "5 stopped")
	screen.Press("[", "2")
	screen.ExpectLine("○ orders")

	screen.Press("?")
	screen.Expect("─── Services")
	screen.ExpectLine("]", "Next tab")
	screen.Press("esc", "0", "?")
	screen.ExpectLine("]", "Next tab")
}

// An empty tab says what goes there.
func TestEmptyTabs(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	shop := newShop(t, "  db: { image: postgres:18 }\n")
	screen := shop.open(120, 35)
	// The workspace has nothing else, so its infra comes first.
	screen.ExpectLine("○ db")
	screen.Press("]")
	screen.Expect("Services with type: task go here")
	screen.Press("]")
	screen.ExpectLine("≡ All")
	screen.Expect("Services that run a command go here")

	// The logs of the last selection do not stay in the main panel.
	shop.write("  orders: { command: 'echo from orders; sleep 1000' }\n")
	shop.up("orders")
	screen.ExpectLine("● orders")
	screen.Expect("from orders")
	screen.Press("]")
	screen.Expect("Images and infra: true go here", "Nothing is selected.")
	screen.ExpectNo("from orders")
}

// Nothing fails out of sight.
func TestFailureInAHiddenTab(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	shop := newShop(t, mixed+"  fixtures: { command: exit 4, type: task }\n  broken: { command: exit 5, infra: true }\n")
	screen := shop.open(120, 35)
	shop.tryUp("migrate", "fixtures", "broken")
	screen.ExpectLine("[2]─Apps - Infra ✗1 - Tasks ✗1")
	screen.Press("]")
	screen.ExpectLine("[2]─Apps - Infra - Tasks ✗1")
	screen.ExpectLine("✗ broken", "exit 5")
	screen.Press("]")
	screen.ExpectLine("[2]─Apps - Infra ✗1 - Tasks─")
	screen.ExpectLine("✓ migrate", "done")
	screen.ExpectLine("✗ fixtures", "exit 4")
}
