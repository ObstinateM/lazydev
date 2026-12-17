package daemon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// noRestart makes a choice without bringing it to what runs. Most tests are about
// the choice itself, and those of the switch are apart.
var noRestart = api.SwitchOptions{NoRestart: true}

// setMode changes the mode of services, and has to succeed.
func setMode(t *testing.T, c *client.Client, ws api.Workspace, mode string, services ...string) api.Workspace {
	t.Helper()
	result, err := c.SetMode(t.Context(), ws.ID, api.ModeRequest{Services: services, Mode: mode, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("mode %q for %v: %+v, %v", mode, services, result.Failures, err)
	}
	return result.Workspace
}

// mustUp starts services, and none may fail.
func mustUp(t *testing.T, c *client.Client, ws api.Workspace, services ...string) api.Workspace {
	t.Helper()
	return succeeds(t)(c.Up(t.Context(), ws.ID, services...))
}

func restart(t *testing.T, c *client.Client, ws api.Workspace, services ...string) api.Workspace {
	t.Helper()
	return succeeds(t)(c.Restart(t.Context(), ws.ID, services...))
}

func succeeds(t *testing.T) func(api.ActionResult, error) api.Workspace {
	return func(result api.ActionResult, err error) api.Workspace {
		t.Helper()
		if err != nil || len(result.Failures) != 0 {
			t.Fatalf("%+v, %v", result.Failures, err)
		}
		return result.Workspace
	}
}

// reopen reads the file again, after a change when there is a content.
func reopen(t *testing.T, c *client.Client, ws api.Workspace, content string) api.Workspace {
	t.Helper()
	if content != "" {
		testkit.Write(t, ws.File, content)
	}
	now, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)})
	if err != nil || now.Error != "" {
		t.Fatalf("%v, %s", err, now.Error)
	}
	return now
}

func TestReferencesFollowTheMode(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  billing:
    command: %q
    port: %d
    remotes:
      integration: https://example.com/billing
      staging: http://staging.example.com:8080
  orders:
    command: echo "$URL $HOST $PORT" > seen; sleep 1000
    depends_on: [billing]
    env: { URL: "${billing.url}/v1", HOST: "${billing.host}", PORT: "${billing.port}" }
  web: { command: sleep 1000 }
`, testkit.Helper(t, "listen", port), port))
	now := mustUp(t, c, ws)
	waitFile(t, ws, "seen", fmt.Sprintf("http://localhost:%[1]d/v1 localhost %[1]d", port))
	before := now

	now = setMode(t, c, ws, "integration", "billing")
	billing, orders := service(t, now, "billing"), service(t, now, "orders")
	if billing.State != api.StateRemote || billing.PID != nil || billing.Port != nil || !billing.Ready ||
		billing.Mode != "integration" || billing.DefaultMode != "local" || billing.URL != "https://example.com/billing" {
		t.Errorf("unexpected remote service: %+v", billing)
	}
	if testkit.Exists(*service(t, before, "billing").PID) {
		t.Error("the local process is still there")
	}
	wantModes := []api.Mode{
		{Name: "local", URL: fmt.Sprintf("http://localhost:%d", port)},
		{Name: "integration", URL: "https://example.com/billing"},
		{Name: "staging", URL: "http://staging.example.com:8080"},
		{Name: "off"},
	}
	if !slices.Equal(billing.Modes, wantModes) {
		t.Errorf("modes = %+v, want %+v", billing.Modes, wantModes)
	}
	// Those that run keep their process, and say what is old.
	if *orders.PID != *service(t, before, "orders").PID || !slices.Equal(orders.Outdated, []string{"HOST", "PORT", "URL"}) || len(orders.Missing) != 0 {
		t.Errorf("unexpected dependent service: %+v", orders)
	}
	if web := service(t, now, "web"); len(web.Outdated) != 0 || *web.PID != *service(t, before, "web").PID {
		t.Errorf("a service that uses nothing is concerned: %+v", web)
	}

	now = restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "https://example.com/billing/v1 example.com 443")
	if orders = service(t, now, "orders"); len(orders.Outdated) != 0 || len(orders.Missing) != 0 || orders.State != api.StateRunning {
		t.Errorf("unexpected service after its restart: %+v", orders)
	}
	if billing := service(t, current(t, c, ws), "billing"); billing.PID != nil || billing.State != api.StateRemote {
		t.Errorf("the restart of orders started billing: %+v", billing)
	}

	setMode(t, c, ws, "staging", "billing")
	restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "http://staging.example.com:8080/v1 staging.example.com 8080")

	// Back on this machine, it only starts when someone asks.
	now = setMode(t, c, ws, "", "billing")
	if billing := service(t, now, "billing"); billing.State != api.StateStopped || billing.Mode != "local" {
		t.Errorf("unexpected service back in its default mode: %+v", billing)
	}
	now = restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", fmt.Sprintf("http://localhost:%[1]d/v1 localhost %[1]d", port))
	if billing := service(t, now, "billing"); billing.State != api.StateRunning {
		t.Errorf("orders needs billing, which is %s", billing.State)
	}
}

func TestOnlyWhatIsUsefulHereStarts(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  web: { command: sleep 1000, depends_on: [orders, billing] }
  orders: { command: sleep 1000, depends_on: [shared-db, mailer] }
  billing: { command: sleep 1000, depends_on: [billing-db, shared-db], remotes: { int: https://a.b } }
  billing-db: { command: sleep 1000, depends_on: [disk] }
  disk: { command: sleep 1000 }
  shared-db: { command: sleep 1000 }
  mailer: { command: sleep 1000, depends_on: [queue] }
  queue: { command: sleep 1000 }
`)
	expect := func(now api.Workspace, want string) {
		t.Helper()
		if got := states(now); got != want {
			t.Errorf("states are %s\nwant %s", got, want)
		}
	}
	setMode(t, c, ws, "int", "billing")
	setMode(t, c, ws, "off", "mailer")
	expect(mustUp(t, c, ws), "web=running orders=running billing=remote billing-db=stopped disk=stopped shared-db=running mailer=off queue=stopped")
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	expect(mustUp(t, c, ws, "web"), "web=running orders=running shared-db=running")
	expect(mustUp(t, c, ws, "billing"), "billing=remote")

	// What someone asks for by its name starts, and a restart keeps it.
	disk := mustUp(t, c, ws, "disk")
	expect(disk, "disk=running")
	again := restart(t, c, ws)
	if *service(t, again, "disk").PID == *service(t, disk, "disk").PID {
		t.Error("the restart of everything left a running service alone")
	}
	expect(again, "web=running orders=running billing=remote billing-db=stopped disk=running shared-db=running mailer=off queue=stopped")

	result, err := c.Up(t.Context(), ws.ID, "mailer")
	if err != nil || len(result.Failures) != 1 || result.Failures[0].Message != "not started, because its mode is off" {
		t.Errorf("a service that is off started by name: %+v, %v", result, err)
	}
	if service(t, current(t, c, ws), "mailer").State != api.StateOff {
		t.Error("mailer is not off")
	}
}

// An address that is used is enough to start a service with the whole
// workspace, even when nothing else that runs here needs it.
func TestWhatUsesAnAddressKeepsItsServiceUseful(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  web: { command: sleep 1000, env: { BILLING: "${billing.url}" } }
  orders: { command: sleep 1000, depends_on: [billing], mode: off }
  billing: { command: sleep 1000, port: %d, ready: { command: "true" }, env: { SELF: "${billing.url}" } }
`, testkit.FreePort(t)))
	if now := mustUp(t, c, ws); states(now) != "web=running orders=off billing=running" {
		t.Errorf("states are %s", states(now))
	}
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	if now := mustUp(t, c, ws, "web"); states(now) != "web=running" {
		t.Errorf("a reference is no dependency, and states are %s", states(now))
	}
}

func TestReferenceToAServiceThatIsOff(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  web: { command: sleep 1000, depends_on: [orders] }
  orders: { command: "touch started; sleep 1000", env: { URL: "${billing.url}", SAFE: yes }, restart: on-failure }
  billing: { command: sleep 1000, port: 3002, mode: off }
`)
	const reason = "URL has no value, because billing is off: choose another mode for it"
	if want := []string{"orders cannot start: " + reason}; !slices.Equal(ws.Warnings, want) {
		t.Errorf("warnings = %q, want %q", ws.Warnings, want)
	}
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []api.Failure{{Service: "web", Message: "not started, because orders failed"}, {Service: "orders", Message: reason}}
	if !slices.Equal(result.Failures, want) || states(result.Workspace) != "web=failed orders=failed billing=off" {
		t.Errorf("failures = %+v, states are %s", result.Failures, states(result.Workspace))
	}
	if len(result.Workspace.Warnings) != 0 {
		t.Errorf("the failure is said twice: %q", result.Workspace.Warnings)
	}
	if _, err := os.Stat(beside(ws, "started")); err == nil {
		t.Error("the command ran")
	}

	setMode(t, c, ws, "local", "billing")
	if now := mustUp(t, c, ws, "web"); states(now) != "web=running orders=running" {
		t.Errorf("states are %s", states(now))
	}
	// A running service whose address is gone.
	now := setMode(t, c, ws, "off", "billing")
	if orders := service(t, now, "orders"); orders.State != api.StateRunning || !slices.Equal(orders.Outdated, []string{"URL"}) {
		t.Errorf("unexpected service: %+v", orders)
	}
	if want := []string{"orders cannot start: " + reason}; !slices.Equal(now.Warnings, want) {
		t.Errorf("warnings = %q, want %q", now.Warnings, want)
	}
	// It would not start again, so it is left alone.
	result, err = c.Restart(t.Context(), ws.ID)
	if err != nil || !slices.Equal(result.Failures, []api.Failure{{Service: "orders", Message: "not restarted: " + reason}}) {
		t.Errorf("%+v, %v", result.Failures, err)
	}
	if orders := service(t, result.Workspace, "orders"); orders.PID == nil || *orders.PID != *service(t, now, "orders").PID {
		t.Errorf("the restart touched a service that cannot start: %+v", orders)
	}
}

func TestReferenceToALocalServiceWithoutAPort(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  orders: { command: sleep 1000, env: { URL: "${billing.url}", HOST: "${billing.host}", PORT: "${queue.port}" } }
  billing: { command: sleep 1000, remotes: { int: https://a.b } }
  queue: { command: sleep 1000, port: 1, mode: int, remotes: { int: redis://a.b } }
`)
	result, err := c.Up(t.Context(), ws.ID, "orders")
	const want = "HOST, URL have no value, because billing runs locally without a port: add one, or choose another mode for it. " +
		"PORT has no value, because the address of queue has no port in its mode int: add it to the remote"
	if err != nil || len(result.Failures) != 1 || result.Failures[0].Message != want {
		t.Errorf("%+v, %v\nwant %s", result.Failures, err, want)
	}
}

func TestModesAreRemembered(t *testing.T) {
	const content = `services:
  billing: { command: sleep 1000, port: 1, remotes: { int: https://a.b } }
  orders: { command: sleep 1000 }
  web: { command: sleep 1000, mode: off }
`
	h := home.Home{Dir: testkit.Home(t)}
	file := func() api.Workspace {
		return api.Workspace{File: testkit.Write(t, filepath.Join(testkit.Dir(t), "lazydev.yaml"), content)}
	}
	shop, other := file(), file()
	expect := func(t *testing.T, now api.Workspace, want string, warnings ...string) {
		t.Helper()
		var modes []string
		for _, s := range now.Services {
			modes = append(modes, s.Name+"="+s.Mode)
		}
		if got := strings.Join(modes, " "); got != want || !slices.Equal(now.Warnings, warnings) {
			t.Errorf("modes are %s, want %s\nwarnings = %q, want %q", got, want, now.Warnings, warnings)
		}
	}
	// Each step has a daemon of its own.
	step := func(name string, do func(t *testing.T, c *client.Client, ws api.Workspace)) {
		t.Run(name, func(t *testing.T) {
			c, _ := testkit.Daemon(t, h.Dir)
			do(t, c, reopen(t, c, shop, ""))
		})
	}
	const gone = "the mode int that was chosen for billing is not in the file any more, so its default applies: local"

	step("choose", func(t *testing.T, c *client.Client, ws api.Workspace) {
		setMode(t, c, ws, "int", "billing")
		expect(t, setMode(t, c, ws, "local", "web"), "billing=int orders=local web=local")
	})
	step("the choice is back, for this workspace only", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "billing=int orders=local web=local")
		expect(t, reopen(t, c, other, ""), "billing=local orders=local web=off")
	})
	step("the remote leaves the file", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, reopen(t, c, ws, strings.Replace(content, "int:", "prod:", 1)), "billing=local orders=local web=local", gone)
	})
	step("the remote comes back, as with another git branch", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "billing=local orders=local web=local", gone)
		expect(t, reopen(t, c, ws, content), "billing=int orders=local web=local")
	})
	step("back to the defaults", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, setMode(t, c, ws, "", "web"), "billing=int orders=local web=off")
		setMode(t, c, ws, "off", "orders")
		expect(t, setMode(t, c, ws, ""), "billing=local orders=local web=off")
	})
	step("also for a service that is not in the file now", func(t *testing.T, c *client.Client, ws api.Workspace) {
		setMode(t, c, ws, "local", "web")
		setMode(t, c, reopen(t, c, ws, "services: { billing: { command: run } }\n"), "")
		expect(t, reopen(t, c, ws, content), "billing=local orders=local web=off")
	})
	step("nothing is remembered any more", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "billing=local orders=local web=off")
		setMode(t, c, ws, "int", "billing")
	})

	files, _ := filepath.Glob(filepath.Join(h.Choices(), "*"))
	if len(files) != 1 {
		t.Fatalf("choices are in %v", files)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	testkit.Write(t, files[0], "{")
	step("a damaged file costs the choices, not the workspace", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "billing=local orders=local web=off")
		expect(t, setMode(t, c, ws, "int", "billing"), "billing=int orders=local web=off")
	})
	step("and the next choice repairs it", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expect(t, ws, "billing=int orders=local web=off")
	})
}

func TestModeRefusals(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  billing: { command: sleep 1000, remotes: { int: https://a.b } }
  orders: { command: sleep 1000 }
`)
	for name, test := range map[string]struct {
		mode     string
		services []string
		code     api.ErrorCode
		reason   string
	}{
		"unknown mode":          {"prod", []string{"billing"}, api.CodeModeNotFound, `billing has no mode "prod", it has: local, int, off`},
		"mode of another one":   {"int", []string{"billing", "orders"}, api.CodeModeNotFound, `orders has no mode "int", it has: local, off`},
		"unknown service":       {"local", []string{"biling"}, api.CodeServiceNotFound, `"biling"`},
		"a mode for nobody":     {"off", nil, api.CodeBadRequest, "name the services"},
		"default for a mistake": {"", []string{"biling"}, api.CodeServiceNotFound, `"biling"`},
	} {
		_, err := c.SetMode(t.Context(), ws.ID, api.ModeRequest{Services: test.services, Mode: test.mode, SwitchOptions: noRestart})
		if errorCode(err) != test.code || !strings.Contains(err.Error(), test.reason) {
			t.Errorf("%s: got %v, want %s with %q", name, err, test.code, test.reason)
		}
	}
	if _, err := c.SetMode(t.Context(), "absent", api.ModeRequest{Services: []string{"billing"}, Mode: "off", SwitchOptions: noRestart}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown workspace: got %v", err)
	}
	if now := current(t, c, ws); service(t, now, "billing").Mode != "local" {
		t.Error("a refused request changed a mode")
	}

	// A choice that cannot be written is not made.
	if err := os.Chmod(h.Choices(), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(h.Choices(), 0o700)
	if _, err := c.SetMode(t.Context(), ws.ID, api.ModeRequest{Services: []string{"billing"}, Mode: "int", SwitchOptions: noRestart}); err == nil || !strings.Contains(err.Error(), "cannot remember the choice") {
		t.Errorf("got %v", err)
	}
	if now := current(t, c, ws); service(t, now, "billing").Mode != "local" {
		t.Error("a choice that is not on disk applies")
	}
}

func TestConfigShowsTheFinalVariables(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  billing: { command: sleep 1000, port: 3002, remotes: { int: "https://a.b" } }
  orders: { command: sleep 1000, env: { URL: "${billing.url}", RAW: "$${x}", LEVEL: info } }
  web: { command: sleep 1000 }
`)
	expect := func(want ...string) {
		t.Helper()
		config, err := c.Config(t.Context(), ws.ID, "orders")
		if err != nil || config.Service != "orders" {
			t.Fatalf("%+v, %v", config, err)
		}
		var got []string
		for _, v := range config.Variables {
			running := "null"
			if v.Running != nil {
				running = *v.Running
			}
			got = append(got, strings.Join([]string{v.Name, v.Value, v.Source, v.Error, running}, "|"))
		}
		if !slices.Equal(got, want) {
			t.Errorf("variables are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	expect("LEVEL|info|info||null", "RAW|${x}|$${x}||null", "URL|http://localhost:3002|${billing.url}||null")
	mustUp(t, c, ws, "orders")
	setMode(t, c, ws, "int", "billing")
	expect("LEVEL|info|info||info", "RAW|${x}|$${x}||${x}", "URL|https://a.b|${billing.url}||http://localhost:3002")
	setMode(t, c, ws, "off", "billing")
	expect("LEVEL|info|info||info", "RAW|${x}|$${x}||${x}",
		"URL||${billing.url}|billing is off: choose another mode for it|http://localhost:3002")

	if config, err := c.Config(t.Context(), ws.ID, "web"); err != nil || config.Variables == nil || len(config.Variables) != 0 {
		t.Errorf("without variables: %+v, %v", config, err)
	}
	if _, err := c.Config(t.Context(), ws.ID, "absent"); errorCode(err) != api.CodeServiceNotFound {
		t.Errorf("unknown service: got %v", err)
	}
}

// Values may be secrets, and everybody who follows the state gets the events.
func TestValuesAreOnlyInTheConfig(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000, env: { TOKEN: s3cr3t } } }\n")
	mustUp(t, c, ws)
	testkit.Write(t, ws.File, "services: { a: { command: sleep 1000, env: { TOKEN: s3cr3t-2 } } }\n")
	now := reopen(t, c, ws, "")
	if !slices.Equal(service(t, now, "a").Outdated, []string{"TOKEN"}) {
		t.Errorf("outdated = %q", service(t, now, "a").Outdated)
	}
	if content, _ := json.Marshal(now); strings.Contains(string(content), "s3cr3t") {
		t.Errorf("a value is in %s", content)
	}
}

// Two services may use each other, which depends_on cannot say. So nothing is
// said until one of them really is absent.
func TestReferenceWithoutDependency(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	orders, billing, db := testkit.FreePort(t), testkit.FreePort(t), testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  orders:
    command: sleep 1000
    port: %d
    ready: { command: "true" }
    depends_on: [db]
    env: { URL: "${billing.url}", PORT: "${billing.port}", SELF: "${orders.port}", WEB: "${web.url}", DB: "${db.port}" }
  billing: { command: sleep 1000, port: %d, ready: { command: "true" }, env: { ORDERS: "${orders.url}" }, remotes: { int: https://a.b } }
  web: { command: sleep 1000, mode: int, remotes: { int: https://a.b } }
  db: { command: sleep 1000, port: %d, ready: { command: "true" } }
`, orders, billing, db))
	expect := func(now api.Workspace, want ...string) {
		t.Helper()
		if !slices.Equal(now.Warnings, want) {
			t.Errorf("warnings = %q\nwant %q", now.Warnings, want)
		}
	}
	const absent = "orders uses ${billing.port}, and billing does not run. With billing in its depends_on, they would start together"
	expect(ws)
	expect(mustUp(t, c, ws, "orders"), absent)
	expect(mustUp(t, c, ws, "billing"))
	expect(current(t, c, ws))
	if _, err := c.Down(t.Context(), ws.ID, "billing", "db"); err != nil {
		t.Fatal(err)
	}
	expect(current(t, c, ws), absent)
	setMode(t, c, ws, "int", "billing")
	expect(restart(t, c, ws, "orders"))
	// What runs uses the remote address until its restart.
	expect(setMode(t, c, ws, "local", "billing"))
}

// A default mode may change in the file while the service runs.
func TestEditedFileMarksWhatRuns(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services:\n  a: { command: sleep 1000, env: { KEPT: 1, GONE: 1, CHANGED: 1 } }\n  b: { command: sleep 1000, remotes: { int: https://a.b } }\n")
	before := mustUp(t, c, ws)
	now := reopen(t, c, ws, `services:
  a: { command: sleep 2000, path: /, port: 3001, shell: env, env: { KEPT: 1, NEW: 1, CHANGED: 2 } }
  b: { command: sleep 1000, remotes: { int: https://a.b }, mode: int }
`)
	a, b := service(t, now, "a"), service(t, now, "b")
	if want := []string{"command", "path", "port", "shell", "CHANGED", "GONE", "NEW"}; !slices.Equal(a.Outdated, want) {
		t.Errorf("outdated = %v, want %v", a.Outdated, want)
	}
	if a.Command != "sleep 1000" || *a.PID != *service(t, before, "a").PID {
		t.Errorf("the edit changed a running service: %+v", a)
	}
	if b.State != api.StateRunning || b.Mode != "int" || !slices.Equal(b.Outdated, []string{"mode"}) || b.PID == nil {
		t.Errorf("the service still runs here, and shows %+v", b)
	}
	setMode(t, c, ws, "local", "a")
	if now = setConfig(t, c, ws, "default", "a", "b"); service(t, now, "b").State != api.StateRunning {
		t.Error("a choice for a, or a config, stopped b")
	}
	if now = mustUp(t, c, ws, "b"); service(t, now, "b").State != api.StateRunning {
		t.Error("up stopped a service")
	}
	if now = restart(t, c, ws, "b"); service(t, now, "b").State != api.StateRemote || testkit.Exists(*b.PID) {
		t.Errorf("a restart left the local process: %+v", service(t, now, "b"))
	}
}

func TestEditedFileMakesAFailedServiceRemote(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	const content = "services: { a: { command: run, path: absent, port: 1, remotes: { int: https://a.b }, mode: local } }\n"
	ws := open(t, c, content)
	if result, err := c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) != 1 {
		t.Fatalf("%+v, %v", result, err)
	}
	now := reopen(t, c, ws, strings.Replace(content, "local", "int", 1))
	if a := service(t, now, "a"); a.State != api.StateRemote || a.Error != "" {
		t.Errorf("unexpected service: %+v", a)
	}
}

// What left the file has no future, so there is nothing to say about it.
func TestRemovedServicesAreNotOutdated(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  web: { command: sleep 1000 }
  orders: { command: sleep 1000, env: { URL: "${billing.url}" } }
  billing: { command: sleep 1000, remotes: { int: https://a.b }, mode: int }
`)
	mustUp(t, c, ws)
	now := reopen(t, c, ws, "services: { web: { command: sleep 1000 } }\n")
	orders := service(t, now, "orders")
	if orders.State != api.StateRunning || len(orders.Outdated) != 0 || len(now.Warnings) != 0 {
		t.Errorf("unexpected service: %+v, %q", orders, now.Warnings)
	}
}

func TestModeChangesAndStartsAtTheSameTime(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  billing: { command: sleep 1000, remotes: { int: https://a.b } }
  orders: { command: sleep 1000, depends_on: [billing] }
`)
	for range 20 {
		setMode(t, c, ws, "local", "billing")
		var all sync.WaitGroup
		for _, action := range []string{"up", "restart", "up"} {
			all.Go(func() {
				if _, failure := post(t, h, ws, action, `{"wait_ms": 0}`); failure != nil {
					t.Error(failure)
				}
			})
		}
		all.Go(func() { setMode(t, c, ws, "int", "billing") })
		all.Wait()
		if billing := service(t, current(t, c, ws), "billing"); billing.State != api.StateRemote {
			t.Fatalf("billing is remote and still %s here", billing.State)
		}
	}
}

func TestAServiceThatFailedHereCanBeRemote(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: exit 3, port: 1, remotes: { int: https://a.b } } }\n")
	if result, err := c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) != 1 {
		t.Fatalf("%+v, %v", result, err)
	}
	if a := service(t, setMode(t, c, ws, "int", "a"), "a"); a.State != api.StateRemote || a.Error != "" {
		t.Errorf("unexpected service: %+v", a)
	}
	if a := service(t, setMode(t, c, ws, "local", "a"), "a"); a.State != api.StateStopped || a.Error != "" {
		t.Errorf("the failure came back: %+v", a)
	}
}

// LazyDev adds variables of its own, for the colours. They say nothing about
// the workspace.
func TestConfigHasTheVariablesOfTheWorkspaceOnly(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services: { orders: { command: 'echo "${PYTHONUNBUFFERED:+set}" > seen; sleep 1000', env: { LEVEL: debug } } }`+"\n")
	now := mustUp(t, c, ws)
	waitFile(t, ws, "seen", "set")
	config, err := c.Config(t.Context(), ws.ID, "orders")
	if err != nil || len(config.Variables) != 1 || config.Variables[0].Name != "LEVEL" {
		t.Errorf("%+v, %v", config, err)
	}
	if got := service(t, now, "orders").Outdated; len(got) != 0 {
		t.Errorf("outdated = %v", got)
	}
}
