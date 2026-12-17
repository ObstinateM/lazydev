package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// failure is the shape of every error with --json.
type failure struct {
	Error *struct {
		Code     string `json:"code"`
		Message  string `json:"message"`
		Hint     string `json:"hint"`
		Problems []struct {
			File, Message string
			Line, Column  int
		} `json:"problems"`
	} `json:"error"`
}

// fails runs a command that must not succeed, with --json and without. It checks
// that both end with the same code and say the same thing, each in one place.
func (term *terminal) fails(code int, args ...string) failure {
	term.t.Helper()
	name := "lazydev " + strings.Join(args, " ")
	_, text, plain := term.run(args...)
	out, stderr, asJSON := term.run(append([]string{"--json"}, args...)...)
	if plain != code || asJSON != code {
		term.t.Errorf("%s ended with code %d, and %d with --json, want %d\n%s%s%s", name, plain, asJSON, code, text, out, stderr)
	}
	var answer failure
	decoder := json.NewDecoder(strings.NewReader(out))
	if err := decoder.Decode(&answer); err != nil || decoder.More() || stderr != "" || answer.Error == nil {
		term.t.Fatalf("%s --json: %v, want one object with an error and nothing else\n%s%s", name, err, out, stderr)
	}
	if answer.Error.Code == "" || answer.Error.Message == "" {
		term.t.Errorf("%s --json: the error is not complete: %s", name, out)
	}
	if answer.Error.Hint != "" && !strings.Contains(text, answer.Error.Hint) {
		term.t.Errorf("%s does not say %q:\n%s", name, answer.Error.Hint, text)
	}
	return answer
}

func TestErrorsHaveOneShape(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `name: shop
services:
  web: { command: sleep 1000, configs: { debug: { env: { A: 1 } } } }
  cache: { image: "redis:8", data: /data }
presets: { demo: { web: off } }
`)
	testkit.Write(t, filepath.Join(term.dir, "wrong.yaml"), "services: { web: { comand: run } }\n")
	for _, test := range []struct {
		args          string
		exit          int
		code          string
		message, hint string
	}{
		{"statsu", 2, "wrong_usage", `unknown command "statsu"`, "lazydev status"},
		{"start", 2, "wrong_usage", `unknown command "start"`, "lazydev up"},
		{"daemon rest", 2, "wrong_usage", `unknown command "rest"`, "Did you mean: lazydev daemon restart"},
		{"daemon bounce", 2, "wrong_usage", `unknown command "bounce"`, "lazydev daemon --help"},
		{"up --prest demo", 2, "wrong_usage", "unknown flag: --prest", "--preset"},
		{"up --nothing", 2, "wrong_usage", "unknown flag: --nothing", "lazydev up --help"},
		{"db reset", 2, "wrong_usage", "1 arg", "lazydev db reset --help"},
		{"status -f a.yaml -w b", 2, "wrong_usage", "[file workspace]", "lazydev status --help"},
		{"logs --tail many", 2, "wrong_usage", `"many"`, "lazydev logs --help"},
		{"logs nope", 2, "service_not_found", `no service named "nope"`, ""},
		{"logs wbe", 2, "service_not_found", `no service named "wbe"`, `Did you mean "web"?`},
		{"mode web far", 2, "mode_not_found", `"far"`, ""},
		{"mode web locl", 2, "mode_not_found", `"locl"`, `Did you mean "local"?`},
		{"config web debgu", 2, "config_not_found", `"debgu"`, `Did you mean "debug"?`},
		{"preset dmeo", 2, "preset_not_found", `"dmeo"`, `Did you mean "demo"?`},
		{"db reset web", 2, "wrong_usage", "has no data", ""},
		{"config web loud", 2, "config_not_found", `"loud"`, ""},
		{"preset nope", 2, "preset_not_found", `"nope"`, ""},
		{"status -f absent.yaml", 3, "workspace_not_found", "absent.yaml", "lazydev init"},
		{"status -w absent", 3, "workspace_not_found", `"absent"`, "lazydev ls"},
		{"up -f wrong.yaml", 3, "invalid_workspace", "problem", "lazydev validate"},
		{"db reset cache", 6, "confirmation_needed", "Nothing was done", "lazydev db reset cache --yes"},
	} {
		got := term.fails(test.exit, strings.Fields(test.args)...).Error
		if got.Code != test.code || !strings.Contains(got.Message, test.message) || !strings.Contains(got.Hint, test.hint) {
			t.Errorf("lazydev %s: got %+v\nwant %+v", test.args, *got, test)
		}
	}
	problems := term.fails(3, "up", "-f", "wrong.yaml").Error.Problems
	if len(problems) == 0 || problems[0].Line != 1 || !strings.HasSuffix(problems[0].File, "wrong.yaml") {
		t.Errorf("problems = %+v", problems)
	}
	// The text is for a person in this folder, so the path is short.
	if _, stderr, _ := term.run("up", "-f", "wrong.yaml"); !strings.HasPrefix(stderr, "wrong.yaml:1:") || !strings.Contains(stderr, `unknown key "comand"`) {
		t.Errorf("got %s", stderr)
	}
}

func TestErrorOfADaemonThatCannotStart(t *testing.T) {
	t.Parallel()
	term := &terminal{t: t, user: testkit.Dir(t), dir: testkit.Dir(t)}
	// A file in the place of its folder.
	term.home = filepath.Join(testkit.Home(t), "file")
	if err := os.WriteFile(term.home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"), "services: { web: { command: run } }\n")
	if got := term.fails(1, "up").Error; got.Code != "daemon_unavailable" {
		t.Errorf("got %+v", *got)
	}
}

// With --json, whatever a command has to say is JSON.
func TestEveryCommandHasJSON(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `name: shop
services:
  web:
    command: echo hello; sleep 1000
    env: { A: 1 }
    files: [{ target: .env, set: { B: 2 } }]
    configs: { debug: { env: { A: 2 } } }
presets: { demo: { web: { config: debug } } }
`)
	for _, args := range []string{
		"up", "status", "status web", "mode", "mode web", "mode web local", "config", "config web", "config web debug", "preset", "preset demo",
		"restart web", "logs", "files", "files restore", "ls", "down", "down --all", "daemon status", "forget", "daemon stop", "daemon status", "daemon stop",
		"validate", "schema", "guide", "render web", "init -f other.yaml", "up --wait web", "restart --timeout 1m",
	} {
		stdout, stderr, code := term.run(append(strings.Fields(args), "--json")...)
		if code != 0 || stderr != "" {
			t.Errorf("lazydev %s --json ended with code %d\n%s%s", args, code, stdout, stderr)
		}
		documents := 0
		for decoder := json.NewDecoder(strings.NewReader(stdout)); decoder.More(); documents++ {
			var value any
			if err := decoder.Decode(&value); err != nil {
				t.Fatalf("lazydev %s --json: %v in\n%s", args, err, stdout)
			}
		}
		if documents == 0 || documents > 1 && args != "logs" {
			t.Errorf("lazydev %s --json printed %d documents:\n%s", args, documents, stdout)
		}
	}
}
