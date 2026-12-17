package workspace_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// lines gives each problem as "file:line: text", with the file relative to dir.
func lines(dir string, problems workspace.Problems) []string {
	var all []string
	for _, p := range problems {
		file, _ := filepath.Rel(dir, p.Pos.File)
		text := strings.ReplaceAll(p.Message, dir+"/", "")
		if p.Suggestion != "" {
			text += " [" + p.Suggestion + "]"
		}
		all = append(all, fmt.Sprintf("%s:%d: %s", file, p.Pos.Line, text))
	}
	return all
}

func TestCheckReadsTheTemplates(t *testing.T) {
	dir := realDir(t)
	file := write(t, filepath.Join(dir, "lazydev.yaml"), `services:
  orders:
    command: run
    port: 3001
    files: [{ target: out, template: out.tmpl }]
    configs: { debug: { files: [{ target: out, template: debug.tmpl }] }, gone: { files: [{ target: out, template: gone.tmpl }] } }
  web: { command: run, portt: 3002 }
`)
	write(t, filepath.Join(dir, "out.tmpl"), "a=${orders.url}\nb=${ordres.url}\nc=${open\n")
	write(t, filepath.Join(dir, "debug.tmpl"), "a=${orders.urll}\n")

	_, warnings, err := workspace.Check(file, nil)
	var problems workspace.Problems
	if !errors.As(err, &problems) {
		t.Fatal(err)
	}
	got := strings.Join(lines(dir, problems), "\n")
	want := []string{
		`lazydev.yaml:7: unknown key "portt" in service "web" [port]`,
		`out.tmpl:2: ${ordres.url}, but no service is named "ordres"`,
		`out.tmpl:3: "${" has no closing "}"`,
		`debug.tmpl:1: ${orders.urll}, but the fields of a service are: url, host, port`,
	}
	if len(problems) != len(want) {
		t.Errorf("got %d problems", len(problems))
	}
	for _, line := range want {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, got)
		}
	}
	if all := lines(dir, warnings); len(all) != 1 || !strings.HasPrefix(all[0], "lazydev.yaml:6: the template gone.tmpl does not exist") {
		t.Errorf("warnings = %v", all)
	}
}

// What depends on this machine does not make the file wrong.
func TestCheckWarnsAboutThisMachine(t *testing.T) {
	dir := realDir(t)
	if err := os.MkdirAll(filepath.Join(dir, "apps/orders"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "lazydev.yaml")
	ws, warnings, err := workspace.Check(file, []byte(`services:
  orders: { command: run, path: apps/ordres, port: 3001 }
  billing: { command: run, path: apps/orders, port: 3001 }
  web: { command: run, path: other/place, port: 3000 }
  db: { image: postgres:18, data: /a, port: 5432, seed: { command: run, path: apps/order } }
`))
	if err != nil || len(ws.Services) != 4 || ws.File != file {
		t.Fatalf("%+v, %v", ws, err)
	}
	got := strings.Join(lines(dir, warnings), "\n")
	if want := `lazydev.yaml:2: the folder apps/ordres of service "orders" does not exist [apps/orders]
lazydev.yaml:3: services "orders" and "billing" have the same port 3001, so they cannot both run on this machine
lazydev.yaml:4: the folder other/place of service "web" does not exist
lazydev.yaml:5: the folder apps/order of seed of service "db" does not exist [apps/orders]`; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
