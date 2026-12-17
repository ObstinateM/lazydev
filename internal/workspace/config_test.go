package workspace_test

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// env returns the variables of a service as the file writes them.
func env(s *workspace.Service) map[string]string {
	all := map[string]string{}
	for name, field := range s.Env {
		all[name] = field.Value.String()
	}
	return all
}

func TestConfigChangesOnlyWhatItMentions(t *testing.T) {
	// The configs come first on purpose: the order of the keys does not matter.
	ws := load(t, `shell: mise exec --
services:
  orders:
    config: debug
    configs:
      debug:
        command: pnpm start:debug
        env: { LOG_LEVEL: debug, TRACE: "1" }
      mock:
        depends_on: [billing-mock]
        ready: { log: ready }
        env: { BILLING_URL: null, PAYMENTS: "${billing-mock.url}" }
      nothing: {}
      port-only: { ready: {}, depends_on: [] }
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    depends_on: [billing]
    ready: { http: /health, timeout: 60s }
    env: { LOG_LEVEL: info, BILLING_URL: "${billing.url}" }
  billing: { command: run, port: 3002 }
  billing-mock: { command: run, port: 3003 }
`)
	orders, billing := ws.Service("orders"), ws.Service("billing")
	if got, want := orders.ConfigNames(), []string{"default", "debug", "mock", "nothing", "port-only"}; !slices.Equal(got, want) {
		t.Errorf("configs of orders = %v, want %v", got, want)
	}
	if got := billing.ConfigNames(); !slices.Equal(got, []string{"default"}) {
		t.Errorf("configs of billing = %v", got)
	}
	if orders.DefaultConfig() != "debug" || billing.DefaultConfig() != "default" {
		t.Errorf("default configs are %s and %s", orders.DefaultConfig(), billing.DefaultConfig())
	}

	for name, want := range map[string]struct {
		command, ready string
		needs          string
		env            map[string]string
	}{
		"default": {"pnpm start:dev", "http: /health, timeout: 1m0s", "billing",
			map[string]string{"LOG_LEVEL": "info", "BILLING_URL": "${billing.url}"}},
		"debug": {"pnpm start:debug", "http: /health, timeout: 1m0s", "billing",
			map[string]string{"LOG_LEVEL": "debug", "TRACE": "1", "BILLING_URL": "${billing.url}"}},
		// ready is replaced as a whole: its timeout is gone with its path.
		"mock": {"pnpm start:dev", "log: ready", "billing-mock",
			map[string]string{"LOG_LEVEL": "info", "PAYMENTS": "${billing-mock.url}"}},
		"nothing": {"pnpm start:dev", "http: /health, timeout: 1m0s", "billing",
			map[string]string{"LOG_LEVEL": "info", "BILLING_URL": "${billing.url}"}},
		"port-only": {"pnpm start:dev", "", "",
			map[string]string{"LOG_LEVEL": "info", "BILLING_URL": "${billing.url}"}},
	} {
		s := orders.With(name)
		var needs []string
		for _, need := range s.DependsOn {
			needs = append(needs, need.Value)
		}
		if s.Using.Name != name || s.Command.Value != want.command || s.Ready.String() != want.ready ||
			strings.Join(needs, " ") != want.needs || !maps.Equal(env(s), want.env) {
			t.Errorf("%s: %s %q, ready %q, needs %v, env %v", name, s.Using.Name, s.Command.Value, s.Ready, needs, env(s))
		}
		// The rest is the same for all.
		if s.ID != orders.ID || s.Name != "orders" || s.Port.Value != 3001 || s.Shell.Value != "mise exec --" ||
			s.Dir != filepath.Join(filepath.Dir(ws.File), "apps/orders") || !slices.Equal(s.ConfigNames(), orders.ConfigNames()) {
			t.Errorf("%s: unexpected definition %+v", name, s)
		}
	}
	if orders.Ready.Timeout.Value != time.Minute {
		t.Errorf("a config changed the base: %+v", orders.Ready)
	}
	if orders.With("absent") != nil {
		t.Error("a config that does not exist has a definition")
	}
}

func TestConfigSaysWhatItSets(t *testing.T) {
	ws := load(t, `services:
  orders:
    command: run
    env: { A: 1, B: 2 }
    configs:
      debug: { env: { B: null, C: 3 }, command: debug }
`)
	for _, test := range []struct{ config, keys, variables string }{{"default", "", ""}, {"debug", "command", "B C"}} {
		using := ws.Service("orders").With(test.config).Using
		if keys, variables := strings.Join(using.Keys, " "), strings.Join(using.Variables, " "); keys != test.keys || variables != test.variables {
			t.Errorf("%s sets the keys %q and the variables %q", test.config, keys, variables)
		}
	}
}

func TestConfigOfAnImage(t *testing.T) {
	ws := load(t, `services:
  cache:
    image: redis:8
    port: 6380
    container_port: 6379
    data: /data
    command: redis-server --appendonly yes
    configs:
      loud: { command: "redis-server --loglevel 'debug'", ready: { command: redis-cli ping }, env: { A: 1 } }
      calm: { env: { A: 2 } }
`)
	for name, want := range map[string][]string{
		"default": {"redis-server", "--appendonly", "yes"},
		"loud":    {"redis-server", "--loglevel", "debug"},
		"calm":    {"redis-server", "--appendonly", "yes"},
	} {
		s := ws.Service("cache").With(name)
		if !slices.Equal(s.Arguments, want) || s.Image.Value != "redis:8" || s.ContainerPort.Value != 6379 ||
			!slices.Equal(s.DataPaths(), []string{"/data"}) || s.Dir != "" {
			t.Errorf("%s: unexpected definition %+v", name, s)
		}
	}
}

// Each mistake is shown inside the config, and only once.
func TestLoadRefusesMistakesInConfigs(t *testing.T) {
	service := func(configs string) string {
		return `services:
  billing: { command: run, port: 3002 }
  orders:
    command: run
    env: { A: 1 }
    configs:
      debug:
` + configs
	}
	tests := []struct {
		name         string
		content      string
		line, column int
		reason       string
	}{
		{"unknown key", service("        prot: 3\n"), 8, 9,
			`unknown key "prot" in config "debug" of service "orders", the known keys are: command, env, files, depends_on, ready`},
		{"key of the service only", service("        port: 3\n"), 8, 9, `unknown key "port" in config "debug" of service "orders"`},
		{"empty", service(""), 7, 13, `config "debug" of service "orders" must be a map, not empty`},
		{"command", service("        command: 3\n"), 8, 18, `command of config "debug" of service "orders" must be text, not "3"`},
		{"unknown dependency", service("        depends_on: [biling]\n"), 8, 22,
			`config "debug" of service "orders" depends on "biling", which does not exist. The services are: billing, orders`},
		{"dependency twice", service("        depends_on: [billing, billing]\n"), 8, 31, `appears twice in depends_on of config "debug" of service "orders"`},
		{"unknown service in a reference", service("        env: { B: \"x ${biling.url}\" }\n"), 8, 22,
			`variable B of config "debug" of service "orders" uses ${biling.url}, but no service is named "biling"`},
		{"two checks", service("        ready: { http: \"http://a.b\", command: x }\n"), 8, 47,
			`ready of config "debug" of service "orders" has both http and command, keep one`},
		{"path without a port", service("        ready: { http: /health }\n"), 8, 24, `a path needs a port, add one to service "orders"`},
		{"timeout alone", service("        ready: { timeout: 3s }\n"), 8, 16, "has nothing to check"},
		{"variable to remove that is not there", service("        env: { B: null }\n"), 8, 19,
			`variable B of config "debug" of service "orders" is null, which removes a variable, but the service has no B`},
		{"variable without a value", service("        env:\n          A:\n"), 9, 13,
			`variable A of config "debug" of service "orders" has no value, write "" for an empty one, or null to remove it`},
		{"removal in the base", "services: { orders: { command: run, env: { A: null } } }\n", 1, 47, `has no value, write "" for an empty one`},
		{"named default", "services:\n  orders:\n    command: run\n    configs: { default: { command: x } }\n", 4, 16,
			`"default" is the name of service "orders" without a config, so a config needs another name`},
		{"bad name", "services:\n  orders:\n    command: run\n    configs: { my.config: { command: x } }\n", 4, 16,
			`the config name "my.config" may only use letters, digits, dashes and underscores`},
		{"list", "services:\n  orders:\n    command: run\n    configs: [debug]\n", 4, 14, `configs of service "orders" must be a map, not a list`},
		{"unknown default", "services:\n  orders:\n    command: run\n    config: prod\n    configs: { debug: { command: x } }\n", 4, 13,
			`config of service "orders" must be one of: default, debug, not "prod"`},
		{"ready of a task", "services:\n  migrate:\n    command: run\n    type: task\n    configs: { a: { ready: { log: x } } }\n", 5, 28,
			`service "migrate" is a task, which is ready when it succeeds, so it cannot have ready`},
		{"command of an image", "services:\n  db:\n    image: redis:8\n    configs: { a: { command: \"a 'b\" } }\n", 4, 30,
			`command of config "a" of service "db" has a ' without its end`},
		// What the base has wrong is not said again for each config.
		{"mistake of the base", "services:\n  db:\n    image: redis:8\n    command: \"a 'b\"\n    configs: { a: { env: { A: 1 } }, b: {} }\n", 4, 14,
			`command of service "db" has a ' without its end`},
		{"dependency of the base", "services:\n  db:\n    command: run\n    depends_on: [x]\n    configs: { a: { env: { A: 1 } }, b: {} }\n", 4, 18,
			`service "db" depends on "x", which does not exist`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { refuses(t, test.content, test.line, test.column, test.reason) })
	}
}

func TestLoadRefusesCyclesOfConfigs(t *testing.T) {
	tests := []struct {
		name         string
		content      string
		line, column int
		reason       string
	}{
		{"one config with the base of another service", `services:
  orders:
    command: run
    configs: { full: { depends_on: [billing] } }
  billing: { command: run, depends_on: [orders] }
`, 4, 37, `depends_on makes a cycle when orders has the config "full": billing needs orders, orders needs billing`},
		{"itself", `services:
  orders:
    command: run
    configs: { full: { depends_on: [orders] } }
`, 4, 37, `a service cannot depend on itself: orders needs orders`},
		// Neither makes a cycle alone.
		{"two configs together", `services:
  orders:
    command: run
    configs: { full: { depends_on: [billing] } }
  billing:
    command: run
    configs: { solo: {}, other: { depends_on: [db, orders] } }
  db: { command: run }
`, 7, 52, `depends_on makes a cycle when orders has the config "full" and billing has the config "other": ` +
			`orders needs billing, billing needs orders`},
		{"through a service without configs", `services:
  a: { command: run, configs: { x: { depends_on: [b] } } }
  b: { command: run, depends_on: [c] }
  c: { command: run, depends_on: [d], configs: { y: { depends_on: [a] } } }
  d: { command: run }
`, 4, 68, `when a has the config "x" and c has the config "y": a needs b, b needs c, c needs a`},
		{"the base alone", `services:
  a: { command: run, depends_on: [b], configs: { x: { command: debug }, y: { depends_on: [b] } } }
  b: { command: run, depends_on: [a], configs: { x: { command: debug } } }
`, 3, 35, "depends_on makes a cycle: a needs b, b needs a"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { refuses(t, test.content, test.line, test.column, test.reason) })
	}
}

// No service can have two configs at once, so this is no cycle.
func TestConfigsOfOneServiceMayDisagree(t *testing.T) {
	ws := load(t, `services:
  a: { command: run, depends_on: [b], configs: { alone: { depends_on: [] }, other: { depends_on: [c] } } }
  b: { command: run, configs: { x: { depends_on: [c] } } }
  c: { command: run }
`)
	if needs := ws.Service("a").With("alone").DependsOn; len(needs) != 0 {
		t.Errorf("an empty list does not replace the one of the base: %+v", needs)
	}
}

// The check follows from a graph, so it is compared here with what it claims:
// to refuse a file exactly when some combination of configs has a cycle.
func TestCycleCheckMatchesEveryCombination(t *testing.T) {
	// Three services with two configs each, and every list of needs of at most
	// one other service.
	names := []string{"a", "b", "c"}
	needs := func(from, code int) string {
		others := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == names[from] })
		return []string{"", others[0], others[1]}[code]
	}
	refused := 0
	for code := range 3 * 3 * 3 * 3 * 3 * 3 {
		// wants[i][j] is what the service i needs with its config j.
		var wants [3][2]string
		content := "services:\n"
		rest := code
		for i, name := range names {
			for j := range 2 {
				wants[i][j] = needs(i, rest%3)
				rest /= 3
			}
			content += "  " + name + ": { command: run, depends_on: [" + wants[i][0] + "], configs: { x: { depends_on: [" + wants[i][1] + "] } } }\n"
		}
		cycle := false
		for combination := range 2 * 2 * 2 {
			need := func(i int) string { return wants[i][combination>>i&1] }
			for start := range names {
				at := names[start]
				for range names {
					if at != "" {
						at = need(slices.Index(names, at))
					}
				}
				cycle = cycle || at != ""
			}
		}
		_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), content))
		var problems workspace.Problems
		if errors.As(err, &problems) != cycle {
			t.Fatalf("a combination has a cycle: %v, and the answer is %v for\n%s", cycle, err, content)
		}
		if cycle {
			refused++
		}
	}
	if refused == 0 || refused == 729 {
		t.Errorf("%d files refused, so this test proves nothing", refused)
	}
}
