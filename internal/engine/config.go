package engine

import (
	"maps"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/secret"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Config returns what a service receives from its workspace, and which config
// gives each value. The secrets have a mask, unless reveal is true: that is for a
// person who asked to see them, this time.
func (e *Engine) Config(id, name string, reveal bool) (api.Config, error) {
	target, err := e.selection(id, []string{name}, true)
	if err != nil {
		return api.Config{}, err
	}
	service := target.services[0]
	e.askGit(target.services, target.plan.Locals...)
	status := e.supervisor.Status(service.ID)
	was := started{spec: status.Spec, running: status.State.Active(), reveal: reveal}
	running := was.values("")
	own := service.Using
	from := func(set bool) string {
		if set {
			return own.Name
		}
		return workspace.Default
	}

	config := api.Config{
		Service: service.Name, Config: own.Name,
		Settings: []api.Setting{}, Variables: []api.Variable{}, Removed: []api.Variable{},
	}
	for _, s := range settings(service) {
		set := slices.Contains(own.Keys, s.name)
		if s.value == "" && !set {
			continue
		}
		setting := api.Setting{Name: s.name, Value: s.value, From: from(set)}
		if status.State.Active() {
			value := status.Spec.Written[s.name]
			setting.Running = &value
		}
		config.Settings = append(config.Settings, setting)
	}
	for _, v := range variables(target.plan, service) {
		variable := was.view("", v)
		variable.From = from(slices.Contains(own.Variables, v.name))
		config.Variables = append(config.Variables, variable)
	}
	absent := map[string]string{} // the From of each, by name
	for name := range running {
		absent[name] = ""
	}
	for _, name := range own.Variables {
		absent[name] = own.Name
	}
	for _, name := range slices.Sorted(maps.Keys(absent)) {
		if _, received := service.Env[name]; received {
			continue
		}
		variable := api.Variable{Name: name, From: absent[name]}
		if value, found := running[name]; found {
			now := ""
			if target.plan.Secret(name) {
				now = secret.Mask
			}
			variable.Running, variable.Secret = was.shown("", name, value, now)
			variable.Changed = true
		}
		config.Removed = append(config.Removed, variable)
	}
	config.Files = e.configFiles(target.plan, service, from(slices.Contains(own.Keys, "files")), was)
	return config, nil
}
