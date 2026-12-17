package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// sixServices has one service that another needs, the first after the row of
// all of them.
const sixServices = `  db: { command: sleep 1000 }
  orders: { command: sleep 1000, depends_on: [db] }
  web: { command: sleep 1000 }
  billing: { command: sleep 1000 }
  mailer: { command: sleep 1000 }
  late: { command: sleep 1000 }
`

// markOf returns what the row of a service shows before its state, "" when it
// shows nothing.
func markOf(t *testing.T, screen *testkit.Screen, service string) string {
	t.Helper()
	const symbols = "●○◔◕◌✗✓"
	for _, line := range screen.Lines() {
		before, _, found := strings.Cut(line, " "+service+" ")
		before, left := strings.CutPrefix(before, "│")
		// The name may be in the main panel too.
		if !found || !left || strings.Trim(before, "▌ "+symbols) != "" {
			continue
		}
		return strings.TrimSpace(strings.TrimRight(before, symbols))
	}
	t.Fatalf("no row for %s:\n%s", service, screen.Text())
	return ""
}

func expectStates(t *testing.T, shop *shop, want map[string]api.State) {
	t.Helper()
	testkit.WaitFor(t, fmt.Sprint("the states ", want), func() bool {
		for name, state := range want {
			if shop.service(name).State != state {
				return false
			}
		}
		return true
	})
}

// Three services far from each other start with what they need, and nothing
// else.
func TestStartTheMarks(t *testing.T) {
	shop := newShop(t, sixServices)
	screen := shop.open(120, 35)
	screen.ExpectLine("Mark: x")

	screen.Press("j", "x", "j", "j", "x", "j", "j", "x")
	screen.ExpectLine("Start 3 marked: <space>")
	for name, want := range map[string]string{"db": "", "orders": "▌", "web": "", "billing": "▌", "mailer": "", "late": "▌"} {
		if got := markOf(t, screen, name); got != want {
			t.Errorf("the row of %s shows %q before its state, want %q\n%s", name, got, want, screen.Text())
		}
	}

	screen.Press("s")
	expectStates(t, shop, map[string]api.State{
		"db": api.StateRunning, "orders": api.StateRunning, "billing": api.StateRunning, "late": api.StateRunning,
	})
	screen.ExpectLine("Stop 3 marked: <space>")
	for _, name := range []string{"web", "mailer"} {
		if state := shop.service(name).State; state != api.StateStopped {
			t.Errorf("%s is %s, and was not marked", name, state)
		}
	}
	// The marks stay after they served.
	if got := markOf(t, screen, "late"); got != "▌" {
		t.Errorf("late lost its mark:\n%s", screen.Text())
	}
}

// Space, r and S act on the marks, and esc forgets them.
func TestActOnTheMarks(t *testing.T) {
	shop := newShop(t, sixServices)
	shop.up("web")
	screen := shop.open(120, 35)
	screen.ExpectLine("● web")
	web := *shop.service("web").PID

	// x marks and unmarks.
	screen.Press("x", "x", "j", "x", "j", "j", "x")
	screen.ExpectLine("Start 2 marked: <space>")
	if got := markOf(t, screen, "db"); got != "" {
		t.Errorf("db is still marked:\n%s", screen.Text())
	}

	screen.Press("space")
	expectStates(t, shop, map[string]api.State{"orders": api.StateRunning, "billing": api.StateRunning})
	screen.ExpectLine("Stop 2 marked: <space>", "Restart the marks: r")

	orders, billing := *shop.service("orders").PID, *shop.service("billing").PID
	screen.Press("r")
	testkit.WaitFor(t, "new processes for orders and billing", func() bool {
		o, b := shop.service("orders").PID, shop.service("billing").PID
		return o != nil && b != nil && *o != orders && *b != billing
	})
	screen.ExpectNo("Restarting")

	// One that runs and one that does not: space starts, S stops.
	screen.Press("j", "x")
	screen.ExpectLine("Start 3 marked: <space>", "Stop the marks: S")
	screen.Press("S")
	expectStates(t, shop, map[string]api.State{"orders": api.StateStopped, "billing": api.StateStopped})
	if pid := shop.service("web").PID; pid == nil || *pid != web {
		t.Error("web was not marked, and stopped or restarted")
	}
	// The service that orders needs was not named.
	if state := shop.service("db").State; state != api.StateRunning {
		t.Errorf("db is %s", state)
	}

	screen.Press("esc")
	screen.ExpectNo("marked")
	for _, name := range []string{"orders", "billing", "mailer"} {
		if got := markOf(t, screen, name); got != "" {
			t.Errorf("%s is still marked:\n%s", name, screen.Text())
		}
	}
	// Without marks, space is about the selected row again.
	screen.ExpectLine("Start/stop: <space>")
}

// Without marks, s and S are about the selected service only.
func TestStartAndStopTheSelectedService(t *testing.T) {
	shop := newShop(t, sixServices)
	screen := shop.open(120, 35)
	screen.Press("j", "s")
	expectStates(t, shop, map[string]api.State{"orders": api.StateRunning, "db": api.StateRunning})
	if state := shop.service("web").State; state != api.StateStopped {
		t.Errorf("web is %s", state)
	}
	// The keys depend on what the UI knows, which may come after the daemon.
	screen.ExpectLine("● orders")
	screen.Press("S")
	expectStates(t, shop, map[string]api.State{"orders": api.StateStopped})
	screen.ExpectLine("○ orders")
	screen.Press("S")
	screen.ExpectLine("Disabled: orders does not run")
}

// a and A start and stop the whole workspace, from its services and from the
// list of the workspaces, where S keeps its meaning.
func TestStartAndStopEverything(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)
	for _, panel := range []string{"2", "1"} {
		screen.Press(panel, "a")
		screen.ExpectLine("shop", "2/2")
		expectStates(t, shop, map[string]api.State{"orders": api.StateRunning, "web": api.StateRunning})
		screen.Press("A")
		screen.ExpectLine("○ shop", "0/2")
		expectStates(t, shop, map[string]api.State{"orders": api.StateStopped, "web": api.StateStopped})
	}
	screen.Press("A")
	screen.ExpectLine("Disabled: nothing runs in shop")
	screen.Press("?")
	for _, row := range [][]string{
		{" a Start all"}, {" A Stop all"}, {" S Stop every workspace"},
	} {
		screen.ExpectLine(row...)
	}
}

// The marks are those of the shown workspace: they stay while the focus moves,
// and go with another workspace.
func TestMarksBelongToTheWorkspace(t *testing.T) {
	s := newStreet(t)
	blog, shop := s.project("blog", "blog"), s.project("shop", "shop")
	s.open(blog)
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("○ shop-api")
	screen.Press("j", "x")
	screen.ExpectLine("Start 1 marked: <space>")

	screen.Press("0", "2", "1", "2", "]", "[")
	screen.ExpectLine("Start 1 marked: <space>")
	screen.Press("1", "j")
	screen.ExpectLine("○ blog-api")
	screen.Press("k")
	screen.ExpectLine("○ shop-api")
	screen.Press("2")
	screen.ExpectNo("marked")
	if state := s.state(shop, "shop-api"); state != api.StateStopped {
		t.Errorf("shop-api is %s", state)
	}
}

// A database is marked in its own tab, and starts with the rest. The marks stay
// from tab to tab.
func TestMarksInEveryTab(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	shop := newShop(t, "  orders: { command: sleep 1000 }\n  web: { command: sleep 1000 }\n  orders-db: { image: postgres:18 }\n")
	screen := shop.open(120, 35)
	screen.Press("x", "]", "x")
	screen.ExpectLine("Start 2 marked: <space>")
	screen.Press("s")
	screen.ExpectLine("◔ orders-db", "downloading")
	if mark := markOf(t, screen, "orders-db"); mark != "▌" {
		t.Errorf("orders-db shows %q before its state", mark)
	}
	screen.Press("[")
	screen.ExpectLine("● orders")
	if mark := markOf(t, screen, "orders"); mark != "▌" {
		t.Errorf("orders shows %q before its state", mark)
	}
	// A stop ends the download once the daemon has answered to the start.
	screen.ExpectNo("Starting ")
	if state := shop.service("web").State; state != api.StateStopped {
		t.Errorf("web is %s", state)
	}
	screen.Press("S")
	screen.ExpectLine("○ orders")
	screen.Press("]")
	screen.ExpectLine("○ orders-db")
}

// The keys say what they do in the "?" menu, and x has no use on the row of all
// the services.
func TestHelpListsTheMarkKeys(t *testing.T) {
	screen := newShop(t, twoServices).openOnAll(120, 35)
	screen.Press("x")
	screen.ExpectLine("Disabled: x marks a service, select one")
	screen.Press("j", "x", "?")
	for _, row := range [][]string{
		{" x Unmark"}, {"<esc> Clear the marks"}, {"<space> Start 1 marked"}, {" r Restart the marks"},
		{" s Start the marks"}, {" S Stop the marks"}, {" a Start all"}, {" A Stop all"},
	} {
		screen.ExpectLine(row...)
	}
}
