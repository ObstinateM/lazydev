package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

type checked struct {
	File, Workspace string
	Services        []string
	Warnings        []api.Problem
	Error           *api.Error
}

func (term *terminal) validate(args ...string) (checked, int) {
	term.t.Helper()
	stdout, stderr, code := term.run(append(append([]string{"validate"}, args...), "--json")...)
	var got checked
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || stderr != "" {
		term.t.Fatalf("validate %v: %v\n%s%s", args, err, stdout, stderr)
	}
	return got, code
}

func TestValidate(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "name: shop\nservices: { orders: { command: run }, web: { command: run, path: front } }\n")
	out := term.must("validate")
	if !strings.HasPrefix(out, "lazydev.yaml is valid. Workspace shop, services: orders, web\n") ||
		!strings.Contains(out, `warning: lazydev.yaml:2:66: the folder front of service "web" does not exist`) {
		t.Errorf("got %s", out)
	}
	if got, code := term.validate(); code != 0 || got.Error != nil || got.Workspace != "shop" || len(got.Services) != 2 || len(got.Warnings) != 1 {
		t.Errorf("code %d, %+v", code, got)
	}

	// Every mistake comes at once, with its place and the name that was meant.
	testkit.Write(t, filepath.Join(term.dir, "other/shop.yaml"), `services:
  orders: { comand: run, port: high }
  web: { command: run, depends_on: [order] }
`)
	stdout, stderr, code := term.run("validate", "other/shop.yaml")
	want := `other/shop.yaml:2:13: unknown key "comand" in service "orders". Did you mean "command"?
other/shop.yaml:2:32: port of service "orders" must be a whole number, not "high"
other/shop.yaml:3:37: service "web" depends on "order", which does not exist. The services are: orders, web. Did you mean "orders"?
`
	if code != 3 || stdout != "" || stderr != want {
		t.Errorf("code %d\n%s\nwant\n%s", code, stdout+stderr, want)
	}
	// The file is written as in the problems, without the link that leads to it.
	if err := os.Symlink(filepath.Join(term.dir, "other"), filepath.Join(term.dir, "link")); err != nil {
		t.Fatal(err)
	}
	got, code := term.validate("-f", "link/shop.yaml")
	if code != 3 || got.Error == nil || got.Error.Code != "invalid_workspace" || len(got.Error.Problems) != 3 ||
		got.Error.Problems[2].Suggestion != "orders" || got.Error.Problems[2].Line != 3 || got.File != got.Error.Problems[0].File {
		t.Errorf("code %d, %+v", code, got)
	}

	term.fails(3, "validate", "nowhere.yaml")
	term.fails(2, "validate", "-w", "shop")

	// Nothing of this needs the daemon.
	if _, err := os.Stat(filepath.Join(term.home, "daemon.log")); !os.IsNotExist(err) {
		t.Errorf("a daemon was started: %v", err)
	}
}

func TestValidateTheStandardInput(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	run := func(input string) (string, string, int) {
		t.Helper()
		cmd := term.command("validate", "-")
		cmd.Stdin = strings.NewReader(input)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		_ = cmd.Run()
		return out.String(), errs.String(), cmd.ProcessState.ExitCode()
	}
	if out, errs, code := run("services: { web: { command: run } }"); code != 0 || !strings.HasPrefix(out, "lazydev.yaml is valid") {
		t.Errorf("code %d\n%s%s", code, out, errs)
	}
	if out, errs, code := run("services: { web: { command: run, prot: 1 } }"); code != 3 || !strings.HasPrefix(errs, "lazydev.yaml:1:34: unknown key") {
		t.Errorf("code %d\n%s%s", code, out, errs)
	}
	if out, errs, code := run(""); code != 3 || !strings.Contains(errs, "the file is empty") {
		t.Errorf("code %d\n%s%s", code, out, errs)
	}
}
