package workspace_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// A mistyped name comes with the one that was probably meant, whatever it names.
func TestLoadSuggestsTheNearestName(t *testing.T) {
	const file = `name: shop
services:
  orders:
    command: run
    port: 3001
    mode: LOCAL
    config: debgu
    configs: { debug: { env: { LEVEL: debug } } }
    remotes: { integration: https://orders.int.example.com }
    ready: { htpp: /health }
    files:
      - { target: .env, sets: { A: 1 } }
    restart: on-failures
  billing:
    comand: run
    environment: { ORDERS_URL: "${order.url}", ORDERS_HOST: "${orders.hots}" }
    depends_on: [oders]
    healthcheck: { http: /health }
    ports: 3002
presets:
  demo: { billling: local, orders: integ }
preset: dmeo
zebra: 1
`
	_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), file))
	var problems workspace.Problems
	if !errors.As(err, &problems) {
		t.Fatal(err)
	}
	want := []struct {
		line       int
		suggestion string
	}{
		{6, "local"}, {7, "debug"}, {10, "http"}, {12, "set"}, {13, "on-failure"},
		{15, "command"}, {16, "env"}, {16, "orders"}, {16, "host"}, {17, "orders"}, {18, "ready"}, {19, "port"},
		{21, "billing"}, {21, "integration"}, {22, "demo"}, {23, ""},
	}
	if len(problems) != len(want) {
		t.Errorf("got %d problems, want %d", len(problems), len(want))
	}
	for i, problem := range problems {
		if i < len(want) && (problem.Pos.Line != want[i].line || problem.Suggestion != want[i].suggestion) {
			t.Errorf("problem %d = %s\nwant line %d, %q", i, problem, want[i].line, want[i].suggestion)
		}
	}
	if got := problems[5].String(); got != problems[5].Pos.String()+`: unknown key "comand" in service "billing". Did you mean "command"?` {
		t.Errorf("text = %s", got)
	}
}

// Two keys of the same meaning would give mistakes that nobody made.
func TestLoadReadsAMistypedKeyOnce(t *testing.T) {
	_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  orders: { command: run, port: 3001, ports: ["3001:3001"] }
`))
	var problems workspace.Problems
	if !errors.As(err, &problems) || len(problems) != 1 || problems[0].Suggestion != "port" {
		t.Errorf("got %v", err)
	}
}
