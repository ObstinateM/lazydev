package tui_test

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// search types a text and confirms it.
func search(screen *testkit.Screen, text string) {
	screen.Press("/")
	for _, letter := range strings.Split(text, "") {
		if letter == " " {
			letter = "space"
		}
		screen.Press(letter)
	}
	screen.Press("enter")
}

// expectMatch waits for the number of the current match, and checks that the
// screen shows its text.
func expectMatch(screen *testkit.Screen, text string, number, total int, row string) {
	screen.ExpectLine(fmt.Sprintf("Matches for '%s' (%d of %d)", text, number, total))
	screen.ExpectLine(row)
}

// The daemon keeps more lines than the UI loads, and all of them count.
func TestSearchInAllThatIsKept(t *testing.T) {
	const last = 30000
	_, screen := newCounter(t, last, 100, 40)
	screen.Press("0")
	search(screen, "777.")
	// Those that end with 777: 777, 1777 and so on. The last one comes first.
	const total = last / 1000
	expectMatch(screen, "777.", total, total, "line 29777.")
	screen.Expect("Paused")
	for number, line := range map[int]int{total - 1: 28777} {
		screen.Press("N")
		expectMatch(screen, "777.", number, total, fmt.Sprintf("line %d.", line))
	}
	for number := total - 2; number >= 1; number-- {
		screen.Press("N")
		expectMatch(screen, "777.", number, total, fmt.Sprintf("line %d.", number*1000-223))
		// There is no hole around it.
		testkit.WaitFor(t, "the lines around", func() bool {
			first, last := visibleLines(t, screen)
			return last-first >= 35
		})
	}
	// Before the first one comes the last one, and the other way round.
	screen.Press("N")
	expectMatch(screen, "777.", total, total, "line 29777.")
	screen.Press("n")
	expectMatch(screen, "777.", 1, total, "line 777.")
	screen.Press("n")
	expectMatch(screen, "777.", 2, total, "line 1777.")
	// Each press counts, also while the lines of the one before are on their way.
	screen.Press("n", "n", "n", "n", "n")
	expectMatch(screen, "777.", 7, total, "line 6777.")
	screen.Press("N", "N", "N", "N", "N")
	expectMatch(screen, "777.", 2, total, "line 1777.")

	// Once the search is over, the text stays there and esc goes back.
	screen.Press("esc")
	screen.ExpectNo("Matches for")
	screen.ExpectLine("line 1777.")
	screen.Press("n")
	screen.ExpectLine("line 1777.")
	screen.ExpectNo("Matches for")
	if got := focused(t, screen.Styled()); got != "[0]" {
		t.Errorf("the focus is on %q", got)
	}
	screen.Press("esc")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Errorf("the focus is on %q", got)
	}
}

// There are far more matches than one answer of the daemon has.
func TestSearchWithManyMatches(t *testing.T) {
	const last = 12000
	_, screen := newCounter(t, last, 100, 12)
	screen.Press("0")
	search(screen, "line")
	expectMatch(screen, "line", last, last, fmt.Sprintf("line %d.", last))
	for number := last - 1; number > last-600; number-- {
		screen.Press("N")
		if number%50 == 0 {
			expectMatch(screen, "line", number, last, fmt.Sprintf("line %d.", number))
		}
	}
	expectMatch(screen, "line", last-599, last, fmt.Sprintf("line %d.", last-599))

	// Once the match is out of sight, the screen says where to go on from.
	screen.Press("<")
	screen.Expect("started,", "line 1.")
	screen.Press("n")
	expectMatch(screen, "line", 1, last, "line 1.")
	screen.Press(">")
	screen.ExpectNo("Paused")
	screen.Press("N")
	expectMatch(screen, "line", last, last, fmt.Sprintf("line %d.", last))
}

// New lines count while the search is open.
func TestSearchWhileLinesCome(t *testing.T) {
	shop, screen := newCounter(t, 100, 100, 20)
	screen.Press("0")
	search(screen, "line 10")
	expectMatch(screen, "line 10", 2, 2, "line 100.")
	shop.printUntil(105)
	expectMatch(screen, "line 10", 2, 7, "line 100.")
	screen.Press("n")
	expectMatch(screen, "line 10", 3, 7, "line 101.")
	// The text follows the service again on request, with the search still open.
	screen.Press(">")
	shop.printUntil(1010)
	screen.ExpectLine("line 1010.")
	screen.ExpectLine("Matches for 'line 10' (3 of 22)")
	// One answer of the daemon does not have all of these.
	search(screen, "line 100")
	expectMatch(screen, "line 100", 11, 11, "line 1009.")
	screen.Press(">")
	screen.ExpectNo("Paused")
	search(screen, "line")
	expectMatch(screen, "line", 1010, 1010, "line 1010.")
	shop.printUntil(3000)
	screen.ExpectLine("Matches for 'line' (1010 of 3000)")
	screen.Press("N")
	expectMatch(screen, "line", 1009, 3000, "line 1009.")
	screen.Press(">")
	screen.ExpectLine("line 3000.")

	search(screen, "nothing like this")
	screen.ExpectLine("No match for 'nothing like this'")
	screen.ExpectNo("Paused")
	screen.Press("n", "N")
	shop.printUntil(3020)
	screen.ExpectLine("line 3020.")
}

func TestSearchPrompt(t *testing.T) {
	_, screen := newCounter(t, 100, 100, 20)
	// From the list, it goes to the logs.
	screen.Press("0", "]", "esc", "/")
	screen.ExpectLine("Search: ", "Confirm: <enter> | Cancel: <esc>")
	screen.Expect("line 100.")
	// The keys are text, also those that do something elsewhere.
	screen.Press("q", "space", "R", "backspace", "backspace", "backspace", "backspace", "l", "i", "n", "e", "space", "9", "x", "backspace", "9")
	screen.ExpectLine("Search: line 99 ")
	screen.Press("enter")
	expectMatch(screen, "line 99", 1, 1, "line 99.")
	screen.ExpectLine("Next match: n | End the search: <esc> | …")
	// A key has one meaning at a time.
	screen.Press("?")
	screen.Expect("<esc> End the search")
	screen.ExpectNo("<esc> Back")
	screen.Press("esc")

	// Esc gives up the new text, and the old search stays.
	screen.Press("/", "x", "esc")
	screen.ExpectNo("Search: x")
	screen.ExpectLine("Matches for 'line 99'")
	// Nothing to look for is the same.
	screen.Press("/", "enter")
	screen.ExpectLine("Matches for 'line 99'")

	// Another service, or a service without logs.
	screen.Press("2", "j")
	screen.Expect("No logs yet")
	screen.Press("/", "a", "enter")
	screen.ExpectLine("No match for 'a'")
	screen.Press("2", "]", "/")
	screen.ExpectLine("Disabled: no service is selected")
}

// painted returns the parts of the screen with this background.
func painted(screen *testkit.Screen, background string) string {
	var parts []string
	inside := false
	for _, match := range regexp.MustCompile(`\x1b\[([0-9;]*)m|[^\x1b]+`).FindAllStringSubmatch(screen.Styled(), -1) {
		if strings.HasPrefix(match[0], "\x1b") {
			codes := ";" + match[1] + ";"
			switch {
			case strings.Contains(codes, ";"+background+";"):
				inside = true
			case match[1] == "", strings.Contains(codes, ";0;"), regexp.MustCompile(`;4[0-9];`).MatchString(codes):
				inside = false
			}
		} else if inside {
			parts = append(parts, match[0])
		}
	}
	return strings.Join(parts, "|")
}

func TestMatchesStandOut(t *testing.T) {
	shop := newShop(t, twoServices)
	testkit.Write(t, filepath.Join(shop.dir, "out.txt"), strings.Join([]string{
		"payment refused, then PAYMENT",
		"pay\x1b[31mment\x1b[0m done",
		strings.Repeat("word ", 11) + "before payment refused and more",
		"pay ment",
	}, "\n")+"\n")
	shop.write("  orders: { command: 'cat out.txt; exit 3' }\n")
	shop.tryUp()
	screen := testkit.NewScreen(t, tui.New(t.Context(), tui.Options{Home: shop.home, Workspace: api.OpenRequest{Dir: shop.dir}}),
		100, 20, tea.WithColorProfile(colorprofile.TrueColor))
	screen.Expect("pay ment", "ended with exit code 3")
	screen.Press("j", "0")
	check := func(text, current, others string, number, total int) {
		t.Helper()
		screen.ExpectLine(fmt.Sprintf("Matches for '%s' (%d of %d)", text, number, total))
		if got := painted(screen, "48;5;45"); got != current {
			t.Errorf("%s: the current match is %q, want %q", text, got, current)
		}
		if got := painted(screen, "48;5;220"); got != others {
			t.Errorf("%s: the other matches are %q, want %q", text, got, others)
		}
	}
	search(screen, "payment")
	check("payment", "payment", "payment|PAYMENT|payment", 4, 4)
	screen.Press("N")
	// The colour of the text comes back after a match, and not inside.
	check("payment", "payment", "payment|PAYMENT|payment", 3, 4)
	screen.Press("N")
	check("payment", "PAYMENT", "payment|payment|payment", 2, 4)
	// A capital letter asks for the exact case.
	search(screen, "PAY")
	check("PAY", "PAY", "", 1, 1)
	// A match may go on in the next row. The space of the cut is not shown.
	search(screen, "before payment refused")
	check("before payment refused", "before|payment refused", "", 1, 1)
	// The marks are found too, and keep their style around.
	search(screen, "exit code")
	check("exit code", "exit code", "", 1, 1)
	if styled := screen.Styled(); !regexp.MustCompile(`\x1b\[31(;22)?m── ended with \x1b\[38;5;16;48;5;45mexit code\x1b\[31;49m 3, `).MatchString(styled) {
		t.Errorf("the mark lost its colour: %q", styled)
	}
	search(screen, "started")
	check("started", "started", "", 1, 1)
}

// Without colours, the matches and the current one still differ.
func TestMatchesWithoutColours(t *testing.T) {
	_, screen := newCounter(t, 5, 100, 20)
	search(screen, "line")
	expectMatch(screen, "line", 5, 5, "line 5.")
	styled := screen.Styled()
	if len(regexp.MustCompile(`\x1b\[[0-9;]*4mline`).FindAllString(styled, -1)) != 4 ||
		len(regexp.MustCompile(`\x1b\[[0-9;]*7mline`).FindAllString(styled, -1)) != 1 {
		t.Errorf("the matches look like the rest: %q", styled)
	}
}

// The names in front of the lines are not part of them.
func TestSearchInAllLogs(t *testing.T) {
	shop := newSpeakers(t, "orders", "web")
	screen := shop.openOnAll(120, 35)
	shop.say("web", 0, "calls orders")
	shop.say("orders", 0, "answers")
	shop.say("orders", 1, "asks orders again")
	screen.Expect("again")
	search(screen, "orders")
	expectMatch(screen, "orders", 2, 2, "orders │ asks orders again")
	screen.Press("N")
	expectMatch(screen, "orders", 1, 2, "web    │ calls orders")
	// Another row is another search.
	screen.Press("esc", "esc", "j")
	screen.ExpectNo("Matches for")
}

// A very long line has more rows than the screen.
func TestSearchInsideALongLine(t *testing.T) {
	shop := newShop(t, fmt.Sprintf("  orders: { command: \"awk 'BEGIN { for (i = 1; i <= 4000; i++) printf \\\"number%%d%s \\\", i; print \\\"\\\" }'; echo after; sleep 1000\" }\n", strings.Repeat("-", 5)))
	shop.up()
	screen := shop.open(100, 30)
	screen.Expect("after")
	screen.Press("0")
	search(screen, "00-----")
	const total = 40
	for _, number := range []int{40, 39, 38} {
		expectMatch(screen, "00-----", number, total, fmt.Sprintf("number%d00-----", number))
		screen.Press("N")
	}
	screen.Press("n", "n", "n")
	expectMatch(screen, "00-----", 40, total, "number4000-----")
	screen.Press("n")
	expectMatch(screen, "00-----", 1, total, "number100-----")
}
