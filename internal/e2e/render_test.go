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

func TestRenderMasksLikeConfig(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `secrets: [API_KEY]
services:
  orders:
    command: sleep 1000
    env:
      API_KEY: key-not-a-real-secret
      DATABASE_URL: "postgres://app:${env.LAZY_PASSWORD}@localhost:5432/orders"
    files:
      - { target: .env, set: { TOKEN: "${env.LAZY_PASSWORD}" } }
      - { target: out.txt, template: out.tmpl }
`)
	testkit.Write(t, filepath.Join(term.dir, "out.tmpl"), "password=${env.LAZY_PASSWORD}\n")
	term.env = []string{"LAZY_PASSWORD=" + theSecret}

	stdout, stderr, code := term.run("render", "orders")
	want := `command: sleep 1000
API_KEY=********
DATABASE_URL=postgres://app:********@localhost:5432/orders
--- .env (set)
TOKEN=********
--- out.txt (template out.tmpl)
password=********
`
	if code != 0 || stdout != want || stderr != "******** hides a secret. To see it: lazydev render orders --reveal\n" {
		t.Errorf("code %d\n%s%s", code, stdout, stderr)
	}
	out := term.must("render", "orders", "--json")
	if strings.Contains(out, theSecret) || strings.Contains(out, "key-not-a-real-secret") || !strings.Contains(out, `"content":"password=********\n"`) {
		t.Errorf("the json shows a secret, or no content:\n%s", out)
	}

	stdout, stderr, code = term.run("render", "orders", "--reveal")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "API_KEY=key-not-a-real-secret\n") ||
		!strings.Contains(stdout, "TOKEN="+theSecret+"\n") || !strings.Contains(stdout, "password="+theSecret+"\n") {
		t.Errorf("code %d\n%s%s", code, stdout, stderr)
	}
	if out := term.must("render", "orders", "--json", "--reveal"); !strings.Contains(out, `"content":"password=`+theSecret+`\n"`) {
		t.Errorf("no secret in\n%s", out)
	}
}
