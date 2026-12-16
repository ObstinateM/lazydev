package engine

import "github.com/ObstinateM/lazydev/internal/api"

// Config returns what a service receives from its workspace.
func (e *Engine) Config(id, name string) (api.Config, error) {
	target, err := e.selection(id, []string{name}, true)
	if err != nil {
		return api.Config{}, err
	}
	service := target.services[0]
	running := map[string]string{}
	if status := e.supervisor.Status(service.ID); status.State.Active() {
		running = values(status.Spec.Env)
	}
	config := api.Config{Service: service.Name, Variables: []api.Variable{}}
	for _, v := range variables(target.plan, service) {
		variable := api.Variable{Name: v.name, Value: v.value, Source: v.source, Error: v.problem}
		if value, found := running[v.name]; found {
			variable.Running = &value
		}
		config.Variables = append(config.Variables, variable)
	}
	return config, nil
}
