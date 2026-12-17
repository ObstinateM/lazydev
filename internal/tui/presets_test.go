package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// setPreset chooses a preset as another client does.
func (s *shop) setPreset(preset string) {
	s.t.Helper()
	result, err := s.client.SetPreset(s.t.Context(), s.workspace().ID, api.PresetRequest{Preset: preset, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) > 0 {
		s.t.Fatal(err, result.Failures)
	}
}

func withPresets(t *testing.T) string {
	return fmt.Sprintf(`  web: { command: sleep 1000, env: { ORDERS: "${orders.url}" } }
  orders: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { integration: https://a.b } }
  billing: { command: sleep 1000, configs: { debug: {} } }
presets:
  front-only: { web: local, orders: integration }
  billing-debug: { billing: { config: debug } }
  everything: {}
`, testkit.FreePort(t))
}

func TestChooseAPresetInTheMenu(t *testing.T) {
	shop := newShop(t, withPresets(t))
	shop.up()
	screen := shop.open(120, 35)
	screen.ExpectLine("Preset: p", "Keybindings: ?")

	screen.Press("p")
	screen.Expect("Presets of shop")
	screen.ExpectLine("front-only", "1 change, 1 restarts, 1 stops")
	screen.ExpectLine("billing-debug", "1 change")
	screen.ExpectLine("everything", "nothing changes")
	// The details are those of the selected one.
	screen.Expect("─── What front-only changes")
	screen.ExpectLine("web", "ORDERS changes", "restarts")
	screen.ExpectLine("orders", "local to integration", "stops")
	screen.ExpectNo("config default to debug")
	screen.Press("j")
	screen.Expect("─── What billing-debug changes")
	screen.ExpectLine("billing", "config default to debug")
	screen.ExpectNo("local to integration")
	screen.Press("j")
	screen.ExpectLine("Nothing changes")

	screen.Press("<", "enter")
	screen.ExpectNo("Presets of shop")
	screen.ExpectLine("● shop", "front-only", "2/2")
	screen.ExpectLine("◇ orders", "integration")
	screen.ExpectNo("Applying front-only...")
	screen.ExpectLine("● web", "local")
	screen.ExpectNo("outdated")
	if ws := shop.workspace(); ws.Preset != "front-only" || ws.PresetModified {
		t.Errorf("the preset is %q, modified: %v", ws.Preset, ws.PresetModified)
	}

	// The menu opens on the one in force, from any panel.
	screen.Press("1", "p")
	screen.ExpectLine("* front-only", "nothing changes")
	screen.Press("esc")
	checkFrames(t, screen)
}

func TestModifiedPresetIsMarked(t *testing.T) {
	shop := newShop(t, withPresets(t))
	screen := shop.open(120, 35)
	screen.Press("1")
	screen.ExpectLine("Preset", "-")
	shop.setPreset("front-only")
	screen.ExpectLine("Preset", "front-only")
	screen.ExpectNo("front-only*", "modified")
	shop.setMode("local", "orders")
	screen.ExpectLine("○ shop", "front-only*", "0/3")
	screen.ExpectLine("Preset", "front-only, modified")
	screen.Press("p")
	screen.ExpectLine("* front-only", "modified", "1 change")
	screen.Press("enter")
	screen.ExpectNo("front-only*", "modified")
	if state := shop.service("orders").State; state != api.StateRemote {
		t.Errorf("orders is %s", state)
	}
	shop.setMode("local", "orders")
	screen.ExpectLine("○ shop", "front-only*")
	shop.setMode("integration", "orders")
	screen.ExpectNo("front-only*")
}

func TestGoBackToTheFileFromAPreset(t *testing.T) {
	shop := newShop(t, withPresets(t))
	shop.setPreset("front-only")
	screen := shop.open(120, 35)
	screen.Press("p", ">")
	screen.Expect("─── Back to the file", "─── What this changes")
	screen.ExpectLine("every service of shop", "1 change")
	screen.ExpectLine("orders", "integration to local")
	screen.Press("enter")
	screen.ExpectLine("○ orders", "local")
	screen.ExpectNo("front-only")

	// With a default preset in the file, it is the one that comes back.
	shop.write(strings.Replace(withPresets(t), "presets:", "preset: billing-debug\npresets:", 1))
	shop.setPreset("front-only")
	screen.ExpectLine("○ shop", "front-only")
	screen.Press("1")
	screen.ExpectLine("Preset", "front-only, and billing-debug in the file")
	screen.Press("p", ">")
	screen.ExpectLine("every service of shop to billing-debug", "2 changes")
	screen.Press("enter")
	screen.ExpectLine("○ shop", "billing-debug")
	// The config of a default preset is the normal one.
	screen.ExpectNo("+debug")
}

func TestWorkspaceWithoutPresets(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)
	screen.ExpectNo("Preset: p")
	screen.Press("p")
	screen.ExpectLine("Disabled: shop has no presets, add them under presets in the file")
	screen.Press("1")
	screen.Expect("Last opened")
	screen.ExpectNo("Preset  ")
}

func TestPresetThatLeftTheFile(t *testing.T) {
	services := withPresets(t)
	shop := newShop(t, services)
	screen := shop.open(120, 35)
	screen.Press("p")
	shop.write(strings.Replace(services, "front-only:", "front:", 1))
	screen.Press("enter")
	screen.Expect("Applying front-only failed", `shop has no preset "front-only"`)
	screen.Press("esc")

	// The way back stays, even without any other preset.
	shop.write(services)
	shop.setPreset("front-only")
	shop.write(services[:strings.Index(services, "presets:")])
	shop.workspace()
	screen.ExpectLine("shop", "front-only*", "1 warning")
	screen.Press("p")
	screen.Expect("Presets of shop")
	screen.Press("enter")
	screen.ExpectNo("front-only")
	screen.ExpectLine("○ orders", "local")
}

// Twenty services do not fit below the list. Every line can still be read.
func TestPresetWithManyServices(t *testing.T) {
	var services, changes, off strings.Builder
	for i := range 20 {
		fmt.Fprintf(&services, "  service-%02d: { command: sleep 1000, remotes: { integration: https://a.b }, configs: { debug: {} } }\n", i)
		fmt.Fprintf(&changes, "    service-%02d: { mode: integration, config: debug }\n", i)
		fmt.Fprintf(&off, "    service-%02d: off\n", i)
	}
	shop := newShop(t, services.String()+"presets:\n  everything: {}\n  remote:\n"+changes.String()+"  quiet:\n"+off.String()+"  one: { service-07: off }\n")
	shop.up("service-03")
	for _, size := range [][2]int{{80, 24}, {120, 35}, {50, 12}} {
		screen := shop.open(size[0], size[1])
		screen.Press("p", "j")
		screen.ExpectLine("remote", "20 changes, 1 stops")
		seen := map[string]bool{}
		for range 40 {
			for i := range 20 {
				name := fmt.Sprintf("service-%02d", i)
				// The panel behind has the same names.
				for _, line := range screen.Lines() {
					if strings.Contains(line, name+"  local to ") {
						seen[name] = true
					}
				}
			}
			screen.Press("J")
		}
		if len(seen) != 20 {
			t.Errorf("at %v, only %d services can be read:\n%s", size, len(seen), screen.Text())
		}
		screen.ExpectLine("service-19  local to ")
		// The details of another preset start at their first line.
		screen.Press("j")
		screen.ExpectLine("service-00  local to off")
		screen.Press("k")
		screen.ExpectLine("service-00  local to integration")
		screen.Press("J", "K")
		screen.ExpectLine("service-00  local to ")
		// A click in the details chooses nothing.
		screen.Click("service-02  local to ")
		screen.Expect("What remote changes")
		// The box does not move when another preset is selected.
		top := strings.Index(screen.Text(), "Presets of shop")
		screen.Press("j", "j")
		screen.Expect("What one changes")
		if now := strings.Index(screen.Text(), "Presets of shop"); now != top {
			t.Errorf("at %v, the box moved:\n%s", size, screen.Text())
		}
		screen.Press("esc")
		checkFrames(t, screen)
	}
}

func TestPresetInANarrowPanel(t *testing.T) {
	services := withPresets(t)
	shop := newShop(t, services)
	shop.setPreset("front-only")
	shop.setMode("off", "web")
	screen := shop.open(80, 24)
	screen.ExpectLine("○ shop front-only*", "0/1")
	checkFrames(t, screen)
	screen.Resize(50, 12)
	screen.ExpectLine("○ shop", "0/1")
	checkFrames(t, screen)
	screen.Press("p")
	screen.Expect("Presets of shop")
	screen.Press("esc")
	// Next to a warning, the name is cut and the star stays.
	screen.Resize(80, 24)
	shop.write(strings.Replace(services, "front-only:", "front:", 1))
	screen.ExpectLine("○ shop fro…*", "0/1, 1 warn")
	checkFrames(t, screen)
}

// A preset sends a service elsewhere while another workspace uses it.
func TestPresetWithASharedService(t *testing.T) {
	port := testkit.FreePort(t)
	s, shop, blog := newTeam(t, fmt.Sprintf("  db: { command: %q, port: %d, remotes: { int: https://db.example.com } }\n",
		testkit.Helper(t, "listen", port), port))
	testkit.Write(t, blog, "name: blog\ninclude: [../databases.yaml]\nservices: { site: { command: sleep 1000, depends_on: [db] } }\n"+
		"presets: { away: { db: int } }\n")
	s.up(shop)
	s.up(blog)
	screen := s.start("blog", 80, 24)
	screen.ExpectLine("● db")
	// The row All has no service, and a preset is for all of them.
	screen.Press("<", "p")
	screen.ExpectLine("away", "1 change, 1 stays")
	screen.ExpectLine("db", "local to int", "stays local for shop")
	screen.Press("enter")
	screen.ExpectLine("db is left to shop")
	// The warning about db takes room, and the preset stays readable.
	screen.ExpectLine("● blog away", "2/2, 1 warn")
	screen.ExpectNo("away*")
	checkFrames(t, screen)
	s.down(shop)
	s.down(blog)
	screen.ExpectLine("◇ db", "int")
}

func TestPresetThatSkipsATaskAndASeed(t *testing.T) {
	shop := newShop(t, fmt.Sprintf(`  billing: { command: sleep 1000, port: %d, remotes: { int: https://a.b } }
  migrate: { type: task, command: "true", env: { URL: "${billing.url}" } }
  db:
    image: alpine
    port: %d
    container_port: 80
    data: /data
    seed: { command: "true", env: { URL: "${billing.url}" } }
presets: { away: { billing: int } }
`, testkit.FreePort(t), testkit.FreePort(t)))
	screen := shop.open(80, 24)
	screen.Press("p")
	screen.ExpectLine("away", "1 change, 2 skipped")
	screen.ExpectLine("migrate", "task skipped")
	screen.ExpectLine("db", "if its data is new", "seed skipped")
	screen.Press("esc")
	checkFrames(t, screen)
}
