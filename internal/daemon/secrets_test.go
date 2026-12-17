package daemon_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// theSecret is in no message, log or file that LazyDev makes for a person.
const theSecret = "not-a-real-secret"

// safeBuffer is a log of the daemon that a test can read at any time.
type safeBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *safeBuffer) Write(line []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(line)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// pair writes a workspace file and the local one beside it, and opens them.
func pair(t *testing.T, c *client.Client, main, local string) api.Workspace {
	t.Helper()
	dir := testkit.Dir(t)
	testkit.Write(t, filepath.Join(dir, "lazydev.yaml"), main)
	if local != "" {
		testkit.Write(t, filepath.Join(dir, "lazydev.local.yaml"), local)
	}
	ws, err := c.Open(t.Context(), api.OpenRequest{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

// values returns what Config says of each variable and of each value of a file.
func values(t *testing.T, config api.Config) map[string]api.Variable {
	t.Helper()
	all := map[string]api.Variable{}
	for _, v := range append(config.Variables, config.Removed...) {
		all[v.Name] = v
	}
	for _, f := range config.Files {
		for _, v := range f.Values {
			all[f.Target+" "+v.Name] = v
		}
	}
	return all
}

func shownBy(t *testing.T, c *client.Client, ws api.Workspace, service string, reveal bool) map[string]api.Variable {
	t.Helper()
	ask := c.Config
	if reveal {
		ask = c.Reveal
	}
	config, err := ask(t.Context(), ws.ID, service)
	if err != nil {
		t.Fatal(err)
	}
	return values(t, config)
}

func text(value *string) string {
	if value == nil {
		return "none"
	}
	return *value
}

func TestValuesOfTheEnvironment(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	t.Setenv("GIVEN", "from here")
	t.Setenv("EMPTY", "")
	ws := open(t, c, `services:
  a:
    command: 'env | grep ^V_ | sort > got.tmp; mv got.tmp got; sleep 1000'
    env:
      V_GIVEN: "<${env.GIVEN}>"
      V_GIVEN_DEFAULT: "<${env.GIVEN:-other}>"
      V_EMPTY: "<${env.EMPTY}>"
      V_EMPTY_DEFAULT: "<${env.EMPTY:-other}>"
      V_MISSING_DEFAULT: "<${env.LAZY_MISSING:-a $1}>"
      V_MISSING_NOTHING: "<${env.LAZY_MISSING:-}>"
`)
	launch(t, c, ws)
	file := filepath.Join(filepath.Dir(ws.File), "got")
	testkit.WaitFor(t, "the variables", func() bool { return testkit.Read(file) != "" })
	const want = `V_EMPTY=<>
V_EMPTY_DEFAULT=<other>
V_GIVEN=<from here>
V_GIVEN_DEFAULT=<from here>
V_MISSING_DEFAULT=<a $1>
V_MISSING_NOTHING=<>`
	if got := testkit.Read(file); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestAMissingVariableRefusesTheWholeStart(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := pair(t, c, `services:
  free: { command: echo run >> runs; sleep 1000 }
  db: { command: sleep 1000, env: { PASSWORD: "${env.LAZY_PASSWORD}" } }
  web:
    command: sleep 1000
    depends_on: [db]
    files:
      - { target: .env, set: { KEY: "${env.LAZY_KEY}" } }
      - { target: web.txt, template: web.tmpl }
presets: { alone: { db: off, web: off } }
`, "services: { db: { env: { USER_NAME: \"${env.LAZY_USER}\" } } }\n")
	dir := filepath.Dir(ws.File)
	testkit.Write(t, filepath.Join(dir, "web.tmpl"), "first\nkey = ${env.LAZY_KEY}\n")
	refused := func(err error, want ...string) {
		t.Helper()
		if errorCode(err) != api.CodeMissingVariable {
			t.Fatalf("got %v", err)
		}
		for _, text := range append(want, "Nothing was started. Set it in this terminal, or write a default value in the file: ${env.LAZY_") {
			if !strings.Contains(err.Error(), text) {
				t.Errorf("%q is missing in\n%v", text, err)
			}
		}
		if details := (*api.Error)(nil); !errors.As(err, &details) || len(details.Problems) != len(want) {
			t.Errorf("problems = %+v", details.Problems)
		}
	}
	main, local := filepath.Join(dir, "lazydev.yaml"), filepath.Join(dir, "lazydev.local.yaml")
	all := []string{
		main + ":3:47: variable PASSWORD of db needs LAZY_PASSWORD, which is not set in your environment",
		local + ":1:37: variable USER_NAME of db needs LAZY_USER",
		main + ":8:37: KEY in .env of web needs LAZY_KEY",
		filepath.Join(dir, "web.tmpl") + ":2:7: web.txt of web needs LAZY_KEY",
	}
	_, err := c.Up(t.Context(), ws.ID)
	refused(err, all...)
	_, err = c.Up(t.Context(), ws.ID, "web")
	refused(err, all...)
	for _, s := range current(t, c, ws).Services {
		if s.State != api.StateStopped {
			t.Errorf("%s is %s", s.Name, s.State)
		}
	}
	if testkit.Read(filepath.Join(dir, "runs")) != "" {
		t.Error("a service ran")
	}

	// What does not need them starts.
	if _, err := c.Up(t.Context(), ws.ID, "free"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAZY_PASSWORD", theSecret)
	t.Setenv("LAZY_USER", "me")
	t.Setenv("LAZY_KEY", "")
	if result, err := c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) > 0 {
		t.Fatal(err, result.Failures)
	}

	// A restart that cannot start stops nothing.
	pid := *service(t, current(t, c, ws), "db").PID
	os.Unsetenv("LAZY_PASSWORD")
	_, err = c.Restart(t.Context(), ws.ID, "db")
	refused(err, all[0])
	_, err = c.Restart(t.Context(), ws.ID)
	refused(err, all[0])
	if db := service(t, current(t, c, ws), "db"); db.PID == nil || *db.PID != pid {
		t.Errorf("db was stopped: %+v", db)
	}
	// What runs already needs nothing new.
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Error(err)
	}
}

func TestAMissingVariableLeavesThePresetAsItWas(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  a: { command: sleep 1000 }
  b: { command: sleep 1000, configs: { real: { env: { KEY: "${env.LAZY_KEY}" } } } }
presets: { real: { b: { config: real }, a: off } }
`)
	launch(t, c, ws)
	if _, err := c.Down(t.Context(), ws.ID, "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpPreset(t.Context(), ws.ID, "real"); errorCode(err) != api.CodeMissingVariable {
		t.Fatalf("got %v", err)
	}
	now := current(t, c, ws)
	if now.Preset != "" || service(t, now, "a").State != api.StateRunning || service(t, now, "b").Config != "default" {
		t.Errorf("the preset was chosen: %+v", now)
	}
}

// Two terminals seldom have the same variables. What runs keeps those of its
// start, whoever looks at it.
func TestAnotherTerminalDoesNotMakeAServiceOutdated(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	t.Setenv("LAZY_COLOR", "red-red-red")
	ws := open(t, c, `services:
  a: { command: sleep 1000, env: { COLOR: "${env.LAZY_COLOR}" }, files: [{ target: .env, set: { COLOR: "${env.LAZY_COLOR}" } }] }
  b: { command: sleep 1000, env: { COLOR: "${env.LAZY_COLOR}" } }
`)
	launch(t, c, ws, "a")
	t.Setenv("LAZY_COLOR", "blue-blue-blue")
	look := func(service, want string) {
		t.Helper()
		ws := reopen(t, c, ws, "")
		if s := current(t, c, ws).Services[0]; len(s.Outdated) > 0 {
			t.Errorf("outdated: %v", s.Outdated)
		}
		if got := shownBy(t, c, ws, service, true)["COLOR"]; got.Value != want || got.Changed || got.Running != nil && *got.Running != want {
			t.Errorf("COLOR of %s is %s, runs with %s, changed %v", service, got.Value, text(got.Running), got.Changed)
		}
	}
	look("a", "red-red-red")
	look("b", "blue-blue-blue") // it does not run, so this terminal would give its own
	os.Unsetenv("LAZY_COLOR")
	look("a", "red-red-red")
	if warnings := strings.Join(reopen(t, c, ws, "").Warnings, "\n"); strings.Contains(warnings, "a cannot start") ||
		!strings.Contains(warnings, "b cannot start: COLOR has no value, because LAZY_COLOR is not set in your environment") {
		t.Errorf("warnings = %s", warnings)
	}
	t.Setenv("LAZY_COLOR", "blue-blue-blue")
	restart(t, c, ws, "a")
	look("a", "blue-blue-blue")
}

const secretServices = `secrets: [NAMED, deep.named]
presets: { loud: { a: { config: loud } } }
services:
  a:
    command: |
      echo "printed $TOKEN and $URL" | tee printed
      printf "half $TOKEN"
      env | grep NAMED
      sleep 1000
    port: PORT
    remotes: { int: https://me:not-a-real-secret@int.example.com }
    ready: { command: 'echo "no $TOKEN"; [ -e ready ]' }
    configs: { loud: { env: { TOKEN: "louder not-a-real-secret", NAMED: not-a-real-secret } } }
    env:
      TOKEN: "${env.LAZY_TOKEN}"
      URL: "postgres://app:${env.LAZY_TOKEN}@localhost/db?x=${b.url}"
      WITH_DEFAULT: "${env.LAZY_NONE:-not-a-real-secret}"
      NAMED: not-a-real-secret, whole
      WRITTEN: https://me:not-a-real-secret@example.com/
      PLAIN: visible
    files:
      - target: set.json
        set: { deep.named: not-a-real-secret, url: "x ${env.LAZY_TOKEN} y", plain: visible }
      - { target: content.txt, content: "a ${env.LAZY_TOKEN} b ${env.LAZY_NONE:-not-a-real-secret}" }
  b: { command: sleep 1000, port: OTHER, mode: int, remotes: { int: https://me:not-a-real-secret@b.example.com } }
`

// startSecrets runs a service that receives and prints the secret in every way.
func startSecrets(t *testing.T, change ...func(*daemon.Options)) (*client.Client, home.Home, api.Workspace) {
	t.Helper()
	t.Setenv("LAZY_TOKEN", theSecret)
	c, h := testkit.Daemon(t, "", change...)
	main := strings.Replace(secretServices, "PORT", fmt.Sprint(testkit.FreePort(t)), 1)
	main = strings.Replace(main, "OTHER", fmt.Sprint(testkit.FreePort(t)), 1)
	ws := open(t, c, main)
	return c, h, ws
}

// Every answer, event, log and file of LazyDev is searched for the secret.
func TestNothingShowsASecret(t *testing.T) {
	var daemonLog safeBuffer
	c, h, ws := startSecrets(t, func(o *daemon.Options) {
		o.Log = slog.New(slog.NewTextHandler(&daemonLog, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	dir := filepath.Dir(ws.File)
	events := testkit.Request(t, h, "GET", "/v1/events", "")
	defer events.Close()
	var seen safeBuffer
	go func() { _, _ = io.Copy(&seen, events) }()

	launch(t, c, ws)
	testkit.WaitFor(t, "the first check", func() bool { return service(t, current(t, c, ws), "a").NotReady != "" })
	checked := 0
	check := func(what, content string) {
		t.Helper()
		checked++
		if strings.Contains(content, theSecret) {
			t.Errorf("%s shows the secret:\n%s", what, content)
		}
	}
	look := func() {
		t.Helper()
		for _, path := range []string{
			"/v1/workspaces", "/v1/workspaces/" + ws.ID, "/v1/workspaces/" + ws.ID + "/services/a/config",
			"/v1/workspaces/" + ws.ID + "/services/b/config", "/v1/workspaces/" + ws.ID + "/services/a/options",
			"/v1/workspaces/" + ws.ID + "/logs", "/v1/daemon",
		} {
			body := testkit.Request(t, h, "GET", path, "")
			content, err := io.ReadAll(body)
			if body.Close(); err != nil || len(content) == 0 {
				t.Fatal(path, err)
			}
			check(path, string(content))
		}
		check("the events", seen.String())
		check("the log of the daemon", daemonLog.String())
		err := filepath.WalkDir(h.Dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() && !strings.HasPrefix(path, h.Files()) {
				check(path, testkit.Read(path))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	look()
	if why := service(t, current(t, c, ws), "a").NotReady; !strings.Contains(why, "no "+api.Mask) {
		t.Errorf("not ready: %s", why)
	}
	testkit.Write(t, filepath.Join(dir, "ready"), "")
	waitState(t, c, ws.ID, "a", api.StateRunning)
	testkit.WaitFor(t, "the lines", func() bool { return strings.Contains(texts(logs(t, c, ws, api.LogQuery{}).Lines), "NAMED=") })
	look()
	if got := texts(logs(t, c, ws, api.LogQuery{}).Lines); !strings.Contains(got, "printed "+api.Mask+" and postgres://app:"+api.Mask+"@localhost/db") ||
		!strings.Contains(got, "half "+api.Mask) || !strings.Contains(got, "NAMED="+api.Mask) {
		t.Errorf("the logs are\n%s", got)
	}

	// The service and its files have the real ones.
	if got := testkit.Read(filepath.Join(dir, "printed")); !strings.HasPrefix(got, "printed "+theSecret+" and postgres://app:"+theSecret+"@localhost") {
		t.Errorf("the service got %s", got)
	}
	if got := testkit.Read(filepath.Join(dir, "content.txt")); got != "a "+theSecret+" b "+theSecret {
		t.Errorf("content.txt = %s", got)
	}

	// Another file, where the same values came from somewhere else.
	testkit.Write(t, ws.File, strings.NewReplacer(`"${env.LAZY_TOKEN}"`, "other", "NAMED: not-a-real-secret, whole", "NAMED: x", "WITH_DEFAULT", "NEW_NAME").
		Replace(testkit.Read(ws.File)))
	ws = reopen(t, c, ws, "")
	look()
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	look()
	if checked < 30 {
		t.Errorf("only %d places were checked", checked)
	}
}

func TestMasksKeepTheRestOfAValue(t *testing.T) {
	c, _, ws := startSecrets(t)
	testkit.Write(t, filepath.Join(filepath.Dir(ws.File), "ready"), "")
	check := func(reveal bool, want map[string][2]string) {
		t.Helper()
		got := shownBy(t, c, ws, "a", reveal)
		for name, pair := range want {
			v, found := got[name]
			secret := name != "PLAIN" && name != "set.json plain"
			if !found || v.Value != pair[0] || v.Source != pair[1] || v.Secret != secret || v.Changed || v.Running != nil && *v.Running != v.Value {
				t.Errorf("%s = %+v (runs with %s), want %v", name, v, text(v.Running), pair)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%d values, want %d: %v", len(got), len(want), got)
		}
	}
	const mask, s = api.Mask, theSecret
	b := "https://me:" + s + "@b.example.com"
	masked := map[string][2]string{
		"TOKEN":                         {mask, "${env.LAZY_TOKEN}"},
		"URL":                           {"postgres://app:" + mask + "@localhost/db?x=https://me:" + mask + "@b.example.com", "postgres://app:${env.LAZY_TOKEN}@localhost/db?x=${b.url}"},
		"WITH_DEFAULT":                  {mask, "${env.LAZY_NONE:-" + mask + "}"},
		"NAMED":                         {mask, mask},
		"WRITTEN":                       {"https://me:" + mask + "@example.com/", "https://me:" + mask + "@example.com/"},
		"PLAIN":                         {"visible", "visible"},
		"set.json deep.named":           {mask, mask},
		"set.json url":                  {"x " + mask + " y", "x ${env.LAZY_TOKEN} y"},
		"set.json plain":                {"visible", "visible"},
		"content.txt ${env.LAZY_TOKEN}": {mask, "${env.LAZY_TOKEN}"},
		"content.txt ${env.LAZY_NONE:-" + mask + "}": {mask, "${env.LAZY_NONE:-" + mask + "}"},
	}
	revealed := map[string][2]string{
		"TOKEN":                         {s, "${env.LAZY_TOKEN}"},
		"URL":                           {"postgres://app:" + s + "@localhost/db?x=" + b, "postgres://app:${env.LAZY_TOKEN}@localhost/db?x=${b.url}"},
		"WITH_DEFAULT":                  {s, "${env.LAZY_NONE:-" + s + "}"},
		"NAMED":                         {s + ", whole", s + ", whole"},
		"WRITTEN":                       {"https://me:" + s + "@example.com/", "https://me:" + s + "@example.com/"},
		"PLAIN":                         {"visible", "visible"},
		"set.json deep.named":           {s, s},
		"set.json url":                  {"x " + s + " y", "x ${env.LAZY_TOKEN} y"},
		"set.json plain":                {"visible", "visible"},
		"content.txt ${env.LAZY_TOKEN}": {s, "${env.LAZY_TOKEN}"},
		"content.txt ${env.LAZY_NONE:-" + s + "}": {s, "${env.LAZY_NONE:-" + s + "}"},
	}
	for range 2 { // stopped, then running
		check(false, masked)
		check(true, revealed)
		check(false, masked) // nothing remembers the question
		launch(t, c, ws)
	}
	a := service(t, current(t, c, ws), "a")
	if a.Modes[1].URL != "https://me:"+mask+"@int.example.com" {
		t.Errorf("modes = %+v", a.Modes)
	}
}

// Two masks look the same, so a word says that the value is another one.
func TestAHiddenValueThatChanged(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	t.Setenv("LAZY_TOKEN", theSecret)
	ws := open(t, c, "services: { a: { command: sleep 1000, env: { TOKEN: \"${env.LAZY_TOKEN}\", OLD: plain-before, GONE: not-a-real-secret } } }\n")
	launch(t, c, ws)
	testkit.Write(t, ws.File, "secrets: [OLD]\nservices: { a: { command: sleep 1000, env: { TOKEN: \"${env.LAZY_TOKEN}-2\", OLD: after } } }\n")
	ws = reopen(t, c, ws, "")
	got := shownBy(t, c, ws, "a", false)
	if v := got["TOKEN"]; v.Value != api.Mask+"-2" || text(v.Running) != api.Mask || !v.Changed || !v.Secret {
		t.Errorf("TOKEN = %+v, %s", v, text(v.Running))
	}
	if v := got["OLD"]; v.Value != api.Mask || text(v.Running) != api.Mask || !v.Changed || !v.Secret {
		t.Errorf("OLD = %+v, %s", v, text(v.Running))
	}
	if v := got["GONE"]; text(v.Running) != theSecret || v.Secret {
		t.Errorf("GONE was never said to be a secret: %+v", v)
	}
	if outdated := service(t, current(t, c, ws), "a").Outdated; strings.Join(outdated, " ") != "GONE OLD TOKEN" {
		t.Errorf("outdated = %v", outdated)
	}
	if v := shownBy(t, c, ws, "a", true)["OLD"]; v.Value != "after" || text(v.Running) != "plain-before" {
		t.Errorf("OLD = %+v, %s", v, text(v.Running))
	}
}

func TestRevealIsOnlyTheExactWord(t *testing.T) {
	_, h, ws := startSecrets(t)
	for query, want := range map[string]bool{"": false, "?reveal": false, "?reveal=false": false, "?reveal=1": false, "?reveal=true": true} {
		body := testkit.Request(t, h, "GET", "/v1/workspaces/"+ws.ID+"/services/a/config"+query, "")
		var config api.Config
		err := json.NewDecoder(body).Decode(&config)
		if body.Close(); err != nil {
			t.Fatal(err)
		}
		if got := values(t, config)["TOKEN"].Value == theSecret; got != want {
			t.Errorf("%q shows the secret: %v", query, got)
		}
	}
}

// Short values, and the folder of the user, are in too many lines.
func TestWhatTheLogsKeep(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	t.Setenv("LAZY_SHORT", "admin")
	t.Setenv("LAZY_LONG", "p@ss word/long")
	t.Setenv("LAZY_KEY", "-----BEGIN KEY-----\nabcdefghijkl\n-----END KEY-----")
	t.Setenv("HOME", "/Users/somebody")
	ws := open(t, c, `services:
  a:
    command: 'echo "admin in $AT"; echo "p%40ss+word%2Flong p@ss word/long"; echo "$KEY"; exit 3'
    env: { SHORT: "${env.LAZY_SHORT}", AT: "${env.HOME}/app", LONG: "${env.LAZY_LONG}", KEY: "${env.LAZY_KEY}" }
`)
	launch(t, c, ws)
	const m = api.Mask
	expectLogs(t, c, ws, "a", "[start]\nadmin in /Users/somebody/app\n"+m+" "+m+"\n"+m+"\n"+m+"\n"+m+"\n[end ended with exit code 3]")
}
