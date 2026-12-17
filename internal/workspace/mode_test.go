package workspace_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

func load(t *testing.T, content string) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), content))
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestLoadReadsTheModesOfAService(t *testing.T) {
	ws := load(t, `services:
  billing:
    command: run
    port: 3002
    mode: integration
    remotes:
      staging: https://billing.staging.example.com
      integration: https://billing.int.example.com
  orders: { command: run, mode: off }
  web: { command: run }
`)
	for name, want := range map[string]struct {
		modes []string
		first string
	}{
		"billing": {[]string{"local", "staging", "integration", "off"}, "integration"},
		"orders":  {[]string{"local", "off"}, "off"},
		"web":     {[]string{"local", "off"}, "local"},
	} {
		service := ws.Service(name)
		if got := service.Modes(); !slices.Equal(got, want.modes) {
			t.Errorf("modes of %s = %v, want %v", name, got, want.modes)
		}
		if got := service.DefaultMode(); got != want.first {
			t.Errorf("default mode of %s = %s, want %s", name, got, want.first)
		}
	}
}

func TestAddressFollowsTheMode(t *testing.T) {
	ws := load(t, `services:
  billing:
    command: run
    port: 3002
    remotes:
      plain: http://billing.example.com
      secure: https://billing.example.com
      exact: https://billing.example.com:8443
      deep: https://example.com/team/billing/
      query: "https://example.com/billing?tenant=1"
      upper: HTTPS://Billing.example.com
      six: "http://[::1]:8080"
      database: postgres://reader@db.example.com:6432/billing
      unknown: redis://cache.example.com
  worker: { command: run }
`)
	for mode, want := range map[string]string{
		"local":    "http://localhost:3002 localhost 3002",
		"plain":    "http://billing.example.com billing.example.com 80",
		"secure":   "https://billing.example.com billing.example.com 443",
		"exact":    "https://billing.example.com:8443 billing.example.com 8443",
		"deep":     "https://example.com/team/billing example.com 443",
		"query":    "https://example.com/billing?tenant=1 example.com 443",
		"upper":    "HTTPS://Billing.example.com Billing.example.com 443",
		"six":      "http://[::1]:8080 ::1 8080",
		"database": "postgres://reader@db.example.com:6432/billing db.example.com 6432",
		"unknown":  "redis://cache.example.com cache.example.com ",
		"off":      "  ",
		"absent":   "  ",
	} {
		a := ws.Service("billing").Address(mode)
		if got := fmt.Sprintf("%s %s %s", a.URL, a.Host, a.Port); got != want {
			t.Errorf("address of %s = %q, want %q", mode, got, want)
		}
	}
	if a := ws.Service("worker").Address("local"); a != (workspace.Address{}) {
		t.Errorf("a service without a port has the address %+v", a)
	}
}

func TestLoadRefusesMistakesAboutModes(t *testing.T) {
	service := func(keys string) string { return "services:\n  billing:\n    command: run\n" + keys }
	tests := []struct {
		name         string
		content      string
		line, column int
		reason       string
	}{
		{"unknown mode", service("    remotes: { integration: https://a.b }\n    mode: prod\n"), 5, 11,
			`mode of service "billing" must be one of: local, integration, off, not "prod"`},
		{"mode of a service without remotes", service("    mode: integration\n"), 4, 11, "must be one of: local, off"},
		{"mode before the remotes", service("    mode: prod\n    remotes: { integration: https://a.b }\n"), 4, 11, "local, integration, off"},
		{"mode as a list", service("    mode: [local]\n"), 4, 11, "must be text, not a list"},
		{"remotes as a list", service("    remotes: [https://a.b]\n"), 4, 14, `remotes of service "billing" must be a map`},
		{"remote named local", service("    remotes: { local: https://a.b }\n"), 4, 16, `"local" is a mode that every service has`},
		{"remote named off", service("    remotes: { off: https://a.b }\n"), 4, 16, `"off" is a mode that every service has`},
		{"remote with a bad name", service("    remotes: { my.env: https://a.b }\n"), 4, 16, `remote name "my.env"`},
		{"remote without a scheme", service("    remotes: { int: billing.example.com }\n"), 4, 21,
			`remote "int" of service "billing" must be a full address, such as https://billing.example.com, not "billing.example.com"`},
		{"remote with a port and no scheme", service("    remotes: { int: \"billing:8080\" }\n"), 4, 21, "must be a full address"},
		{"remote without a host", service("    remotes: { int: \"https:///billing\" }\n"), 4, 21, "must be a full address"},
		{"remote with a bad port", service("    remotes: { int: \"https://a.b:99999\" }\n"), 4, 21, "must be a full address"},
		{"remote as a map", service("    remotes: { int: { url: https://a.b } }\n"), 4, 21, "must be text, not a map"},
		{"task with remotes", service("    type: task\n    remotes: { int: https://a.b }\n"), 5, 16,
			`service "billing" is a task, which has no address, so it cannot have remotes`},
		{"allow_remote as text", service("    type: task\n    allow_remote: yes please\n"), 5, 19,
			`allow_remote of service "billing" must be true or false, not "yes please"`},
		{"allow_remote of a service", service("    allow_remote: true\n"), 4, 19,
			`allow_remote of service "billing" only goes with type: task`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { refuses(t, test.content, test.line, test.column, test.reason) })
	}
}

// refuses checks that a file has exactly one problem.
func refuses(t *testing.T, content string, line, column int, reason string) {
	t.Helper()
	_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), content))
	var problems workspace.Problems
	if !errors.As(err, &problems) {
		t.Fatalf("got %v, want problems with a position", err)
	}
	p := problems[0]
	if len(problems) != 1 || p.Pos.Line != line || p.Pos.Column != column || !strings.Contains(p.Message, reason) {
		t.Errorf("got %v\nwant one problem at %d:%d with %q", problems, line, column, reason)
	}
}

func TestLoadFindsTheReferences(t *testing.T) {
	ws := load(t, `services:
  billing: { command: run, port: 3002 }
  orders:
    command: run
    env:
      URL: "${billing.url}/v1?from=$HOME&raw=$${billing.url}&port=${billing.port}"
      PLAIN: $5 {}
      NUMBER: 3
`)
	orders := ws.Service("orders")
	text := orders.Env["URL"].Value
	var names []string
	for _, r := range text.References() {
		names = append(names, r.Name+"/"+r.Field+"@"+text.String()[r.Offset:][:3])
	}
	if want := []string{"billing/url@${b", "billing/port@${b"}; !slices.Equal(names, want) {
		t.Errorf("references = %v, want %v", names, want)
	}
	for name, want := range map[string]string{
		"URL":    "<url>/v1?from=$HOME&raw=${billing.url}&port=<port>",
		"PLAIN":  "$5 {}",
		"NUMBER": "3",
	} {
		got, err := orders.Env[name].Value.Resolve(func(r expand.Reference) (string, error) { return "<" + r.Field + ">", nil })
		if err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestLoadRefusesBadReferences(t *testing.T) {
	file := func(env string) string {
		return `services:
  billing: { command: run, port: 3002, remotes: { int: https://a.b } }
  worker: { command: run }
  queue: { command: run, remotes: { int: redis://a.b } }
  migrate: { command: run, type: task }
  orders:
    command: run
    env:
` + env
	}
	tests := []struct {
		name         string
		env          string
		line, column int
		reason       string
	}{
		{"unknown service", "      A: ${biling.url}\n", 9, 10,
			`variable A of service "orders" uses ${biling.url}, but no service is named "biling". The services are: billing, worker, queue, migrate, orders`},
		{"unknown field", "      A: ${billing.uri}\n", 9, 10,
			`variable A of service "orders" uses ${billing.uri}, but the fields of a service are: url, host, port`},
		{"second one", "      A: ${billing.url}/${biling.port}\n", 9, 25, "${biling.port}"},
		{"inside quotes", "      A: \"${billing.url} é ${biling.url}\"\n", 9, 28, "${biling.url}"},
		{"after a literal one", "      A: $${biling.url} ${biling.url}\n", 9, 25, "${biling.url}"},
		{"on another line", "      A: |\n        first\n        at ${biling.url}\n", 11, 12, "${biling.url}"},
		{"folded", "      A: >-\n        first\n        ${billing.url}\n        ${biling.url}\n", 12, 9, "${biling.url}"},
		{"no dot", "      A: ${HOME}/x\n", 9, 10,
			`${HOME} is not a reference such as ${billing.url}. For this exact text, write $${HOME}`},
		{"not closed", "      A: x ${billing.url\n", 9, 12, `"${" has no closing "}"`},
		{"empty", "      A: \"${}\"\n", 9, 11, "${} is not a reference"},
		{"spaces", "      A: ${ billing.url }\n", 9, 10, "${ billing.url } is not a reference"},
		{"too many dots", "      A: ${billing.url.host}\n", 9, 10, "${billing.url.host} is not a reference"},
		{"service without an address", "      A: ${worker.url}\n", 9, 10,
			`variable A of service "orders" uses ${worker.url}, but "worker" has neither a port nor a remote, so it has no address`},
		{"task", "      A: ${migrate.host}\n", 9, 10, `"migrate" has neither a port nor a remote`},
		{"port that no mode gives", "      A: ${queue.port}\n", 9, 10,
			`variable A of service "orders" uses ${queue.port}, but "queue" has no port in any mode. Write it in the address of its remote "int"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { refuses(t, file(test.env), test.line, test.column, test.reason) })
	}
}

func TestReferencesMayGoBothWaysAndToTheServiceItself(t *testing.T) {
	load(t, `services:
  orders: { command: run, port: 1, env: { SELF: "${orders.port}", BILLING: "${billing.url}" } }
  billing: { command: run, port: 2, env: { ORDERS: "${orders.url}" } }
`)
}
