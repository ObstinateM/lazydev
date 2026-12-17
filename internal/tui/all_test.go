package tui_test

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// speakers is a workspace whose services print a line each time that a file
// with its text appears.
type speakers struct {
	*shop
	said int
}

func newSpeakers(t *testing.T, names ...string) *speakers {
	t.Helper()
	shop := newShop(t, twoServices)
	var services strings.Builder
	for _, name := range names {
		fmt.Fprintf(&services, "  %s: { command: 'i=1; while true; do until [ -e %s/%s-$i ]; do sleep 0.01; done; cat %[2]s/%[1]s-$i; i=$((i+1)); done' }\n",
			name, shop.dir, name)
	}
	shop.write(services.String())
	shop.up()
	return &speakers{shop: shop}
}

// say makes a service print some lines, and waits until the daemon has them.
// count is how many times it spoke before.
func (s *speakers) say(service string, count int, text string) {
	s.t.Helper()
	s.said++
	end := fmt.Sprintf("(%d)", s.said)
	written := testkit.Write(s.t, filepath.Join(s.dir, "new"), text+" "+end+"\n")
	rename(s.t, written, filepath.Join(s.dir, fmt.Sprintf("%s-%d", service, count+1)))
	testkit.WaitFor(s.t, service+" to say "+text, func() bool {
		page, err := s.client.Logs(s.t.Context(), s.workspace().ID, api.LogQuery{Limit: 1})
		return err == nil && len(page.Lines) == 1 && strings.HasSuffix(page.Lines[0].Text, end)
	})
}

// shown returns the rows of the main panel, without the borders and the spaces
// around.
func shown(screen *testkit.Screen) []string {
	var rows []string
	for _, line := range screen.Lines() {
		columns := strings.Split(line, "│")
		if strings.HasSuffix(line, "▐") {
			columns = append(strings.Split(strings.TrimSuffix(line, "▐"), "│"), "")
		}
		// Those of a name have one more border.
		if len(columns) >= 3 {
			rows = append(rows, strings.TrimRight(strings.Join(columns[len(columns)-3:len(columns)-1], "|"), " "))
		}
	}
	return rows
}

// The first row has the lines of everything, as they come.
func TestAllLogs(t *testing.T) {
	shop := newSpeakers(t, "orders", "web", "mailer")
	screen := shop.openOnAll(120, 35)
	screen.ExpectLine("≡ All")
	screen.Expect("1 of 4")
	shop.say("web", 0, "first")
	shop.say("orders", 0, "second")
	shop.say("web", 1, "third")
	shop.say("mailer", 0, "fourth")
	screen.Expect("fourth")
	var said []string
	for _, row := range shown(screen) {
		if strings.Contains(row, "(") {
			said = append(said, row)
		}
	}
	want := []string{"web    | first (1)", "orders | second (2)", "web    | third (3)", "mailer | fourth (4)"}
	if !slices.Equal(said, want) {
		t.Errorf("the lines are %q, want %q\n%s", said, want, screen.Text())
	}
	// The marks of the runs say whose they are too.
	screen.ExpectLine("orders │ ── started, 20")

	// One service has no name in front.
	screen.Press("j")
	screen.ExpectNo("third")
	screen.ExpectLine("│second (2)")
}

// The databases are in another tab, and their lines are here all the same.
func TestAllLogsHaveTheDatabases(t *testing.T) {
	shop := newShopIn(t, testkit.Docker(t), fmt.Sprintf(`  orders: { command: "echo from orders; sleep 1000" }
  orders-db: { image: %s, command: "sh -c 'echo from the database; sleep 1000'" }
`, testkit.SmallImage))
	screen := shop.openOnAll(120, 35)
	screen.ExpectLine("Start all: <space>")
	screen.Press("space")
	screen.ExpectLine("orders    │ from orders")
	screen.ExpectLine("orders-db │ from the database")
	screen.ExpectLine("Stop all: <space>")
}

// A workspace may have nothing but databases, or nothing at all.
func TestAllRowWithoutServices(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	shop := newShop(t, "  db: { image: postgres:18 }\n")
	screen := shop.openOnAll(120, 35)
	screen.ExpectLine("○ db")
	screen.Press("[")
	screen.ExpectLine("≡ All")
	screen.Press("space", "]")
	screen.ExpectLine("◔ db")

	empty := newShop(t, "  orders: { comand: run }\n").start(120, 35)
	empty.Expect("Invalid file", "Services that run a command go here")
	empty.ExpectNo("≡ All")
}

// On this row, the keys of a service act on the whole workspace.
func TestKeysOnTheAllRow(t *testing.T) {
	shop := newShop(t, twoServices+"  late: { command: sleep 1000 }\n  elsewhere: { command: sleep 1000, remotes: { int: 'http://localhost:1' }, mode: int }\n")
	screen := shop.openOnAll(120, 35)
	running := func() (names []string) {
		for _, service := range shop.workspace().Services {
			if service.State == api.StateRunning {
				names = append(names, service.Name)
			}
		}
		return names
	}
	screen.ExpectLine("Start all: <space>")
	screen.Press("space")
	screen.ExpectLine("● shop", "3/3")
	screen.ExpectLine("Stop all: <space>")

	before := *shop.service("orders").PID
	screen.Press("r")
	testkit.WaitFor(t, "a restart of all", func() bool {
		pid := shop.service("orders").PID
		return pid != nil && *pid != before && len(running()) == 3
	})

	// The label says what a press would do to a workspace that runs in part.
	if _, err := shop.client.Down(t.Context(), shop.workspace().ID, "web"); err != nil {
		t.Fatal(err)
	}
	screen.ExpectNo("Restarting shop...")
	screen.ExpectLine("Stop the 2 that run: <space>")
	screen.Press("space")
	screen.ExpectLine("○ shop", "0/3")
	if names := running(); len(names) > 0 {
		t.Errorf("still running: %v", names)
	}

	// What makes no sense for all of them says so.
	screen.ExpectLine("Start all: <space>")
	screen.Press("m")
	screen.ExpectLine("Disabled: each service has its own mode, select one")
	screen.Press("c")
	screen.ExpectLine("Disabled: each service has its own config, select one")
	screen.Press("?")
	screen.ExpectLine("<space>", "Start all")
	screen.Press("esc")

	content := testkit.Write(t, filepath.Join(testkit.Dir(t), "new.yaml"), "name: shop\nservices:\n  added: { command: sleep 1000 }\n"+twoServices)
	t.Setenv("EDITOR", "cp '"+content+"'")
	screen.Press("e")
	screen.ExpectLine("○ added")
	screen.ExpectLine("≡ All")
}

func TestTabsOnTheAllRow(t *testing.T) {
	shop := newShop(t, twoServices+"  mailer: { command: exit 3 }\n")
	shop.up("web")
	shop.tryUp("mailer")
	screen := shop.openOnAll(120, 35)
	screen.Press("0", "]")
	screen.Expect("Each service has its own configuration")
	screen.Press("]")
	screen.ExpectLine("Name", "shop")
	screen.ExpectLine("Services", "1 stopped, 1 running, 1 failed")
	for _, row := range [][]string{{"│○ orders", "local"}, {"│● web", "local"}, {"│✗ mailer", "local", "exit 3"}} {
		screen.ExpectLine(row...)
	}
	screen.Press("esc", "j")
	screen.ExpectLine("Name", "orders")
}

// A new service may have lines between those that are on the screen.
func TestAllLogsAfterANewService(t *testing.T) {
	shop := newShop(t, "  a: { command: 'echo from a; sleep 1000' }\n  b: { command: 'echo from b; sleep 1000' }\n")
	shop.up("b")
	shop.up("a")
	shop.write("  a: { command: 'echo from a; sleep 1000' }\n")
	screen := shop.openOnAll(120, 35)
	screen.Expect("from a")
	shop.write("  a: { command: 'echo from a; sleep 1000' }\n  b: { command: 'echo from b; sleep 1000' }\n  new: { command: 'echo from new; sleep 1000' }\n")
	shop.up("new")
	screen.ExpectLine("new │ from new")
	screen.ExpectLine("b   │ from b")
}

// nameColours returns the colour sequence of each name before its lines.
func nameColours(t *testing.T, styled string) map[string]string {
	t.Helper()
	found := map[string]string{}
	for _, match := range regexp.MustCompile(`\x1b\[([0-9;]+)m([\w-]+) *│`).FindAllStringSubmatch(styled, -1) {
		if before, seen := found[match[2]]; seen && before != match[1] {
			t.Errorf("%s changes from %s to %s", match[2], before, match[1])
		}
		found[match[2]] = match[1]
	}
	return found
}

func TestColourOfEachService(t *testing.T) {
	names := []string{"orders", "billing", "web", "mailer", "search", "stock", "users", "front"}
	yaml := func(names []string) string {
		var services strings.Builder
		for _, name := range names {
			fmt.Fprintf(&services, "  %s: { command: 'echo one; sleep 1000' }\n", name)
		}
		return services.String()
	}
	look := func(names []string) map[string]string {
		shop := newShop(t, yaml(names))
		shop.up()
		screen := testkit.NewScreen(t, tui.New(t.Context(), tui.Options{Home: shop.home, Workspace: api.OpenRequest{Dir: shop.dir}}),
			120, 45, tea.WithColorProfile(colorprofile.TrueColor))
		for _, name := range names {
			screen.ExpectLine(name+" ", "│ one")
		}
		return nameColours(t, screen.Styled())
	}
	first := look(names)
	different := map[string]bool{}
	for _, colour := range first {
		different[colour] = true
		if slices.Contains([]string{"31", "32", "33", "91", "92", "93"}, colour) {
			t.Errorf("%s is the colour of a state", colour)
		}
	}
	if len(different) != len(names) {
		t.Errorf("%d colours for %d services: %v", len(different), len(names), first)
	}
	// Another daemon, another folder and a new service at the end.
	for name, colour := range look(append(names, "added")) {
		if before, seen := first[name]; seen && before != colour {
			t.Errorf("%s had the colour %s and has %s now", name, before, colour)
		}
	}
}

// A long name does not take the place of the text, and does not look like
// another one.
func TestLongNames(t *testing.T) {
	names := []string{
		"a", "checkout-payment-worker", "checkout-payment-server", "checkout-invoice-worker",
		"one-very-long-name-that-differs-HERE-from-the-next-one-of-them", "one-very-long-name-that-differs-THEN-from-the-next-one-of-them",
	}
	var services strings.Builder
	for i, name := range names {
		fmt.Fprintf(&services, "  %s: { command: \"echo line %d of $(printf '%%0100d' 0); sleep 1000\" }\n", name, i)
	}
	shop := newShop(t, services.String())
	shop.up()
	for _, width := range []int{80, 120, 200} {
		screen := shop.openOnAll(width, 45)
		labels := map[string]bool{}
		for i := range names {
			text := fmt.Sprintf("│ line %d of", i)
			screen.Expect(text)
			columns := strings.Split(screen.Line(text), "│")
			label := columns[len(columns)-3]
			if size := len([]rune(label)); size > (width-width/3)/4+1 {
				t.Errorf("at %d columns, %q takes %d", width, label, size)
			}
			labels[label] = true
		}
		if len(labels) != len(names) {
			t.Errorf("at %d columns, two names look the same: %v", width, labels)
		}
		// The other rows of a long line stay under its text.
		if row := regexp.MustCompile(`│ +│ 0{20,}`); width < 200 && !row.MatchString(screen.Text()) {
			t.Errorf("at %d columns:\n%s", width, screen.Text())
		}
		checkFrames(t, screen)
	}
}
