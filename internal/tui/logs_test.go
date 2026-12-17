package tui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// counter is a service that prints numbered lines: the first ones at once, then
// as many as the file "more" says.
func counter(dir string, first int) string {
	return fmt.Sprintf(`  orders: { command: "i=0; last=%d; while true; do while [ $i -lt $last ]; do i=$((i+1)); echo line $i.; done; `+
		`sleep 0.01; last=$(cat %s/more 2>/dev/null || echo %d); done" }`+"\n", first, dir, first)
}

func (s *shop) printUntil(line int) {
	s.t.Helper()
	// A rename, so that the service never reads half of it.
	rename(s.t, testkit.Write(s.t, filepath.Join(s.dir, "more.new"), fmt.Sprint(line)), filepath.Join(s.dir, "more"))
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// newCounter opens the UI on a counter that printed its first lines.
func newCounter(t *testing.T, first, width, height int) (*shop, *testkit.Screen) {
	t.Helper()
	shop := newShop(t, twoServices)
	shop.write(counter(shop.dir, first) + "  web: { command: 'echo from web; sleep 1000' }\n")
	shop.up("orders")
	testkit.WaitFor(t, "the first lines", func() bool {
		page, err := shop.client.Logs(t.Context(), shop.workspace().ID, api.LogQuery{Services: []string{"orders"}, Limit: 1})
		return err == nil && len(page.Lines) == 1 && page.Lines[0].Text == fmt.Sprintf("line %d.", first)
	})
	screen := shop.open(width, height)
	screen.Expect(fmt.Sprintf("line %d.", first))
	return shop, screen
}

func TestLogsFollow(t *testing.T) {
	shop, screen := newCounter(t, 100, 100, 20)
	screen.ExpectNo("Paused", "line 80.")
	shop.printUntil(110)
	screen.Expect("line 110.")

	// Scrolling up stops it, and the text stays still.
	screen.Press("0", "k")
	screen.Expect("Paused", "line 93.", "line 109.")
	shop.printUntil(150)
	testkit.WaitFor(t, "more lines in the logs", func() bool {
		page, _ := shop.client.Logs(t.Context(), shop.workspace().ID, api.LogQuery{Limit: 1})
		return len(page.Lines) == 1 && page.Lines[0].Text == "line 150."
	})
	screen.Press("k", "j")
	screen.Expect("Paused", "line 93.")
	screen.ExpectNo("line 150.")

	// At the end, it follows again.
	for range 8 {
		screen.Press("pgdown")
	}
	screen.Expect("line 150.")
	screen.ExpectNo("Paused")
	shop.printUntil(160)
	screen.Expect("line 160.")
	screen.Press("<")
	screen.Expect("Paused", "started,", "line 1.")
	screen.Press(">")
	screen.Expect("line 160.")
	screen.ExpectNo("Paused")
	shop.printUntil(170)
	screen.Expect("line 170.")

	// The same from the list of services, and with the wheel.
	screen.Press("2", "pgup")
	screen.Expect("Paused, scroll to the end")
	screen.Press("pgdown")
	screen.ExpectNo("Paused")
	screen.Wheel("line 165.", -2)
	screen.Expect("Paused", "line 166.")
	screen.ExpectNo("line 167.")
	screen.Wheel("line 165.", 2)
	screen.ExpectNo("Paused")
}

// The logs are longer than what the UI keeps: it loads them on the way.
func TestScrollThroughLongLogs(t *testing.T) {
	const last, height = 12000, 150
	_, screen := newCounter(t, last, 100, height)
	screen.Press("0")
	visible := func() (first, last int) { return visibleLines(t, screen) }
	travel := func(key string, arrived func() bool) {
		t.Helper()
		// When the lines of a page are on their way, the text goes as far as it can.
		// The rest of that page then comes with the next one.
		owed := 0
		for step := 0; !arrived(); step++ {
			if step > 2*last/height {
				t.Fatalf("%s does not reach the end:\n%s", key, screen.Text())
			}
			first, last := visible()
			screen.Press(key)
			var top, bottom int
			testkit.WaitFor(t, "the text to move after "+key, func() bool {
				top, bottom = visible()
				return top != first || arrived()
			})
			page, moved := last-first+1, max(top-first, first-top)
			if moved > page+owed {
				t.Fatalf("%s jumps from lines %d to %d to lines %d to %d", key, first, last, top, bottom)
			}
			owed = min(page, page+owed-moved)
		}
	}
	travel("pgup", func() bool { return strings.Contains(screen.Text(), "started,") })
	travel("pgdown", func() bool { _, bottom := visible(); return bottom == last })
	screen.ExpectNo("Paused")

	screen.Press("<")
	screen.Expect("started,", "line 1.", "Paused")
	travel("pgdown", func() bool { first, _ := visible(); return first > 1500 })
	screen.Press(">")
	screen.Expect(fmt.Sprintf("line %d.", last))
	screen.ExpectNo("Paused")
}

// visibleLines returns the numbers of the first and the last line of a counter
// on the screen. None may be missing in between.
func visibleLines(t *testing.T, screen *testkit.Screen) (first, last int) {
	t.Helper()
	for _, line := range screen.Lines() {
		if _, text, found := strings.Cut(line, "line "); found {
			var number int
			fmt.Sscanf(text, "%d.", &number)
			if first == 0 {
				first = number
			} else if number != last+1 {
				t.Fatalf("line %d follows line %d:\n%s", number, last, screen.Text())
			}
			last = number
		}
	}
	return first, last
}

// The stream skips lines when a service prints too fast. The tab must not show
// the two sides of such a hole as if nothing was missing.
func TestNoHoleAfterABurst(t *testing.T) {
	const last = 60000
	shop, screen := newCounter(t, 10, 100, 60)
	shop.printUntil(last)
	screen.Expect(fmt.Sprintf("line %d.", last))
	screen.Press("0")
	for range 60 {
		first, _ := visibleLines(t, screen)
		screen.Press("pgup")
		testkit.WaitFor(t, "the text to move", func() bool { top, _ := visibleLines(t, screen); return top < first })
	}
}

func TestLogsOfTheSelectedService(t *testing.T) {
	shop, screen := newCounter(t, 50, 100, 20)
	screen.Press("0", "k", "2", "j")
	screen.Expect("No logs yet")
	screen.ExpectNo("line 50.", "Paused")
	shop.up("web")
	screen.Expect("started,", "from web")
	screen.Press("k")
	screen.Expect("line 50.")
	// Another tab, then back.
	screen.Press("0", "]")
	screen.ExpectNo("line 50.")
	shop.printUntil(60)
	screen.Press("[")
	screen.Expect("line 60.")
}

// The runs of a service are apart, and a crash can be read afterwards.
func TestLogsOfSeveralRuns(t *testing.T) {
	shop := newShop(t, "  mailer: { command: 'echo no SMTP server; exit 3' }\n")
	screen := shop.open(100, 20)
	for run := 1; run <= 2; run++ {
		shop.tryUp()
		testkit.WaitFor(t, fmt.Sprint("run ", run), func() bool {
			return strings.Count(screen.Text(), "── started, 20") == run && strings.Count(screen.Text(), "no SMTP server") == run &&
				strings.Count(screen.Text(), "── ended with exit code 3, 20") == run
		})
	}
}

func TestLongAndColouredLines(t *testing.T) {
	shop := newShop(t, `  orders: { command: "printf '\\033[31m%0150d\\033[0m end\\n\\tat tab\\n\\033[2J\\033[H\\033]0;title\\007safe\\n'; printf 'go on? '; sleep 1000" }`+"\n")
	shop.up()
	screen := shop.open(100, 20)
	screen.Expect("end", "        at tab", "safe", "go on? ")
	rows := 0
	for _, line := range strings.Split(screen.Styled(), "\n") {
		if strings.Contains(line, "00000000") {
			rows++
			if !strings.Contains(line, "31m0000") {
				t.Errorf("row %d lost its colour: %q", rows, line)
			}
		}
	}
	// 65 columns are free.
	if rows != 3 {
		t.Errorf("the long line takes %d rows, want 3:\n%s", rows, screen.Text())
	}
	for _, line := range screen.Lines() {
		if len([]rune(line)) != 100 {
			t.Errorf("a row of %d columns: %q", len([]rune(line)), line)
		}
	}
	// Another width.
	screen.Press("0", "+")
	testkit.WaitFor(t, "the line to take two rows", func() bool {
		return strings.Count(screen.Text(), "00000000000000000000000000000000000000000000000000\x20") <= 1 && strings.Count(screen.Text(), "│000") == 2
	})
	screen.Expect("go on? ")
}

// Long lines are cut between words when that is possible, with or without
// colours.
func TestLongLinesKeepTheirWords(t *testing.T) {
	words := strings.TrimSpace(strings.Repeat("word ", 20)) // 99 columns
	shop := newShop(t, fmt.Sprintf(`  orders: { command: "echo '%[1]s'; printf '\\033[31m%[1]s\\033[0m\\n'; echo 'url %[2]s'; echo 'déjà %[2]s'; sleep 1000" }`+"\n",
		words, strings.Repeat("/path", 20)))
	shop.up()
	screen := shop.open(100, 20) // 65 columns are free
	screen.Expect("déjà")
	var rows []string
	for _, line := range screen.Lines()[2:10] {
		columns := strings.Split(line, "│")
		rows = append(rows, strings.TrimRight(columns[len(columns)-2], " "))
	}
	full, rest := strings.TrimSpace(strings.Repeat("word ", 13)), strings.TrimSpace(strings.Repeat("word ", 7))
	long := strings.Repeat("/path", 20)
	want := []string{full, rest, full, rest, "url " + long[:61], long[61:], "déjà " + long[:60], long[60:]}
	if !slices.Equal(rows, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
}

// A word that moves to the next row keeps its colours, also when they change
// in the middle of it.
func TestColoursAfterACut(t *testing.T) {
	shop := newShop(t, fmt.Sprintf(`  orders: { command: "printf '%splain\\033[31mred and more\\033[0m\\n'; sleep 1000" }`+"\n", strings.Repeat("word ", 11)+"abc "))
	shop.up()
	screen := shop.open(100, 20) // 65 columns are free, the cut is in "red"
	screen.Expect("plainred and")
	if styled := screen.Styled(); !strings.Contains(styled, "plain\x1b[31mred and") || strings.Contains(styled, "31mplain") {
		t.Errorf("the colours changed: %q", styled)
	}
}

// A service that prints as fast as it can leaves the UI responsive.
func TestLogsOfAVeryFastService(t *testing.T) {
	shop := newShop(t, twoServices)
	shop.write("  orders: { command: \"yes 'a line that comes again and again'\" }\n  web: { command: echo one }\n")
	shop.up("orders")
	screen := shop.open(100, 20)
	for range 5 {
		screen.Expect("a line that comes again")
		screen.Press("0", "k")
		screen.Expect("Paused")
		screen.Press(">")
		screen.ExpectNo("Paused")
		screen.Press("2", "j")
		screen.ExpectNo("a line that comes again")
		screen.Press("k")
	}
	if _, err := shop.client.Down(t.Context(), shop.workspace().ID); err != nil {
		t.Fatal(err)
	}
	screen.Expect("── stopped, ")
}
