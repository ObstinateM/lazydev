package daemon_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// Nobody has to say that the local file changed: the list looks at it like at
// the shared one.
func TestTheLocalFileIsFollowed(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := pair(t, c, "services: { a: { command: sleep 1000, env: { A: shared } } }\n", "")
	launch(t, c, ws)
	local := filepath.Join(filepath.Dir(ws.File), "lazydev.local.yaml")
	expect := func(when, value, problem string, outdated bool) {
		t.Helper()
		list, err := c.Workspaces(t.Context())
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: %+v, %v", when, list, err)
		}
		now := list[0]
		if got := shownBy(t, c, now, "a", false)["A"].Value; got != value || len(now.Services[0].Outdated) > 0 != outdated {
			t.Errorf("%s: A = %s, outdated %v", when, got, now.Services[0].Outdated)
		}
		if problem == "" && now.Error != "" || !strings.Contains(now.Error, problem) {
			t.Errorf("%s: the error is %q", when, now.Error)
		}
		if problem != "" && now.Problems[0].File != local {
			t.Errorf("%s: the problem is in %s", when, now.Problems[0].File)
		}
		if files := strings.Join(now.LocalFiles, " "); (files == local) != (when != "before" && when != "gone") {
			t.Errorf("%s: the local files are %q", when, files)
		}
	}
	expect("before", "shared", "", false)
	testkit.Write(t, local, "services: { a: { env: { A: mine } } }\n")
	expect("there", "mine", "", true)
	testkit.Write(t, local, "services: { a: { env: { A: changed } } }\n")
	expect("changed", "changed", "", true)
	testkit.Write(t, local, "services: { a: { prot: 3 } }\n")
	expect("broken", "changed", local+`:1:18: unknown key "prot"`, true)
	if _, err := c.Up(t.Context(), ws.ID); errorCode(err) != api.CodeInvalidWorkspace || !strings.Contains(err.Error(), local) {
		t.Errorf("a start with a broken local file gives %v", err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	expect("gone", "shared", "", false)
}

func TestTheLocalFileChoosesThePresetAndTheRest(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := pair(t, c, `preset: all
presets: { all: {}, less: { b: off } }
services:
  a: { command: sleep 1000, port: 4001, config: plain, configs: { plain: {}, loud: {} }, remotes: { int: https://a.int } }
  b: { command: sleep 1000 }
`, "preset: less\npresets: { less: { a: int }, mine: { a: { config: plain } } }\nservices: { a: { config: loud } }\n")
	if ws.Preset != "less" || ws.DefaultPreset != "less" || len(ws.Presets) != 3 {
		t.Errorf("preset %s among %+v", ws.Preset, ws.Presets)
	}
	if a, b := service(t, ws, "a"), service(t, ws, "b"); a.Mode != "int" || a.Config != "loud" || b.Mode != "off" {
		t.Errorf("a is %s with %s, b is %s", a.Mode, a.Config, b.Mode)
	}
}

func TestALocalFileIsNeverInTheList(t *testing.T) {
	dir := testkit.Dir(t)
	testkit.Write(t, filepath.Join(dir, "tools.yaml"), "services: { a: { command: run } }\n")
	testkit.Write(t, filepath.Join(dir, "tools.local.yaml"), "services: { a: { command: mine } }\n")
	c, _ := testkit.Daemon(t, "", func(o *daemon.Options) { o.ConfigDir = dir })
	list, err := c.Workspaces(t.Context())
	if err != nil || len(list) != 1 || list[0].Name != "tools" || list[0].Services[0].Command != "mine" {
		t.Fatalf("%+v, %v", list, err)
	}
	_, err = c.Open(t.Context(), api.OpenRequest{Dir: dir, File: "tools.local.yaml"})
	if errorCode(err) != api.CodeWorkspaceNotFound || !strings.Contains(err.Error(), "it completes tools.yaml") {
		t.Errorf("got %v", err)
	}
}

// tracked is a project in git, with a local file and a file that receives a
// secret.
func tracked(t *testing.T, local string) *project {
	t.Helper()
	t.Setenv("LAZY_TOKEN", theSecret)
	c, h := testkit.Daemon(t, "")
	p := &project{t: t, c: c, home: h, dir: testkit.Dir(t)}
	p.git("init", "-q")
	if local != "" {
		p.write("lazydev.local.yaml", local)
	}
	p.workspace("      - { target: secret.env, set: { TOKEN: \"${env.LAZY_TOKEN}\", PLAIN: 1 } }\n")
	return p
}

func TestWarningAboutALocalFileThatGitSees(t *testing.T) {
	p := tracked(t, "services: {}\n")
	local := p.path("lazydev.local.yaml")
	expect := func(want string) {
		t.Helper()
		got := p.warnings()
		if want == "" && strings.Contains(got, "lazydev.local.yaml") || !strings.Contains(got, want) {
			t.Errorf("the warnings are %q, want %q", got, want)
		}
	}
	expect("git does not ignore " + local + ", which is for your own values and can have secrets. Add *.local.yaml to .gitignore, or it can end up in a commit")
	p.git("add", "lazydev.local.yaml")
	expect("git tracks " + local + ", which is for your own values")
	p.git("rm", "-q", "--cached", "lazydev.local.yaml")
	p.write(".gitignore", "*.local.yaml\n")
	expect("")

	// One that appears while the daemon runs is seen without a command.
	p.write(".gitignore", "")
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	expect("")
	p.write("lazydev.local.yaml", "{}\n")
	list, err := p.c.Workspaces(t.Context())
	if err != nil || !strings.Contains(strings.Join(list[0].Warnings, "\n"), "git does not ignore "+local) {
		t.Errorf("%+v, %v", list, err)
	}
}

func TestASecretIsNotWrittenInAFileThatGitTracks(t *testing.T) {
	p := tracked(t, "")
	p.write("secret.env", "TOKEN=\nPLAIN=0\n")
	p.git("add", "secret.env")
	const reason = "secret.env would receive a secret (TOKEN), and git tracks this file, so a commit could take it. " +
		"Take it out of git with git rm --cached and add it to .gitignore, or tell git to leave your changes out: git update-index --skip-worktree secret.env"
	if warnings := p.warnings(); !strings.Contains(warnings, "orders cannot start: "+reason) {
		t.Errorf("the warnings are %s", warnings)
	}
	if got := p.fails(); got != reason {
		t.Errorf("got %s", got)
	}
	p.expect("secret.env", "TOKEN=\nPLAIN=0\n")

	// Git leaves the changes of such a file out of every commit.
	p.git("update-index", "--skip-worktree", "secret.env")
	p.start()
	p.expect("secret.env", "TOKEN="+theSecret+"\nPLAIN=1\n")

	// Somebody adds it to git again while the service runs. A restart would write
	// it, so the service goes on as it is.
	p.git("update-index", "--no-skip-worktree", "secret.env")
	if warnings := p.warnings(); !strings.Contains(warnings, "orders: A SECRET CAN END UP IN A COMMIT. LazyDev writes TOKEN in secret.env, and git tracks it. Take it out of git with git rm --cached") {
		t.Errorf("the warnings are %s", warnings)
	}
	result, err := p.c.Restart(t.Context(), p.ws.ID, "orders")
	if err != nil || len(result.Failures) != 1 || !strings.HasPrefix(result.Failures[0].Message, "not restarted: secret.env would receive a secret") {
		t.Fatalf("%+v, %v", result.Failures, err)
	}
	if orders := service(t, result.Workspace, "orders"); orders.State != api.StateRunning {
		t.Errorf("orders is %s", orders.State)
	}
}

func TestASecretInAFileThatGitDoesNotIgnore(t *testing.T) {
	p := tracked(t, "")
	p.start()
	if warnings := p.warnings(); !strings.Contains(warnings, "orders: A SECRET CAN END UP IN A COMMIT. LazyDev writes TOKEN in secret.env, and git does not ignore it") ||
		strings.Contains(warnings, theSecret) {
		t.Errorf("the warnings are %s", warnings)
	}
	// Nobody else reads a new file with a secret.
	if info, err := os.Stat(p.path("secret.env")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	p.write(".gitignore", "*.env\n")
	if warnings := p.warnings(); strings.Contains(warnings, "SECRET") {
		t.Errorf("the warnings are %s", warnings)
	}
}

// An older version, or a copy from another machine, may have left files that
// others can read.
func TestTheHomeIsForItsOwnerOnly(t *testing.T) {
	dir := testkit.Home(t)
	h := home.Home{Dir: dir}
	var old []string
	for _, name := range []string{"daemon.log", "recents.json", "logs/shop.a/1", "choices/shop.json", "files/out-1/original", "run/x.json", "seeds/y"} {
		path := testkit.Write(t, filepath.Join(dir, name), "{}")
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		old = append(old, path)
	}
	other := testkit.Write(t, filepath.Join(dir, "notes.txt"), "not from LazyDev")
	t.Setenv("LAZY_TOKEN", theSecret)
	c, _ := testkit.Daemon(t, dir)
	ws := open(t, c, "services: { a: { command: echo $TOKEN; sleep 1000, env: { TOKEN: \"${env.LAZY_TOKEN}\" }, files: [{ target: a.txt, content: \"${env.LAZY_TOKEN}\" }] } }\n")
	launch(t, c, ws)
	for _, path := range old {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm() != 0o600 {
			t.Errorf("%s has the mode %o", path, info.Mode().Perm())
		}
	}
	err := filepath.WalkDir(h.Dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == other {
			return err
		}
		info, err := entry.Info()
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("others can open %s, whose mode is %o", path, info.Mode().Perm())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(other); info.Mode().Perm() != 0o644 {
		t.Errorf("a file of somebody else has the mode %o", info.Mode().Perm())
	}
}
