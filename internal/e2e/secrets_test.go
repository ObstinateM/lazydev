package e2e

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const (
	theSecret = "not-a-real-secret"

	sharedFile = `name: shop
secrets: [API_KEY]
services:
  orders:
    command: echo "$DATABASE_URL" > seen; echo "url $DATABASE_URL"; sleep 1000
    env:
      DATABASE_URL: "postgres://app:${env.LAZY_PASSWORD}@localhost:5432/orders"
      LEVEL: info
    files:
      - { target: out/.env, set: { API_KEY: "", URL: "${env.LAZY_PASSWORD}" } }
    configs:
      debug: { env: { LEVEL: debug } }
`
	localFile = `services:
  orders:
    path: mine
    config: debug
    env: { API_KEY: "key-not-a-real-secret", EXTRA: "${env.LAZY_EXTRA:-none}" }
`
)

func (term *terminal) local(content string) string {
	term.t.Helper()
	return testkit.Write(term.t, filepath.Join(term.dir, "lazydev.local.yaml"), content)
}

func TestLocalFileAndSecretsFromTheCommandLine(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, sharedFile)
	local := term.local(localFile)
	testkit.Write(t, filepath.Join(term.dir, "mine/keep"), "")
	term.env = []string{"LAZY_PASSWORD=" + theSecret}

	contains := func(out string, want ...string) {
		t.Helper()
		lines := strings.Split(out, "\n")
		for i, line := range lines {
			lines[i] = strings.Join(strings.Fields(line), " ")
		}
		for _, text := range want {
			if !strings.Contains(strings.Join(lines, "\n"), text) {
				t.Errorf("missing %q in:\n%s", text, out)
			}
		}
	}
	out := term.must("config", "orders")
	contains(out, "shop "+filepath.Join(term.dir, "lazydev.yaml")+"\nLocal file: "+local, "\n* debug LEVEL\n",
		"\nVARIABLE VALUE CONFIG IN THE FILE\n",
		"\nAPI_KEY ******** default\n",
		"\nDATABASE_URL postgres://app:********@localhost:5432/orders default postgres://app:${env.LAZY_PASSWORD}@localhost:5432/orders\n",
		"\nEXTRA ******** default ${env.LAZY_EXTRA:-********}\n", "\nLEVEL debug debug\n",
		"\nout/.env", "\nURL ******** default ${env.LAZY_PASSWORD}\n",
		"\n******** hides a secret. To see it: lazydev config orders --reveal\n")
	if strings.Contains(out, theSecret) {
		t.Errorf("the secret is in\n%s", out)
	}
	out = term.must("config", "orders", "--reveal")
	contains(out, "\nAPI_KEY key-not-a-real-secret default\n", "\nEXTRA none default ${env.LAZY_EXTRA:-none}\n",
		"\nDATABASE_URL postgres://app:not-a-real-secret@localhost:5432/orders default postgres://app:${env.LAZY_PASSWORD}@localhost:5432/orders\n")
	if strings.Contains(out, "To see it") {
		t.Errorf("there is nothing left to see in\n%s", out)
	}

	var config api.Config
	out = term.must("config", "orders", "--json")
	if err := json.Unmarshal([]byte(out), &config); err != nil || len(config.Variables) != 4 || config.Variables[0].Value != api.Mask || !config.Variables[0].Secret || strings.Contains(out, theSecret) {
		t.Errorf("%v, %s", err, out)
	}
	out = term.must("config", "orders", "--json", "--reveal")
	if err := json.Unmarshal([]byte(out), &config); err != nil || config.Variables[0].Value != "key-not-a-real-secret" {
		t.Errorf("%v, %s", err, out)
	}

	// The service has the real value, and the logs do not.
	term.must("up")
	term.expectFile("mine/seen", "postgres://app:"+theSecret+"@localhost:5432/orders")
	testkit.WaitFor(t, "the line", func() bool {
		return strings.Contains(term.must("logs", "orders"), "url postgres://app:********@localhost")
	})

	// Another terminal, without the variable or with another one.
	term.env = nil
	if orders := term.status()["orders"]; len(orders.Outdated) > 0 {
		t.Errorf("outdated: %v", orders.Outdated)
	}
	contains(term.must("config", "orders", "--reveal"), "DATABASE_URL postgres://app:not-a-real-secret@")
	term.local(strings.Replace(localFile, "key-not", "other-key-not", 1))
	out = term.must("config", "orders")
	contains(out, "\nAPI_KEY: the service runs with another value until a restart\n")

	// Nothing that a command prints has it, and nothing on the disk but the copies
	// of generated files.
	for _, args := range [][]string{{"status"}, {"status", "--json"}, {"config"}, {"config", "orders"}, {"files"}, {"mode"}, {"preset"}, {"preset", "--json"}, {"ls"}, {"ls", "--json"}, {"logs"}, {"logs", "--json"}} {
		stdout, stderr, code := term.run(args...)
		if code != 0 || strings.Contains(stdout+stderr, theSecret) {
			t.Errorf("lazydev %v ends with code %d, or shows the secret:\n%s%s", args, code, stdout, stderr)
		}
	}
	err := filepath.WalkDir(term.home, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() && !strings.HasPrefix(path, filepath.Join(term.home, "files")) && strings.Contains(testkit.Read(path), theSecret) {
			t.Errorf("the secret is in %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	for want, args := range map[string][]string{
		"--reveal shows the values of one service: lazydev config <service> --reveal": {"config", "--reveal"},
		"choose the config debug or --reveal, not both":                               {"config", "orders", "debug", "--reveal"},
		"--json shows the values of one service: lazydev config <service> --json":     {"config", "--json"},
		"choose --default or --reveal, not both":                                      {"config", "orders", "--default", "--reveal"},
	} {
		if _, stderr, code := term.run(args...); code != 1 || !strings.Contains(stderr, want) {
			t.Errorf("lazydev %v gives code %d, %s", args, code, stderr)
		}
	}
}

func TestErrorsOfTheLocalFileAndOfTheEnvironment(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, sharedFile)
	_, stderr, code := term.run("up")
	want := filepath.Join(term.dir, "lazydev.yaml") + ":7:21: variable DATABASE_URL of orders needs LAZY_PASSWORD, which is not set in your environment"
	if code != 1 || !strings.Contains(stderr, want) || !strings.Contains(stderr, "Nothing was started") {
		t.Errorf("code %d, %s", code, stderr)
	}
	if orders := term.status()["orders"]; orders.State != api.StateStopped {
		t.Errorf("orders is %s", orders.State)
	}
	local := term.local("services:\n  orders: { mode: staging }\n")
	if _, stderr, code = term.run("up"); code != 1 || !strings.Contains(stderr, local+`:2:19: mode of service "orders" must be one of: local, off`) {
		t.Errorf("code %d, %s", code, stderr)
	}
	if _, stderr, code = term.run("-f", "lazydev.local.yaml", "status"); code != 1 || !strings.Contains(stderr, "it completes lazydev.yaml") {
		t.Errorf("code %d, %s", code, stderr)
	}
}

func TestGitWarningOfTheLocalFile(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is missing")
	}
	term := newTerminal(t, "services: { a: { command: sleep 1000 } }\n")
	term.local("{}\n")
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir, cmd.Env = term.dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out := term.must("up"); !strings.Contains(out, "warning: git does not ignore "+filepath.Join(term.dir, "lazydev.local.yaml")) {
		t.Errorf("no warning in\n%s", out)
	}
	testkit.Write(t, filepath.Join(term.dir, ".gitignore"), "*.local.yaml\n")
	if out := term.must("status"); strings.Contains(out, "warning") {
		t.Errorf("a warning in\n%s", out)
	}
}
