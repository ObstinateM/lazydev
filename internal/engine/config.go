package engine

import (
	"maps"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Config returns what a service receives from its workspace, and which config
// gives each value.
func (e *Engine) Config(id, name string) (api.Config, error) {
	target, err := e.selection(id, []string{name}, true)
	if err != nil {
		return api.Config{}, err
	}
	service := target.services[0]
	e.askGit(target.services)
	status := e.supervisor.Status(service.ID)
	running, received := map[string]string{}, []files.File(nil)
	if status.State.Active() {
		running, received = values(status.Spec.Env), status.Spec.Files
	}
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
		variable := v.view(running)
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
			variable.Running = &value
		}
		config.Removed = append(config.Removed, variable)
	}
	config.Files = e.configFiles(target.plan, service, from(slices.Contains(own.Keys, "files")), received)
	return config, nil
}
