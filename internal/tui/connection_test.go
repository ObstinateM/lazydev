package tui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// The crash of a daemon, and starting one, need the real program: see the e2e
// tests.

func TestStoppedDaemon(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)
	if err := shop.client.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	screen.Expect("Daemon stopped", "Start it again?")
	// No is an answer, and any action asks again.
	screen.Press("esc")
	screen.ExpectNo("Start it again?")
	screen.ExpectLine("Daemon stopped", "Start/stop")
	screen.Press("space")
	screen.Expect("Start it again?")

	// Somebody else starts a daemon: the UI finds it and opens its workspace.
	shop.client, _ = testkit.Daemon(t, shop.home.Dir)
	screen.ExpectNo("Start it again?", "Daemon stopped")
	screen.Press("space")
	screen.ExpectLine("● orders")
}

func TestDaemonThatCannotStart(t *testing.T) {
	dir := testkit.Dir(t)
	screen := testkit.NewScreen(t, tui.New(t.Context(), tui.Options{
		Home: home.Home{Dir: testkit.Home(t)}, Program: filepath.Join(dir, "missing"), Workspace: api.OpenRequest{Dir: dir},
	}), 120, 35)
	screen.Expect("Cannot reach the daemon", "cannot start the daemon", "LazyDev keeps trying")
	screen.Press("space", "R", "1", "?", "esc", "q")
	screen.WaitEnd()
}

func TestNoWorkspaceHere(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.startWith(api.OpenRequest{Dir: testkit.Dir(t)}, 120, 35)
	screen.Expect("No workspace", "no lazydev.yaml in", "lazydev -f <file>")
	screen.Press("e")
	screen.ExpectLine("Disabled: no workspace is open")
	screen.Press("R")
	screen.ExpectLine("Disabled: no workspace is open")

	// A workspace opened by another client appears.
	shop.workspace()
	screen.ExpectLine("○ shop", "0/2")
	screen.ExpectLine("○ orders")
}

// The other workspaces must not hide that the one asked for is missing.
func TestMissingFileAskedFor(t *testing.T) {
	shop := newShop(t, twoServices)
	shop.workspace()
	screen := shop.startWith(api.OpenRequest{Dir: shop.dir, File: filepath.Join(shop.dir, "other.yaml")}, 120, 35)
	screen.Expect("Cannot open the workspace", "other.yaml")
	screen.Press("esc")
	screen.ExpectLine("○ orders")
	screen.ExpectNo("Cannot open")
}

func TestFileRemovedWhileTheDaemonWasAway(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)
	if err := shop.client.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	screen.Expect("Start it again?")
	if err := os.Remove(shop.file); err != nil {
		t.Fatal(err)
	}
	testkit.Daemon(t, shop.home.Dir)
	screen.Expect("Cannot open the workspace", "lazydev.yaml")
}

func TestSeveralWorkspaces(t *testing.T) {
	shop := newShop(t, twoServices)
	shop.up("web")
	blog := testkit.Write(t, filepath.Join(testkit.Dir(t), "lazydev.yaml"), "name: blog\nservices: { front: { command: sleep 1000 } }\n")
	if _, err := shop.client.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(blog)}); err != nil {
		t.Fatal(err)
	}

	// The one of the folder is selected, even when it is not the first.
	screen := shop.open(120, 35)
	screen.ExpectLine("○ blog", "0/1")
	screen.ExpectLine("○ orders")
	screen.ExpectNo("front")
	screen.Press("1", "k")
	screen.ExpectLine("○ front")
	screen.ExpectNo("orders")
	screen.ExpectLine("Name", "blog")
	screen.Press("enter", "space")
	screen.ExpectLine("● front")
	screen.ExpectLine("● blog", "1/1")
}

func TestEditTheFile(t *testing.T) {
	shop := newShop(t, "  orders: { comand: sleep 1000 }\n")
	editor := func(services string) {
		content := testkit.Write(t, filepath.Join(testkit.Dir(t), "new.yaml"), "name: shop\nservices:\n"+services)
		t.Setenv("EDITOR", "cp '"+content+"'")
	}

	// An invalid file is shown with its mistakes, and can be repaired from here.
	screen := shop.start(120, 35)
	screen.Expect("Invalid file", `unknown key "comand"`, "Press e to edit the file")
	screen.ExpectLine(filepath.Base(shop.dir), "invalid file")
	screen.Press("R")
	screen.ExpectLine("Disabled: this workspace has no valid service")

	editor(twoServices)
	screen.Press("e")
	screen.ExpectLine("○ shop", "0/2")
	screen.ExpectLine("○ web")
	screen.ExpectNo("invalid file", "Invalid file")

	// A mistake made later leaves the last valid version, and says so.
	editor("  orders: { port: high, command: run }\n")
	screen.Press("e")
	screen.Expect("Invalid file", "must be a whole number")
	screen.Press("esc")
	screen.ExpectLine("shop", "invalid file")
	screen.ExpectLine("○ web")
	screen.Press("1")
	screen.Expect("so this is its last valid version", "must be a whole number")

	t.Setenv("EDITOR", "false")
	screen.Press("e")
	screen.Expect("The editor false failed")
}

func TestLongListOfMistakesScrolls(t *testing.T) {
	var services strings.Builder
	for i := range 30 {
		fmt.Fprintf(&services, "  service-%02d: { comand: run }\n", i)
	}
	screen := newShop(t, services.String()).start(80, 24)
	screen.Expect("Invalid file", "service-00", "▐")
	screen.ExpectNo("Press e to edit")
	screen.Press("0", ">")
	screen.Expect("service-29", "Press e to edit the file")
	// There is no other tab to go to.
	screen.Press("]", "[", "<")
	screen.Expect("service-00")
	checkFrames(t, screen)
}

func TestEditorWithArguments(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)
	seen := filepath.Join(shop.dir, "seen")
	script := testkit.Write(t, filepath.Join(shop.dir, "my editor"), "#!/bin/sh\nprintf '%s|' \"$@\" > '"+seen+"'\n")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "'"+script+"' --wait")
	screen.Press("e")
	testkit.WaitFor(t, "the editor to run", func() bool { return testkit.Read(seen) == "--wait|"+shop.file+"|" })
}
