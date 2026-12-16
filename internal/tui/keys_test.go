package tui_test

import (
	"regexp"
	"strings"
	"testing"
)

// focused returns the title of the box that has the focus.
func focused(t *testing.T, styled string) string {
	t.Helper()
	active := regexp.MustCompile(`\x1b\[(?:1;32|32;1)m╭─(\[\d\])`).FindStringSubmatch(styled)
	if active == nil {
		return ""
	}
	return active[1]
}

func TestKeysReachEveryPanel(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	for _, step := range []struct{ key, want string }{
		{"1", "[1]"}, {"2", "[2]"}, {"3", "[3]"}, {"0", "[0]"}, {"esc", "[3]"},
		// The panels of the left make a circle.
		{"l", "[1]"}, {"l", "[2]"}, {"h", "[1]"}, {"h", "[3]"}, {"tab", "[1]"}, {"shift+tab", "[3]"},
		{"right", "[1]"}, {"left", "[3]"},
		// Enter goes in and esc comes back by the same way.
		{"1", "[1]"}, {"enter", "[2]"}, {"enter", "[0]"}, {"esc", "[2]"}, {"esc", "[2]"},
		{"0", "[0]"}, {"h", "[2]"},
	} {
		screen.Press(step.key)
		if got := focused(t, screen.Styled()); got != step.want {
			t.Fatalf("%s gives the focus to %q, want %s\n%s", step.key, got, step.want, screen.Text())
		}
	}
}

func TestSelectionStopsAtTheEnds(t *testing.T) {
	screen := newShop(t, twoServices+"  late: { command: sleep 1000 }\n").open(120, 35)
	for _, step := range []struct{ key, want string }{
		{"k", "1 of 3"}, {"j", "2 of 3"}, {"down", "3 of 3"}, {"j", "3 of 3"}, {"up", "2 of 3"},
		{"<", "1 of 3"}, {">", "3 of 3"}, {"home", "1 of 3"}, {".", "3 of 3"}, {",", "1 of 3"},
	} {
		screen.Press(step.key)
		if !strings.Contains(screen.Text(), step.want) {
			t.Fatalf("%s does not lead to %s\n%s", step.key, step.want, screen.Text())
		}
	}
}

func TestTabsGoRound(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	screen.Expect("No logs yet") // once the daemon answered
	for _, step := range []struct{ key, want string }{
		{"]", "No configuration to show yet"}, {"]", "Process id"}, {"]", "No logs yet"},
		{"[", "Process id"}, {"[", "No configuration to show yet"},
	} {
		screen.Press(step.key)
		if !strings.Contains(screen.Text(), step.want) {
			t.Fatalf("%s does not show %q\n%s", step.key, step.want, screen.Text())
		}
	}
	// A workspace has its own tab.
	screen.Press("1")
	screen.ExpectLine("Services", "2 stopped")
}

func TestHelpListsTheKeysOfTheFocusedPanel(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	screen.Press("?")
	screen.Expect("Keybindings", "─── Services", "─── Global", "─── Navigation")
	for _, row := range [][]string{
		{"<space>", "Start/stop"}, {"r", "Restart"}, {"R", "Restart all"}, {"e", "Edit file"},
		{"]", "Next tab"}, {"+", "Next screen mode"}, {"q, <ctrl+c>", "Quit"}, {"j, <down>", "Next row"},
		{"1", "Go to Workspaces"}, {"0", "Go to the main panel"},
	} {
		screen.ExpectLine(row...)
	}
	screen.Press("esc")
	screen.ExpectNo("─── Services")

	// The workspaces have no service to start.
	screen.Press("1", "?")
	screen.Expect("─── Workspaces", "Go to its services")
	screen.ExpectNo("Start/stop")
	screen.Press("esc", "2", "0", "?")
	screen.Expect("─── Logs", "Scroll down", "Start/stop")
}

func TestHelpRunsTheChosenKey(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	screen.Press("?", "j", "j", "k", "k", "enter")
	screen.ExpectNo("Keybindings─")
	screen.ExpectLine("● orders")
}

func TestKeysThatCannotBeUsedSayWhy(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	screen.Press("3", "space")
	screen.ExpectLine("Disabled: no service is selected")
	screen.Press("2")
	screen.ExpectNo("Disabled")
}

func TestScreenModes(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	expect := func(shown, hidden string) {
		t.Helper()
		text := screen.Text()
		for title := range strings.FieldsSeq(shown) {
			if !strings.Contains(text, title) {
				t.Fatalf("%s is hidden\n%s", title, text)
			}
		}
		for title := range strings.FieldsSeq(hidden) {
			if strings.Contains(text, title) {
				t.Fatalf("%s is visible\n%s", title, text)
			}
		}
		checkFrames(t, screen)
	}
	screen.Press("+")
	expect("[2] [0]", "[1] [3]")
	screen.Press("+")
	expect("[2]", "[1] [3] [0]")
	screen.Press("+")
	expect("[1] [2] [3] [0]", "")
	screen.Press("_")
	expect("[2]", "[1] [3] [0]")
	// An enlarged main panel takes the whole screen.
	screen.Press("_", "0")
	expect("[0]", "[1] [2] [3]")
	screen.Press("esc")
	expect("[2] [0]", "[1] [3]")
}
