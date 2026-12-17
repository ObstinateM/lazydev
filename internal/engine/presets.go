package engine

import (
	"cmp"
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
// remembers it. As with SetMode, those that leave this machine stop, and the
// others keep running as they are.
func (e *Engine) SetPreset(id string, request api.PresetRequest) (api.ActionResult, error) {
	defer e.hold(id)()
	now, failures, err := e.choosePreset(id, request.Preset)
	if err != nil {
		return api.ActionResult{}, err
	}
	return api.ActionResult{Workspace: e.view(now), Failures: failures, Kept: now.kept}, nil
}

// choosePreset is SetPreset for a caller that holds the workspace.
func (e *Engine) choosePreset(id, name string) (selection, []api.Failure, error) {
	return e.relocate(id, nil, func(target selection) (choices.Workspace, error) {
		preset := target.plan.PresetNamed(name)
		if name != "" && preset == nil {
			return choices.Workspace{}, noPreset(target.plan, name)
		}
		return apply(preset), nil
	})
}

func noPreset(p plan, name string) error {
	message := p.Name + " has no presets, add them under presets in the file"
	if len(p.Presets) > 0 {
		names := make([]string, len(p.Presets))
		for i, preset := range p.Presets {
			names[i] = preset.Name
		}
		message = fmt.Sprintf("%s has no preset %q, it has: %s", p.Name, name, joinNames(names))
	}
	return &api.Error{Code: api.CodePresetNotFound, Message: message}
}

// viewPresets says which preset is in force, and what each one would change.
func (e *Engine) viewPresets(p plan) api.PresetState {
	view := api.PresetState{Presets: []api.Preset{}, DefaultChanges: []api.PresetChange{}}
	if len(p.Services) == 0 { // nothing is known of the file
		return view
	}
	view.Preset, view.PresetModified = p.preset()
	view.DefaultPreset = p.Workspace.Preset.Value
	// Also of the services that the request is not about.
	shared := e.sharing(selection{plan: p, services: p.Services})
	changes := func(preset *workspace.Preset) []api.PresetChange {
		return e.preview(p, e.planAfter(p, apply(preset)), shared)
	}
	view.DefaultChanges = changes(nil)
	for _, preset := range p.Presets {
		view.Presets = append(view.Presets, api.Preset{Name: preset.Name, Changes: changes(preset)})
	}
	return view
}

// preview says what would happen to the services if a plan took the place of
// another one. What another workspace uses goes on as it is.
func (e *Engine) preview(now, then plan, shared map[string]sharing) []api.PresetChange {
	changes := []api.PresetChange{}
	for i, s := range now.Services {
		after, status, shared := then.Services[i], e.supervisor.Status(s.ID), shared[s.ID]
		from, to := now.settled(s), then.settled(after)
		change := api.PresetChange{
			Service: s.Name, FromMode: from.Mode, Mode: to.Mode, FromConfig: from.Config, Config: to.Config,
			Outdated: []string{}, StaysFor: []string{},
		}
		concerned := from != to
		others := []string{}
		for _, user := range shared.users {
			if user.ID != now.ID {
				others = append(others, user.Name)
			}
		}
		runs := status.State.Active() && status.State != api.StateStopping
		switch pending := status.State == api.StateWaiting || status.State == api.StateRestarting; {
		case !runs:
			if what := skips(then, after); what != "" && (from != to || skips(now, s) == "") {
				change.Skips, concerned = what, true
			}
		case !then.local(after) || pending && !then.starts(after):
			if len(others) == 0 { // or it goes on for them
				change.Stops, concerned = true, true
			}
		case !pending: // what waits goes on with the new choices
			was, _ := shared.changes(now, s, status.Spec)
			old, _ := shared.changes(then, after, status.Spec)
			change.Outdated = append(change.Outdated, old...)
			concerned = concerned || len(old) > 0 && len(was) == 0
		}
		if then.mode(after) != to.Mode {
			change.StaysFor = others
		} else if runs && from != to && then.starts(after) && shared.starter != nil {
			if _, differs := shared.changes(then, after, status.Spec); len(differs) > 0 {
				change.RunsAs = shared.starter.Name
			}
		}
		if concerned {
			changes = append(changes, change)
		}
	}
	return changes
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
