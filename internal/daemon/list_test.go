package daemon_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// place is a daemon with a folder for projects and one for personal workspaces.
type place struct {
	t                *testing.T
	client           *client.Client
	home, dir, perso string
}

func newPlace(t *testing.T) *place {
	p := &place{t: t, home: testkit.Home(t), dir: testkit.Dir(t)}
	p.perso = filepath.Join(p.dir, "config")
	p.start()
	return p
}

// start runs a daemon, again after a stop.
func (p *place) start() {
	p.t.Helper()
	p.client, _ = testkit.Daemon(p.t, p.home, func(o *daemon.Options) { o.ConfigDir = p.perso })
}

func (p *place) restart() {
	p.t.Helper()
	if err := p.client.StopDaemon(p.t.Context()); err != nil {
		p.t.Fatal(err)
	}
	p.start()
}

const oneService = "services: { a: { command: sleep 1000 } }\n"

// write creates a file, with the name of the workspace in it.
func (p *place) write(file, name string) string {
	p.t.Helper()
	return testkit.Write(p.t, filepath.Join(p.dir, file), "name: "+name+"\n"+oneService)
}

func (p *place) open(file string) api.Workspace {
	p.t.Helper()
	ws, err := p.client.Open(p.t.Context(), api.OpenRequest{Dir: p.dir, File: file})
	if err != nil {
		p.t.Fatal(err)
	}
	return ws
}

func (p *place) up(ws api.Workspace) {
	p.t.Helper()
	result, err := p.client.Up(p.t.Context(), ws.ID)
	if err != nil || len(result.Failures) > 0 {
		p.t.Fatal(err, result.Failures)
	}
}

func (p *place) forget(request api.OpenRequest) error {
	_, err := p.client.Forget(p.t.Context(), request)
	return err
}

func (p *place) list() []api.Workspace {
	p.t.Helper()
	all, err := p.client.Workspaces(p.t.Context())
	if err != nil {
		p.t.Fatal(err)
	}
	return all
}

// expect compares the names in the list, with what is special about each.
func (p *place) expect(want ...string) []api.Workspace {
	p.t.Helper()
	all := p.list()
	var got []string
	for _, ws := range all {
		text := ws.Name
		if slices.ContainsFunc(ws.Services, func(s api.Service) bool { return s.State.Active() }) {
			text += " up"
		}
		if ws.Missing {
			text += " missing"
		} else if ws.Error != "" {
			text += " broken"
		}
		got = append(got, text)
	}
	if !slices.Equal(got, want) {
		p.t.Fatalf("the list is %q, want %q", got, want)
	}
	return all
}

func TestListJoinsItsThreeSources(t *testing.T) {
	p := newPlace(t)
	p.write("config/notes.yaml", "notes")
	p.write("config/blog.yml", "blog")
	testkit.Write(t, filepath.Join(p.perso, "README.md"), "not a workspace")
	p.write("shop/lazydev.yaml", "shop")
	p.write("old/lazydev.yaml", "old")
	p.expect("blog", "notes")

	p.open("old/lazydev.yaml")
	p.open("shop/lazydev.yaml")
	all := p.expect("shop", "old", "blog", "notes")
	if all[0].OpenedAt == nil || all[2].OpenedAt != nil {
		t.Errorf("shop was opened at %v, blog at %v", all[0].OpenedAt, all[2].OpenedAt)
	}
	if all[0].Personal || !all[2].Personal {
		t.Errorf("shop is personal: %v, blog is: %v", all[0].Personal, all[2].Personal)
	}

	// Reading a file starts nothing, and shows its services.
	if a := service(t, all[3], "a"); a.State != api.StateStopped || a.Command != "sleep 1000" {
		t.Errorf("unexpected service of a workspace that nobody opened: %+v", a)
	}

	// A file that two sources have counts once.
	p.open("config/notes.yaml")
	if err := os.Symlink(filepath.Join(p.dir, "shop/lazydev.yaml"), filepath.Join(p.perso, "same.yaml")); err != nil {
		t.Fatal(err)
	}
	p.expect("notes", "shop", "old", "blog")
}

func TestRunningWorkspacesComeFirst(t *testing.T) {
	p := newPlace(t)
	p.write("config/perso.yaml", "perso")
	var all []api.Workspace
	for _, name := range []string{"one", "two", "three"} {
		p.write(name+"/lazydev.yaml", name)
		all = append(all, p.open(name+"/lazydev.yaml"))
	}
	p.expect("three", "two", "one", "perso")
	p.up(all[0])
	p.expect("one up", "three", "two", "perso")

	// One that was never opened can start from the list.
	p.up(p.list()[3])
	p.expect("one up", "perso up", "three", "two")
	if _, err := p.client.Down(t.Context(), all[0].ID); err != nil {
		t.Fatal(err)
	}
	p.expect("perso up", "three", "two", "one")
}

func TestRecentWorkspacesOutliveTheDaemon(t *testing.T) {
	p := newPlace(t)
	for _, name := range []string{"one", "two", "three"} {
		p.write(name+"/lazydev.yaml", name)
		p.open(name + "/lazydev.yaml")
	}
	p.open("one/lazydev.yaml")
	before := p.expect("one", "three", "two")
	p.restart()
	after := p.expect("one", "three", "two")
	if after[0].ID != before[0].ID || !after[0].OpenedAt.Equal(*before[0].OpenedAt) {
		t.Errorf("after a restart, one is %+v, it was %+v", after[0], before[0])
	}
	if a := service(t, after[2], "a"); a.Command != "sleep 1000" {
		t.Errorf("the services are not read again: %+v", a)
	}
}

func TestRecentWorkspacesHaveALimit(t *testing.T) {
	p := newPlace(t)
	p.write("first/lazydev.yaml", "first")
	p.up(p.open("first/lazydev.yaml"))
	for i := range 25 {
		file := fmt.Sprintf("w%02d/lazydev.yaml", i)
		p.write(file, fmt.Sprintf("w%02d", i))
		p.open(file)
	}
	// One that runs stays, or nobody could stop it.
	all := p.list()
	if len(all) != 21 || all[0].Name != "first" || all[1].Name != "w24" || all[20].Name != "w05" {
		t.Fatalf("%d workspaces: %v", len(all), all)
	}
	if _, err := p.client.Down(t.Context(), all[0].ID); err != nil {
		t.Fatal(err)
	}
	if all := p.list(); len(all) != 20 || all[0].Name != "w24" {
		t.Errorf("%d workspaces after the stop", len(all))
	}
}

func TestUnreadableRecentsAreNotFatal(t *testing.T) {
	p := newPlace(t)
	p.write("shop/lazydev.yaml", "shop")
	p.open("shop/lazydev.yaml")
	if err := p.client.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(p.home, "recents.json"), "{")
	p.start()
	p.expect()
	p.open("shop/lazydev.yaml")
	p.restart()
	p.expect("shop")
}

func TestABrokenWorkspaceIsAloneWithItsProblem(t *testing.T) {
	p := newPlace(t)
	p.write("config/good.yaml", "good")
	testkit.Write(t, filepath.Join(p.perso, "bad.yaml"), "name: bad\nservices: { a: { comand: x } }\n")
	testkit.Write(t, filepath.Join(p.perso, "worse.yaml"), "a: b: c\n")
	all := p.expect("bad broken", "good", "worse broken")
	if !strings.Contains(all[0].Error, "bad.yaml:2:18: unknown key \"comand\"") || len(all[0].Services) != 0 {
		t.Errorf("unexpected broken workspace: %+v", all[0])
	}

	// The project where somebody opens LazyDev is worth showing even then. The
	// error says which workspace it is.
	testkit.Write(t, filepath.Join(p.dir, "shop/lazydev.yaml"), "services: { a: { comand: x } }\n")
	_, err := p.client.Open(t.Context(), api.OpenRequest{Dir: filepath.Join(p.dir, "shop")})
	var failure *api.Error
	if !errors.As(err, &failure) || failure.Code != api.CodeInvalidWorkspace {
		t.Fatalf("got %v, want an invalid workspace", err)
	}
	all = p.expect("shop broken", "bad broken", "good", "worse broken")
	if failure.Workspace != all[0].ID {
		t.Errorf("the error is about %q, want %q", failure.Workspace, all[0].ID)
	}

	// A repaired file is read again by itself.
	p.write("shop/lazydev.yaml", "shop")
	p.expect("shop", "bad broken", "good", "worse broken")
}

func TestMissingWorkspace(t *testing.T) {
	p := newPlace(t)
	p.write("shop/lazydev.yaml", "boutique")
	p.write("blog/lazydev.yaml", "blog")
	shop := p.open("shop/lazydev.yaml")
	p.open("blog/lazydev.yaml")
	p.up(shop)
	if err := os.RemoveAll(filepath.Join(p.dir, "shop")); err != nil {
		t.Fatal(err)
	}

	// Its services can still be stopped, and then it has none.
	all := p.expect("boutique up missing", "blog")
	if !strings.Contains(all[0].Error, filepath.Join(p.dir, "shop/lazydev.yaml")) {
		t.Errorf("the error does not name the file: %q", all[0].Error)
	}
	if err := p.forget(api.OpenRequest{Dir: p.dir, File: shop.File}); err == nil ||
		!strings.Contains(err.Error(), "still run") {
		t.Errorf("a workspace that runs was removed from the list: %v", err)
	}
	if ws := p.open(shop.File); !ws.Missing || len(ws.Services) != 1 {
		t.Errorf("opened again, it is %+v", ws)
	}
	if _, err := p.client.Down(t.Context(), shop.ID); err != nil {
		t.Fatal(err)
	}
	if all = p.expect("blog", "boutique missing"); len(all[1].Services) != 0 {
		t.Errorf("a missing workspace has services: %+v", all[1].Services)
	}

	// It keeps its name and its id, also for another daemon.
	p.restart()
	if all = p.expect("blog", "boutique missing"); all[1].ID != shop.ID {
		t.Errorf("the id was %s and is now %s", shop.ID, all[1].ID)
	}
	if _, err := p.client.Open(t.Context(), api.OpenRequest{Dir: p.dir, File: shop.File}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("a missing workspace opens: %v", err)
	}
	if err := p.forget(api.OpenRequest{Dir: p.dir, File: shop.File}); err != nil {
		t.Fatal(err)
	}
	p.expect("blog")
	p.restart()
	p.expect("blog")
}

func TestAFileThatComesBack(t *testing.T) {
	p := newPlace(t)
	file := p.write("shop/lazydev.yaml", "shop")
	p.open(file)
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	p.expect("shop missing")
	if err := os.Rename(file+".old", file); err != nil {
		t.Fatal(err)
	}
	if all := p.expect("shop"); len(all[0].Services) != 1 {
		t.Errorf("the services did not come back: %+v", all[0])
	}
}

// A folder that moves and leaves a link behind is still one workspace.
func TestMovedFolderWithALink(t *testing.T) {
	p := newPlace(t)
	p.write("old/shop/lazydev.yaml", "shop")
	p.open("old/shop/lazydev.yaml")
	p.expect("shop")
	if err := os.Rename(filepath.Join(p.dir, "old"), filepath.Join(p.dir, "new")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(p.dir, "new"), filepath.Join(p.dir, "old")); err != nil {
		t.Fatal(err)
	}
	if all := p.expect("shop"); all[0].File != filepath.Join(p.dir, "new/shop/lazydev.yaml") {
		t.Errorf("the file is %s", all[0].File)
	}
	p.open("new/shop/lazydev.yaml")
	p.expect("shop")
}

func TestForget(t *testing.T) {
	p := newPlace(t)
	p.write("shop/lazydev.yaml", "shop")
	perso := p.write("config/perso.yaml", "perso")
	p.open("shop/lazydev.yaml")
	p.open(perso)
	if err := p.forget(api.OpenRequest{Dir: p.dir, Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	p.expect("perso")
	// The folder of the personal ones would bring it back at once.
	if err := p.forget(api.OpenRequest{Dir: p.dir, Name: "perso"}); err == nil || !strings.Contains(err.Error(), p.perso) {
		t.Errorf("got %v, want a refusal that names the folder", err)
	}
	if err := p.forget(api.OpenRequest{Dir: p.dir, File: "absent.yaml"}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown workspace: %v", err)
	}
	// The file is not touched, so the workspace opens again.
	p.open("shop/lazydev.yaml")
	p.expect("shop", "perso")
}

func TestOpenByName(t *testing.T) {
	p := newPlace(t)
	p.write("a/shop/lazydev.yaml", "shop")
	p.write("b/shop/lazydev.yaml", "shop")
	p.write("config/work.yaml", "payments")
	testkit.Write(t, filepath.Join(p.perso, "broken.yaml"), "a: b: c\n")
	byName := func(name string) (api.Workspace, error) {
		return p.client.Open(t.Context(), api.OpenRequest{Dir: "/", Name: name})
	}

	// The name in the file and the one of a personal file both work.
	for _, name := range []string{"payments", "work"} {
		if ws, err := byName(name); err != nil || ws.File != filepath.Join(p.perso, "work.yaml") {
			t.Errorf("%s opens %+v, %v", name, ws, err)
		}
	}
	// A link counts by its own name.
	elsewhere := p.write("dotfiles/0001.yaml", "elsewhere")
	if err := os.Symlink(elsewhere, filepath.Join(p.perso, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if ws, err := byName("link"); err != nil || ws.File != elsewhere {
		t.Errorf("link opens %+v, %v", ws, err)
	}
	if _, err := byName("broken"); errorCode(err) != api.CodeInvalidWorkspace {
		t.Errorf("broken: got %v", err)
	}
	if _, err := byName("shop"); errorCode(err) != api.CodeWorkspaceNotFound || !strings.Contains(err.Error(), "payments") {
		t.Errorf("got %v, want an error that lists the known names", err)
	}

	// A recent workspace has no folder to search, its name is enough.
	a := p.open("a/shop/lazydev.yaml")
	if ws, err := byName("shop"); err != nil || ws.ID != a.ID {
		t.Errorf("shop opens %+v, %v", ws, err)
	}
	b := p.open("b/shop/lazydev.yaml")
	if a.ID == b.ID {
		t.Fatal("two files have the same id")
	}
	_, err := byName("shop")
	if errorCode(err) != api.CodeAmbiguousName || !strings.Contains(err.Error(), a.File) || !strings.Contains(err.Error(), b.File) {
		t.Errorf("got %v, want an error that names both files", err)
	}

	// What is gone does not make the name ambiguous.
	if err := os.Remove(a.File); err != nil {
		t.Fatal(err)
	}
	if ws, err := byName("shop"); err != nil || ws.ID != b.ID {
		t.Errorf("shop opens %+v, %v", ws, err)
	}
}

func TestSameNameDoesNotMixTheServices(t *testing.T) {
	p := newPlace(t)
	p.write("a/lazydev.yaml", "shop")
	p.write("b/lazydev.yaml", "shop")
	a, b := p.open("a/lazydev.yaml"), p.open("b/lazydev.yaml")
	p.up(a)
	all := p.expect("shop up", "shop")
	if all[0].ID != a.ID || all[1].ID != b.ID {
		t.Errorf("the wrong one runs: %+v", all)
	}
	if _, err := p.client.Down(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	p.expect("shop up", "shop")
}

func TestDownAll(t *testing.T) {
	p := newPlace(t)
	var pids []int
	for _, name := range []string{"one", "two", "idle"} {
		ws := p.open(p.write(name+"/lazydev.yaml", name))
		if name != "idle" {
			p.up(ws)
			pids = append(pids, *service(t, p.open(ws.File), "a").PID)
		}
	}
	results, err := p.client.DownAll(t.Context())
	if err != nil || len(results) != 2 {
		t.Fatalf("got %+v, %v, want the two that ran", results, err)
	}
	for i, want := range []string{"two", "one"} {
		ws := results[i].Workspace
		if ws.Name != want || len(results[i].Failures) != 0 || service(t, ws, "a").State != api.StateStopped {
			t.Errorf("unexpected result: %+v", results[i])
		}
	}
	for _, pid := range pids {
		if testkit.Exists(pid) {
			t.Errorf("process %d still runs", pid)
		}
	}
	if results, err := p.client.DownAll(t.Context()); err != nil || len(results) != 0 {
		t.Errorf("a second time: %+v, %v", results, err)
	}
}

// A client that watches learns about the list without asking.
func TestEventsFollowTheList(t *testing.T) {
	p := newPlace(t)
	shop := p.open(p.write("shop/lazydev.yaml", "shop"))
	blog := p.open(p.write("blog/lazydev.yaml", "blog"))
	events, err := p.client.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	known := map[string]api.Workspace{}
	expect := func(what string, want ...string) {
		t.Helper()
		for {
			event, err := events.Next()
			if err != nil {
				t.Fatalf("waiting for %s: %v", what, err)
			}
			if event.Type == api.EventWorkspace {
				known[event.Workspace.ID] = *event.Workspace
			}
			if event.Type != api.EventOrder {
				continue
			}
			var names []string
			for _, id := range event.Order {
				names = append(names, known[id].Name)
			}
			if slices.Equal(names, want) {
				return
			}
		}
	}

	expect("the first list", "blog", "shop")
	p.up(shop)
	expect("a start", "shop", "blog")
	if err := p.forget(api.OpenRequest{Dir: p.dir, File: blog.File}); err != nil {
		t.Fatal(err)
	}
	expect("a removal", "shop")
	// Nobody tells the daemon about this one.
	p.write("config/perso.yaml", "perso")
	expect("a new file", "shop", "perso")
	if err := os.Remove(filepath.Join(p.perso, "perso.yaml")); err != nil {
		t.Fatal(err)
	}
	expect("a deleted file", "shop")
}

// A workspace that the daemon finds by itself has the modes that were chosen.
func TestListedWorkspacesKeepTheirModes(t *testing.T) {
	p := newPlace(t)
	file := testkit.Write(t, filepath.Join(p.dir, "shop/lazydev.yaml"),
		"name: shop\nservices: { a: { command: sleep 1000, remotes: { int: https://a.example.com } } }\n")
	ws := p.open(file)
	if _, err := p.client.SetMode(t.Context(), ws.ID, api.ModeRequest{Services: []string{"a"}, Mode: "int", SwitchOptions: noRestart}); err != nil {
		t.Fatal(err)
	}
	mode := func(when string) {
		t.Helper()
		if got := p.expect("shop")[0].Services[0]; got.Mode != "int" || got.State != api.StateRemote {
			t.Errorf("%s, a is %s in the mode %s", when, got.State, got.Mode)
		}
	}
	mode("at first")
	p.restart()
	mode("after another daemon")

	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	p.expect("shop missing")
	if err := os.Rename(file+".old", file); err != nil {
		t.Fatal(err)
	}
	mode("once the file is back")
}
