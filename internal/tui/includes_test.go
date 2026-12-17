package tui_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// team is a street whose workspaces shop and blog include the same file.
func newTeam(t *testing.T, databases string) (s *street, shop, blog string) {
	t.Helper()
	s = newStreet(t)
	testkit.Write(t, filepath.Join(s.dir, "databases.yaml"), "services:\n"+databases)
	write := func(name, service string) string {
		return testkit.Write(t, filepath.Join(s.dir, name, "lazydev.yaml"), fmt.Sprintf(
			"name: %s\ninclude: [../databases.yaml]\nservices: { %s: { command: sleep 1000, depends_on: [db] } }\n", name, service))
	}
	return s, write("shop", "web"), write("blog", "site")
}

func (s *street) down(file string, services ...string) {
	s.t.Helper()
	if result, err := s.client.Down(s.t.Context(), s.open(file).ID, services...); err != nil || len(result.Failures) > 0 {
		s.t.Fatal(err, result.Failures)
	}
}

const plainDatabase = "  db: { command: sleep 1000 }\n"

func TestAnIncludedServiceShowsWhereItComesFrom(t *testing.T) {
	s, shop, _ := newTeam(t, plainDatabase+"  cache: { command: sleep 1000 }\n")
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("○ db")
	screen.ExpectLine("─── databases")
	// The headline is no service, and the selection goes over it.
	screen.Expect("1 of 4")
	screen.Press("0", "]", "]", "esc", "j")
	screen.ExpectLine("Name", "web")
	screen.ExpectNo("From")
	screen.Press("j")
	screen.ExpectLine("Name", "db")
	screen.ExpectLine("From", "databases")
	screen.Expect(filepath.Join(s.dir, "databases.yaml"))
	screen.Expect("3 of 4")
	if lines := strings.Count(screen.Text(), "─── "); lines != 1 {
		t.Errorf("the origin is shown %d times:\n%s", lines, screen.Text())
	}

	screen.Press("1")
	screen.ExpectLine("Includes", "databases")
	screen.Expect(filepath.Join(s.dir, "databases.yaml"))

	// A narrow terminal shows the same rows.
	screen.Press("2")
	screen.Resize(80, 24)
	s.up(shop)
	screen.ExpectLine("─── databases")
	screen.ExpectLine("● cache")
	checkFrames(t, screen)
}

// The tab of all the services groups them too. A database of the workspace itself
// is not under the name of another file.
func TestAllRowWithIncludedServices(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	s, shop, _ := newTeam(t, plainDatabase+"  orders-db: { image: postgres:18 }\n")
	testkit.Write(t, shop, "name: shop\ninclude: [../databases.yaml]\nservices: { web: { command: run }, web-db: { image: postgres:18 } }\n")
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("≡ All")
	screen.Press("0", "]", "]")
	screen.ExpectLine("Includes", "databases")
	screen.ExpectLine("│○ orders-db")
	var got []string
	for _, row := range shown(screen) {
		_, row, _ = strings.Cut(row, "|")
		if words := strings.Fields(row); len(words) > 1 && slices.Contains([]string{"○", "───"}, words[0]) {
			got = append(got, words[1])
		}
	}
	if want := []string{"web", "web-db", "databases", "db", "orders-db"}; !slices.Equal(got, want) {
		t.Errorf("the rows are %q, want %q\n%s", got, want, screen.Text())
	}
}

// In full screen, the next service is never the name of a file.
func TestIncludedServicesInFullScreen(t *testing.T) {
	s, _, _ := newTeam(t, plainDatabase+"  cache: { command: sleep 1000 }\n")
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("─── databases")
	screen.Press("enter", "enter")
	screen.ExpectLine("≡ All  1 of 4")
	for _, step := range [][2]string{
		{"right", "○ web  2 of 4"}, {"right", "○ db  3 of 4"}, {"right", "○ cache  4 of 4"}, {"right", "≡ All  1 of 4"},
		{"left", "○ cache  4 of 4"}, {"left", "○ db  3 of 4"}, {"left", "○ web  2 of 4"},
	} {
		screen.Press(step[0])
		screen.ExpectLine(step[1])
	}
}

// The colour of a service comes from its own file. So it is the same in every
// workspace, whatever else they include.
func TestColoursOfIncludedServices(t *testing.T) {
	const speaks = ": { command: 'echo one; sleep 1000' }\n"
	s, shop, blog := newTeam(t, "  db"+speaks+"  cache"+speaks+"  queue"+speaks)
	others := "services:\n"
	for i := range 8 {
		others += fmt.Sprintf("  other-%d%s", i, speaks)
	}
	testkit.Write(t, filepath.Join(s.dir, "others.yaml"), others)
	look := func(file, folder, include string, names ...string) map[string]string {
		t.Helper()
		testkit.Write(t, file, "name: "+folder+"\ninclude: ["+include+"]\nservices:\n  web-"+folder+speaks+"  api-"+folder+speaks)
		s.up(file)
		screen := testkit.NewScreen(t, tui.New(t.Context(), tui.Options{
			Home: s.home, Workspace: api.OpenRequest{Dir: filepath.Join(s.dir, folder)},
		}), 120, 45, tea.WithColorProfile(colorprofile.TrueColor))
		for _, name := range names {
			screen.ExpectLine(name+" ", "│ one")
		}
		return nameColours(t, screen.Styled())
	}
	databases := []string{"db", "cache", "queue"}
	first := look(shop, "shop", "../databases.yaml", append(databases, "web-shop", "api-shop")...)
	for _, again := range []map[string]string{
		look(shop, "shop", "../others.yaml, ../databases.yaml", append(databases, "web-shop", "api-shop", "other-7")...),
		look(blog, "blog", "../others.yaml, ../databases.yaml", databases...),
	} {
		for name, colour := range first {
			if now, seen := again[name]; seen && now != colour {
				t.Errorf("%s had the colour %s and has %s now", name, colour, now)
			}
		}
	}
	if first["db"] == first["cache"] || first["cache"] == first["queue"] || first["db"] == first["queue"] {
		t.Errorf("two services of one file have the same colour: %v", first)
	}
}

// A service that moves to another file is another one, with its own logs. The
// restart stops the one before.
func TestLogsOfAServiceThatMovesToAnotherFile(t *testing.T) {
	s, shop, _ := newTeam(t, "  db: { command: 'echo from the included file; sleep 1000' }\n")
	s.up(shop)
	all, one := s.start("shop", 120, 35), s.start("shop", 120, 35)
	all.ExpectLine("db  │ from the included file")
	one.Press("j", "j")
	one.ExpectLine("│from the included file")
	testkit.Write(t, shop, "name: shop\nservices: { web: { command: sleep 1000 }, db: { command: 'echo from shop itself; sleep 1000' } }\n")
	one.ExpectLine("○ db")
	if result, err := s.client.Restart(t.Context(), s.open(shop).ID, "db"); err != nil || len(result.Failures) > 0 {
		t.Fatal(err, result.Failures)
	}
	for _, screen := range []*testkit.Screen{all, one} {
		screen.ExpectLine("│", "from shop itself")
		screen.ExpectNo("from the included file", "─── databases")
	}
}

func TestTwoIncludedFilesWithTheSameName(t *testing.T) {
	s := newStreet(t)
	testkit.Write(t, filepath.Join(s.dir, "east/data.yaml"), "name: data\nservices: { a: { command: run } }\n")
	testkit.Write(t, filepath.Join(s.dir, "west/data.yaml"), "name: data\nservices: { b: { command: run } }\n")
	testkit.Write(t, filepath.Join(s.dir, "shop/lazydev.yaml"), "name: shop\ninclude: [../east/data.yaml, ../west/data.yaml]\n")
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("─── data east/data.yaml")
	screen.ExpectLine("─── data west/data.yaml")
}

func TestAServiceThatRunsForAnotherWorkspace(t *testing.T) {
	s, shop, blog := newTeam(t, plainDatabase)
	s.open(blog)
	s.up(shop)
	screen := s.start("blog", 120, 35)
	screen.ExpectLine("○ blog", "0/2")
	screen.ExpectLine("● db", "for shop")
	screen.Press("1")
	screen.ExpectLine("Start all: <space>")
	screen.ExpectLine("Services", "1 stopped, 1 running for others")

	// It is up, and space makes it one of this workspace too.
	screen.Press("2", "j", "j", "0", "]", "]", "esc")
	screen.ExpectLine("State", "● running for shop")
	screen.ExpectNo("Also in")
	screen.Press("space")
	screen.ExpectLine("blog", "1/2")
	screen.ExpectLine("State", "● running")
	screen.ExpectLine("Runs for", "blog, shop")
	screen.ExpectNo("for shop")

	// Now space leaves it, and says why it still runs.
	screen.Press("space")
	screen.Expect("Stopping db", "db still runs, because the workspace shop uses it.", "last workspace that uses it.")
	screen.ExpectNo("failed")
	screen.Press("esc")
	screen.ExpectLine("● db", "for shop")
	if state := s.state(shop, "db"); state != api.StateRunning {
		t.Errorf("db is %s", state)
	}
	s.down(shop)
	screen.ExpectLine("Also in", "shop")
}

func TestStopAWorkspaceWhoseServiceRunsForAnother(t *testing.T) {
	s, shop, blog := newTeam(t, plainDatabase)
	s.up(shop)
	s.up(blog)
	screen := s.start("blog", 120, 35)
	screen.ExpectLine("● blog", "2/2")
	screen.Press("R")
	screen.ExpectLine("db is left to shop")
	screen.Press("1")
	screen.ExpectLine("Stop all: <space>")
	screen.Press("space")
	screen.ExpectLine("○ blog", "0/2")
	screen.ExpectLine("● db", "for shop")
	screen.ExpectLine("db is left to shop")
	// Nothing is left to stop here, and the rest can be removed from the list.
	screen.ExpectLine("Start all: <space>")
	s.down(shop)
	screen.ExpectLine("○ db")
	screen.ExpectNo("for shop")
}

func TestModeOfAServiceThatAnotherWorkspaceUses(t *testing.T) {
	port := testkit.FreePort(t)
	s, shop, blog := newTeam(t, fmt.Sprintf("  db: { command: %q, port: %d, remotes: { int: https://db.example.com } }\n",
		testkit.Helper(t, "listen", port), port))
	s.up(shop)
	s.up(blog)
	screen := s.start("blog", 120, 35)
	screen.ExpectLine("● db")
	screen.Press("j", "j", "m", "j", "enter")
	screen.Expect("Switching db to int", "db stays local, because the workspace shop uses it. The mode int")
	screen.ExpectNo("failed")
	screen.Press("esc", "0", "]", "]", "esc")
	screen.ExpectLine("blog", "1 warning")
	screen.ExpectLine("Mode", "local, and int once it has stopped")
	screen.Press("m")
	screen.ExpectLine("* local")
	screen.ExpectLine("int", "once it has stopped")
	screen.Press("esc")
	s.down(shop)
	s.down(blog)
	screen.ExpectLine("◇ db", "int")
}

// Nobody can destroy the data of a workspace that runs from another one.
func TestEmptyADatabaseThatAnotherWorkspaceUses(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	s, shop, blog := newTeam(t, "  db: { image: postgres:18, data: /a }\n")
	s.open(shop)
	s.open(blog)
	screen := s.start("blog", 120, 35)
	screen.Press("]")
	screen.ExpectLine("○ db")
	screen.Press("D")
	screen.Expect("for good. It is the same", "data in shop.")
	screen.Press("esc")
	s.up(shop, "db")
	screen.ExpectLine("◔ db", "for shop")
	screen.Press("D")
	screen.ExpectLine("Disabled: db also runs for shop, stop it there first")
}

func TestEditTheFileOfAnIncludedService(t *testing.T) {
	s, shop, _ := newTeam(t, plainDatabase)
	databases := filepath.Join(s.dir, "databases.yaml")
	write := func(content string) {
		fixed := testkit.Write(t, filepath.Join(testkit.Dir(t), "new.yaml"), content)
		t.Setenv("EDITOR", "cp '"+fixed+"'")
	}
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("○ db")
	write("services:\n" + plainDatabase + "  cache: { comand: sleep 1000 }\n")
	screen.Press("j", "j", "e")
	screen.Expect("Invalid file", "databases.yaml:3:12: unknown key", "included by")
	screen.Press("esc")

	// The mistake is in the included file, so it opens from anywhere.
	write("services:\n" + plainDatabase + "  cache: { command: sleep 1000 }\n")
	screen.Press("1", "e")
	screen.ExpectLine("○ cache")
	screen.ExpectNo("invalid file")
	if got := testkit.Read(databases); !strings.Contains(got, "cache") {
		t.Errorf("databases.yaml is %s", got)
	}
	write("name: shop\nservices: { one: { command: run } }\n")
	screen.Press("e")
	screen.ExpectLine("○ one")
	screen.ExpectNo("○ db")
	if got := testkit.Read(shop); !strings.Contains(got, "one") {
		t.Errorf("the file of shop is %s", got)
	}
}

// The config of a service that runs is the one of the workspace that started it.
func TestConfigOfAServiceThatAnotherWorkspaceStarted(t *testing.T) {
	s, shop, blog := newTeam(t, "  db: { command: sleep 1000, env: { LEVEL: info }, configs: { debug: { env: { LEVEL: debug } } } }\n")
	s.up(shop)
	s.up(blog)
	screen := s.start("blog", 120, 35)
	screen.ExpectLine("● db")
	screen.Press("j", "j", "c", "j", "enter")
	screen.ExpectLine("● db", "+debug", "as in shop")
	screen.ExpectLine("blog", "1 warning")
	screen.Press("0", "]")
	screen.ExpectLine("LEVEL", "debug")
	screen.ExpectLine("runs with info, as shop started it")
	screen.Press("]")
	screen.ExpectLine("Differs", "LEVEL, as shop started it, r restarts it for all")
	screen.Press("r")
	screen.ExpectNo("as in shop", "Differs", "1 warning")
	screen.ExpectLine("● db", "+debug")
}
