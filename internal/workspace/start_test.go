package workspace_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

func TestLoadReadsHowServicesStart(t *testing.T) {
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  db: { command: run, port: 5433, ready: { command: pg_isready, timeout: 90s } }
  migrate: { command: run, type: task, depends_on: [db] }
  orders:
    command: run
    port: 3001
    depends_on: [migrate, db]
    ready: { http: /health }
    restart: on-failure
  web: { command: run, ready: { log: "compiled in [0-9]+ ms" }, restart: no, type: service }
`)
	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	db, migrate, orders, web := ws.Services[0], ws.Services[1], ws.Services[2], ws.Services[3]
	if db.Ready.Command.Value != "pg_isready" || db.Ready.Timeout.Value != 90*time.Second {
		t.Errorf("ready of db = %+v", db.Ready)
	}
	if !migrate.IsTask() || orders.IsTask() || web.IsTask() {
		t.Error("only migrate is a task")
	}
	var names []string
	for _, name := range orders.DependsOn {
		names = append(names, name.Value)
	}
	if !slices.Equal(names, []string{"migrate", "db"}) || orders.DependsOn[1].Pos.Line != 7 {
		t.Errorf("depends_on of orders = %+v", orders.DependsOn)
	}
	if orders.Ready.HTTP.Value != "/health" || !orders.RestartsOnFailure() || web.RestartsOnFailure() || db.RestartsOnFailure() {
		t.Errorf("unexpected ready or restart: %+v, %+v", orders, web)
	}
	if !web.Ready.Log.Value.MatchString("compiled in 12 ms") {
		t.Errorf("log of web = %v", web.Ready.Log.Value)
	}
}

func TestLoadRefusesMistakesAboutTheStart(t *testing.T) {
	service := func(keys string) string {
		return "services:\n  a: { command: run, port: 1 }\n  b:\n    command: run\n" + keys
	}
	tests := []struct {
		name    string
		content string
		line    int
		reason  string
	}{
		{"unknown dependency", service("    depends_on: [a, ab]\n"), 5, `service "b" depends on "ab", which does not exist. The services are: a, b`},
		{"dependency as text", service("    depends_on: a\n"), 5, `depends_on of service "b" must be a list of services, such as [a], not "a"`},
		{"dependency as a map", service("    depends_on: [{ a: 1 }]\n"), 5, "must be text, not a map"},
		{"same dependency twice", service("    depends_on: [a, a]\n"), 5, `"a" appears twice in depends_on of service "b"`},
		{"need of itself", service("    depends_on:\n      - a\n      - b\n"), 7, "a service cannot depend on itself: b needs b"},
		{"unknown type", service("    type: job\n"), 5, `type of service "b" must be service or task, not "job"`},
		{"unknown restart", service("    restart: always\n"), 5, `restart of service "b" must be no or on-failure, not "always"`},
		{"ready as text", service("    ready: /health\n"), 5, `ready of service "b" must be a map, not "/health"`},
		{"unknown check", service("    ready: { tcp: 1 }\n"), 5, `unknown key "tcp" in ready of service "b", the known keys are: http, log, command, timeout`},
		{"two checks", service("    ready:\n      log: x\n      http: http://localhost:1\n"), 7, `ready of service "b" has both log and http, keep one`},
		{"no check", service("    ready: { timeout: 10s }\n"), 5, `ready of service "b" has nothing to check, add http, log or command, or a port to the service`},
		{"path without a port", service("    ready: { http: /health }\n"), 5, "a path needs a port"},
		{"neither path nor URL", service("    port: 2\n    ready: { http: localhost/health }\n"), 6, `must be a path such as /health or a full URL, not "localhost/health"`},
		{"URL without a host", service("    ready: { http: \"http:///health\" }\n"), 5, "must be a path such as /health or a full URL"},
		{"bad pattern", service("    ready: { log: \"(\" }\n"), 5, "missing closing )"},
		{"timeout without a unit", service("    port: 2\n    ready: { timeout: 60 }\n"), 6, `must be a duration such as 60s or 2m, not "60"`},
		{"negative timeout", service("    port: 2\n    ready: { timeout: -1s }\n"), 6, "must be a duration such as"},
		{"task with a port", service("    type: task\n    port: 2\n"), 6, `service "b" is a task, which ends, so it cannot have a port`},
		{"task with a check", service("    type: task\n    ready: { log: x }\n"), 6, `service "b" is a task, which is ready when it succeeds, so it cannot have ready`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), test.content))
			var problems workspace.Problems
			if !errors.As(err, &problems) {
				t.Fatalf("got %v, want problems with a position", err)
			}
			if len(problems) != 1 || problems[0].Pos.Line != test.line || !strings.Contains(problems[0].Message, test.reason) {
				t.Errorf("got %v\nwant one problem on line %d with %q", problems, test.line, test.reason)
			}
		})
	}
}

func TestLoadShowsThePathOfEachCycle(t *testing.T) {
	_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  web: { command: run, depends_on: [orders] }
  orders: { command: run, depends_on: [db, billing] }
  billing: { command: run, depends_on: [mailer] }
  mailer: { command: run, depends_on: [db, orders] }
  db: { command: run }
  one: { command: run, depends_on: [two] }
  two: { command: run, depends_on: [one] }
`))
	var problems workspace.Problems
	if !errors.As(err, &problems) || len(problems) != 2 {
		t.Fatalf("got %v, want one problem for each cycle", err)
	}
	for i, want := range []struct {
		line, column int
		message      string
	}{
		{5, 44, "depends_on makes a cycle: orders needs billing, billing needs mailer, mailer needs orders"},
		{8, 37, "depends_on makes a cycle: one needs two, two needs one"},
	} {
		if p := problems[i]; p.Message != want.message || p.Pos.Line != want.line || p.Pos.Column != want.column {
			t.Errorf("problem %d = %v, want %d:%d %s", i, p, want.line, want.column, want.message)
		}
	}
}
