package workspace

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Preset is a named combination of choices for the services of a workspace.
type Preset struct {
	Name string
	// Pos is the place of the name.
	Pos Pos
	// Choices are in the order of the file. A service without one has its own
	// defaults.
	Choices []Choice
}

// Choice is what a preset gives to one service: a mode, a config or both. The
// one that is missing is the default of the service.
type Choice struct {
	Service string
	// Pos is the place of the name.
	Pos          Pos
	Mode, Config Field[string]

	preset string
}

// For returns what the preset gives to a service, with "" for a default. There
// may be no preset at all.
func (p *Preset) For(service string) (mode, config string) {
	if p == nil {
		return "", ""
	}
	for _, choice := range p.Choices {
		if choice.Service == service {
			return choice.Mode.Value, choice.Config.Value
		}
	}
	return "", ""
}

// PresetNamed returns the preset with this name, or nil.
func (w *Workspace) PresetNamed(name string) *Preset {
	for _, preset := range w.Presets {
		if preset.Name == name {
			return preset
		}
	}
	return nil
}

// DefaultPreset is the one that applies when nobody chose anything, or nil. This
// is the only reader of the key `preset`.
func (w *Workspace) DefaultPreset() *Preset { return w.PresetNamed(w.Preset.Value) }

// choiceKeys are those of the long form.
var choiceKeys = []key[Choice]{
	{"mode", func(d *decoder, c *Choice, v *yaml.Node) { c.Mode = d.text(v, c.what("mode")) }},
	{"config", func(d *decoder, c *Choice, v *yaml.Node) { c.Config = d.text(v, c.what("config")) }},
}

// what names a key of the choice in messages.
func (c *Choice) what(key string) string {
	return fmt.Sprintf("%s of %q in preset %q", key, c.Service, c.preset)
}

func decodePresets(d *decoder, ws *Workspace, value *yaml.Node) {
	for _, e := range d.entries(value, "presets") {
		if !serviceName.MatchString(e.key.Value) {
			d.fail(e.key, "the preset name %q may only use letters, digits, dashes and underscores", e.key.Value)
			continue
		}
		preset := &Preset{Name: e.key.Value, Pos: d.pos(e.key)}
		for _, e := range d.entries(e.value, fmt.Sprintf("preset %q", preset.Name)) {
			preset.Choices = append(preset.Choices, d.presetChoice(preset.Name, e))
		}
		ws.Presets = append(ws.Presets, preset)
	}
}

// presetChoice reads `web: local`, which is a mode, or the long form.
func (d *decoder) presetChoice(preset string, e entry) Choice {
	c := Choice{Service: e.key.Value, Pos: d.pos(e.key), preset: preset}
	if e.value.Kind == yaml.ScalarNode {
		c.Mode = d.text(e.value, c.what("mode"))
		return c
	}
	found := decodeKeys(d, &c, e.value, fmt.Sprintf("%q of preset %q", c.Service, preset), choiceKeys)
	if found != nil && len(e.value.Content) == 0 {
		d.fail(e.value, "%q in preset %q has neither a mode nor a config. A service that a preset leaves out returns to its defaults",
			c.Service, preset)
	}
	return c
}

// presets checks them once every service is known, those of the includes too.
// The presets of an included file stay there: one speaks for a whole workspace.
func (d *decoder) presets(ws *Workspace) {
	names := make([]string, len(ws.Presets))
	for i, preset := range ws.Presets {
		names[i] = preset.Name
		for _, choice := range preset.Choices {
			service := ws.Service(choice.Service)
			if d.incomplete && (service == nil || service.File != d.file) {
				continue // the mistake may be in the included file
			}
			if service == nil {
				d.add(choice.Pos, "preset %q has %q, which does not exist. %s", preset.Name, choice.Service, d.scope().known())
				d.near(choice.Service, d.scope().names())
				continue
			}
			d.oneOf(choice, "mode", choice.Mode, service.Modes(), "config", service.ConfigNames())
			d.oneOf(choice, "config", choice.Config, service.ConfigNames(), "mode", service.Modes())
		}
	}
	switch {
	case !ws.Preset.IsSet() || ws.DefaultPreset() != nil:
	case len(names) == 0:
		d.add(ws.Preset.Pos, "preset is %q, but the file has no presets", ws.Preset.Value)
	default:
		d.add(ws.Preset.Pos, "preset must be one of: %s, not %q", strings.Join(names, ", "), ws.Preset.Value)
		d.near(ws.Preset.Value, names)
	}
}

// oneOf refuses a value that the service does not have. It is easy to take a
// config for a mode, or the other way round, so the message says it.
func (d *decoder) oneOf(c Choice, key string, value Field[string], known []string, otherKey string, others []string) {
	if !value.IsSet() || slices.Contains(known, value.Value) {
		return
	}
	hint := ""
	if slices.Contains(others, value.Value) {
		hint = fmt.Sprintf(". This is the name of a %s, so write %s: { %[1]s: %[3]s }", otherKey, c.Service, value.Value)
	}
	d.add(value.Pos, "%s must be one of: %s, not %q%s", c.what(key), strings.Join(known, ", "), value.Value, hint)
	if hint == "" {
		d.near(value.Value, known)
	}
}
