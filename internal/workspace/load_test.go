package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// realDir returns a temporary folder without symbolic links in its path.
func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadReadsServices(t *testing.T) {
	dir := realDir(t)
	file := write(t, filepath.Join(dir, "lazydev.yaml"), `name: shop
services:
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    env: { LOG_LEVEL: info, RETRIES: 3, DEBUG: true }
  web:
    command: pnpm start
`)

	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Name != "shop" || ws.File != file || len(ws.Services) != 2 {
		t.Fatalf("unexpected workspace: %+v", ws)
	}

	orders, web := ws.Services[0], ws.Services[1]
	if orders.Name != "orders" || web.Name != "web" {
		t.Errorf("services are not in the order of the file: %s, %s", orders.Name, web.Name)
	}
	if want := filepath.Join(dir, "apps/orders"); orders.Dir != want {
		t.Errorf("dir = %s, want %s", orders.Dir, want)
	}
	if web.Dir != dir {
		t.Errorf("without a path, dir = %s, want the folder of the file", web.Dir)
	}
	if orders.Command.Value != "pnpm start:dev" || orders.Port.Value != 3001 || web.Port.IsSet() {
		t.Errorf("unexpected command or port: %+v %+v", orders, web)
	}
	for name, want := range map[string]string{"LOG_LEVEL": "info", "RETRIES": "3", "DEBUG": "true"} {
		if got := orders.Env[name].Value.String(); got != want {
			t.Errorf("env %s = %q, want %q", name, got, want)
		}
	}
}

func TestLoadKeepsPositions(t *testing.T) {
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), `name: shop
services:
  orders:
    command: run
    env:
      BILLING_URL: http://localhost
`)
	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	orders := ws.Services[0]
	if want := (workspace.Pos{File: file, Line: 3, Column: 3}); orders.Pos != want {
		t.Errorf("service position = %v, want %v", orders.Pos, want)
	}
	if want := (workspace.Pos{File: file, Line: 6, Column: 20}); orders.Env["BILLING_URL"].Pos != want {
		t.Errorf("env position = %v, want %v", orders.Env["BILLING_URL"].Pos, want)
	}
}

func TestLoadAcceptsAnchorsAndMergeKeys(t *testing.T) {
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  orders: &node
    command: pnpm start:dev
    port: 3001
  billing:
    <<: *node
    port: 3002
`)
	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	billing := ws.Services[1]
	if billing.Command.Value != "pnpm start:dev" || billing.Port.Value != 3002 {
		t.Errorf("merge key not applied: %+v", billing)
	}
}

func TestLoadGivesTheShellOfTheWorkspaceToItsServices(t *testing.T) {
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  orders: { command: run }
  web: { command: run, shell: " direnv exec . " }
  db: { command: run, shell: "" }
shell: mise exec --
`)
	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"orders": "mise exec --", "web": "direnv exec .", "db": ""} {
		if got := ws.Service(name).Shell.Value; got != want {
			t.Errorf("shell of %s = %q, want %q", name, got, want)
		}
	}
}

func TestLoadExpandsHomeInPath(t *testing.T) {
	home := realDir(t)
	t.Setenv("HOME", home)
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), "services: { a: { command: run, path: ~/apps/a } }\n")
	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "apps/a"); ws.Services[0].Dir != want {
		t.Errorf("dir = %s, want %s", ws.Services[0].Dir, want)
	}
}

func TestLoadNamesWorkspaceAfterItsFile(t *testing.T) {
	dir := realDir(t)
	for path, want := range map[string]string{
		"My Shop/lazydev.yaml": "My-Shop",
		"any/payments.yaml":    "payments",
	} {
		ws, err := workspace.Load(write(t, filepath.Join(dir, path), "services: { a: { command: run } }\n"))
		if err != nil {
			t.Fatal(err)
		}
		if ws.Name != want {
			t.Errorf("%s is named %q, want %q", path, ws.Name, want)
		}
	}
}

func TestLoadGivesStableAndDistinctIDs(t *testing.T) {
	dir := realDir(t)
	content := "name: shop\nservices: { a: { command: run } }\n"
	load := func(path string) *workspace.Workspace {
		ws, err := workspace.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	first := load(write(t, filepath.Join(dir, "one/lazydev.yaml"), content))
	second := load(write(t, filepath.Join(dir, "two/lazydev.yaml"), content))
	if first.ID == second.ID || first.Services[0].ID == second.Services[0].ID {
		t.Error("two files with the same content share an id")
	}

	if err := os.Symlink(filepath.Join(dir, "one"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if again := load(filepath.Join(dir, "link/lazydev.yaml")); again.ID != first.ID {
		t.Error("the same file reached through a link has another id")
	}

	write(t, filepath.Join(dir, "one/lazydev.yaml"), "name: renamed\nservices: { a: { command: run } }\n")
	if again := load(filepath.Join(dir, "one/lazydev.yaml")); again.ID != first.ID {
		t.Error("renaming the workspace changed its id")
	}
}

func TestLoadRefusesMistakes(t *testing.T) {
	tests := []struct {
		name    string
		content string
		line    int
		reason  string
	}{
		{"unknown workspace key", "nmae: shop\nservices: { a: { command: run } }\n", 1, `unknown key "nmae"`},
		{"unknown service key", "services:\n  orders:\n    command: run\n    prot: 3001\n", 4, `unknown key "prot" in service "orders"`},
		{"port as text", "services:\n  orders:\n    command: run\n    port: http\n", 4, `port of service "orders" must be a whole number`},
		{"port out of range", "services:\n  orders:\n    command: run\n    port: 70000\n", 4, "between 1 and 65535"},
		{"command as list", "services:\n  orders:\n    command: [pnpm, start]\n", 3, `command of service "orders" must be text, not a list`},
		{"command as boolean", "services:\n  orders:\n    command: true\n", 3, "must be text"},
		{"empty command", "services:\n  orders:\n    command: \"  \"\n", 3, "empty"},
		{"missing command", "services:\n  orders:\n    port: 3001\n", 2, `service "orders" has no command`},
		{"empty service", "services:\n  orders:\n", 2, `service "orders"`},
		{"env as list", "services:\n  orders:\n    command: run\n    env: [A=1]\n", 4, "must be a map"},
		{"env without a value", "services:\n  orders:\n    command: run\n    env:\n      A:\n", 5, "has no value"},
		{"env with a nested value", "services:\n  orders:\n    command: run\n    env:\n      A: { b: 1 }\n", 5, "must be a single value"},
		{"env with a bad name", "services:\n  orders:\n    command: run\n    env:\n      A=B: 1\n", 5, "A=..."},
		{"shell without a value", "services:\n  orders:\n    command: run\n    shell:\n", 4, `shell of service "orders" must be text, not empty`},
		{"shell of the workspace as list", "shell: [mise, exec]\nservices: { a: { command: run } }\n", 1, "shell of the workspace must be text, not a list"},
		{"shell on several lines", "shell: |\n  one\n  two\nservices: { a: { command: run } }\n", 1, "one line"},
		{"shell that takes a script", "services:\n  orders:\n    command: run\n    shell: /bin/zsh -l -c\n", 4, `write: /bin/zsh -l -c '"$@"' sh`},
		{"services as list", "services:\n  - orders\n", 2, "must be a map"},
		{"no services", "name: shop\n", 1, "no services"},
		{"duplicate key", "services:\n  a: { command: one }\n  a: { command: two }\n", 3, `"a" appears twice`},
		{"names that differ by case", "services:\n  api: { command: one }\n  API: { command: two }\n", 3, "only by upper and lower case"},
		{"bad service name", "services:\n  my.api: { command: run }\n", 2, "my.api"},
		{"syntax", "services:\n  a: b: c\n", 2, "mapping values are not allowed"},
		{"tab", "services:\n\ta: 1\n", 2, "tab"},
		{"unknown anchor", "services: *nope\n", 1, "no anchor has this name"},
		{"endless merge", "services:\n  a: &a { <<: *a, command: run }\n", 2, "includes itself"},
		{"two documents", "services: { a: { command: run } }\n---\nname: other\n", 3, "second one"},
		{"not a map", "- a\n", 1, "must be a map"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), test.content)
			_, err := workspace.Load(file)
			var problems workspace.Problems
			if !errors.As(err, &problems) {
				t.Fatalf("got %v, want problems with a position", err)
			}
			first := problems[0]
			if first.Pos.File != file || first.Pos.Line != test.line || first.Pos.Column < 1 {
				t.Errorf("position = %v, want line %d", first.Pos, test.line)
			}
			if !strings.Contains(first.Message, test.reason) {
				t.Errorf("message = %q, want it to contain %q", first.Message, test.reason)
			}
		})
	}
}

func TestLoadRefusesFilesWithoutContent(t *testing.T) {
	for name, content := range map[string]string{
		"empty":         "",
		"only comments": "# nothing\n",
	} {
		t.Run(name, func(t *testing.T) {
			file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), content)
			_, err := workspace.Load(file)
			if err == nil || !strings.HasPrefix(err.Error(), file+":1:1: ") {
				t.Errorf("got %v, want an error on the first line of the file", err)
			}
		})
	}
}

func TestLoadReportsEveryProblemInFileOrder(t *testing.T) {
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  orders:
    prot: 3001
  web:
    command: run
    port: no
`)
	_, err := workspace.Load(file)
	var problems workspace.Problems
	if !errors.As(err, &problems) || len(problems) != 3 {
		t.Fatalf("got %v, want three problems", err)
	}
	for i, line := range []int{2, 3, 6} {
		if problems[i].Pos.Line != line {
			t.Errorf("problem %d is on line %d, want %d", i, problems[i].Pos.Line, line)
		}
	}
	if want := file + ":3:5: unknown key"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err, want)
	}
}

func TestLoadReportsMissingFile(t *testing.T) {
	file := filepath.Join(realDir(t), "absent.yaml")
	_, err := workspace.Load(file)
	if !errors.Is(err, workspace.ErrNotFound) || !strings.Contains(err.Error(), file) {
		t.Errorf("got %v, want a not found error that names the file", err)
	}
}
