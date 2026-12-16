package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const oneService = "services: { a: { command: sleep 1000 } }\n"

// line returns the row of a table that has all these texts, or fails.
func line(t *testing.T, table string, texts ...string) string {
	t.Helper()
	for row := range strings.SplitSeq(table, "\n") {
		all := true
		for _, text := range texts {
			all = all && strings.Contains(row, text)
		}
		if all {
			return row
		}
	}
	t.Fatalf("no row with %q in:\n%s", texts, table)
	return ""
}

func TestListOfWorkspaces(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	if out := term.must("ls"); !strings.Contains(out, "No workspace yet") || !strings.Contains(out, "lazydev.yaml") {
		t.Errorf("an empty list does not say what to do:\n%s", out)
	}

	project := func(folder, content string) string {
		return testkit.Write(t, filepath.Join(term.dir, folder, "lazydev.yaml"), content)
	}
	shop := project("shop", "name: shop\nservices: { a: { command: sleep 1000 }, b: { command: sleep 1000 } }\n")
	bad := project("bad", "services: { a: { comand: run } }\n")
	old := project("old", "name: old\n"+oneService)
	perso := testkit.Write(t, filepath.Join(term.user, ".config/lazydev/perso.yaml"), oneService)
	term.must("-f", old, "status")
	term.run("-f", bad, "status")
	term.must("-f", shop, "up", "a")
	if err := os.RemoveAll(filepath.Join(term.dir, "old")); err != nil {
		t.Fatal(err)
	}

	out := term.must("ls")
	rows := []string{
		line(t, out, "WORKSPACE", "STATE", "SERVICES", "FILE"),
		line(t, out, "shop", "running", "1/2", shop),
		line(t, out, "bad", "invalid file", bad),
		line(t, out, "old", "missing file", old),
		line(t, out, "perso", "stopped", "0/1", perso),
	}
	if want := strings.Join(rows, "\n") + "\n"; out != want {
		t.Errorf("got:\n%swant:\n%s", out, want)
	}

	var all []api.Workspace
	if err := json.Unmarshal([]byte(term.must("ls", "--json")), &all); err != nil || len(all) != 4 {
		t.Fatalf("ls --json gives %+v, %v", all, err)
	}
	if !all[2].Missing || all[0].Services[0].State != api.StateRunning || all[0].File != shop {
		t.Errorf("unexpected list: %+v", all)
	}
}

// Everything can be stopped from any folder.
func TestDownByNameAndDownAll(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	if out := term.must("down", "--all"); !strings.Contains(out, "Nothing runs") {
		t.Errorf("down --all without anything gives:\n%s", out)
	}
	files := map[string]string{}
	for _, name := range []string{"shop", "blog", "api"} {
		files[name] = testkit.Write(t, filepath.Join(term.dir, name, "lazydev.yaml"), "name: "+name+"\n"+oneService)
		term.must("-f", files[name], "up")
	}

	term.must("down", "-w", "shop")
	line(t, term.must("ls"), "shop", "stopped", "0/1")

	out := term.must("down", "--all")
	line(t, out, "blog", "a", files["blog"])
	line(t, out, "api", "a", files["api"])
	if strings.Contains(out, "shop") {
		t.Errorf("shop did not run:\n%s", out)
	}
	if out := term.must("ls"); strings.Contains(out, "running") {
		t.Errorf("something still runs:\n%s", out)
	}
	// The daemon stays, unlike with "daemon stop".
	if out := term.must("daemon", "status"); !strings.Contains(out, "is running") {
		t.Error(out)
	}

	for _, args := range [][]string{{"down", "--all", "a"}, {"down", "--all", "-w", "shop"}, {"down", "--all", "-f", files["shop"]}} {
		if _, stderr, code := term.run(args...); code != 1 || !strings.Contains(stderr, "--all") {
			t.Errorf("lazydev %v: code %d, %s", args, code, stderr)
		}
	}
}

func TestSameNameInTwoFolders(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	one := testkit.Write(t, filepath.Join(term.dir, "one/lazydev.yaml"), "name: shop\n"+oneService)
	two := testkit.Write(t, filepath.Join(term.dir, "two/lazydev.yaml"), "name: shop\n"+oneService)
	term.must("-f", one, "up")
	term.must("-f", two, "status")
	out := term.must("ls")
	line(t, out, "shop", "running", one)
	line(t, out, "shop", "stopped", two)

	stdout, stderr, code := term.run("down", "-w", "shop")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "-f") || !strings.Contains(stderr, one) || !strings.Contains(stderr, two) {
		t.Errorf("code %d, %s%s", code, stdout, stderr)
	}
	line(t, term.must("ls"), "shop", "running", one)
	term.must("down", "-f", one)
	line(t, term.must("ls"), "shop", "stopped", one)
}

func TestForgetAWorkspace(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	file := testkit.Write(t, filepath.Join(term.dir, "retired/lazydev.yaml"), "name: retired\n"+oneService)
	term.must("-f", file, "status")
	if err := os.RemoveAll(filepath.Dir(file)); err != nil {
		t.Fatal(err)
	}
	if out := term.must("forget", "-w", "retired"); !strings.Contains(out, "retired") || !strings.Contains(out, file) {
		t.Errorf("forget prints:\n%s", out)
	}
	if out := term.must("ls"); strings.Contains(out, "retired") {
		t.Errorf("retired is still listed:\n%s", out)
	}
	if _, stderr, code := term.run("forget", "-w", "retired"); code != 1 || !strings.Contains(stderr, `"retired"`) {
		t.Errorf("a second time: code %d, %s", code, stderr)
	}
}

// A file that disappears must not leave its services without a way to stop them.
func TestDownOfAMissingFile(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "name: shop\n"+oneService)
	term.must("up")
	pid := *term.status()["a"].PID
	if err := os.Remove(filepath.Join(term.dir, "lazydev.yaml")); err != nil {
		t.Fatal(err)
	}
	line(t, term.must("ls"), "shop", "running, missing file", "1/1")
	stdout, stderr, _ := term.run("status", "-w", "shop")
	if !strings.Contains(stderr, "The file is gone") || !regexp.MustCompile(`a +local +running`).MatchString(stdout) {
		t.Errorf("status prints:\n%s%s", stderr, stdout)
	}
	term.must("down", "-w", "shop")
	if testkit.Exists(pid) {
		t.Error("the service still runs")
	}
}

func TestFolderOfThePersonalWorkspaces(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	other := testkit.Dir(t)
	testkit.Write(t, filepath.Join(term.user, ".config/lazydev/hidden.yaml"), oneService)
	testkit.Write(t, filepath.Join(other, "shown.yaml"), oneService)
	term.env = []string{"LAZYDEV_CONFIG_DIR=" + other}
	if out := term.must("ls"); !strings.Contains(out, "shown") || strings.Contains(out, "hidden") {
		t.Errorf("LAZYDEV_CONFIG_DIR does not choose the folder:\n%s", out)
	}
}
