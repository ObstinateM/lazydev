package tui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// street has several projects next to each other, and a folder for the personal
// workspaces.
type street struct {
	t      *testing.T
	client *client.Client
	home   home.Home
	dir    string
	perso  string
}

func newStreet(t *testing.T) *street {
	t.Helper()
	// A short path stays on one line of the screen.
	dir, err := filepath.EvalSymlinks(testkit.Home(t))
	if err != nil {
		t.Fatal(err)
	}
	s := &street{t: t, dir: dir}
	s.perso = filepath.Join(s.dir, "config")
	s.client, s.home = testkit.Daemon(t, "", func(o *daemon.Options) { o.ConfigDir = s.perso })
	return s
}

// project writes a workspace with a service that has its name.
func (s *street) project(folder, name string) string {
	s.t.Helper()
	return testkit.Write(s.t, filepath.Join(s.dir, folder, "lazydev.yaml"), fmt.Sprintf(
		"name: %s\nservices: { %[1]s-api: { command: sleep 1000 }, %[1]s-web: { command: sleep 1000 } }\n", name))
}

func (s *street) open(file string) api.Workspace {
	s.t.Helper()
	ws, err := s.client.Open(s.t.Context(), api.OpenRequest{Dir: s.dir, File: file})
	if err != nil {
		s.t.Fatal(err)
	}
	return ws
}

func (s *street) up(file string, services ...string) {
	s.t.Helper()
	if result, err := s.client.Up(s.t.Context(), s.open(file).ID, services...); err != nil || len(result.Failures) > 0 {
		s.t.Fatal(err, result.Failures)
	}
}

// state returns what the daemon says about a service.
func (s *street) state(file, service string) api.State {
	s.t.Helper()
	all, err := s.client.Workspaces(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	for _, ws := range all {
		for _, other := range ws.Services {
			if ws.File == file && other.Name == service {
				return other.State
			}
		}
	}
	s.t.Fatalf("no service %s in %s", service, file)
	return ""
}

// start opens the UI from a folder, which may be no project.
func (s *street) start(folder string, width, height int) *testkit.Screen {
	s.t.Helper()
	return testkit.NewScreen(s.t, tui.New(s.t.Context(), tui.Options{
		Home: s.home, Version: "v1.2.3", Workspace: api.OpenRequest{Dir: filepath.Join(s.dir, folder)},
	}), width, height)
}

// rows returns the names in the Workspaces panel, from top to bottom.
func rows(screen *testkit.Screen, names ...string) string {
	var found []string
	inside := false
	for _, line := range screen.Lines() {
		left, _, _ := strings.Cut(strings.TrimPrefix(line, "│"), "│")
		inside = (inside || strings.Contains(line, "[1]")) && !strings.Contains(line, "[2]")
		for _, name := range names {
			if inside && strings.Contains(left, " "+name+" ") {
				found = append(found, name)
			}
		}
	}
	return strings.Join(found, " ")
}

func expectRows(t *testing.T, screen *testkit.Screen, want string) {
	t.Helper()
	testkit.WaitFor(t, "the rows "+want+" in:\n"+screen.Text(), func() bool {
		return rows(screen, strings.Fields(want)...) == want
	})
}

// The services keep running when the UI closes. Opened again, anywhere, it shows
// them and stops them.
func TestStopAWorkspaceLeftRunning(t *testing.T) {
	s := newStreet(t)
	blog, shop := s.project("blog", "blog"), s.project("shop", "shop")
	s.up(shop)
	s.open(blog)

	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("● shop", "2/2")
	screen.ExpectLine("○ blog", "0/2")
	// What runs comes first and is selected, so one key is enough.
	expectRows(t, screen, "shop blog")
	if got := focused(t, screen.Styled()); got != "[1]" {
		t.Errorf("the focus is on %q", got)
	}
	screen.ExpectLine("● shop-api")
	screen.ExpectLine("Stop all: <space>")
	screen.Press("space")
	screen.ExpectLine("○ shop", "0/2")
	screen.ExpectLine("Start all: <space>")
	if state := s.state(shop, "shop-web"); state != api.StateStopped {
		t.Errorf("shop-web is %s", state)
	}

	screen.Press("space")
	screen.ExpectLine("● shop", "2/2")
	if state := s.state(shop, "shop-web"); state != api.StateRunning {
		t.Errorf("shop-web is %s", state)
	}
}

func TestProjectIsSelected(t *testing.T) {
	s := newStreet(t)
	s.up(s.project("shop", "shop"))
	s.project("blog/apps/web", "nested")
	s.project("blog", "blog")
	screen := s.start("blog", 120, 35)
	screen.ExpectLine("○ blog-api")
	expectRows(t, screen, "shop blog")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Errorf("the focus is on %q", got)
	}
}

// Moving in the list only shows things.
func TestMovingShowsTheServicesOfEachWorkspace(t *testing.T) {
	s := newStreet(t)
	testkit.Write(t, filepath.Join(s.perso, "perso.yaml"), "services: { notes: { command: sleep 1000 } }\n")
	testkit.Write(t, filepath.Join(s.perso, "wrong.yaml"), "services: { notes: { comand: sleep 1000 } }\n")
	shop := s.project("shop", "shop")
	s.open(shop)
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("○ shop-api")
	screen.Press("j")
	screen.ExpectLine("○ notes")
	screen.ExpectLine("Name", "perso")
	screen.ExpectNo("shop-api")
	screen.Press("j")
	screen.Expect("Invalid file", `unknown key "comand"`, "Press e to edit the file", "Services that run a command go here")
	screen.ExpectLine("○ wrong", "invalid file")
	screen.ExpectLine("Edit file: e | Keybindings: ?")
	screen.ExpectNo("Start all: <space>", "<enter>", "Restart all")
	screen.Press("space")
	screen.ExpectLine("Disabled: this workspace has no valid service")
	screen.Press("k", "k")
	screen.ExpectLine("○ shop-api")
	if state := s.state(shop, "shop-api"); state != api.StateStopped {
		t.Errorf("shop-api is %s", state)
	}
}

// Going into a workspace leads to a tab that has something.
func TestWorkspaceWithOnlyDatabases(t *testing.T) {
	s := newStreet(t)
	s.open(testkit.Write(t, filepath.Join(s.dir, "data/lazydev.yaml"), "name: data\nservices: { db: { image: postgres:18 } }\n"))
	s.open(s.project("shop", "shop"))
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("○ shop-api")
	screen.Press("j", "enter")
	for _, keys := range [][]string{nil, {"ctrl+r", "enter", "ctrl+r", "enter"}} {
		screen.Press(keys...)
		testkit.WaitFor(t, "the focus on the databases", func() bool {
			return focused(t, screen.Styled()) == "[2]" && screen.Line("○ db") != "" && screen.Line("○ shop-api") == ""
		})
	}
}

// Space stops as soon as something runs: a workspace with a single service that
// failed must not need to be repaired before it can stop.
func TestSpaceWhenOnlySomeServicesRun(t *testing.T) {
	s := newStreet(t)
	file := testkit.Write(t, filepath.Join(s.dir, "shop/lazydev.yaml"), "name: shop\nservices:\n"+
		"  api: { command: sleep 1000 }\n  web: { command: sleep 1000 }\n  mailer: { command: exit 3 }\n  init: { command: exit 0, type: task }\n")
	s.up(file, "api")
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("● shop", "1/4")
	screen.ExpectLine("Stop the one that runs: <space>")
	s.up(file, "web")
	screen.ExpectLine("Stop the 2 that run: <space>")
	screen.Press("space")
	screen.ExpectLine("○ shop", "0/4")

	// A task that succeeded is not a service to start.
	testkit.Write(t, file, "name: shop\nservices:\n  api: { command: sleep 1000 }\n  init: { command: exit 0, type: task }\n")
	screen.ExpectLine("shop", "0/2")
	screen.ExpectLine("Start all: <space>")
	screen.Press("space")
	screen.ExpectLine("● shop", "2/2")
	screen.ExpectLine("Stop all: <space>")
	screen.Press("?")
	screen.ExpectLine("<space>", "Stop all")
}

// What is remote has nothing to start or to stop here.
func TestSpaceWithRemoteServices(t *testing.T) {
	s := newStreet(t)
	s.open(testkit.Write(t, filepath.Join(s.dir, "far/lazydev.yaml"), `name: far
services: { api: { command: sleep 1000, mode: int, remotes: { int: https://api.example.com } } }
`))
	s.open(testkit.Write(t, filepath.Join(s.dir, "shop/lazydev.yaml"), `name: shop
services:
  api: { command: sleep 1000 }
  web: { command: sleep 1000, mode: int, remotes: { int: https://web.example.com } }
`))
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("○ shop", "0/1")
	screen.ExpectLine("Start all: <space>")
	screen.Press("space")
	screen.ExpectLine("● shop", "1/1")
	screen.ExpectLine("Stop all: <space>")
	screen.Press("j")
	screen.ExpectLine("Name", "far")
	screen.ExpectNo("<space>")
	screen.Press("space")
	screen.ExpectLine("Disabled: none of its services runs on this machine")
}

// The rows stay in place under the cursor. They take the order of the daemon
// once the focus is elsewhere.
func TestOrderIsStableWhileTheUserMoves(t *testing.T) {
	s := newStreet(t)
	for _, name := range []string{"one", "two", "three"} {
		s.open(s.project(name, name))
	}
	screen := s.start("elsewhere", 120, 35)
	expectRows(t, screen, "three two one")
	screen.Press("j", "j", "space")
	screen.ExpectLine("● one", "2/2")
	s.open(s.project("four", "four"))
	screen.ExpectLine("○ four", "0/2")
	expectRows(t, screen, "three two one four")
	screen.Press("2")
	expectRows(t, screen, "one four three two")
	screen.ExpectLine("● one-api")
	screen.Press("1")
	screen.ExpectLine("Name", "one")
}

func TestMissingWorkspace(t *testing.T) {
	s := newStreet(t)
	shop := s.project("shop", "shop")
	s.open(s.project("blog", "blog"))
	s.up(shop, "shop-api")
	perso := testkit.Write(t, filepath.Join(s.perso, "perso.yaml"), "services: { notes: { command: sleep 1000 } }\n")
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("● shop", "1/2")
	if err := os.RemoveAll(filepath.Dir(shop)); err != nil {
		t.Fatal(err)
	}

	// It is marked, and what runs can still be stopped.
	screen.ExpectLine("● shop", "missing")
	screen.Press("d")
	screen.ExpectLine("Disabled: stop it first")
	screen.Press("space")
	screen.ExpectLine("○ shop", "missing")
	screen.Expect("Missing file", shop, "Press d to remove it from the list")
	screen.ExpectLine("Remove from the list: d")
	for key, reason := range map[string]string{"space": "its file is missing", "R": "its file is missing", "e": "its file is missing"} {
		screen.Press(key)
		screen.ExpectLine("Disabled: " + reason)
	}

	screen.Press("d")
	screen.Expect("Remove shop from the list?")
	screen.Press("esc")
	screen.ExpectNo("Remove shop from the list?")
	screen.Press("d", "enter")
	screen.ExpectNo("shop")
	screen.ExpectLine("○ blog", "0/2")

	// A file that is still there stays there.
	screen.Press("d")
	screen.Expect("Remove blog from the list?", "The file stays")
	screen.Press("enter")
	screen.ExpectNo("○ blog")
	if testkit.Read(filepath.Join(s.dir, "blog/lazydev.yaml")) == "" {
		t.Error("the file was touched")
	}
	screen.ExpectLine("○ perso", "0/1")
	screen.Press("d")
	screen.ExpectLine("Disabled: its file is in", "config")
	if testkit.Read(perso) == "" {
		t.Error("the personal file was touched")
	}
}

func TestSameNamesShowTheirFolder(t *testing.T) {
	s := newStreet(t)
	s.open(s.project("work/shop", "shop"))
	s.up(s.project("perso/shop", "shop"))
	s.open(s.project("blog", "blog"))
	screen := s.start("elsewhere", 160, 35)
	screen.ExpectLine("● shop", "perso/shop", "2/2")
	screen.ExpectLine("○ shop", "work/shop", "0/2")
	if line := screen.Line("○ blog"); strings.Contains(line[:50], "/blog") {
		t.Errorf("a name that is alone shows its folder: %s", line)
	}
	// Each one has its own services.
	screen.Press("space")
	screen.ExpectLine("○ shop", "perso/shop", "0/2")
}

func TestRecentWorkspaces(t *testing.T) {
	s := newStreet(t)
	for _, name := range []string{"notes", "blog", "shop-admin", "shop"} {
		s.open(s.project(name, name))
	}
	s.up(filepath.Join(s.dir, "notes/lazydev.yaml"))
	s.open(s.project("shop", "shop"))
	s.open("blog/lazydev.yaml")
	if err := os.Remove(filepath.Join(s.dir, "shop-admin/lazydev.yaml")); err != nil {
		t.Fatal(err)
	}
	screen := s.start("blog", 120, 35)
	screen.ExpectLine("○ blog-api")

	// It works from any panel, and leaves out the current one. The last opened
	// comes first, running or not.
	screen.Press("3", "ctrl+r")
	screen.ExpectLine("Recent workspaces", "(Type to filter)")
	screen.ExpectLine("1 of 4")
	menu := func() string {
		var found []string
		inside := false
		for _, line := range screen.Lines() {
			inside = (inside || strings.Contains(line, "Recent workspaces")) && !strings.Contains(line, " of ")
			_, text, _ := strings.Cut(line, "│")
			for _, part := range strings.Split(text, "│") {
				if fields := strings.Fields(part); inside && len(fields) > 1 && strings.Contains(part, s.dir[:8]) {
					found = append(found, fields[0]+" "+fields[1])
				}
			}
		}
		return strings.Join(found, ", ")
	}
	if got := menu(); got != "shop stopped, notes running, shop-admin missing" {
		t.Errorf("the menu has %q\n%s", got, screen.Text())
	}
	screen.Press("esc")
	screen.ExpectNo("Recent workspaces")

	// Enter goes to the workspace before this one.
	screen.Press("ctrl+r", "enter")
	screen.ExpectLine("○ shop-api")
	if got := focused(t, screen.Styled()); got != "[2]" {
		t.Errorf("the focus is on %q", got)
	}
	screen.Press("ctrl+r")
	testkit.WaitFor(t, "blog to be the last one", func() bool { return strings.HasPrefix(menu(), "blog stopped, ") })
	screen.Press("esc")
	testkit.WaitFor(t, "shop to be the last opened", func() bool {
		all, err := s.client.Workspaces(t.Context())
		return err == nil && all[0].Name == "notes" && all[1].Name == "shop"
	})

	// A missing one explains itself.
	screen.Press("ctrl+r", "a", "d", "m", "enter")
	screen.Expect("Missing file", "shop-admin")
	if got := focused(t, screen.Styled()); got != "[1]" {
		t.Errorf("the focus is on %q", got)
	}
}

// The filter works as the one of LazyGit 0.66 for its recent repositories.
func TestFilterOfTheRecentWorkspaces(t *testing.T) {
	s := newStreet(t)
	for _, name := range []string{"shop", "blog", "jobs", "here"} {
		s.open(s.project("code/"+name, name))
	}
	s.open(s.project("work/blog", "blog"))
	screen := s.start("code/here", 120, 35)
	screen.ExpectLine("○ here-api")
	screen.Press("ctrl+r")
	screen.ExpectLine("1 of 5") // with Cancel
	// Until the filter starts, the usual keys move.
	screen.Press("j")
	screen.ExpectLine("2 of 5")
	screen.ExpectNo("Filter:")
	screen.Press("b", "l")
	screen.ExpectLine("Filter: bl")
	screen.ExpectLine("1 of 2")
	screen.ExpectNo("Type to filter")
	// Then they are text. Every word must match, in the name or in the path.
	screen.Press("space", "w", "o", "r", "k")
	screen.ExpectLine("Filter: bl work")
	screen.ExpectLine("1 of 1")
	screen.Press("j")
	screen.ExpectLine("0 of 0")
	screen.Press("enter")
	screen.ExpectLine("Filter: bl workj")
	screen.Press("ctrl+u", "q", "backspace", "J")
	screen.ExpectLine("Filter: J")
	screen.ExpectLine("0 of 0") // a capital letter asks for this case
	screen.Press("backspace", "j", "o")
	screen.ExpectLine("1 of 1")
	// The first esc ends the filter and keeps the selected row.
	screen.Press("esc")
	screen.ExpectLine("(Type to filter)")
	screen.ExpectLine("2 of 5")
	screen.Press("enter")
	screen.ExpectLine("○ jobs-api")

	screen.Press("ctrl+r", "c", "a", "n", "enter")
	screen.ExpectNo("Recent workspaces")
	screen.ExpectLine("○ jobs-api")
	checkFrames(t, screen)
}

func TestRecentMenuFitsEverySize(t *testing.T) {
	s := newStreet(t)
	for i := range 20 {
		s.open(s.project(fmt.Sprintf("a-folder-with-a-rather-long-name/another-one/%02d", i), fmt.Sprintf("workspace-with-a-very-long-name-%02d", i)))
	}
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("workspace-with-a-very")
	screen.Press("ctrl+r")
	for _, size := range [][2]int{{120, 35}, {80, 24}, {50, 12}, {200, 50}} {
		screen.Resize(size[0], size[1])
		for _, keys := range [][]string{{"<"}, {">"}, {"0", "7"}, {"esc"}} {
			screen.Press(keys...)
			lines := screen.Lines()
			if len(lines) != size[1] || len([]rune(lines[0])) != size[0] {
				t.Fatalf("%dx%d at %v after %v\n%s", len([]rune(lines[0])), len(lines), size, keys, screen.Text())
			}
			if !strings.Contains(screen.Text(), " of ") {
				t.Fatalf("the menu is cut at %v\n%s", size, screen.Text())
			}
		}
	}
}

func TestMouseInTheRecentMenu(t *testing.T) {
	s := newStreet(t)
	for i := range 20 {
		s.open(s.project(fmt.Sprintf("%02d", i), fmt.Sprintf("shop-%02d", i)))
	}
	screen := s.start("elsewhere", 80, 16)
	screen.ExpectLine("shop-19")
	screen.Press("ctrl+r", "s", "h", "o", "p")
	screen.ExpectLine("1 of 19")
	// Below the rows there is nothing to choose, even when some are hidden.
	screen.Click("Filter: shop")
	screen.Press("down")
	screen.ExpectLine("2 of 19")
	screen.Click("shop-16")
	screen.ExpectLine("3 of 19")
	screen.Click("shop-16")
	screen.ExpectNo("Recent workspaces")
	screen.ExpectLine("○ shop-16-api")
}

func TestFirstUse(t *testing.T) {
	s := newStreet(t)
	folder := filepath.Join(s.dir, "project")
	screen := s.start("project", 120, 45)
	screen.Expect("No workspace yet", "Getting started", "A workspace is", folder, "lazydev.yaml", s.perso)
	screen.ExpectNo("lazydev init")
	// The bottom line has only what works here.
	screen.ExpectLine("Keybindings: ?")
	screen.ExpectNo("<space>", "<enter>", "Restart all", "Edit file")

	// What the page shows can be used as it is, and is seen at once.
	var example []string
	lines := screen.Lines()
	for _, line := range lines[:len(lines)-1] {
		text := strings.TrimRight(string([]rune(line)[41:119]), " ")
		if strings.HasPrefix(text, "  ") {
			example = append(example, strings.TrimPrefix(text, "  "))
		}
	}
	testkit.Write(t, filepath.Join(folder, "lazydev.yaml"), strings.Join(example, "\n")+"\n")
	screen.ExpectLine("○ shop", "0/2")
	screen.ExpectNo("Getting started", "Invalid file")
	screen.Press("enter", "0", "]", "]", "esc", "j")
	screen.ExpectLine("Name", "api")
	screen.ExpectLine("Port", "3000")
	checkFrames(t, screen)
}

func TestFirstUseFitsASmallTerminal(t *testing.T) {
	s := newStreet(t)
	screen := s.start("project", 80, 24)
	screen.Expect("Getting started", "A workspace is", "name: shop")
	checkFrames(t, screen)
}

func TestStopEverything(t *testing.T) {
	s := newStreet(t)
	shop, blog := s.project("shop", "shop"), s.project("blog", "blog")
	s.up(shop)
	s.up(blog)
	s.open(s.project("idle", "idle"))
	screen := s.start("elsewhere", 120, 35)
	screen.ExpectLine("● shop", "2/2")
	screen.Press("S")
	screen.Expect("Stop every workspace?", "blog, shop")
	screen.ExpectNo("idle,")
	screen.Press("enter")
	screen.ExpectLine("○ shop", "0/2")
	screen.ExpectLine("○ blog", "0/2")
	screen.Press("S")
	screen.ExpectLine("Disabled: nothing runs")
}

// The list belongs to the daemon, so it survives one.
func TestListAfterAnotherDaemon(t *testing.T) {
	s := newStreet(t)
	s.open(s.project("shop", "shop"))
	s.up(s.project("blog", "blog"))
	screen := s.start("shop", 120, 35)
	screen.ExpectLine("● blog", "2/2")
	if err := s.client.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	screen.Expect("Start it again?")
	testkit.Daemon(t, s.home.Dir, func(o *daemon.Options) { o.ConfigDir = s.perso })
	screen.ExpectNo("Start it again?")
	screen.ExpectLine("○ blog", "0/2")
	screen.ExpectLine("○ shop-api")
}
