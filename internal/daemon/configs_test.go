package daemon_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// setConfig changes the config of services, and has to succeed.
func setConfig(t *testing.T, c *client.Client, ws api.Workspace, config string, services ...string) api.Workspace {
	t.Helper()
	result, err := c.SetConfig(t.Context(), ws.ID, api.ConfigRequest{Services: services, Config: config, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("config %q for %v: %+v, %v", config, services, result.Failures, err)
	}
	return result.Workspace
}

func TestConfigChangesWhatAServiceIs(t *testing.T) {
	t.Setenv("PAYMENTS", "of the terminal")
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders:
    command: echo "base $LEVEL $PAYMENTS $KEPT" > seen; sleep 1000
    env: { LEVEL: info, PAYMENTS: real, KEPT: "1" }
    configs:
      debug:
        command: echo "debug $LEVEL $PAYMENTS $KEPT" > seen; sleep 1000
        env: { LEVEL: debug, PAYMENTS: null }
      quiet: { env: { LEVEL: error } }
  web: { command: sleep 1000 }
`)
	before := mustUp(t, c, ws)
	waitFile(t, ws, "seen", "base info real 1")
	orders := service(t, before, "orders")
	if orders.Config != "default" || orders.DefaultConfig != "default" || len(orders.Outdated) != 0 {
		t.Errorf("unexpected service: %+v", orders)
	}
	var configs []string
	for _, config := range orders.Configs {
		configs = append(configs, config.Name+":"+strings.Join(config.Changes, ","))
	}
	if want := []string{"default:", "debug:command,LEVEL,PAYMENTS", "quiet:LEVEL"}; !slices.Equal(configs, want) {
		t.Errorf("configs = %q, want %q", configs, want)
	}
	if web := service(t, before, "web"); web.Config != "default" || len(web.Configs) != 1 || web.Configs[0].Changes == nil {
		t.Errorf("a service without configs has %+v", web.Configs)
	}

	// What runs keeps its process, and says what is old.
	now := setConfig(t, c, ws, "debug", "orders")
	orders = service(t, now, "orders")
	if orders.Config != "debug" || orders.State != api.StateRunning || *orders.PID != *service(t, before, "orders").PID ||
		!slices.Equal(orders.Outdated, []string{"command", "LEVEL", "PAYMENTS"}) || !strings.Contains(orders.Command, "base") {
		t.Errorf("unexpected service after the choice: %+v", orders)
	}
	if web := service(t, now, "web"); len(web.Outdated) != 0 {
		t.Errorf("the config of another service marks web: %+v", web)
	}
	if orders = service(t, restart(t, c, ws, "orders"), "orders"); len(orders.Outdated) != 0 || !strings.Contains(orders.Command, "debug") {
		t.Errorf("unexpected service after its restart: %+v", orders)
	}
	// Without a variable of the workspace, the one of the terminal is back.
	waitFile(t, ws, "seen", "debug debug of the terminal 1")

	if orders = service(t, setConfig(t, c, ws, "quiet", "orders"), "orders"); !slices.Equal(orders.Outdated, []string{"command", "LEVEL", "PAYMENTS"}) {
		t.Errorf("outdated = %v", orders.Outdated)
	}
	restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "base error real 1")
	if orders = service(t, setConfig(t, c, ws, "", "orders"), "orders"); orders.Config != "default" || !slices.Equal(orders.Outdated, []string{"LEVEL"}) {
		t.Errorf("unexpected service back in its default config: %+v", orders)
	}
	// Nothing is old once the running config is chosen again.
	if orders = service(t, setConfig(t, c, ws, "quiet", "orders"), "orders"); len(orders.Outdated) != 0 {
		t.Errorf("outdated = %v", orders.Outdated)
	}
}

func TestConfigChangesWhatAServiceNeeds(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders:
    command: sleep 1000
    depends_on: [billing]
    configs:
      alone: { depends_on: [] }
      mock: { depends_on: [billing-mock], ready: { command: "test -e ready" } }
  billing: { command: sleep 1000, depends_on: [billing-db] }
  billing-db: { command: sleep 1000 }
  billing-mock: { command: sleep 1000 }
`)
	expect := func(now api.Workspace, want string) {
		t.Helper()
		if got := states(now); got != want {
			t.Errorf("states are %s\nwant %s", got, want)
		}
	}
	touch(t, ws, "ready")
	setConfig(t, c, ws, "mock", "orders")
	expect(mustUp(t, c, ws, "orders"), "orders=running billing-mock=running")
	now := setConfig(t, c, ws, "alone", "orders")
	if orders := service(t, now, "orders"); !slices.Equal(orders.Outdated, []string{"depends_on", "ready"}) || len(orders.DependsOn) != 0 {
		t.Errorf("unexpected service: %+v", orders)
	}
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	expect(mustUp(t, c, ws, "orders"), "orders=running")

	// A restart starts what the new config needs.
	expect(setConfig(t, c, ws, "", "orders"), "orders=running billing=stopped billing-db=stopped billing-mock=stopped")
	expect(restart(t, c, ws, "orders"), "orders=running billing=running billing-db=running")
}

// A mock that one config needs does not start with the others, and neither does
// what the mock replaces.
func TestOnlyWhatTheConfigsNeedStarts(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders:
    command: sleep 1000
    depends_on: [billing]
    configs:
      mock: { depends_on: [billing-mock] }
      alone: { depends_on: [] }
  billing: { command: sleep 1000, depends_on: [db] }
  billing-mock: { command: sleep 1000 }
  db: { command: sleep 1000 }
  web: { command: sleep 1000 }
`)
	for config, want := range map[string]string{
		"":      "orders=running billing=running billing-mock=stopped db=running web=running",
		"mock":  "orders=running billing=stopped billing-mock=running db=stopped web=running",
		"alone": "orders=running billing=stopped billing-mock=stopped db=stopped web=running",
	} {
		setConfig(t, c, ws, config, "orders")
		if got := states(mustUp(t, c, ws)); got != want {
			t.Errorf("with the config %q, states are %s\nwant %s", config, got, want)
		}
		if _, err := c.Down(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// What waits has received nothing yet, so it goes on with the new config.
func TestWaitingServiceFollowsItsConfig(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders:
    command: echo "$LEVEL" > seen; sleep 1000
    depends_on: [slow]
    env: { LEVEL: info }
    configs:
      mock: { depends_on: [mock], env: { LEVEL: debug } }
  slow: { command: sleep 1000, ready: { command: "test -e go" } }
  mock: { command: sleep 1000 }
`)
	startNow(t, h, ws, "orders")
	waitStates(t, c, ws, "orders=waiting slow=starting mock=stopped")
	setConfig(t, c, ws, "mock", "orders")
	waitStates(t, c, ws, "orders=running slow=starting mock=running")
	waitFile(t, ws, "seen", "debug")
	if orders := service(t, current(t, c, ws), "orders"); len(orders.Outdated) != 0 {
		t.Errorf("outdated = %v", orders.Outdated)
	}
}

// The command of a task is what it does, so another command is another task.
func TestTaskRunsAgainWithAnotherCommand(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders: { command: sleep 1000, depends_on: [migrate] }
  migrate:
    type: task
    command: echo run >> runs
    configs:
      fixtures: { command: "echo run >> runs; echo filled > fixtures" }
`)
	mustUp(t, c, ws, "orders")
	mustUp(t, c, ws, "orders")
	if got := runs(ws); got != 1 {
		t.Fatalf("the task ran %d times, want once", got)
	}
	setConfig(t, c, ws, "fixtures", "migrate")
	restart(t, c, ws, "orders")
	waitFile(t, ws, "fixtures", "filled")
	restart(t, c, ws, "orders")
	if got := runs(ws); got != 2 {
		t.Errorf("the task ran %d times, want twice", got)
	}
}

// The rules about modes apply to the final definition.
func TestConfigWithModes(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders:
    command: sleep 1000
    configs: { linked: { env: { URL: "${billing.url}" } } }
  migrate:
    type: task
    command: touch migrated
    configs: { shared: { env: { URL: "${billing.url}" } } }
  billing: { command: sleep 1000, port: 3002, remotes: { int: https://a.b }, configs: { debug: { env: { A: "1" } } } }
`)
	setMode(t, c, ws, "int", "billing")
	now := setConfig(t, c, ws, "shared", "migrate")
	if got := states(now); got != "orders=stopped migrate=skipped billing=remote" {
		t.Errorf("states are %s", got)
	}
	if now = setConfig(t, c, ws, "", "migrate"); service(t, now, "migrate").State != api.StateStopped {
		t.Errorf("states are %s", states(now))
	}

	setMode(t, c, ws, "off", "billing")
	if now = setConfig(t, c, ws, "linked", "orders"); len(now.Warnings) != 1 || !strings.Contains(now.Warnings[0], "URL has no value, because billing is off") {
		t.Errorf("warnings = %q", now.Warnings)
	}

	// The two choices are separate, and one for a service that is elsewhere
	// waits for its return.
	now = setConfig(t, c, ws, "debug", "billing")
	if billing := service(t, now, "billing"); billing.Mode != "off" || billing.State != api.StateOff || billing.Config != "debug" {
		t.Errorf("unexpected service: %+v", billing)
	}
	now = setMode(t, c, ws, "")
	if billing := service(t, now, "billing"); billing.Mode != "local" || billing.Config != "debug" {
		t.Errorf("the default mode changed the config: %+v", billing)
	}
	setMode(t, c, ws, "int", "billing")
	now = setConfig(t, c, ws, "")
	if billing := service(t, now, "billing"); billing.Mode != "int" || billing.Config != "default" || service(t, now, "orders").Config != "default" {
		t.Errorf("the default configs changed the mode: %+v", now.Services)
	}
}

func TestConfigsAreRemembered(t *testing.T) {
	const content = `services:
  orders: { command: sleep 1000, configs: { debug: { env: { A: "1" } }, mock: {} } }
  web: { command: sleep 1000, config: debug, configs: { debug: { env: { A: "1" } } } }
`
	h := home.Home{Dir: testkit.Home(t)}
	shop := api.Workspace{File: testkit.Write(t, filepath.Join(testkit.Dir(t), "lazydev.yaml"), content)}
	expect := func(t *testing.T, now api.Workspace, want string, warnings ...string) {
		t.Helper()
		var configs []string
		for _, s := range now.Services {
			configs = append(configs, s.Name+"="+s.Config)
		}
		if got := strings.Join(configs, " "); got != want || !slices.Equal(now.Warnings, warnings) {
			t.Errorf("configs are %s, want %s\nwarnings = %q, want %q", got, want, now.Warnings, warnings)
		}
	}
	// Each step has a daemon of its own.
	step := func(name string, do func(t *testing.T, c *client.Client, ws api.Workspace)) {
		t.Run(name, func(t *testing.T) {
			c, _ := testkit.Daemon(t, h.Dir)
			do(t, c, reopen(t, c, shop, ""))
		})
	}
	const gone = "the config debug that was chosen for orders is not in the file any more, so its default applies: default"

	step("choose", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "orders=default web=debug")
		setConfig(t, c, ws, "debug", "orders")
		expect(t, setConfig(t, c, ws, "default", "web"), "orders=debug web=default")
	})
	step("the choice is back", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "orders=debug web=default")
	})
	step("the config leaves the file", func(t *testing.T, c *client.Client, ws api.Workspace) {
		now := reopen(t, c, ws, strings.Replace(content, "{ debug:", "{ trace:", 1))
		expect(t, now, "orders=default web=default", gone)
		if value := configOf(t, c, ws, "orders"); value.Config != "default" || len(value.Variables) != 0 {
			t.Errorf("the old config still applies: %+v", value)
		}
	})
	step("it comes back, as with another git branch", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "orders=default web=default", gone)
		expect(t, reopen(t, c, ws, content), "orders=debug web=default")
	})
	step("back to the defaults", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, setConfig(t, c, ws, ""), "orders=default web=debug")
	})
	step("nothing is remembered any more", func(t *testing.T, _ *client.Client, ws api.Workspace) {
		expect(t, ws, "orders=default web=debug")
	})
}

func TestConfigRefusals(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders: { command: sleep 1000, configs: { debug: {} } }
  web: { command: sleep 1000 }
`)
	for name, test := range map[string]struct {
		config   string
		services []string
		code     api.ErrorCode
		reason   string
	}{
		"unknown config":      {"prod", []string{"orders"}, api.CodeConfigNotFound, `orders has no config "prod", it has: default, debug`},
		"none in the file":    {"debug", []string{"web"}, api.CodeConfigNotFound, `web has no config "debug", it has: default`},
		"one of the two":      {"debug", []string{"orders", "web"}, api.CodeConfigNotFound, `web has no config "debug"`},
		"unknown service":     {"debug", []string{"order"}, api.CodeServiceNotFound, `"order"`},
		"a config for nobody": {"debug", nil, api.CodeBadRequest, "name the services"},
	} {
		_, err := c.SetConfig(t.Context(), ws.ID, api.ConfigRequest{Services: test.services, Config: test.config, SwitchOptions: noRestart})
		if errorCode(err) != test.code || !strings.Contains(err.Error(), test.reason) {
			t.Errorf("%s: got %v, want %s with %q", name, err, test.code, test.reason)
		}
	}
	if _, err := c.SetConfig(t.Context(), "absent", api.ConfigRequest{Services: []string{"orders"}, Config: "debug", SwitchOptions: noRestart}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown workspace: got %v", err)
	}
	if now := current(t, c, ws); service(t, now, "orders").Config != "default" {
		t.Error("a refused request changed a config")
	}
}

func configOf(t *testing.T, c *client.Client, ws api.Workspace, name string) api.Config {
	t.Helper()
	config, err := c.Config(t.Context(), ws.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestConfigSaysWhereEachValueComesFrom(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders:
    command: sleep 1000
    depends_on: [web, billing]
    env: { LEVEL: info, PORT: "1", PAYMENTS: real, EMPTY: "" }
    configs:
      debug:
        command: sleep 2000
        ready: { command: "true", timeout: 90s }
        env: { LEVEL: debug, PAYMENTS: null, EMPTY: "", TRACE: "1" }
      alone: { depends_on: [] }
  web: { command: sleep 1000 }
  billing: { command: sleep 1000 }
`)
	expect := func(want string) {
		t.Helper()
		value := configOf(t, c, ws, "orders")
		got := value.Config + "\n"
		show := func(running *string) string {
			if running == nil {
				return "null"
			}
			return *running
		}
		for _, s := range value.Settings {
			got += strings.Join([]string{s.Name, s.Value, s.From, show(s.Running)}, "|") + "\n"
		}
		for _, v := range value.Variables {
			got += strings.Join([]string{v.Name, v.Value, v.From, show(v.Running)}, "|") + "\n"
		}
		for _, v := range value.Removed {
			got += strings.Join([]string{"removed " + v.Name, v.From, show(v.Running)}, "|") + "\n"
		}
		if got != want {
			t.Errorf("the config is\n%s\nwant\n%s", got, want)
		}
	}
	expect(`default
command|sleep 1000|default|null
depends_on|billing, web|default|null
EMPTY||default|null
LEVEL|info|default|null
PAYMENTS|real|default|null
PORT|1|default|null
`)
	mustUp(t, c, ws)
	setConfig(t, c, ws, "debug", "orders")
	expect(`debug
command|sleep 2000|debug|sleep 1000
depends_on|billing, web|default|billing, web
ready|command: true, timeout: 1m30s|debug|
EMPTY||debug|
LEVEL|debug|debug|info
PORT|1|default|1
TRACE|1|debug|null
removed PAYMENTS|debug|real
`)
	setConfig(t, c, ws, "alone", "orders")
	expect(`alone
command|sleep 1000|default|sleep 1000
depends_on||alone|billing, web
EMPTY||default|
LEVEL|info|default|info
PAYMENTS|real|default|real
PORT|1|default|1
`)
	restart(t, c, ws, "orders")
	setConfig(t, c, ws, "debug", "orders")
	restart(t, c, ws, "orders")
	setConfig(t, c, ws, "", "orders")
	// Only the running process still has TRACE.
	expect(`default
command|sleep 1000|default|sleep 2000
depends_on|billing, web|default|billing, web
EMPTY||default|
LEVEL|info|default|debug
PAYMENTS|real|default|null
PORT|1|default|1
removed TRACE||1
`)
	if value := configOf(t, c, ws, "web"); value.Removed == nil || len(value.Settings) != 1 {
		t.Errorf("unexpected config: %+v", value)
	}
}

// A service that left the file is still shown with what it was.
func TestRemovedServiceKeepsItsConfig(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  web: { command: sleep 1000 }
  orders: { command: sleep 1000, configs: { debug: { command: sleep 2000, env: { A: "1" } } } }
`)
	setConfig(t, c, ws, "debug", "orders")
	mustUp(t, c, ws)
	now := reopen(t, c, ws, "services: { web: { command: sleep 1000 } }\n")
	if orders := service(t, now, "orders"); orders.Config != "debug" || orders.Command != "sleep 2000" || len(now.Warnings) != 0 {
		t.Errorf("unexpected service: %+v, %q", orders, now.Warnings)
	}
	if value := configOf(t, c, ws, "orders"); len(value.Variables) != 1 || value.Variables[0].From != "debug" {
		t.Errorf("unexpected config: %+v", value)
	}
}

func TestEditedConfigMarksWhatRuns(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	const content = "services: { orders: { command: sleep 1000, configs: { debug: { env: { A: \"1\" } }, other: { env: { A: \"1\" } } } } }\n"
	ws := open(t, c, content)
	setConfig(t, c, ws, "debug", "orders")
	mustUp(t, c, ws)
	if now := reopen(t, c, ws, strings.Replace(content, `"1"`, `"2"`, 1)); !slices.Equal(service(t, now, "orders").Outdated, []string{"A"}) {
		t.Errorf("outdated = %v", service(t, now, "orders").Outdated)
	}
	// An edit of a config that is not in use changes nothing for what runs.
	if now := reopen(t, c, ws, content[:len(content)-20]+strings.Replace(content[len(content)-20:], `"1"`, `"2"`, 1)); len(service(t, now, "orders").Outdated) != 0 {
		t.Errorf("outdated = %v", service(t, now, "orders").Outdated)
	}
}

func TestConfigOfAContainer(t *testing.T) {
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	command := func(word string) string { return `sh -c 'trap "exit 0" TERM; sleep 1000 & wait $!' ` + word }
	ws := open(t, c, fmt.Sprintf(`services:
  db:
    image: %s
    command: %q
    env: { LEVEL: info, GONE: "1" }
    data: /kept
    configs:
      debug:
        command: %q
        env: { LEVEL: debug, GONE: null }
        ready: { command: "test -e /kept/ready || touch /kept/ready" }
`, testkit.SmallImage, command("base"), command("debug")))
	up(t, c, ws, "db=running")
	seen := func() string {
		return in(t, c, ws, "db", `echo "$LEVEL $GONE $(tr '\0' ' ' < /proc/1/cmdline | sed 's/.* //; s/ *$//')"; ls /kept`)
	}
	before := seen()
	now := setConfig(t, c, ws, "debug", "db")
	if db := service(t, now, "db"); !slices.Equal(db.Outdated, []string{"command", "ready", "GONE", "LEVEL"}) {
		t.Errorf("outdated = %v", db.Outdated)
	}
	restart(t, c, ws, "db")
	waitStates(t, c, ws, "db=running")
	after := seen()
	if !strings.HasPrefix(before, "info 1") || !strings.HasPrefix(after, "debug ") || strings.Contains(after, " 1") || !strings.Contains(after, "ready") {
		t.Errorf("the container has %q, then %q", before, after)
	}
}
