package e2e

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestRender(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  billing: { command: sleep 1000, port: 3002, remotes: { int: https://billing.int.example.com } }
  orders:
    command: sleep 1000
    env: { BILLING_URL: "${billing.url}", LEVEL: debug }
    files:
      - { target: .env, set: { BILLING: "${billing.host}" } }
      - { target: out.ts, template: out.tmpl }
`)
	testkit.Write(t, filepath.Join(term.dir, "out.tmpl"), "export const billing = '${billing.url}';\n")
	want := `command: sleep 1000
BILLING_URL=http://localhost:3002
LEVEL=debug
--- .env (set)
BILLING=localhost
--- out.ts (template out.tmpl)
export const billing = '${billing.url}';
`
	if got := term.must("render", "orders"); got != strings.ReplaceAll(want, "${billing.url}", "http://localhost:3002") {
		t.Errorf("got\n%s", got)
	}
	term.must("mode", "billing", "int")
	var config api.Config
	if err := json.Unmarshal([]byte(term.must("render", "orders", "--json")), &config); err != nil {
		t.Fatal(err)
	}
	if f := config.Files[1]; f.Content == nil || *f.Content != "export const billing = 'https://billing.int.example.com';\n" {
		t.Errorf("%+v", config.Files)
	}
	// Nothing was started or written.
	if term.status()["orders"].State != api.StateStopped || testkit.Read(filepath.Join(term.dir, "out.ts")) != "" {
		t.Error("render started something")
	}

	term.must("mode", "billing", "off")
	stdout, stderr, code := term.run("render", "orders")
	if code != 4 || !strings.Contains(stderr, "BILLING_URL: ") || !strings.Contains(stderr, "billing is off") || !strings.Contains(stdout, "LEVEL=debug") {
		t.Errorf("code %d\n%s%s", code, stdout, stderr)
	}
	term.fails(2, "render", "ordres")
}
