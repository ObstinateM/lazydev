package daemon_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// project is a workspace whose service orders writes files. billing only
// exists to have an address.
type project struct {
	t    *testing.T
	c    *client.Client
	home home.Home
	dir  string
	ws   api.Workspace
}

const billingService = `  billing:
    command: sleep 1000
    port: 3002
    remotes: { int: https://b.int/v1, dev: https://b.dev }
`

// newProject writes the workspace file and opens it. files is the list of the
// service orders, which says in runs how often it started.
func newProject(t *testing.T, files string) *project {
	t.Helper()
	c, h := testkit.Daemon(t, "")
	return newProjectIn(t, c, h, files)
}

func newProjectIn(t *testing.T, c *client.Client, h home.Home, files string) *project {
	t.Helper()
	p := &project{t: t, c: c, home: h, dir: testkit.Dir(t)}
	p.workspace(files)
	return p
}

// workspace changes the workspace file and reads it again.
func (p *project) workspace(files string) {
	p.t.Helper()
	p.write("lazydev.yaml", "services:\n"+billingService+
		"  orders:\n    command: echo run >> runs; sleep 1000\n    files:\n"+files)
	ws, err := p.c.Open(p.t.Context(), api.OpenRequest{Dir: p.dir})
	if err != nil {
		p.t.Fatal(err)
	}
	p.ws = ws
}

func (p *project) write(name, content string) string {
	p.t.Helper()
	return testkit.Write(p.t, p.path(name), content)
}

func (p *project) path(name string) string { return filepath.Join(p.dir, name) }

func (p *project) mode(mode string) {
	p.t.Helper()
	setMode(p.t, p.c, p.ws, mode, "billing")
}

// start stops orders and starts it again, as a person who changed something.
func (p *project) start() api.Service {
	p.t.Helper()
	return service(p.t, restart(p.t, p.c, p.ws, "orders"), "orders")
}

// fails starts orders, which must not run, and returns the reason.
func (p *project) fails() string {
	p.t.Helper()
	runs := testkit.Read(p.path("runs"))
	result, err := p.c.Up(p.t.Context(), p.ws.ID, "orders")
	if err != nil {
		p.t.Fatal(err)
	}
	if len(result.Failures) != 1 || result.Failures[0].Service != "orders" {
		p.t.Fatalf("failures = %+v", result.Failures)
	}
	if now := testkit.Read(p.path("runs")); now != runs {
		p.t.Errorf("the service ran")
	}
	return result.Failures[0].Message
}

func (p *project) expect(name, want string) {
	p.t.Helper()
	content, err := os.ReadFile(p.path(name))
	if err != nil || string(content) != want {
		p.t.Errorf("%s = %q, %v\nwant %q", name, content, err, want)
	}
}

func (p *project) file(target string) api.File {
	p.t.Helper()
	ws, err := p.c.Workspace(p.t.Context(), p.ws.ID)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, f := range service(p.t, ws, "orders").Files {
		if f.Target == target {
			return f
		}
	}
	p.t.Fatalf("no file %s", target)
	return api.File{}
}

func (p *project) expectState(target string, want api.FileState) {
	p.t.Helper()
	if got := p.file(target).State; got != want {
		p.t.Errorf("%s is %s, want %s", target, got, want)
	}
}

// warnings reads the workspace again, as each command does.
func (p *project) warnings() string {
	p.t.Helper()
	return strings.Join(reopen(p.t, p.c, p.ws, "").Warnings, "\n")
}

// restore asks for the originals, and returns the only answer.
func (p *project) restore(force bool, want api.RestoreOutcome) api.RestoredFile {
	p.t.Helper()
	result, err := p.c.Restore(p.t.Context(), p.ws.ID, api.RestoreRequest{Services: []string{"orders"}, Force: force})
	if err != nil || len(result.Files) != 1 {
		p.t.Fatalf("%+v, %v", result, err)
	}
	if result.Files[0].Outcome != want {
		p.t.Errorf("outcome %+v, want %s", result.Files[0], want)
	}
	return result.Files[0]
}

// git runs a git command that depends on no configuration of the machine.
func (p *project) git(args ...string) {
	p.t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		p.t.Skip("git is missing")
	}
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		p.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

const (
	envFile      = "      - { target: .env, set: { BILLING_URL: \"${billing.url}\" } }\n"
	templateFile = "      - { target: out.ts, template: out.tmpl }\n"
)

// The layout that the Angular command line gives to a project.
func TestAngularProject(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, "")
	p := &project{t: t, c: c, home: h, dir: testkit.Dir(t)}
	p.write("lazydev.yaml", "services:\n"+billingService+`  web:
    path: apps/web
    command: cat src/environments/environment.development.ts > served; sleep 1000
    files:
      - target: src/environments/environment.development.ts
        template: environment.lazydev.ts.tmpl
`)
	angular := p.write("apps/web/angular.json", `{
  "$schema": "./node_modules/@angular/cli/lib/config/schema.json",
  "version": 1,
  "projects": { "web": { "architect": { "build": { "configurations": { "development": {
    "fileReplacements": [
      { "replace": "src/environments/environment.ts", "with": "src/environments/environment.development.ts" }
    ]
  } } } } } }
}
`)
	const generated = "apps/web/src/environments/environment.development.ts"
	p.write("apps/web/src/environments/environment.ts", "export const environment = { production: true, billingUrl: '/api/billing' };\n")
	p.write(generated, "export const environment = { production: false, billingUrl: 'http://localhost:1' };\n")
	p.write("apps/web/environment.lazydev.ts.tmpl", `// Written by LazyDev, edit environment.lazydev.ts.tmpl instead.
export const environment = {
  production: false,
  billingUrl: '${billing.url}',
  invoice: (id: string) => `+"`$${environment.billingUrl}/invoices/$${id}`"+`,
};
`)
	want := func(url string) string {
		return `// Written by LazyDev, edit environment.lazydev.ts.tmpl instead.
export const environment = {
  production: false,
  billingUrl: '` + url + `',
  invoice: (id: string) => ` + "`${environment.billingUrl}/invoices/${id}`" + `,
};
`
	}
	before := testkit.Read(angular)
	var err error
	if p.ws, err = c.Open(t.Context(), api.OpenRequest{Dir: p.dir}); err != nil {
		t.Fatal(err)
	}
	mustUp(t, c, p.ws, "web")
	p.expect(generated, want("http://localhost:3002"))
	p.mode("int")
	restart(t, c, p.ws, "web")
	p.expect(generated, want("https://b.int/v1"))
	// The file was there before the command began.
	testkit.WaitFor(t, "the second run", func() bool {
		return strings.Contains(testkit.Read(p.path("apps/web/served")), "https://b.int/v1")
	})
	p.expect("apps/web/src/environments/environment.ts", "export const environment = { production: true, billingUrl: '/api/billing' };\n")
	if testkit.Read(angular) != before {
		t.Error("angular.json changed")
	}
}

func TestContentOfTheWorkspaceFile(t *testing.T) {
	t.Parallel()
	p := newProject(t, `      - target: new/folder/app.ini
        content: |
          [billing]
          url = ${billing.url}
          port = ${billing.port}
          raw = $${HOME}
`)
	p.start()
	p.expect("new/folder/app.ini", "[billing]\nurl = http://localhost:3002\nport = 3002\nraw = ${HOME}\n")
	p.mode("int")
	p.start()
	p.expect("new/folder/app.ini", "[billing]\nurl = https://b.int/v1\nport = 443\nraw = ${HOME}\n")
	p.expectState("new/folder/app.ini", api.FileGenerated)
	p.restore(false, api.OutcomeRemoved)
	if _, err := os.Stat(p.path("new/folder/app.ini")); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}
	p.expectState("new/folder/app.ini", api.FileUntouched)
}

func TestTemplateKeepsItsBytes(t *testing.T) {
	t.Parallel()
	p := newProject(t, templateFile)
	p.write("out.tmpl", "\ufeffa\r\n\xff ${billing.url} $1 $$ }\r\nno newline at the end")
	p.start()
	p.expect("out.ts", "\ufeffa\r\n\xff http://localhost:3002 $1 $$ }\r\nno newline at the end")
}

func TestRestoreGivesTheOriginalBack(t *testing.T) {
	t.Parallel()
	p := newProject(t, envFile)
	const original = "# mine\nBILLING_URL=http://mine\nSECRET=s3cret"
	path := p.write(".env", original)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	p.expectState(".env", api.FileUntouched)
	for _, mode := range []string{"local", "int", "dev"} {
		p.mode(mode)
		p.start()
	}
	p.expect(".env", "# mine\nBILLING_URL=https://b.dev\nSECRET=s3cret")
	p.expectState(".env", api.FileGenerated)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
		t.Errorf("the rights became %o", info.Mode().Perm())
	}

	// The copy is in the home of LazyDev, and nobody else can read it.
	found := false
	_ = filepath.WalkDir(p.home.Files(), func(path string, entry fs.DirEntry, _ error) error {
		info, _ := entry.Info()
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has the rights %o", path, info.Mode().Perm())
		}
		content, _ := os.ReadFile(path)
		found = found || string(content) == original
		return nil
	})
	if !found {
		t.Error("no copy of the original")
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	restored := p.restore(false, api.OutcomeRestored)
	if !restored.Running || restored.Copy != "" || restored.Path != path {
		t.Errorf("unexpected answer: %+v", restored)
	}
	p.expect(".env", original)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
		t.Errorf("the original had the rights 640, the restored one has %o", info.Mode().Perm())
	}
	p.expectState(".env", api.FileUntouched)

	result, err := p.c.Restore(t.Context(), p.ws.ID, api.RestoreRequest{})
	if err != nil || len(result.Files) != 0 {
		t.Errorf("a second restore did something: %+v, %v", result, err)
	}
	// The next start begins again.
	p.start()
	p.restore(false, api.OutcomeRestored)
	p.expect(".env", original)
}

// What a person adds to a file that LazyDev changes is theirs.
func TestEditsSurviveSet(t *testing.T) {
	t.Parallel()
	p := newProject(t, envFile)
	p.write(".env", "A=1\n")
	p.start()
	p.write(".env", testkit.Read(p.path(".env"))+"\nMINE=1\n")
	p.expectState(".env", api.FileEdited)
	p.mode("int")
	p.start()
	p.mode("dev")
	p.start()
	const edited = "A=1\nBILLING_URL=https://b.dev\nMINE=1\n"
	p.expect(".env", edited)
	// LazyDev wrote the file last, but the original does not have MINE.
	p.expectState(".env", api.FileEdited)

	if refused := p.restore(false, api.OutcomeEdited); refused.Message == "" {
		t.Error("the refusal has no reason")
	}
	p.expect(".env", edited)
	done := p.restore(true, api.OutcomeRestored)
	p.expect(".env", "A=1\n")
	if content, _ := os.ReadFile(done.Copy); string(content) != edited {
		t.Errorf("the copy %s has %q", done.Copy, content)
	}
}

// An editor can save the file while LazyDev prepares the next one. No lock
// exists between the two, so a few microseconds stay, which the test accepts.
// Without any care, several lines are lost.
func TestLinesAddedDuringAStartAreKept(t *testing.T) {
	t.Parallel()
	p := newProject(t, envFile)
	path := p.write(".env", "A=1\n")
	p.start()
	stop, written := make(chan struct{}), make(chan int)
	go func() {
		for n := 0; ; {
			select {
			case <-stop:
				written <- n
				return
			case <-time.After(40 * time.Millisecond):
			}
			if file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0); err == nil {
				fmt.Fprintf(file, "LINE_%d=1\n", n)
				file.Close()
				n++
			}
		}
	}()
	for i := range 25 {
		p.mode([]string{"int", "dev"}[i%2])
		// A start may give up, but it must not lose anything.
		if _, err := p.c.Restart(t.Context(), p.ws.ID, "orders"); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	lines, content := <-written, testkit.Read(path)+"\n"
	lost := 0
	for i := range lines {
		if !strings.Contains(content, fmt.Sprintf("LINE_%d=1\n", i)) {
			lost++
		}
	}
	if lines < 10 || lost > 1 {
		t.Errorf("%d of %d lines are lost", lost, lines)
	}
}

func TestEditsOfAGeneratedFileAreKeptInACopy(t *testing.T) {
	t.Parallel()
	p := newProject(t, templateFile)
	p.write("out.tmpl", "url = ${billing.url}\n")
	p.write("out.ts", "original\n")
	p.start()
	if strings.Contains(p.warnings(), "replaced") {
		t.Errorf("a warning without a reason: %s", p.warnings())
	}
	p.write("out.ts", "url = by hand\n")
	p.expectState("out.ts", api.FileEdited)
	p.start()
	p.expect("out.ts", "url = http://localhost:3002\n")
	p.expectState("out.ts", api.FileGenerated)

	warning := p.warnings()
	_, after, found := strings.Cut(warning, "A copy is in ")
	kept, _, _ := strings.Cut(after, ". To change")
	if content, err := os.ReadFile(kept); !found || string(content) != "url = by hand\n" || !strings.Contains(warning, p.path("out.tmpl")) {
		t.Errorf("warning %q, copy %q, %v", warning, content, err)
	}
	// The warning is about the last start only.
	p.start()
	if strings.Contains(p.warnings(), "replaced") {
		t.Errorf("the warning stays: %s", p.warnings())
	}
	p.restore(false, api.OutcomeRestored)
	p.expect("out.ts", "original\n")
}

// After `git checkout` or an undo in the editor, the original is simply there
// again.
func TestOriginalThatIsBackIsNoEdit(t *testing.T) {
	t.Parallel()
	p := newProject(t, templateFile)
	p.write("out.tmpl", "${billing.url}")
	p.write("out.ts", "original\n")
	p.start()
	p.write("out.ts", "original\n")
	p.expectState("out.ts", api.FileUntouched)
	p.start()
	p.expect("out.ts", "http://localhost:3002")
	if strings.Contains(p.warnings(), "replaced") {
		t.Errorf("unexpected warning: %s", p.warnings())
	}
	p.restore(false, api.OutcomeRestored)
	p.expect("out.ts", "original\n")
}

// A pull brings a new version of the file. Restoring the one before it would
// undo the work of a colleague.
func TestNewVersionFromGitIsTheNewOriginal(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, files, target, wrote string }{
		{"template", templateFile, "out.ts", "http://localhost:3002"},
		{"set", envFile, ".env", "V=2\nBILLING_URL=http://localhost:3002\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProject(t, test.files)
			p.write("out.tmpl", "${billing.url}")
			p.write(test.target, "V=1\n")
			p.git("init", "-q")
			p.git("add", ".")
			p.git("commit", "-qm", "one")
			p.start()
			p.write(test.target, "V=2\n")
			p.git("commit", "-qam", "two")
			p.start()
			p.expect(test.target, test.wrote)
			p.expectState(test.target, api.FileGenerated)
			if strings.Contains(p.warnings(), "replaced") {
				t.Errorf("unexpected warning: %s", p.warnings())
			}
			p.restore(false, api.OutcomeRestored)
			p.expect(test.target, "V=2\n")
		})
	}
}

func TestFileThatDisappears(t *testing.T) {
	t.Parallel()
	p := newProject(t, envFile)
	path := p.write(".env", "A=1\n")
	p.start()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	p.expectState(".env", api.FileDeleted)
	p.start()
	p.expect(".env", "BILLING_URL=http://localhost:3002\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	p.restore(false, api.OutcomeRestored)
	p.expect(".env", "A=1\n")
}

// A watcher must not wake up for nothing, and it must never see half a file.
func TestFileIsReplacedInOneStepAndOnlyWhenItChanges(t *testing.T) {
	t.Parallel()
	p := newProject(t, templateFile)
	p.write("out.tmpl", strings.Repeat("${billing.url}\n", 20000))
	p.start()
	first, err := os.Stat(p.path("out.ts"))
	if err != nil {
		t.Fatal(err)
	}
	p.start()
	if same, _ := os.Stat(p.path("out.ts")); !os.SameFile(first, same) || !same.ModTime().Equal(first.ModTime()) {
		t.Error("a file with the same content was written again")
	}

	stop, watched := make(chan struct{}), make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				watched <- ""
				return
			default:
			}
			if content, err := os.ReadFile(p.path("out.ts")); err != nil || strings.Count(string(content), "\n") != 20000 {
				watched <- fmt.Sprintf("%d lines, %v", strings.Count(string(content), "\n"), err)
				return
			}
		}
	}()
	for i := range 20 {
		p.mode([]string{"int", "dev"}[i%2])
		p.start()
	}
	close(stop)
	if problem := <-watched; problem != "" {
		t.Errorf("a reader saw %s", problem)
	}
	entries, _ := os.ReadDir(p.dir)
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "lazydev-tmp") {
			t.Errorf("%s is left", entry.Name())
		}
	}
}

func TestLinks(t *testing.T) {
	t.Parallel()
	link := func(to, at string) {
		t.Helper()
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("inside the service", func(t *testing.T) {
		p := newProject(t, envFile)
		p.write("config/real.env", "A=1\n")
		link("config/real.env", p.path(".env"))
		p.start()
		p.expect("config/real.env", "A=1\nBILLING_URL=http://localhost:3002\n")
		if to, err := os.Readlink(p.path(".env")); to != "config/real.env" {
			t.Errorf("the link was replaced: %s, %v", to, err)
		}
		p.restore(false, api.OutcomeRestored)
		p.expect("config/real.env", "A=1\n")
	})
	t.Run("out of the service", func(t *testing.T) {
		outside := filepath.Join(testkit.Dir(t), "other.env")
		testkit.Write(t, outside, "A=1\n")
		p := newProject(t, envFile)
		link(outside, p.path(".env"))
		if reason := p.fails(); !strings.Contains(reason, p.path(".env")+" leads to "+outside+", which is outside the folder of the service") {
			t.Error(reason)
		}
		if testkit.Read(outside) != "A=1" {
			t.Error("a file outside of the service changed")
		}
	})
	t.Run("folder out of the service", func(t *testing.T) {
		outside := testkit.Dir(t)
		p := newProject(t, "      - { target: config/new/app.json, set: { a: 1 } }\n")
		link(outside, p.path("config"))
		if reason := p.fails(); !strings.Contains(reason, "which is outside the folder of the service") {
			t.Error(reason)
		}
		if entries, _ := os.ReadDir(outside); len(entries) > 0 {
			t.Errorf("something was created outside of the service: %v", entries)
		}
	})
	t.Run("to nothing", func(t *testing.T) {
		p := newProject(t, envFile)
		link("gone.env", p.path(".env"))
		if reason := p.fails(); !strings.Contains(reason, "which leads nowhere") {
			t.Error(reason)
		}
	})
	t.Run("service behind a link", func(t *testing.T) {
		real := testkit.Dir(t)
		c, h := testkit.Daemon(t, "")
		p := &project{t: t, c: c, home: h, dir: testkit.Dir(t)}
		link(real, p.path("apps"))
		p.write("lazydev.yaml", "services:\n  orders: { path: apps, command: sleep 1000, files: [{ target: .env, set: { A: 1 } }] }\n")
		ws, err := c.Open(t.Context(), api.OpenRequest{Dir: p.dir})
		if err != nil {
			t.Fatal(err)
		}
		mustUp(t, c, ws)
		if got := testkit.Read(filepath.Join(real, ".env")); got != "A=1" {
			t.Errorf("got %q", got)
		}
	})
}

// Each of these is an error of the start. It names the file, the service does
// not run, and nothing in the project changes.
func TestStartThatCannotWriteItsFiles(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can read and write everything")
	}
	var unlock []func() // before the folders of the test are removed
	chmod := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		unlock = append(unlock, func() { _ = os.Chmod(path, 0o755) })
	}
	for _, test := range []struct {
		name, files string
		prepare     func(p *project)
		want        string
	}{
		{"missing template", templateFile, func(p *project) {}, "the template DIR/out.tmpl does not exist"},
		{"unreadable template", templateFile, func(p *project) { chmod(p.write("out.tmpl", "x"), 0) },
			"cannot read the template: open DIR/out.tmpl: permission denied"},
		{"unreadable target", envFile, func(p *project) { chmod(p.write(".env", "x"), 0) }, "cannot read DIR/.env: permission denied"},
		{"read-only target", envFile, func(p *project) { chmod(p.write(".env", "x"), 0o444) }, "cannot write DIR/.env: permission denied"},
		{"read-only folder", "      - { target: sub/.env, set: { A: 1 } }\n", func(p *project) {
			p.write("sub/other", "x")
			chmod(p.path("sub"), 0o555)
		}, "cannot write .env in the folder DIR/sub: permission denied"},
		{"target that is a folder", envFile, func(p *project) { p.write(".env/file", "x") }, "DIR/.env is a folder, not a file"},
		{"file in the place of a folder", "      - { target: sub/.env, set: { A: 1 } }\n", func(p *project) { p.write("sub", "x") }, "DIR/sub/.env"},
		// The first file could be written, but a half that changed would surprise.
		{"second file", "      - { target: a.env, set: { A: 1 } }\n      - { target: b.json, set: { a: 1 } }\n", func(p *project) {
			p.write("a.env", "Z=1\n")
			p.write("b.json", "{")
		}, "DIR/b.json:1:2: it is not valid JSON"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProject(t, test.files)
			test.prepare(p)
			t.Cleanup(func() {
				for _, act := range unlock {
					act()
				}
			})
			want := strings.ReplaceAll(test.want, "DIR", p.dir)
			if reason := p.fails(); !strings.Contains(reason, want) {
				t.Errorf("got  %s\nwant %s", reason, want)
			}
			if test.name == "second file" {
				p.expect("a.env", "Z=1\n")
			}
			// The state says it too, once.
			if got := strings.Count(p.warnings(), want) + strings.Count(service(t, reopen(t, p.c, p.ws, ""), "orders").Error, want); got != 1 {
				t.Errorf("the reason is told %d times: %s", got, p.warnings())
			}
		})
	}
}

// Without a copy of the original, LazyDev must not touch it.
func TestNothingChangesWhenTheCopyCannotBeKept(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	p := newProject(t, envFile)
	p.write(".env", "A=1\n")
	if err := os.Chmod(p.home.Files(), 0o500); err != nil {
		t.Fatal(err)
	}
	if reason := p.fails(); !strings.Contains(reason, "cannot keep a copy of "+p.path(".env")+", so it stays as it is") {
		t.Error(reason)
	}
	p.expect(".env", "A=1\n")
	if err := os.Chmod(p.home.Files(), 0o700); err != nil {
		t.Fatal(err)
	}
	p.start()
	p.expect(".env", "A=1\nBILLING_URL=http://localhost:3002\n")
}

// The copies are what is left when the rest goes wrong, so a damaged one is
// never given back.
func TestDamagedCopyIsNotRestored(t *testing.T) {
	t.Parallel()
	p := newProject(t, envFile)
	p.write(".env", "A=1\n")
	p.start()
	copies, _ := filepath.Glob(filepath.Join(p.home.Files(), "*", "*.env"))
	if len(copies) != 1 {
		t.Fatalf("copies: %v", copies)
	}
	testkit.Write(t, copies[0], "")
	failed := p.restore(false, api.OutcomeFailed)
	if !strings.Contains(failed.Message, "missing or damaged in "+filepath.Dir(copies[0])) {
		t.Error(failed.Message)
	}
	p.expect(".env", "A=1\nBILLING_URL=http://localhost:3002\n")
}

func TestOriginalsOutliveTheDaemonAndTheList(t *testing.T) {
	t.Parallel()
	dir := testkit.Home(t)
	var p *project
	t.Run("first daemon", func(t *testing.T) {
		c, h := testkit.Daemon(t, dir)
		p = &project{c: c, home: h, dir: filepath.Join(dir, "project")}
		p.t = t
		p.write(".env", "A=1\n")
		p.workspace(envFile)
		p.start()
		succeeds(t)(c.Down(t.Context(), p.ws.ID))
		if _, err := c.Forget(t.Context(), api.OpenRequest{Dir: p.dir}); err != nil {
			t.Fatal(err)
		}
		p.expect(".env", "A=1\nBILLING_URL=http://localhost:3002\n")
	})
	c, _ := testkit.Daemon(t, dir)
	p.t, p.c = t, c
	p.workspace(envFile)
	p.expectState(".env", api.FileGenerated)
	p.restore(false, api.OutcomeRestored)
	p.expect(".env", "A=1\n")
}

// The daemon can die between its note about a file and the file itself, or the
// other way round.
func TestCrashBetweenTwoSteps(t *testing.T) {
	t.Parallel()
	dir := testkit.Home(t)
	project := &project{home: home.Home{Dir: dir}, dir: filepath.Join(dir, "project")}
	record := func() string {
		t.Helper()
		found, _ := filepath.Glob(filepath.Join(project.home.Files(), "*", "record.json"))
		if len(found) != 1 {
			t.Fatalf("records: %v", found)
		}
		return found[0]
	}
	daemon := func(name string, act func()) {
		t.Run(name, func(t *testing.T) {
			project.c, _ = testkit.Daemon(t, dir)
			project.t = t
			project.workspace(templateFile)
			act()
		})
	}
	const original, local, remote = "original\n", "http://localhost:3002", "https://b.int/v1"
	project.t = t
	project.write("out.tmpl", "${billing.url}")
	project.write("out.ts", original)
	daemon("first start", func() { project.start() })
	daemon("second start", func() { project.mode("int"); project.start() })

	// The note was saved, and the file still has what the run before it wrote.
	project.write("out.ts", local)
	project.write(".out.ts.lazydev-tmp", "half of")
	daemon("after a crash before the file", func() {
		project.expectState("out.ts", api.FileGenerated)
		project.start()
		project.expect("out.ts", remote)
		if strings.Contains(project.warnings(), "replaced") {
			t.Errorf("LazyDev takes its own content for an edit: %s", project.warnings())
		}
		if _, err := os.Stat(project.path(".out.ts.lazydev-tmp")); !os.IsNotExist(err) {
			t.Errorf("the temporary file is left: %v", err)
		}
	})

	// The original is back, and the note still says that the file is generated.
	project.write("out.ts", original)
	daemon("after a crash during a restore", func() {
		project.expectState("out.ts", api.FileUntouched)
		project.start()
		project.restore(false, api.OutcomeRestored)
		project.expect("out.ts", original)
		project.start()
	})

	// A note that cannot be read must not stop the daemon, and the copies stay.
	copies := filepath.Dir(record())
	testkit.Write(t, record(), "{")
	daemon("after a damaged note", func() {
		project.expectState("out.ts", api.FileUntouched)
		kept, _ := filepath.Glob(filepath.Join(copies, "*.ts"))
		if !slices.ContainsFunc(kept, func(path string) bool { return testkit.Read(path) == "original" }) {
			t.Errorf("the copy of the original is gone, %v are left", kept)
		}
	})
}

func TestMistakesOfATemplate(t *testing.T) {
	t.Parallel()
	p := newProject(t, templateFile)
	template := p.write("out.tmpl", "é = `${biling.url}`;\n\n  x = `${name}`, `$${name}`;\r\n  y = `${billing.uri}`;\n")
	reason := p.fails()
	if want := template + `:1:6: ${biling.url}, but no service is named "biling". The services are: billing, orders. For this exact text, write $${biling.url}. Did you mean "billing"?` +
		"\n" + template + ":3:8: ${name} is not a reference such as ${billing.url}. For this exact text, write $${name}" +
		"\n" + template + `:4:8: ${billing.uri}, but the fields of a service are: url, host, port. For this exact text, write $${billing.uri}. Did you mean "url"?`; reason != want {
		t.Errorf("got  %s\nwant %s", reason, want)
	}
	p.write("out.tmpl", strings.Repeat("${a} ", 12)+"${")
	if reason = p.fails(); strings.Count(reason, "${a} is not a reference") != 10 || !strings.HasSuffix(reason, "\nand 3 more") {
		t.Errorf("got %s", reason)
	}
	if _, err := os.Stat(p.path("out.ts")); !os.IsNotExist(err) {
		t.Errorf("the file exists: %v", err)
	}
}

// A service that runs goes on when it could not start again.
func TestRestartThatCannotWriteLeavesTheServiceRunning(t *testing.T) {
	t.Parallel()
	p := newProject(t, "      - { target: a.json, set: { url: \"${billing.url}\" } }\n")
	pid := *p.start().PID
	for name, prepare := range map[string]struct {
		do   func()
		want string
	}{
		"value": {func() { p.mode("off") }, "not restarted: url in a.json has no value, because billing is off"},
		"file":  {func() { p.mode("int"); p.write("a.json", "{") }, "not restarted: " + p.path("a.json") + ":1:2: it is not valid JSON"},
	} {
		prepare.do()
		result, err := p.c.Restart(t.Context(), p.ws.ID, "orders")
		if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, prepare.want) {
			t.Errorf("%s: %+v, %v", name, result.Failures, err)
		}
		if now := service(t, result.Workspace, "orders"); now.PID == nil || *now.PID != pid {
			t.Errorf("%s: the service stopped: %+v", name, now)
		}
	}
}

func TestOutdatedSeesTheFiles(t *testing.T) {
	t.Parallel()
	both := envFile + templateFile
	p := newProject(t, both)
	p.write("out.tmpl", "fixed")
	p.start()
	expect := func(want ...string) {
		t.Helper()
		ws, err := p.c.Workspace(t.Context(), p.ws.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := service(t, ws, "orders").Outdated; !slices.Equal(got, want) {
			t.Errorf("outdated = %v, want %v", got, want)
		}
	}
	expect()
	p.mode("int")
	expect(".env")
	p.write("out.tmpl", "fixed, and more")
	expect(".env", "out.ts")
	p.mode("local")
	expect("out.ts")
	p.start()
	expect()
	// What somebody writes in the project is not what the service received.
	p.write(".env", "MINE=1\n")
	expect()
	p.workspace(envFile)
	expect("out.ts")
	p.workspace(both + "      - { target: b.env, set: { A: 1 } }\n")
	expect("b.env")
	if err := os.Remove(p.path("out.tmpl")); err != nil {
		t.Fatal(err)
	}
	expect("out.ts", "b.env")
	if warning := "orders cannot start: the template " + p.path("out.tmpl") + " does not exist"; !strings.Contains(p.warnings(), warning) {
		t.Errorf("missing %q in %s", warning, p.warnings())
	}
}

func TestConfigHasTheFiles(t *testing.T) {
	t.Parallel()
	p := newProject(t, "      - { target: a.json, set: { b.url: \"${billing.url}/x\", c: 1 } }\n"+templateFile)
	p.write("out.tmpl", "${billing.port} ${billing.url} ${billing.url}")
	p.start()
	p.mode("int")
	config, err := p.c.Config(t.Context(), p.ws.ID, "orders")
	if err != nil || len(config.Files) != 2 {
		t.Fatalf("%+v, %v", config, err)
	}
	show := func(f api.ConfigFile) string {
		text := fmt.Sprintf("%s %s %s %s %q %q:", f.Target, f.Path, f.Source, f.State, f.Template, f.Error)
		for _, v := range f.Values {
			text += fmt.Sprintf(" %s=%s(%s)", v.Name, v.Value, v.Source)
			if v.Running != nil {
				text += "<" + *v.Running
			}
		}
		return strings.ReplaceAll(text, p.dir, "DIR")
	}
	if got, want := show(config.Files[0]), `a.json DIR/a.json set generated "" "": b.url=https://b.int/v1/x(${billing.url}/x)<http://localhost:3002/x c=1(1)<1`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got, want := show(config.Files[1]), `out.ts DIR/out.ts template generated "DIR/out.tmpl" "": ${billing.port}=443(${billing.port})<3002 `+
		`${billing.url}=https://b.int/v1(${billing.url})<http://localhost:3002`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// The whole content of a template is known before the start. Set keeps the
	// rest of the target, which may change until then.
	if f := config.Files[1]; f.Content == nil || *f.Content != "443 https://b.int/v1 https://b.int/v1" || config.Files[0].Content != nil {
		t.Errorf("content of %+v", config.Files)
	}

	p.write("a.json", "{")
	p.write("out.tmpl", "${x}")
	p.mode("off")
	config, err = p.c.Config(t.Context(), p.ws.ID, "orders")
	if err != nil {
		t.Fatal(err)
	}
	// The value comes first: without it, the target does not matter yet.
	if f := config.Files[0]; f.Error != "" || !strings.Contains(f.Values[0].Error, "billing is off") {
		t.Errorf("%+v", f)
	}
	if f := config.Files[1]; !strings.Contains(f.Error, "out.tmpl:1:1: ${x} is not a reference") || len(f.Values) != 0 || f.Content != nil {
		t.Errorf("%+v", f)
	}
	p.mode("int")
	if config, err = p.c.Config(t.Context(), p.ws.ID, "orders"); err != nil || !strings.Contains(config.Files[0].Error, "a.json:1:2") {
		t.Errorf("%+v, %v", config.Files[0], err)
	}
}

// A migration finds its database in a file as well as in a variable, so both
// count for what must not run against something remote.
func TestTaskWithARemoteAddressInItsFiles(t *testing.T) {
	t.Parallel()
	for name, file := range map[string]string{
		"set":      `{ target: .env, set: { URL: "${db.url}" } }`,
		"content":  `{ target: db.ini, content: "${db.url}" }`,
		"template": `{ target: db.ini, template: db.tmpl }`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := testkit.Daemon(t, "")
			ws := open(t, c, `services:
  db: { command: sleep 1000, port: 3003, remotes: { int: "postgres://db.int" } }
  migrate: { type: task, command: echo run >> runs, files: [`+file+`] }
  orders: { command: sleep 1000, depends_on: [migrate] }
`)
			dir := filepath.Dir(ws.File)
			testkit.Write(t, filepath.Join(dir, "db.tmpl"), "${db.url}")
			setMode(t, c, ws, "int", "db")
			mustUp(t, c, ws, "orders")
			ws, err := c.Workspace(t.Context(), ws.ID, "migrate")
			if err != nil || !strings.HasPrefix(ws.Services[0].Skipped, "db is remote (int)") {
				t.Errorf("%+v, %v", ws.Services, err)
			}
			if testkit.Read(filepath.Join(dir, "runs")) != "" {
				t.Error("the migration ran")
			}
			// With other files, it is another task.
			setMode(t, c, ws, "", "db")
			mustUp(t, c, ws, "migrate")
			waitState(t, c, ws.ID, "migrate", api.StateDone)
		})
	}
}

func TestTaskRunsAgainWithOtherFiles(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  db: { command: sleep 1000, port: 3003, remotes: { int: "postgres://db.int" } }
  migrate: { type: task, allow_remote: true, command: cat .env >> runs, files: [{ target: .env, set: { URL: "${db.url}" } }] }
  orders: { command: sleep 1000, depends_on: [migrate] }
`)
	runs := filepath.Join(filepath.Dir(ws.File), "runs")
	mustUp(t, c, ws, "orders")
	waitState(t, c, ws.ID, "orders", api.StateRunning)
	restart(t, c, ws, "orders")
	waitState(t, c, ws.ID, "orders", api.StateRunning)
	setMode(t, c, ws, "int", "db")
	restart(t, c, ws, "orders")
	waitState(t, c, ws.ID, "orders", api.StateRunning)
	if got, want := testkit.Read(runs), "URL=http://localhost:3003\nURL=postgres://db.int"; got != want {
		t.Errorf("the task ran with:\n%s\nwant:\n%s", got, want)
	}
}

func TestTwoServicesShareAFile(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  api: { command: sleep 1000, files: [{ target: .env, set: { A: 1, B: 2 } }] }
  worker: { command: sleep 1000, files: [{ target: .env, set: { B: 2, C: 3 } }] }
`)
	path := testkit.Write(t, filepath.Join(filepath.Dir(ws.File), ".env"), "Z=0\n")
	ws = mustUp(t, c, ws)
	for _, name := range []string{"api", "worker"} {
		if s := service(t, ws, name); len(s.Outdated) > 0 || s.Files[0].State != api.FileGenerated {
			t.Errorf("%+v", s)
		}
	}
	lines := strings.Fields(testkit.Read(path))
	slices.Sort(lines)
	if want := []string{"A=1", "B=2", "C=3", "Z=0"}; !slices.Equal(lines, want) {
		t.Errorf("got %v, want %v", lines, want)
	}
	result, err := c.Restore(t.Context(), ws.ID, api.RestoreRequest{})
	if err != nil || len(result.Files) != 1 || result.Files[0].Outcome != api.OutcomeRestored || testkit.Read(path) != "Z=0" {
		t.Errorf("%+v, %v, %s", result, err, testkit.Read(path))
	}
}

func TestGitStates(t *testing.T) {
	t.Parallel()
	list := ""
	for _, name := range []string{"tracked", "hidden", "assumed", "new", "ignored", "[a-z]*", ":odd name", ":!odd ignored"} {
		list += fmt.Sprintf("      - { target: %q, set: { A: 1 }, format: env }\n", name+".conf")
	}
	p := newProject(t, list)
	p.git("init", "-q")
	p.write(".gitignore", "ignored.conf\n:!odd ignored.conf\n")
	for _, name := range []string{"tracked", "hidden", "assumed"} {
		p.write(name+".conf", "Z=1\n")
	}
	p.git("add", "tracked.conf", "hidden.conf", "assumed.conf")
	p.git("commit", "-qm", "one")
	p.git("update-index", "--skip-worktree", "hidden.conf")
	p.git("update-index", "--assume-unchanged", "assumed.conf")

	// Nothing to say before LazyDev changes something.
	if warnings := p.warnings(); warnings != "" {
		t.Errorf("warnings before the first start: %s", warnings)
	}
	for name, want := range map[string]api.GitState{
		"tracked": api.GitTracked, "hidden": api.GitHidden, "assumed": api.GitHidden, "new": api.GitUntracked, "ignored": api.GitIgnored,
		"[a-z]*": api.GitUntracked, ":odd name": api.GitUntracked,
		":!odd ignored": api.GitIgnored,
	} {
		if got := p.file(name + ".conf").Git; got != want {
			t.Errorf("git state of %s = %q, want %q", name, got, want)
		}
	}
	p.start()
	p.expect("tracked.conf", "Z=1\nA=1\n")
	warnings := p.warnings()
	for _, want := range []string{
		"orders: LazyDev writes tracked.conf, which git tracks, so its values can end up in a commit. To put the original back before that: lazydev files restore orders",
		"orders: LazyDev writes new.conf, and git does not ignore it. Add it to .gitignore, or it can end up in a commit",
	} {
		if !strings.Contains(warnings, want) {
			t.Errorf("missing %q in:\n%s", want, warnings)
		}
	}
	if got := strings.Count(warnings, "\n") + 1; got != 4 {
		t.Errorf("%d warnings:\n%s", got, warnings)
	}
	succeeds(t)(p.c.Down(t.Context(), p.ws.ID))
	if !strings.Contains(p.warnings(), "which git tracks") {
		t.Error("the warning ends with the service, although the file stays")
	}
	if _, err := p.c.Restore(t.Context(), p.ws.ID, api.RestoreRequest{}); err != nil {
		t.Fatal(err)
	}
	if warnings := p.warnings(); warnings != "" {
		t.Errorf("warnings after the restore: %s", warnings)
	}
}

// Files that the workspace file does not mention any more can still be
// restored.
func TestFileThatLeftTheWorkspace(t *testing.T) {
	t.Parallel()
	p := newProject(t, envFile+templateFile)
	p.write("out.tmpl", "x")
	p.write(".env", "A=1\n")
	p.start()
	p.workspace(templateFile)
	want := "LazyDev changed " + p.path(".env") + ", and the workspace file does not mention it any more. To put the original back: lazydev files restore"
	if warnings := p.warnings(); !strings.Contains(warnings, want) || strings.Contains(warnings, "out.ts,") {
		t.Errorf("got %s, want %s", warnings, want)
	}
	// A file with a mistake does not say what is in it.
	p.write("lazydev.yaml", "services: [")
	if ws, err := p.c.Open(t.Context(), api.OpenRequest{Dir: p.dir}); err != nil || strings.Contains(strings.Join(ws.Warnings, ""), ".env") {
		t.Errorf("%v, %v", ws.Warnings, err)
	}
	p.workspace(templateFile)
	result, err := p.c.Restore(t.Context(), p.ws.ID, api.RestoreRequest{})
	if err != nil || len(result.Files) != 2 {
		t.Fatalf("%+v, %v", result, err)
	}
	p.expect(".env", "A=1\n")
	if strings.Contains(p.warnings(), ".env") {
		t.Errorf("the warning stays: %s", p.warnings())
	}
}

func TestRestoreOfOneFile(t *testing.T) {
	t.Parallel()
	p := newProject(t, "      - { target: a.env, set: { A: 1 } }\n      - { target: b.env, set: { A: 1 } }\n")
	p.start()
	request := api.RestoreRequest{Services: []string{"orders"}, Target: "./a.env"}
	result, err := p.c.Restore(t.Context(), p.ws.ID, request)
	if err != nil || len(result.Files) != 1 || result.Files[0].Target != "a.env" {
		t.Errorf("%+v, %v", result, err)
	}
	p.expect("b.env", "A=1\n")
	request.Target = "c.env"
	if _, err = p.c.Restore(t.Context(), p.ws.ID, request); err == nil || !strings.Contains(err.Error(), `LazyDev writes no file "c.env" there, its files are: a.env, b.env`) {
		t.Errorf("got %v", err)
	}
	request.Services = []string{"nobody"}
	if _, err = p.c.Restore(t.Context(), p.ws.ID, request); errorCode(err) != api.CodeServiceNotFound {
		t.Errorf("got %v", err)
	}
}

// Old versions must not pile up for ever, and the original is not one of them.
func TestNumberOfCopiesIsLimited(t *testing.T) {
	t.Parallel()
	p := newProject(t, templateFile)
	p.write("out.tmpl", "x")
	p.write("out.ts", "original")
	p.start()
	for i := range 25 {
		p.write("out.ts", fmt.Sprintf("edit %d", i))
		p.start()
	}
	copies, _ := filepath.Glob(filepath.Join(p.home.Files(), "*", "*.ts"))
	if len(copies) != 20 {
		t.Errorf("%d copies are kept", len(copies))
	}
	var kept []string
	for _, path := range copies {
		kept = append(kept, testkit.Read(path))
	}
	if !slices.Contains(kept, "original") || !slices.Contains(kept, "edit 24") || slices.Contains(kept, "edit 0") {
		t.Errorf("the copies are %v", kept)
	}
	p.restore(false, api.OutcomeRestored)
	p.expect("out.ts", "original")
}

// The answer of status has no value of a file, since they can be secrets.
func TestStatusHasNoValueOfAFile(t *testing.T) {
	t.Parallel()
	p := newProject(t, "      - { target: .env, set: { TOKEN: s3cret } }\n")
	p.start()
	ws, err := p.c.Workspace(t.Context(), p.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := json.Marshal(ws); strings.Contains(string(text), "s3cret") {
		t.Errorf("the value is in %s", text)
	}
	if strings.Contains(testkit.Read(p.home.DaemonLog()), "s3cret") {
		t.Error("the value is in the log")
	}
}

// New files get the rights that the user gives to any new file.
func TestRightsOfANewFile(t *testing.T) {
	old := syscall.Umask(0o027)
	defer syscall.Umask(old)
	p := newProject(t, envFile)
	p.start()
	info, err := os.Stat(p.path(".env"))
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("%v, %v", info.Mode(), err)
	}
}

const filesOfConfigs = `      - { target: .env, set: { URL: "${billing.url}" } }
    configs:
      debug:
        files:
          - { target: .env, set: { URL: "${billing.url}", DEBUG: 1 } }
          - { target: debug.json, set: { verbose: true } }
      plain: { files: [] }
`

func (p *project) config(name string) {
	p.t.Helper()
	succeeds(p.t)(p.c.SetConfig(p.t.Context(), p.ws.ID, api.ConfigRequest{Services: []string{"orders"}, Config: name, SwitchOptions: noRestart}))
}

// What a config wrote must not stay when another one takes its place.
func TestConfigsHaveTheirOwnFiles(t *testing.T) {
	t.Parallel()
	p := newProject(t, filesOfConfigs)
	p.write(".env", "A=1\n")
	p.start()
	p.expect(".env", "A=1\nURL=http://localhost:3002\n")

	p.config("debug")
	outdated := func(want ...string) {
		t.Helper()
		if got := service(t, reopen(t, p.c, p.ws, ""), "orders").Outdated; !slices.Equal(got, want) {
			t.Errorf("outdated = %v, want %v", got, want)
		}
	}
	outdated(".env", "debug.json")
	p.start()
	outdated()
	p.expect(".env", "A=1\nURL=http://localhost:3002\nDEBUG=1\n")
	p.expect("debug.json", "{\n  \"verbose\": true\n}\n")

	p.config("default")
	outdated(".env", "debug.json")
	if f := p.file("debug.json"); f.Source != api.SourceOriginal || f.State != api.FileGenerated {
		t.Errorf("%+v", f)
	}
	if s := p.start(); len(s.Files) != 1 || len(s.Outdated) != 0 {
		t.Errorf("files = %+v, outdated = %v", s.Files, s.Outdated)
	}
	p.expect(".env", "A=1\nURL=http://localhost:3002\n")
	if _, err := os.Stat(p.path("debug.json")); !os.IsNotExist(err) {
		t.Errorf("the file of the other config is still there: %v", err)
	}

	p.config("plain")
	p.start()
	p.expect(".env", "A=1\n")
	if strings.Contains(p.warnings(), "any more") {
		t.Errorf("unexpected warning: %s", p.warnings())
	}
}

func TestEditedFileOfAnotherConfigStays(t *testing.T) {
	t.Parallel()
	p := newProject(t, filesOfConfigs)
	p.config("debug")
	p.start()
	const edited = `{ "verbose": true, "mine": 1 }`
	p.write("debug.json", edited)
	p.config("default")
	p.start()
	p.expect("debug.json", edited)
	want := "orders: debug.json can still have values of another config, because somebody changed it since. " +
		"To put the original back: lazydev files restore orders debug.json --yes"
	if !strings.Contains(p.warnings(), want) {
		t.Errorf("missing %q in %s", want, p.warnings())
	}
	result, err := p.c.Restore(t.Context(), p.ws.ID, api.RestoreRequest{Services: []string{"orders"}, Target: "debug.json", Force: true})
	if err != nil || len(result.Files) != 1 || result.Files[0].Outcome != api.OutcomeRemoved || testkit.Read(result.Files[0].Copy) != edited {
		t.Errorf("%+v, %v", result, err)
	}
	if strings.Contains(p.warnings(), "debug.json") {
		t.Errorf("the warning stays: %s", p.warnings())
	}
}

// One service must not take away what another one put in the same file.
func TestConfigsOfServicesThatShareAFile(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  api:
    command: sleep 1000
    files: [{ target: .env, set: { A: 1 } }]
    configs: { plain: { files: [] }, debug: { files: [{ target: .env, set: { A: 1, DEBUG: 1 } }] } }
  worker: { command: sleep 1000, files: [{ target: .env, set: { B: 2 } }] }
`)
	path := testkit.Write(t, filepath.Join(filepath.Dir(ws.File), ".env"), "Z=0\n")
	mustUp(t, c, ws)
	for _, config := range []string{"debug", "plain"} {
		succeeds(t)(c.SetConfig(t.Context(), ws.ID, api.ConfigRequest{Services: []string{"api"}, Config: config, SwitchOptions: noRestart}))
		restart(t, c, ws, "api")
		if got := testkit.Read(path); !strings.Contains(got, "Z=0") || !strings.Contains(got, "B=2") {
			t.Errorf("with %s: %s", config, got)
		}
	}
}
