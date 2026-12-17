package e2e

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const withPresets = `name: shop
services:
  web: { command: sleep 1000, depends_on: [orders] }
  orders:
    command: sleep 1000
    depends_on: [orders-db]
    env: { LEVEL: info }
    remotes: { integration: https://orders.example.com }
    configs: { debug: { env: { LEVEL: debug } } }
  orders-db: { command: sleep 1000 }
presets:
  front-only: { web: local, orders: integration }
  orders-debug: { orders: { config: debug } }
`

// table returns the lines of a table, with single spaces, from its header on.
func table(t *testing.T, out, header string) string {
	t.Helper()
	var lines []string
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == header || len(lines) > 0 {
			if line == "" {
				break
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func TestPresetFromTheCommandLine(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, withPresets)
	if out := term.must("status"); strings.Contains(out, "Preset:") {
		t.Errorf("a preset is shown before any choice:\n%s", out)
	}

	out := term.must("up", "--preset", "front-only")
	for service, want := range map[string]string{
		"web": "local - running", "orders": "integration default remote", "orders-db": "local - stopped",
	} {
		if got := row(t, out, service); !strings.HasPrefix(got, want) {
			t.Errorf("%s is %s, want %s", service, got, want)
		}
	}
	if !strings.Contains(out, "\nPreset: front-only\n") {
		t.Errorf("the preset is not shown:\n%s", out)
	}

	const header = "PRESET SERVICE CHANGE EFFECT"
	want := header + `
* front-only - - -
orders-debug orders integration to local, config default to debug starts
orders-db - starts`
	if got := table(t, term.must("preset"), header); got != want {
		t.Errorf("the presets are\n%s\nwant\n%s", got, want)
	}

	if out := term.must("preset", "orders-debug"); !strings.Contains(out, "\norders: started, because web uses it\norders-db: started, because orders uses it\n") {
		t.Errorf("the starts are not shown:\n%s", out)
	}
	want = header + `
front-only orders local to integration, config debug to default stops
orders-db - stops, nothing needs it
* orders-debug - - -`
	if got := table(t, term.must("preset"), header); got != want {
		t.Errorf("the presets are\n%s\nwant\n%s", got, want)
	}

	// A change by hand shows, also after the daemon restarts.
	term.must("config", "orders", "default")
	term.must("daemon", "stop")
	if out := term.must("status"); !strings.Contains(out, "\nPreset: orders-debug, modified\n") {
		t.Errorf("the change is not shown:\n%s", out)
	}
	if out := term.must("preset", "--default"); strings.Contains(out, "Preset:") || !strings.HasPrefix(row(t, out, "orders"), "local default") {
		t.Errorf("unexpected output of --default:\n%s", out)
	}

	for want, args := range map[string][]string{
		`shop has no preset "front", it has: front-only, orders-debug`: {"preset", "front"},
		`shop has no preset "back"`:                                    {"up", "--preset", "back"},
		"not both":                                                     {"preset", "front-only", "--default"},
		"without the name of a preset":                                 {"preset", "front-only", "--json"},
		"--preset needs a name":                                        {"up", "--preset", ""},
	} {
		if _, stderr, code := term.run(args...); code != 1 || !strings.Contains(stderr, want) {
			t.Errorf("lazydev %v gives code %d, %s", args, code, stderr)
		}
	}
}

func TestPresetsAsJSON(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "preset: front-only\n"+withPresets)
	term.must("mode", "web", "off")
	var alone api.PresetState
	if err := json.Unmarshal([]byte(term.must("preset", "--json")), &alone); err != nil {
		t.Fatal(err)
	}
	if alone.Preset != "front-only" || !alone.PresetModified || alone.DefaultPreset != "front-only" || len(alone.Presets) != 2 ||
		len(alone.DefaultChanges) != 1 || alone.DefaultChanges[0].Service != "web" || alone.DefaultChanges[0].FromMode != "off" {
		t.Errorf("unexpected answer: %+v", alone)
	}
	// status has the same fields.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(term.must("status", "--json")), &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["preset"]) != `"front-only"` || string(fields["preset_modified"]) != "true" || fields["presets"] == nil || fields["services"] == nil {
		t.Errorf("unexpected fields: %s", fields)
	}
}

func TestWorkspaceWithoutPresets(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "name: shop\nservices: { web: { command: sleep 1000 } }\n")
	if out := term.must("preset"); !strings.Contains(out, "shop has no presets, add them under presets in the file") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestPresetThatLeftTheFile(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, withPresets)
	term.must("preset", "front-only")
	testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"), strings.Replace(withPresets, "front-only:", "front:", 1))
	const want = "warning: the preset front-only that was chosen is not in the file any more. Its modes and configs stay until another choice"
	for _, command := range []string{"status", "preset"} {
		if out := term.must(command); !strings.Contains(out, want) {
			t.Errorf("%s misses %q:\n%s", command, want, out)
		}
	}
}

func TestMistakesInAPreset(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, strings.Replace(withPresets, "{ web: local, orders: integration }", "{ wbe: local, orders: debug }", 1))
	_, stderr, code := term.run("up")
	for _, want := range []string{
		`lazydev.yaml:12:17: preset "front-only" has "wbe", which does not exist. The services are: web, orders, orders-db`,
		`lazydev.yaml:12:37: mode of "orders" in preset "front-only" must be one of: local, integration, off, not "debug". This is the name of a config`,
	} {
		if code != 1 || !strings.Contains(stderr, want) {
			t.Errorf("code %d, %s\nwant %s", code, stderr, want)
		}
	}
}

// Another workspace uses the service that the preset sends elsewhere.
func TestPresetWithASharedService(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	term := newTeamTerminal(t, fmt.Sprintf("{ command: %q, port: %d, remotes: { int: https://db.example.com } }",
		testkit.Helper(t, "listen", port), port))
	testkit.Write(t, filepath.Join(term.dir, "blog.yaml"),
		"include: [databases.yaml]\nservices: { site: { command: sleep 1000, depends_on: [db] } }\npresets: { away: { db: int } }\n")
	term.must("-f", "shop.yaml", "up")
	want := "PRESET SERVICE CHANGE EFFECT\naway db local to int stays local for shop"
	if got := table(t, term.must("-f", "blog.yaml", "preset"), "PRESET SERVICE CHANGE EFFECT"); got != want {
		t.Errorf("the presets are\n%s\nwant\n%s", got, want)
	}
	for _, args := range [][]string{{"preset", "away"}, {"up", "--preset", "away"}} {
		out := term.must(append([]string{"-f", "blog.yaml"}, args...)...)
		expect(t, out, "Preset: away SERVICE", "db: stays local, because the workspace shop uses it. The mode int applies once it has stopped")
	}
	line(t, term.must("-f", "shop.yaml", "status"), "db", "local", "running")
}

func TestPresetThatSkipsATaskAndASeed(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  billing: { command: sleep 1000, port: 4001, remotes: { int: https://a.b } }
  migrate: { type: task, command: "true", env: { URL: "${billing.url}" } }
  db: { image: alpine, port: 4002, container_port: 80, data: /data, seed: { command: "true", env: { URL: "${billing.url}" } } }
presets: { away: { billing: int } }
`)
	const header = "PRESET SERVICE CHANGE EFFECT"
	want := header + `
away billing local to int -
migrate - task skipped
db - seed skipped, if its data is new`
	if got := table(t, term.must("preset"), header); got != want {
		t.Errorf("the presets are\n%s\nwant\n%s", got, want)
	}
}
