package tui_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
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
	screen.Expect("1 of 3")
	screen.Press("]", "]")
	screen.ExpectLine("Name", "web")
	screen.ExpectNo("From")
	screen.Press("j")
	screen.ExpectLine("Name", "db")
	screen.ExpectLine("From", "databases")
	screen.Expect(filepath.Join(s.dir, "databases.yaml"))
	screen.Expect("2 of 3")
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
	screen.Press("2", "j", "]", "]")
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
	screen.Press("j", "m", "j", "enter")
	screen.Expect("Switching db to int", "db stays local, because the workspace shop uses it. The mode int")
	screen.ExpectNo("failed")
	screen.Press("esc", "]", "]")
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
	screen.ExpectLine("○ db")
	screen.Press("3", "D")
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
	screen.Press("j", "e")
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
	screen.Press("j", "c", "j", "enter")
	screen.ExpectLine("● db", "+debug", "as in shop")
	screen.ExpectLine("blog", "1 warning")
	screen.Press("]")
	screen.ExpectLine("LEVEL", "debug")
	screen.ExpectLine("runs with info, as shop started it")
	screen.Press("]")
	screen.ExpectLine("Differs", "LEVEL, as shop started it, r restarts it for all")
	screen.Press("r")
	screen.ExpectNo("as in shop", "Differs", "1 warning")
	screen.ExpectLine("● db", "+debug")
}
