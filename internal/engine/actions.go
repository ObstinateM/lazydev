package engine

import (
	"errors"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Up starts the services that do not run yet.
func (e *Engine) Up(id string, names []string) (api.ActionResult, error) {
	return e.act(id, names, true, func(ws *workspace.Workspace, s *workspace.Service) error {
		return e.supervisor.Start(spec(ws, s))
	})
}

// Down stops the services and all their processes. It also works when the
// file became invalid.
func (e *Engine) Down(id string, names []string) (api.ActionResult, error) {
	return e.act(id, names, false, func(_ *workspace.Workspace, s *workspace.Service) error {
		return e.supervisor.Stop(s.ID)
	})
}

// Restart stops the services that run, then starts all the selected ones with
// the current content of the file.
func (e *Engine) Restart(id string, names []string) (api.ActionResult, error) {
	return e.act(id, names, true, func(ws *workspace.Workspace, s *workspace.Service) error {
		return e.supervisor.Restart(spec(ws, s))
	})
}

// act runs an action on every selected service at the same time. The failure
// of one service does not prevent the others.
func (e *Engine) act(
	id string, names []string, starts bool, action func(*workspace.Workspace, *workspace.Service) error,
) (api.ActionResult, error) {
	// A service that left the file can be stopped, not started.
	target, err := e.selection(id, names, !starts)
	if err != nil {
		return api.ActionResult{}, err
	}
	if starts && target.problem != nil {
		return api.ActionResult{}, translate(target.problem)
	}

	errs := make([]error, len(target.services))
	var all sync.WaitGroup
	for i, service := range target.services {
		all.Go(func() { errs[i] = action(target.definition, service) })
	}
	all.Wait()

	result := api.ActionResult{Workspace: e.view(target), Failures: []api.Failure{}}
	for i, err := range errs {
		if errors.Is(err, supervisor.ErrStopping) {
			return api.ActionResult{}, &api.Error{Code: api.CodeStopping, Message: err.Error()}
		}
		if err != nil {
			result.Failures = append(result.Failures, api.Failure{Service: target.services[i].Name, Message: err.Error()})
		}
	}
	return result, nil
}

// spec is what the supervisor needs to run a service. The variables of the
// workspace win over those of the daemon.
func spec(ws *workspace.Workspace, s *workspace.Service) supervisor.Spec {
	environment := os.Environ()
	for _, name := range slices.Sorted(maps.Keys(s.Env)) {
		environment = append(environment, name+"="+s.Env[name].Value)
	}
	return supervisor.Spec{
		ID:      s.ID,
		Label:   ws.Name + "/" + s.Name,
		Command: s.Command.Value,
		Dir:     s.Dir,
		Env:     environment,
		Port:    s.Port.Value,
	}
}
