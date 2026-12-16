package engine

import (
	"errors"
	"sync"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Up starts the services that do not run yet.
func (e *Engine) Up(id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.act(id, request.Services, true, func(ws *workspace.Workspace, s *workspace.Service) error {
		return e.supervisor.Start(e.spec(ws, s, request.Env))
	})
}

// Down stops the services and all their processes. It also works when the
// file became invalid.
func (e *Engine) Down(id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.act(id, request.Services, false, func(_ *workspace.Workspace, s *workspace.Service) error {
		return e.supervisor.Stop(s.ID)
	})
}

// Restart stops the services that run, then starts all the selected ones with
// the current content of the file.
func (e *Engine) Restart(id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.act(id, request.Services, true, func(ws *workspace.Workspace, s *workspace.Service) error {
		return e.supervisor.Restart(e.spec(ws, s, request.Env))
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

// spec is what the supervisor needs to run a service. given is the environment
// of the client, or nil when no client asked for this start.
func (e *Engine) spec(ws *workspace.Workspace, s *workspace.Service, given api.Environment) supervisor.Spec {
	return supervisor.Spec{
		ID:        s.ID,
		Label:     ws.Name + "/" + s.Name,
		Shell:     s.Shell.Value,
		Command:   s.Command.Value,
		Dir:       s.Dir,
		Inherited: e.inherited(s, given),
		Env:       variables(s),
		Port:      s.Port.Value,
	}
}
