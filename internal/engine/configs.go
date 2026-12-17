package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// newPlan applies the configs that the user chose. This is the only place that
// does: every service of a plan has its final definition, so the rest of the
// engine works as if configs did not exist.
func newPlan(ws *workspace.Workspace, chosen choices.Workspace) plan {
	now := *ws
	p := plan{Workspace: &now, choices: chosen, templates: newTemplates()}
	if chosen.Preset == "" {
		p.fallback = ws.DefaultPreset()
	}
	now.Services = p.withConfigs(ws.Services)
	return p
}

// withConfigs returns the definition that each service has with its config.
func (p plan) withConfigs(services []*workspace.Service) []*workspace.Service {
	now := make([]*workspace.Service, len(services))
	for i, service := range services {
		now[i] = service.With(p.settled(service).Config)
	}
	return now
}

// SetConfig chooses how services are set up, and remembers it. Those that run
// keep running as they are: the answer shows which ones are outdated. It also
// warns about those that run as another workspace started them.
func (e *Engine) SetConfig(id string, request api.ConfigRequest) (api.ActionResult, error) {
	if len(request.Services) == 0 && request.Config != "" {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: "name the services that get this config"}
	}
	defer e.hold(id)()
	now, leaving, err := e.decide(id, request.Services, func(target selection) (choices.Workspace, error) {
		for _, s := range target.services {
			if request.Config != "" && s.With(request.Config) == nil {
				return choices.Workspace{}, &api.Error{Code: api.CodeConfigNotFound, Message: fmt.Sprintf(
					"%s has no config %q, it has: %s", s.Name, request.Config, strings.Join(s.ConfigNames(), ", "))}
			}
		}
		return target.plan.change(request.Services, func(choice *choices.Service) *string { return &choice.Config }, request.Config), nil
	}, func([]*workspace.Service) {})
	if err != nil {
		return api.ActionResult{}, err
	}
	failures := e.leave(id, leaving)
	return api.ActionResult{Workspace: e.view(now), Failures: failures, Kept: []api.Kept{}}, nil
}

// viewConfig fills the part of a service that depends on its configs.
func viewConfig(p plan, s *workspace.Service, view *api.Service) {
	view.Config, view.DefaultConfig = s.Using.Name, p.byFile(s).Config
	for _, config := range s.Configs {
		changes := append([]string{}, config.Keys...)
		changes = append(changes, slices.Sorted(slices.Values(config.Variables))...)
		view.Configs = append(view.Configs, api.NamedConfig{Name: config.Name, Changes: changes})
	}
}

// setting is a key that a config can change, with its value as text.
type setting struct{ name, value string }

// settings returns those that the file gives, except env. They are kept with
// what a service started with, to tell later what changed.
func settings(s *workspace.Service) []setting {
	return []setting{
		{"command", s.Command.Value},
		{"files", joinNames(targets(s.Files))},
		{"depends_on", joinNames(slices.Sorted(slices.Values(declared(s))))},
		{"ready", s.Ready.String()},
	}
}

// configKey has the name of the config next to its settings.
const configKey = "config"

func settingsByName(s *workspace.Service) map[string]string {
	all := map[string]string{configKey: s.Using.Name}
	for _, setting := range settings(s) {
		all[setting.name] = setting.value
	}
	return all
}
