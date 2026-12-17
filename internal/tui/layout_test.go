package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// checkFrames verifies that every box has straight and complete borders. Call
// it without a popup, which would hide a part of them.
func checkFrames(t *testing.T, screen *testkit.Screen) {
	t.Helper()
	var grid [][]rune
	for _, line := range screen.Lines() {
		// A wide character takes two columns, so it needs two places here.
		var cells []rune
		for _, r := range line {
			cells = append(cells, r)
			for range lipgloss.Width(string(r)) - 1 {
				cells = append(cells, ' ')
			}
		}
		grid = append(grid, cells)
	}
	at := func(x, y int) rune {
		if y >= len(grid) || x >= len(grid[y]) {
			return 0
		}
		return grid[y][x]
	}
	boxes := 0
	for top := range grid {
		for left := range grid[top] {
			if at(left, top) != '╭' {
				continue
			}
			boxes++
			right := left + 1
			for at(right, top) != '╮' {
				if at(right, top) == 0 {
					t.Fatalf("the box at %d,%d has no right corner\n%s", left, top, screen.Text())
				}
				right++
			}
			bottom := top + 1
			for at(left, bottom) == '│' && strings.ContainsRune("│▐", at(right, bottom)) {
				bottom++
			}
			if at(left, bottom) != '╰' || at(right, bottom) != '╯' {
				t.Fatalf("the box at %d,%d breaks on row %d\n%s", left, top, bottom, screen.Text())
			}
		}
	}
	if boxes == 0 {
		t.Fatalf("no box\n%s", screen.Text())
	}
}

func TestLayoutHoldsAtEverySize(t *testing.T) {
	var services strings.Builder
	for i := range 30 {
		fmt.Fprintf(&services, "  service-%d-with-a-name-that-is-far-too-long-for-the-panel: { command: exit 3 }\n", i)
	}
	fmt.Fprintf(&services, "  wide: { command: \"echo %s\" }\n", strings.Repeat("日本語のサービス🚀é", 20))
	mode := strings.Repeat("integration-", 10)
	fmt.Fprintf(&services, "  last-one-and-far: { command: exit 3, mode: %[1]s, remotes: { %[1]s: https://a.b } }\n", mode)
	shop := newShop(t, services.String())
	screen := shop.open(80, 24)
	screen.Press("0", "]", "]", "esc", ">")
	screen.ExpectLine("◇ last-one… integration-…")

	for _, size := range [][2]int{{80, 24}, {120, 35}, {200, 50}, {50, 12}, {81, 25}, {80, 24}} {
		screen.Resize(size[0], size[1])
		for _, key := range []string{"<", ">", "1", "0", "2"} {
			screen.Press(key)
			checkFrames(t, screen)
			lines := screen.Lines()
			if len(lines) != size[1] {
				t.Fatalf("%d rows at %v", len(lines), size)
			}
			for _, line := range lines {
				if lipgloss.Width(line) != size[0] {
					t.Fatalf("a row of %d columns at %v: %s", lipgloss.Width(line), size, line)
				}
			}
			if !strings.Contains(lines[len(lines)-1], "Keybindings: ?") {
				t.Fatalf("the way to the help is hidden at %v\n%s", size, screen.Text())
			}
		}
	}
	// The end of a long name is cut, not what comes after it.
	shop.tryUp()
	screen.Press("<")
	screen.ExpectLine("✗ service-0-", "…", "exit 3")
	checkFrames(t, screen)
}

func TestTooSmall(t *testing.T) {
	screen := newShop(t, twoServices).open(80, 24)
	for _, size := range [][2]int{{49, 24}, {80, 11}} {
		screen.Resize(size[0], size[1])
		screen.Expect("at least 50x12", fmt.Sprintf("%dx%d", size[0], size[1]))
		screen.ExpectNo("[2]")
	}
	screen.Resize(6, 2)
	screen.Expect("LazyDe")
	screen.Resize(80, 24)
	screen.ExpectLine("○ orders")
}

func TestLongTextScrolls(t *testing.T) {
	shop := newShop(t, "  web: { command: \"echo start "+strings.Repeat("word ", 200)+"last; sleep 1000\" }\n  api: { command: sleep 1000 }\n")
	screen := shop.open(80, 24)
	screen.Press("0", "]", "]", "esc")
	screen.Expect("echo start", "▐")
	screen.ExpectNo("Last exit code")
	// From the list, then from the main panel.
	screen.Press("J", "J", "J", "J", "J", "J")
	screen.Expect("Last exit code")
	screen.Press("0", "<")
	screen.Expect("echo start")
	screen.Press("j")
	screen.ExpectNo("Name  ")
	screen.Press(">")
	screen.Expect("Last exit code")
	// Another service starts at its top.
	screen.Press("esc", "j")
	screen.ExpectLine("Name", "api")
}

// The test terminal has no colours: the selected row must still stand out.
func TestSelectionWithoutColours(t *testing.T) {
	screen := newShop(t, twoServices).open(80, 24)
	for line := range strings.SplitSeq(screen.Styled(), "\n") {
		const reverse = ";7m"
		if strings.Contains(line, "orders") && !strings.Contains(line, reverse+"○ orders") {
			t.Errorf("the selected row is like the others: %q", line)
		}
		if strings.Contains(line, "web") && strings.Contains(line, reverse) {
			t.Errorf("another row looks selected: %q", line)
		}
	}
}
