package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestFullScreen(t *testing.T) {
	_, screen := newCounter(t, 300, 100, 20)
	for _, keys := range [][2]string{{"enter", "esc"}, {"+", "esc"}, {"_", "_"}, {"+", "+"}, {"enter", "_"}} {
		screen.Press("2", "enter", "pgup", "pgup", "k")
		testkit.WaitFor(t, "the pause", func() bool { return strings.Contains(screen.Text(), "Paused") })
		before := screen.Text()
		screen.Press(keys[0])
		screen.ExpectNo("[1]", "[2]")
		// The name of the service has no other place.
		screen.ExpectLine("[0]─Logs - Config - Info", "● orders  2 of 3")
		checkFrames(t, screen)
		if first, last := visibleLines(t, screen); last-first != 16 {
			t.Errorf("%v: lines %d to %d", keys, first, last)
		}
		screen.Press(keys[1])
		if after := screen.Text(); after != before {
			t.Errorf("%v comes back to another place:\n%s\nbefore:\n%s", keys, after, before)
		}
		screen.Press("esc")
		if got := focused(t, screen.Styled()); got != "[2]" {
			t.Errorf("%v, then esc gives the focus to %q", keys, got)
		}
		screen.Press("0", ">")
		screen.ExpectNo("Paused")
	}

	// While it follows, it goes on.
	screen.Press("enter")
	screen.ExpectLine("line 300.")
	screen.ExpectNo("Paused", "[2]")
	// A number leaves the full screen for the panel.
	screen.Press("2")
	screen.Expect("[1]", "[2]")
	// The other tabs have it too.
	screen.Press("0", "]", "]", "+")
	screen.ExpectLine("Name", "orders")
	screen.ExpectNo("[2]")
	screen.Press("esc")
	screen.ExpectLine("[2]")
}

// Lines that wrap take another number of rows on a wider screen. The text comes
// back to the same row, in the middle of a line or near the end.
func TestFullScreenWithLongLines(t *testing.T) {
	var lines strings.Builder
	for i := range 60 {
		fmt.Fprintf(&lines, "echo %d %s; ", i, strings.Repeat(fmt.Sprintf("word%d ", i), 5+i*7%60))
	}
	shop := newShop(t, "  orders: { command: \""+lines.String()+"echo last; sleep 1000\" }\n"+"  web: { command: 'echo web; sleep 1000' }\n")
	shop.up()
	screen := shop.openOnAll(80, 24)
	screen.ExpectLine("│ last")
	screen.Press("0")
	for up := range 60 {
		screen.Press("k")
		if up == 0 {
			screen.Expect("Paused")
		}
		before := screen.Text()
		screen.Press("enter", "esc")
		if after := screen.Text(); after != before {
			t.Fatalf("%d rows up, it comes back to another place:\n%s\nbefore:\n%s", up, after, before)
		}
		screen.Press("enter")
		screen.Resize(120, 40)
		screen.Resize(80, 24)
		screen.Press("esc")
		if after := screen.Text(); after != before {
			t.Fatalf("%d rows up, after another size:\n%s\nbefore:\n%s", up, after, before)
		}
	}
}

// In full screen, the services follow each other, tab after tab.
func TestOtherServicesInFullScreen(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	shop := newShop(t, "  orders: { command: 'echo from orders; sleep 1000' }\n  db: { image: postgres:18 }\n"+
		"  migrate: { command: 'echo from migrate', type: task }\n  web: { command: 'echo from web; sleep 1000' }\n")
	shop.up("orders", "web")
	screen := shop.openOnAll(100, 20)
	screen.Press("enter", "enter")
	screen.ExpectLine("≡ All  1 of 5")
	screen.ExpectLine("Previous service: <left> | Next service: <right>")
	for _, step := range []struct{ key, title, text string }{
		{"right", "● orders  2 of 5", "from orders"}, {"l", "● web  3 of 5", "from web"}, {"tab", "○ db  4 of 5", "No logs yet"},
		{"l", "○ migrate  5 of 5", "No logs yet"}, {"l", "≡ All  1 of 5", "orders  │ from orders"},
		{"left", "○ migrate  5 of 5", "No logs yet"}, {"h", "○ db  4 of 5", "No logs yet"}, {"h", "● web  3 of 5", "from web"},
	} {
		screen.Press(step.key)
		screen.ExpectLine(step.title)
		screen.Expect(step.text)
		screen.ExpectNo("[2]")
	}
	// The open tab stays open.
	screen.Press("]", "]", "l")
	screen.ExpectLine("Name", "db")
	screen.Press("h")
	screen.ExpectLine("Name", "web")
	screen.Press("[", "[")
	// Esc comes back by the same way, with the service that was on the screen,
	// in its tab.
	screen.Press("l", "esc")
	screen.ExpectLine("[2]─Apps - Infra - Tasks")
	screen.ExpectLine("○ db")
	screen.Press("esc")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Errorf("the focus is on %q", got)
	}
}

// A question that waits for its answer has no end of line yet.
func TestFullScreenKeepsAnUnfinishedLine(t *testing.T) {
	shop := newShop(t, "  orders: { command: \"seq 60; printf 'Continue? '; sleep 1000\" }\n")
	shop.up()
	screen := shop.openOnAll(100, 20)
	screen.ExpectLine("orders │ Continue?")
	search(screen, "60")
	screen.Expect("Paused")
	before := screen.Text()
	screen.Press("enter")
	screen.ExpectLine("orders │ Continue?")
	screen.Press("_")
	if after := screen.Text(); after != before {
		t.Errorf("it comes back to another place:\n%s\nbefore:\n%s", after, before)
	}
}
