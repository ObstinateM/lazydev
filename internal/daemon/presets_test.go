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

// setPreset chooses a preset, and has to succeed.
func setPreset(t *testing.T, c *client.Client, ws api.Workspace, preset string) api.Workspace {
	t.Helper()
	return succeeds(t)(c.SetPreset(t.Context(), ws.ID, api.PresetRequest{Preset: preset, SwitchOptions: noRestart}))
}

// chosen describes the preset in force, then the mode and the config of each
// service.
func chosen(ws api.Workspace) string {
	all := []string{"[" + ws.Preset + "]"}
	if ws.PresetModified {
		all[0] = "[" + ws.Preset + " modified]"
	}
	for _, s := range ws.Services {
		all = append(all, s.Name+"="+s.Mode+"+"+s.Config)
	}
	return strings.Join(all, " ")
}

func expectChosen(t *testing.T, ws api.Workspace, want string) {
	t.Helper()
	if got := chosen(ws); got != want {
		t.Errorf("the choices are\n%s\nwant\n%s", got, want)
	}
}

// preview describes what a preset would change, with "" for going back to the
// file.
func preview(t *testing.T, ws api.Workspace, preset string) string {
	t.Helper()
	changes := ws.DefaultChanges
	if preset != "" {
		i := slices.IndexFunc(ws.Presets, func(p api.Preset) bool { return p.Name == preset })
		if i < 0 {
			t.Fatalf("no preset %s in %+v", preset, ws.Presets)
		}
		changes = ws.Presets[i].Changes
	}
	return describe(changes)
}

// describe has one line for each change, such as "web restarts:ORDERS".
func describe(changes []api.Change) string {
	var all []string
	for _, c := range changes {
		line := c.Service
		if c.Mode != c.FromMode {
			line += " " + c.FromMode + ">" + c.Mode
		}
		if c.Config != c.FromConfig {
			line += " +" + c.FromConfig + ">" + c.Config
		}
		if c.Stops {
			line += " stops"
		}
		if c.Starts {
			line += " starts"
		}
		switch old := strings.Join(c.Outdated, ","); {
		case c.Restarts:
			line += " restarts:" + old
		case c.Updates:
			line += " updates:" + old
		case old != "":
			line += " outdated:" + old
		}
		if len(c.Keeps) > 0 {
			line += " keeps:" + strings.Join(c.Keeps, ",")
		}
		if len(c.AlsoFor) > 0 {
			line += " also for " + strings.Join(c.AlsoFor, ",")
		}
		if len(c.StaysFor) > 0 {
			line += " stays for " + strings.Join(c.StaysFor, ",")
		}
		if c.RunsAs != "" {
			line += " as in " + c.RunsAs
		}
		if c.Skips != "" {
			line += " skips " + c.Skips
		}
		all = append(all, line)
	}
	return strings.Join(all, "; ")
}

func TestPresetSetsEveryService(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  web: { command: sleep 1000, env: { ORDERS: "${orders.url}" } }
  orders: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://orders.int, staging: https://orders.staging } }
  billing: { command: sleep 1000, mode: int, remotes: { int: https://a.b }, env: { A: "1" }, configs: { debug: { env: { A: "2" } } } }
  mailer: { command: sleep 1000, config: quiet, configs: { quiet: {}, loud: {} } }
  plain: { command: sleep 1000 }
presets:
  front-only:
    web: local
    orders: int
    billing: { mode: local, config: debug }
  # Only the config: the mode is the one of the service in the file. And the
  # other way round for mailer.
  halves:
    billing: { config: debug }
    mailer: { mode: off }
  everything: {}
`, testkit.FreePort(t)))
	expectChosen(t, ws, "[] web=local+default orders=local+default billing=int+default mailer=local+quiet plain=local+default")
	if ws.DefaultPreset != "" || len(ws.Presets) != 3 || ws.Presets[0].Name != "front-only" {
		t.Errorf("unexpected presets: %+v", ws.PresetState)
	}

	before := mustUp(t, c, ws)
	setMode(t, c, ws, "off", "plain")
	setConfig(t, c, ws, "loud", "mailer")
	now := setPreset(t, c, ws, "front-only")
	expectChosen(t, now, "[front-only] web=local+default orders=int+default billing=local+debug mailer=local+quiet plain=local+default")

	// Who leaves this machine stops, and the others keep their process.
	if got := states(now); got != "web=running orders=remote billing=stopped mailer=running plain=stopped" {
		t.Errorf("states are %s", got)
	}
	if testkit.Exists(*service(t, before, "orders").PID) {
		t.Error("the process of orders is still there")
	}
	web := service(t, now, "web")
	if *web.PID != *service(t, before, "web").PID || !slices.Equal(web.Outdated, []string{"ORDERS"}) {
		t.Errorf("unexpected service: %+v", web)
	}

	expectChosen(t, setPreset(t, c, ws, "halves"),
		"[halves] web=local+default orders=local+default billing=int+debug mailer=off+quiet plain=local+default")
	expectChosen(t, setPreset(t, c, ws, "everything"),
		"[everything] web=local+default orders=local+default billing=int+default mailer=local+quiet plain=local+default")
	expectChosen(t, setPreset(t, c, ws, ""),
		"[] web=local+default orders=local+default billing=int+default mailer=local+quiet plain=local+default")
}

const modifiable = `services:
  web: { command: sleep 1000, configs: { debug: {} } }
  orders: { command: sleep 1000, remotes: { int: https://a.b, staging: https://b.c } }
presets:
  front-only: { orders: int }
  back-only: { web: off }
`

func TestModifiedPreset(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, modifiable)
	setPreset(t, c, ws, "front-only")
	const asIs, modified = "[front-only] web=local+default orders=int+default", "[front-only modified] web=local+default orders="

	expectChosen(t, setMode(t, c, ws, "staging", "orders"), modified+"staging+default")
	expectChosen(t, setMode(t, c, ws, "int", "orders"), asIs)
	// A service that the preset leaves out counts too, and so does its default
	// chosen by its name.
	expectChosen(t, setConfig(t, c, ws, "debug", "web"), "[front-only modified] web=local+debug orders=int+default")
	expectChosen(t, setConfig(t, c, ws, "default", "web"), asIs)
	expectChosen(t, setMode(t, c, ws, "local", "web"), asIs)
	expectChosen(t, setMode(t, c, ws, "", "orders"), modified+"local+default")
	expectChosen(t, setMode(t, c, ws, "int", "orders"), asIs)

	// The choices stay when the preset changes in the file. What it leaves out
	// follows the file, as without a preset.
	expectChosen(t, reopen(t, c, ws, strings.Replace(modifiable, "{ orders: int }", "{ orders: staging }", 1)), modified+"int+default")
	expectChosen(t, setMode(t, c, ws, "staging", "orders"), "[front-only] web=local+default orders=staging+default")
	setPreset(t, c, ws, "back-only")
	reopen(t, c, ws, modifiable)
	setPreset(t, c, ws, "front-only")
	expectChosen(t, reopen(t, c, ws, strings.Replace(modifiable, "web: { command: sleep 1000,", "web: { command: sleep 1000, config: debug,", 1)),
		"[front-only] web=local+debug orders=int+default")

	// So do they when the preset leaves the file, and it may come back.
	now := reopen(t, c, ws, strings.Replace(modifiable, "front-only:", "front:", 1))
	expectChosen(t, now, modified+"int+default")
	const gone = "the preset front-only that was chosen is not in the file any more. Its modes and configs stay until another choice"
	if !slices.Equal(now.Warnings, []string{gone}) {
		t.Errorf("warnings = %q", now.Warnings)
	}
	now = reopen(t, c, ws, modifiable)
	if expectChosen(t, now, asIs); len(now.Warnings) != 0 {
		t.Errorf("warnings = %q", now.Warnings)
	}
}

const withDefaultPreset = `preset: front-only
services:
  web: { command: sleep 1000, configs: { debug: {} } }
  orders: { command: sleep 1000, remotes: { int: https://a.b, staging: https://b.c } }
  billing: { command: sleep 1000, config: quiet, remotes: { int: https://a.b }, configs: { quiet: {}, debug: {} } }
presets:
  front-only: { orders: int, billing: { mode: int, config: debug } }
  back-only: { web: off }
`

func TestDefaultPreset(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, withDefaultPreset)
	const byFile = "[front-only] web=local+default orders=int+default billing=int+debug"
	expectChosen(t, ws, byFile)
	if orders, billing := service(t, ws, "orders"), service(t, ws, "billing"); ws.DefaultPreset != "front-only" ||
		orders.DefaultMode != "int" || billing.DefaultMode != "int" || billing.DefaultConfig != "debug" {
		t.Errorf("unexpected defaults: %s, %+v, %+v", ws.DefaultPreset, orders, billing)
	}

	// What the user picks wins, and the rest stays.
	expectChosen(t, setMode(t, c, ws, "local", "billing"), "[front-only modified] web=local+default orders=int+default billing=local+debug")
	expectChosen(t, setConfig(t, c, ws, "quiet", "billing"), "[front-only modified] web=local+default orders=int+default billing=local+quiet")
	expectChosen(t, setMode(t, c, ws, "", "billing"), "[front-only modified] web=local+default orders=int+default billing=int+quiet")
	expectChosen(t, setConfig(t, c, ws, ""), byFile)

	// It is still the file that speaks, so an edit of the file applies at once.
	changed := strings.Replace(withDefaultPreset, "{ orders: int,", "{ orders: staging,", 1)
	expectChosen(t, reopen(t, c, ws, changed), "[front-only] web=local+default orders=staging+default billing=int+debug")
	expectChosen(t, reopen(t, c, ws, strings.Replace(withDefaultPreset, "preset: front-only", "preset: back-only", 1)),
		"[back-only] web=off+default orders=local+default billing=local+quiet")
	reopen(t, c, ws, withDefaultPreset)

	// Another preset means the same whatever the default one: what it leaves out
	// has the default of the service.
	const back = "[back-only] web=off+default orders=local+default billing=local+quiet"
	expectChosen(t, setPreset(t, c, ws, "back-only"), back)
	// The default one of the file does not matter then, and does not come back by
	// itself.
	expectChosen(t, reopen(t, c, ws, strings.Replace(withDefaultPreset, "preset: front-only\n", "", 1)), back)
	expectChosen(t, reopen(t, c, ws, withDefaultPreset), back)
	expectChosen(t, setPreset(t, c, ws, ""), byFile)

	// A choice that left the file falls back to the default preset.
	setMode(t, c, ws, "staging", "orders")
	now := reopen(t, c, ws, strings.Replace(withDefaultPreset, ", staging: https://b.c", "", 1))
	expectChosen(t, now, byFile)
	if want := "the mode staging that was chosen for orders is not in the file any more, so its default applies: int"; !slices.Equal(now.Warnings, []string{want}) {
		t.Errorf("warnings = %q", now.Warnings)
	}
}

// Whatever the preset that was picked, "back to the file" is the default preset
// of the file.
func TestBackToTheFileFromAPreset(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, withDefaultPreset)
	setPreset(t, c, ws, "back-only")
	expectChosen(t, setMode(t, c, ws, "", "orders"), "[back-only modified] web=off+default orders=int+default billing=local+quiet")
	expectChosen(t, setConfig(t, c, ws, "", "billing"), "[back-only modified] web=off+default orders=int+default billing=local+debug")
	expectChosen(t, setPreset(t, c, ws, "back-only"), "[back-only] web=off+default orders=local+default billing=local+quiet")

	// All the modes are back, and the configs are still those of the preset.
	expectChosen(t, setMode(t, c, ws, ""), "[back-only modified] web=local+default orders=int+default billing=int+quiet")
	// Then nothing is left of the preset, so it is forgotten.
	expectChosen(t, setConfig(t, c, ws, ""), "[front-only] web=local+default orders=int+default billing=int+debug")
	expectChosen(t, reopen(t, c, ws, strings.Replace(withDefaultPreset, "{ orders: int,", "{ orders: staging,", 1)),
		"[front-only] web=local+default orders=staging+default billing=int+debug")

	// A preset that still matches stays, whatever returns to the file.
	ws = open(t, c, modifiable)
	setPreset(t, c, ws, "front-only")
	expectChosen(t, setConfig(t, c, ws, ""), "[front-only] web=local+default orders=int+default")
	expectChosen(t, setMode(t, c, ws, ""), "[] web=local+default orders=local+default")
}

func TestPresetIsRemembered(t *testing.T) {
	h := home.Home{Dir: testkit.Home(t)}
	shop := api.Workspace{File: testkit.Write(t, filepath.Join(testkit.Dir(t), "lazydev.yaml"), modifiable)}
	// Each step has a daemon of its own.
	step := func(name string, do func(t *testing.T, c *client.Client, ws api.Workspace)) {
		t.Run(name, func(t *testing.T) {
			c, _ := testkit.Daemon(t, h.Dir)
			do(t, c, reopen(t, c, shop, ""))
		})
	}
	step("choose", func(t *testing.T, c *client.Client, ws api.Workspace) { setPreset(t, c, ws, "front-only") })
	step("it is back", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expectChosen(t, ws, "[front-only] web=local+default orders=int+default")
		setMode(t, c, ws, "staging", "orders")
	})
	step("so is a change by hand", func(t *testing.T, c *client.Client, ws api.Workspace) {
		expectChosen(t, ws, "[front-only modified] web=local+default orders=staging+default")
		setPreset(t, c, ws, "")
	})
	step("nothing is remembered any more", func(t *testing.T, _ *client.Client, ws api.Workspace) {
		expectChosen(t, ws, "[] web=local+default orders=local+default")
	})
}

// The preview says what happens, so each preset is also applied to compare.
func TestPresetSaysWhatItWouldChange(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(`services:
  web: { command: sleep 1000, env: { ORDERS: "${orders.url}" }, configs: { debug: { env: { LEVEL: debug } } } }
  orders: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://orders.int } }
  billing: { command: sleep 1000, env: { A: "1" }, remotes: { int: https://a.b }, configs: { debug: { env: { A: "2" } }, same: {} } }
  slow: { command: sleep 1000, depends_on: [gate] }
  gate: { command: sleep 1000, ready: { command: "test -e open" } }
  idle: { command: sleep 1000, configs: { debug: { env: { A: "2" } } } }
presets:
  front-only: { orders: int, billing: { mode: int, config: debug } }
  debug: { web: { config: debug }, billing: { config: debug }, idle: { config: debug } }
  same: { billing: { config: same } }
  alone: { slow: off, gate: off }
  everything: {}
`, testkit.FreePort(t)))
	if got := preview(t, ws, "front-only"); got != "orders local>int; billing local>int +default>debug" {
		t.Errorf("when nothing runs: %s", got)
	}

	for _, test := range []struct{ preset, want string }{
		{"front-only", "web restarts:ORDERS; orders local>int stops; billing local>int +default>debug stops"},
		{"debug", "web +default>debug restarts:LEVEL; billing +default>debug restarts:A; idle +default>debug"},
		{"same", "billing +default>same"},
		{"alone", "slow local>off stops; gate local>off stops"},
		{"everything", ""},
	} {
		result, err := c.Up(t.Context(), ws.ID, "web", "orders", "billing", "slow")
		if err != nil || len(result.Failures) != 0 {
			t.Fatal(err, result.Failures)
		}
		now := waitStates(t, c, ws, "web=running orders=running billing=running slow=waiting gate=starting idle=stopped")
		if got := preview(t, now, test.preset); got != test.want {
			t.Errorf("%s: the preview is\n%s\nwant\n%s", test.preset, got, test.want)
		}
		result, err = c.SetPreset(t.Context(), ws.ID, api.PresetRequest{Preset: test.preset, SwitchOptions: patient()})
		after := succeeds(t)(result, err)
		for _, was := range now.Services {
			is, change := service(t, after, was.Name), api.Change{}
			for _, preset := range now.Presets {
				for _, c := range preset.Changes {
					if preset.Name == test.preset && c.Service == was.Name {
						change = c
					}
				}
			}
			stopped := was.State.Active() && !is.State.Active()
			restarted := is.State == api.StateRunning && runOf(is) != runOf(was)
			if stopped != change.Stops || restarted != change.Restarts || len(is.Outdated) > 0 {
				t.Errorf("%s: %s is %s, restarted: %v, outdated by %v, not as in the preview", test.preset, was.Name, is.State, restarted, is.Outdated)
			}
		}
		if got := preview(t, after, test.preset); got != "" {
			t.Errorf("%s changes something again: %s", test.preset, got)
		}
		// Back to the start, with the same words for the way back.
		setPreset(t, c, ws, "")
		if _, err := c.Down(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
	}

	setPreset(t, c, ws, "debug")
	if got := preview(t, current(t, c, ws), ""); got != "web +debug>default; billing +debug>default; idle +debug>default" {
		t.Errorf("the way back to the file is %s", got)
	}
}

func TestUpWithAPreset(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	const content = `services:
  web: { command: sleep 1000, depends_on: [orders] }
  orders: { command: sleep 1000, depends_on: [orders-db], remotes: { int: https://a.b } }
  orders-db: { command: sleep 1000 }
presets:
  front-only: { orders: int }
  everything: {}
`
	ws := open(t, c, content)
	expect := func(now api.Workspace, want string) {
		t.Helper()
		if got := now.Preset + ": " + states(now); got != want {
			t.Errorf("got %s\nwant %s", got, want)
		}
	}
	// Only what is useful in this preset starts.
	expect(succeeds(t)(c.UpPreset(t.Context(), ws.ID, "front-only")), "front-only: web=running orders=remote orders-db=stopped")
	expect(succeeds(t)(c.UpPreset(t.Context(), ws.ID, "everything", "orders")), "everything: orders=running orders-db=running")
	expect(succeeds(t)(c.UpPreset(t.Context(), ws.ID, "front-only", "web")), "front-only: web=running")
	// The database was only there for orders.
	expect(current(t, c, ws), "front-only: web=running orders=remote orders-db=stopped")

	// After an error, everything is as it was.
	for name, request := range map[string]struct {
		preset   string
		services []string
		code     api.ErrorCode
	}{
		"unknown preset":  {"everythin", nil, api.CodePresetNotFound},
		"unknown service": {"everything", []string{"order"}, api.CodeServiceNotFound},
	} {
		if _, err := c.UpPreset(t.Context(), ws.ID, request.preset, request.services...); errorCode(err) != request.code {
			t.Errorf("%s: got %v", name, err)
		}
		expect(current(t, c, ws), "front-only: web=running orders=remote orders-db=stopped")
	}
	testkit.Write(t, ws.File, strings.Replace(content, "depends_on: [orders]", "depends_on: [order]", 1))
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpPreset(t.Context(), ws.ID, "everything"); errorCode(err) != api.CodeInvalidWorkspace {
		t.Errorf("invalid file: got %v", err)
	}
	expect(current(t, c, ws), "front-only: web=running orders=remote orders-db=stopped")
}

func TestPresetRefusals(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, modifiable)
	setPreset(t, c, ws, "front-only")
	_, err := c.SetPreset(t.Context(), ws.ID, api.PresetRequest{Preset: "front", SwitchOptions: noRestart})
	if want := `has no preset "front", it has: front-only, back-only`; errorCode(err) != api.CodePresetNotFound || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want %s", err, want)
	}
	expectChosen(t, current(t, c, ws), "[front-only] web=local+default orders=int+default")
	if _, err := c.SetPreset(t.Context(), "absent", api.PresetRequest{Preset: "front-only", SwitchOptions: noRestart}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown workspace: got %v", err)
	}
	// Only a start takes a preset.
	for _, action := range []string{"down", "restart", "reset"} {
		if _, refused := post(t, h, ws, action, `{"preset":"back-only"}`); refused == nil || refused.Code != api.CodeBadRequest {
			t.Errorf("%s with a preset: got %v", action, refused)
		}
	}

	none := open(t, c, "services: { web: { command: sleep 1000 } }\n")
	if _, err := c.SetPreset(t.Context(), none.ID, api.PresetRequest{Preset: "front-only", SwitchOptions: noRestart}); errorCode(err) != api.CodePresetNotFound ||
		!strings.Contains(err.Error(), "has no presets, add them under presets in the file") {
		t.Errorf("without presets: got %v", err)
	}
}
