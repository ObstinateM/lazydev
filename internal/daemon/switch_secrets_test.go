package daemon_test

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// The value that another terminal has is no reason to touch anything, and what
// restarts for a real reason keeps the one of its own terminal.
func TestSwitchFromAnotherTerminal(t *testing.T) {
	t.Setenv("LAZY_TOKEN", "first-terminal")
	s := newStack(t, fmt.Sprintf(`services:
  web: { command: sleep 1000, env: { TOKEN: "${env.LAZY_TOKEN}" }, files: [{ target: web.env, set: { TOKEN: "${env.LAZY_TOKEN}" } }] }
  orders:
    command: 'echo "$TOKEN $BILLING" > orders.seen; exec sleep 1000'
    depends_on: [migrate]
    env: { TOKEN: "${env.LAZY_TOKEN}", BILLING: "${billing.url}" }
  migrate: { type: task, command: echo started >> migrate.runs, env: { TOKEN: "${env.LAZY_TOKEN}" } }
  billing: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: "https://billing.int", dev: "https://billing.dev" } }
`, testkit.FreePort(t)))
	again := func(mode, want string) {
		t.Helper()
		options, err := s.c.Options(t.Context(), s.ws.ID, "billing")
		if err != nil {
			t.Fatal(err)
		}
		for _, option := range options.Mode.Options {
			for _, change := range option.Changes {
				if option.Name == mode && (change.Service == "web" || change.Service == "migrate" || change.Problem != "") {
					t.Errorf("the preview of %s has %+v", mode, change)
				}
			}
		}
		s.expectDid(s.mode(mode, "billing"), want)
		testkit.WaitFor(t, "orders to start again", func() bool {
			return strings.TrimSpace(testkit.Read(s.path("orders.seen"))) == "first-terminal https://billing."+mode
		})
		if web := service(t, s.now(), "web"); runOf(web) != s.runs["web"] || len(web.Outdated) > 0 {
			t.Errorf("web: %+v", web)
		}
		if got := s.starts("migrate"); got != 1 {
			t.Errorf("the task ran %d times", got)
		}
	}
	t.Setenv("LAZY_TOKEN", "second-terminal")
	s.ws = reopen(t, s.c, s.ws, testkit.Read(s.ws.File))
	again("int", "orders restarted, billing stopped")
	if err := os.Unsetenv("LAZY_TOKEN"); err != nil {
		t.Fatal(err)
	}
	s.ws = reopen(t, s.c, s.ws, testkit.Read(s.ws.File))
	again("dev", "orders restarted")
}

// What a switch cannot give to a service leaves the service as it is.
func TestSwitchThatNeedsAMissingVariable(t *testing.T) {
	s := newStack(t, `services:
  orders: { command: 'echo "$TOKEN" > seen; exec sleep 1000', configs: { real: { env: { TOKEN: "${env.LAZY_LATER}" } } } }
  web: { command: sleep 1000, configs: { mocked: { depends_on: [mock] } } }
  mock: { command: sleep 1000, env: { KEY: "${env.LAZY_LATER}" } }
`, "orders", "web")
	const why = "TOKEN has no value, because LAZY_LATER was not set in the terminal that started it"
	result := s.askConfig("real", "orders")
	if got := failures(result); got != "orders still runs with its old configuration, because "+why {
		t.Errorf("the failures are %s", got)
	}
	result = s.askConfig("mocked", "web")
	if got := failures(result); !strings.Contains(got, "mock KEY has no value, because LAZY_LATER is not set in your environment") {
		t.Errorf("the failures are %s", got)
	}
	s.expectChanged("")

	// The service kept its environment, so only a restart from a terminal that has
	// the variable helps.
	t.Setenv("LAZY_LATER", "here-it-is")
	if got := strings.Join(s.now().Warnings, "\n"); !strings.Contains(got, "orders still runs with its old configuration, because "+why+". To try again: lazydev restart orders") {
		t.Errorf("the warnings are %s", got)
	}
	restart(t, s.c, s.ws, "orders")
	testkit.WaitFor(t, "the value", func() bool { return strings.TrimSpace(testkit.Read(s.path("seen"))) == "here-it-is" })
}

// Without a restart too, git has the last word about a file with a secret, and
// nothing shows what the file received.
func TestSwitchWritesASecretWhileTheServiceRuns(t *testing.T) {
	t.Setenv("LAZY_TOKEN", theSecret)
	var daemonLog safeBuffer
	c, h := testkit.Daemon(t, "", func(o *daemon.Options) {
		o.Log = slog.New(slog.NewTextHandler(&daemonLog, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	dir := testkit.Dir(t)
	p := &project{t: t, c: c, home: h, dir: dir}
	p.git("init", "-q")
	const content = `services:
  web:
    command: while true; do echo "has $(cat web.env)"; sleep 0.1; done
    on_change: none
    files: [{ target: web.env, set: { KEY: plain } }]
    configs: { real: { files: [{ target: web.env, set: { KEY: "${env.LAZY_TOKEN}" } }] } }
`
	p.write("lazydev.yaml", content)
	ws, err := c.Open(t.Context(), api.OpenRequest{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	s := &stack{t: t, c: c, ws: ws}
	mustUp(t, c, ws)
	s.mark()
	var answers []string
	see := func(result api.ActionResult) api.ActionResult {
		content, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		answers = append(answers, string(content))
		return result
	}

	// Somebody adds the file to git while the service runs.
	p.git("add", "web.env")
	if got := failures(see(s.askConfig("real", "web"))); !strings.Contains(got, "web still runs with its old configuration, because web.env would receive a secret (KEY), and git tracks this file") {
		t.Errorf("the failures are %s", got)
	}
	p.expect("web.env", "KEY=plain\n")
	// It has no secret yet, so only the reason of the refusal is there, once.
	if got := strings.Join(s.now().Warnings, "\n"); strings.Contains(got, "A SECRET") || strings.Count(got, "would receive a secret") != 1 {
		t.Errorf("the warnings are %s", got)
	}

	p.git("rm", "-q", "--cached", "web.env")
	p.write(".gitignore", "web.env\n")
	s.expectDid(s.fine(see(s.askConfig("real", "web"))), "web updated")
	p.expect("web.env", "KEY="+theSecret+"\n")
	s.expectChanged("")
	testkit.WaitFor(t, "the new line", func() bool {
		return strings.Contains(texts(logs(t, c, ws, api.LogQuery{}).Lines), "has KEY="+api.Mask)
	})

	// The file says something plain again, but the service still has the secret.
	p.write(".gitignore", "")
	s.ws = reopen(t, c, ws, strings.ReplaceAll(content, "${env.LAZY_TOKEN}", "plainer"))
	if got := strings.Join(s.now().Warnings, "\n"); !strings.Contains(got, "A SECRET CAN END UP IN A COMMIT. LazyDev writes KEY in web.env, and git does not ignore it") {
		t.Errorf("the warnings are %s", got)
	}
	if got := shownBy(t, c, s.ws, "web", false)["web.env KEY"]; text(got.Running) != api.Mask || !got.Secret || !got.Changed || got.Value != "plainer" {
		t.Errorf("KEY is %+v, running %s", got, text(got.Running))
	}
	for _, path := range []string{"", "/services/web/config", "/services/web/options", "/logs"} {
		body := testkit.Request(t, h, "GET", "/v1/workspaces/"+ws.ID+path, "")
		content, err := io.ReadAll(body)
		if body.Close(); err != nil || len(content) == 0 {
			t.Fatal(path, err)
		}
		answers = append(answers, string(content))
	}
	for _, answer := range append(answers, daemonLog.String()) {
		if strings.Contains(answer, theSecret) {
			t.Errorf("the secret is in %s", answer)
		}
	}
	err = filepath.WalkDir(h.Dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() && !strings.HasPrefix(path, h.Files()) && strings.Contains(testkit.Read(path), theSecret) {
			t.Errorf("the secret is in %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// An edit of the local file is an edit of the workspace file: it waits for the
// user, also when a switch restarts something else.
func TestSwitchLeavesWhatTheLocalFileChanged(t *testing.T) {
	s := newStack(t, shop(t))
	local := testkit.Write(t, s.path("lazydev.local.yaml"), "services: { mail: { env: { A: mine } }, orders: { config: loud, configs: { loud: { env: { LEVEL: 1 } } } } }\n")
	expect := func(name, want string) {
		t.Helper()
		if got := service(t, s.now(), name); strings.Join(got.Outdated, " ") != want {
			t.Errorf("%s is outdated for %v, want %s", name, got.Outdated, want)
		}
	}
	if s.now().Error != "" {
		t.Fatal(s.now().Error)
	}
	if _, err := s.c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(s.ws.File)}); err != nil {
		t.Fatal(err)
	}
	expect("mail", "A")
	expect("orders", "LEVEL")
	s.expectChanged("")
	s.expectDid(s.mode("int", "billing"), "orders restarted, billing stopped, billing-db stopped")
	expect("mail", "A")
	s.expectChanged("other orders, gone billing, gone billing-db")

	// With a mistake in it, a choice is refused and what runs goes on.
	s.mark()
	testkit.Write(t, local, "services: { mail: { prot: 1 } }\n")
	if ws, err := s.c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(s.ws.File)}); err != nil || !strings.Contains(ws.Error, local) {
		t.Fatal(ws.Error, err)
	}
	_, err := s.c.SetMode(t.Context(), s.ws.ID, api.ModeRequest{Services: []string{"billing"}, Mode: "staging", SwitchOptions: patient()})
	if errorCode(err) != api.CodeInvalidWorkspace || !strings.Contains(err.Error(), local+":1:21") {
		t.Errorf("got %v", err)
	}
	s.expectChanged("")
}
