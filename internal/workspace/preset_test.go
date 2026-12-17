package workspace_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// The presets come first on purpose: the order of the keys does not matter.
const threePresets = `preset: front-only
presets:
  front-only:
    web: local
    orders: integration
    billing: { mode: local, config: debug }
  quiet:
    billing: { config: debug }
    orders: off
  everything: {}
services:
  web: { command: run }
  orders: { command: run, remotes: { integration: https://orders.example.com } }
  billing: { command: run, configs: { debug: { env: { A: 1 } } } }
`

func TestLoadReadsPresets(t *testing.T) {
	ws := load(t, threePresets)
	var got []string
	for _, preset := range ws.Presets {
		line := preset.Name + ":"
		for _, choice := range preset.Choices {
			line += fmt.Sprintf(" %s=%s+%s", choice.Service, choice.Mode.Value, choice.Config.Value)
		}
		got = append(got, line)
	}
	want := "front-only: web=local+ orders=integration+ billing=local+debug\nquiet: billing=+debug orders=off+\neverything:"
	if strings.Join(got, "\n") != want {
		t.Errorf("presets are\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
	if ws.DefaultPreset() != ws.Presets[0] {
		t.Errorf("the default preset is %+v", ws.DefaultPreset())
	}
	if mode, config := ws.Presets[0].For("billing"); mode != "local" || config != "debug" {
		t.Errorf("billing has %q and %q", mode, config)
	}
	if mode, config := ws.Presets[1].For("web"); mode != "" || config != "" {
		t.Errorf("a service that the preset leaves out has %q and %q", mode, config)
	}
	var none *workspace.Preset
	if mode, config := none.For("web"); mode != "" || config != "" {
		t.Errorf("no preset gives %q and %q", mode, config)
	}
	if ws = load(t, "services: { web: { command: run } }\n"); ws.DefaultPreset() != nil || len(ws.Presets) != 0 {
		t.Errorf("a file without presets has %+v", ws.Presets)
	}
}

func TestLoadRefusesMistakesInPresets(t *testing.T) {
	in := func(preset string) string {
		return `services:
  web: { command: run }
  billing: { command: run, remotes: { staging: https://a.b }, configs: { debug: {}, staging: {} } }
presets:
  demo:
` + preset
	}
	tests := []struct {
		name         string
		content      string
		line, column int
		reason       string
	}{
		{"unknown service", in("    biling: local\n"), 6, 5,
			`preset "demo" has "biling", which does not exist. The services are: web, billing`},
		{"unknown mode", in("    billing: prod\n"), 6, 14,
			`mode of "billing" in preset "demo" must be one of: local, staging, off, not "prod"`},
		{"unknown mode in the long form", in("    billing: { mode: prod }\n"), 6, 22,
			`mode of "billing" in preset "demo" must be one of: local, staging, off, not "prod"`},
		{"unknown config", in("    billing: { config: dbug }\n"), 6, 24,
			`config of "billing" in preset "demo" must be one of: default, debug, staging, not "dbug"`},
		{"config in the short form", in("    billing: debug\n"), 6, 14,
			`must be one of: local, staging, off, not "debug". This is the name of a config, so write billing: { config: debug }`},
		{"config as a mode", in("    billing: { mode: debug }\n"), 6, 22, `so write billing: { config: debug }`},
		{"mode as a config", in("    billing: { config: local }\n"), 6, 24,
			`must be one of: default, debug, staging, not "local". This is the name of a mode, so write billing: { mode: local }`},
		{"unknown key", in("    billing: { modes: local }\n"), 6, 16,
			`unknown key "modes" in "billing" of preset "demo", the known keys are: mode, config`},
		{"nothing chosen", in("    billing: {}\n"), 6, 14,
			`"billing" in preset "demo" has neither a mode nor a config. A service that a preset leaves out returns to its defaults`},
		{"no value", in("    billing:\n"), 6, 13, `mode of "billing" in preset "demo" must be text, not empty`},
		{"list", in("    billing: [local]\n"), 6, 14, `"billing" of preset "demo" must be a map, not a list`},
		{"twice", in("    web: local\n    web: off\n"), 7, 5, `"web" appears twice in preset "demo"`},
		{"empty preset", in(""), 5, 8, `preset "demo" must be a map, not empty`},
		{"bad name", "services: { web: { command: run } }\npresets: { my.preset: {} }\n", 2, 12,
			`the preset name "my.preset" may only use letters, digits, dashes and underscores`},
		{"list of presets", "services: { web: { command: run } }\npresets: [demo]\n", 2, 10, "presets must be a map, not a list"},
		{"unknown default", in("    web: local\n") + "preset: dmo\n", 7, 9, `preset must be one of: demo, not "dmo"`},
		{"default without presets", "services: { web: { command: run } }\npreset: demo\n", 2, 9,
			`preset is "demo", but the file has no presets`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { refuses(t, test.content, test.line, test.column, test.reason) })
	}
}

// The short form is a mode, also when a config has the same name.
func TestShortFormIsAMode(t *testing.T) {
	ws := load(t, `services:
  billing: { command: run, remotes: { staging: https://a.b }, configs: { staging: {} } }
presets: { demo: { billing: staging } }
`)
	if mode, config := ws.Presets[0].For("billing"); mode != "staging" || config != "" {
		t.Errorf("billing has the mode %q and the config %q", mode, config)
	}
}
