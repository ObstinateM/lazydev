package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// A preset that the user picks is copied into the choices, next to its name. So
// an edit of the preset in the file never moves a service by itself: the preset
// shows as modified. The default preset of the file is not copied, because
// nobody chose it: the file says it, and what the file says applies at once.

// settle completes the choice for a service. What is missing, or left the file,
// comes from a preset, which may be nil, or else from the service itself.
func settle(s *workspace.Service, choice choices.Service, preset *workspace.Preset) choices.Service {
	mode, config := preset.For(s.Name)
	if !slices.Contains(s.Modes(), choice.Mode) {
		choice.Mode = cmp.Or(mode, s.DefaultMode())
	}
	if s.With(choice.Config) == nil {
		choice.Config = cmp.Or(config, s.DefaultConfig())
	}
	return choice
}

// settled is the mode and the config that a service has.
func (p plan) settled(s *workspace.Service) choices.Service {
	return settle(s, p.choices.Services[s.Name], p.fallback)
}

// byFile is what a service has when nobody chose anything.
func (p plan) byFile(s *workspace.Service) choices.Service {
	return settle(s, choices.Service{}, p.DefaultPreset())
}

// follows tells whether every service has what a preset gives, or its own
// defaults without a preset.
func (p plan) follows(preset *workspace.Preset) bool {
	return !slices.ContainsFunc(p.Services, func(s *workspace.Service) bool {
		return p.settled(s) != settle(s, choices.Service{}, preset)
	})
}

// preset is the one in force, and whether the choices are still those of it.
func (p plan) preset() (name string, modified bool) {
	name = cmp.Or(p.choices.Preset, p.Preset.Value)
	preset := p.PresetNamed(name)
	return name, name != "" && (preset == nil || !p.follows(preset))
}

// change returns the choices with one field of some services replaced, or of all
// of them without names. The value "" means what the file says.
func (p plan) change(names []string, field func(*choices.Service) *string, value string) choices.Workspace {
	chosen, whole := p.choices, len(names) == 0
	if whole {
		for _, service := range p.Services {
			names = append(names, service.Name)
		}
		for name := range chosen.Services {
			if !slices.Contains(names, name) { // the file does not have it now
				names = append(names, name)
			}
		}
	}
	for _, name := range names {
		choice, byFile := chosen.Services[name], choices.Service{}
		if chosen.Preset != "" {
			// No choice at all would mean the default of the service.
			byFile.Mode, byFile.Config = p.DefaultPreset().For(name)
		}
		*field(&choice) = cmp.Or(value, *field(&byFile))
		chosen = chosen.With(name, choice)
	}
	if !whole || value != "" || chosen.Preset == "" {
		return chosen
	}
	// Once the whole workspace is back to what the file says, nothing is left of
	// the preset.
	if now := newPlan(p.Workspace, chosen); now.follows(p.DefaultPreset()) && !now.follows(p.PresetNamed(chosen.Preset)) {
		chosen.Preset = ""
		for _, service := range p.Services {
			chosen = chosen.With(service.Name, choices.Service{})
		}
	}
	return chosen
}

// apply returns the choices that a preset makes. They replace all the others.
// Without a preset, there are none.
func apply(preset *workspace.Preset) choices.Workspace {
	if preset == nil {
		return choices.Workspace{}
	}
	chosen := choices.Workspace{Preset: preset.Name}
	for _, c := range preset.Choices {
		chosen = chosen.With(c.Service, choices.Service{Mode: c.Mode.Value, Config: c.Config.Value})
	}
	return chosen
}

// SetPreset chooses the mode and the config of every service at once, and
// remembers it. The switch brings it to what runs, all at once.
func (e *Engine) SetPreset(ctx context.Context, id string, request api.PresetRequest) (api.ActionResult, error) {
	return e.choose(ctx, id, choiceOfPreset(request.Preset), request.SwitchOptions)
}

func choiceOfPreset(name string) choice {
	return choice{moves: true, change: func(target selection) (choices.Workspace, error) {
		preset := target.plan.PresetNamed(name)
		if name != "" && preset == nil {
			return choices.Workspace{}, noPreset(target.plan, name)
		}
		return apply(preset), nil
	}}
}

func noPreset(p plan, name string) error {
	failure := &api.Error{Code: api.CodePresetNotFound, Message: p.Name + " has no presets, add them under presets in the file"}
	if len(p.Presets) > 0 {
		names := make([]string, len(p.Presets))
		for i, preset := range p.Presets {
			names[i] = preset.Name
		}
		failure.Message = fmt.Sprintf("%s has no preset %q, it has: %s", p.Name, name, joinNames(names))
		failure.Hint = meant(name, names)
	}
	return failure
}

// viewPresets says which preset is in force, and what each one would change.
func (e *Engine) viewPresets(p plan) api.PresetState {
	view := api.PresetState{Presets: []api.Preset{}, DefaultChanges: []api.Change{}}
	if len(p.Services) == 0 { // nothing is known of the file
		return view
	}
	view.Preset, view.PresetModified = p.preset()
	view.DefaultPreset = p.Workspace.Preset.Value
	changes := func(name string) []api.Change { return e.preview(p, choiceOfPreset(name)) }
	view.DefaultChanges = changes("")
	for _, preset := range p.Presets {
		view.Presets = append(view.Presets, api.Preset{Name: preset.Name, Changes: changes(preset.Name)})
	}
	return view
}

// skips tells what of a service would be skipped at its next start: the task that
// it is, or its seed. This one only runs on new data anyway, which nobody knows
// before the start.
func skips(p plan, s *workspace.Service) string {
	switch {
	case p.skipped(s) != "":
		return s.Type.Value
	case s.Seed != nil && p.local(s) && p.skipped(s.Seed) != "":
		return s.Seed.Type.Value
	}
	return ""
}

// presetGone warns about a preset that was chosen and left the file.
func presetGone(p plan) []string {
	if name := p.choices.Preset; name != "" && p.PresetNamed(name) == nil && len(p.Services) > 0 {
		return []string{fmt.Sprintf("the preset %s that was chosen is not in the file any more. Its modes and configs stay until another choice", name)}
	}
	return nil
}
