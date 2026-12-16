package engine

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// defaultWait is how long the answer to a start waits for the services, unless
// the client says otherwise. It is enough to report what fails at once, and
// short enough for a person who looks at the terminal.
const defaultWait = 2 * time.Second

// Up starts the services that do not run yet, with what they need.
func (e *Engine) Up(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.launch(ctx, id, request, e.supervisor.Start)
}

// Restart stops the services that run, then starts all the selected ones with
// the current content of the file. What they need only starts if it does not
// run.
func (e *Engine) Restart(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.launch(ctx, id, request, e.supervisor.Restart)
}

// Down stops the services and all their processes. It also works when the
// file became invalid.
func (e *Engine) Down(_ context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	// A service that left the file can be stopped, not started.
	target, err := e.selection(id, request.Services, true)
	if err != nil {
		return api.ActionResult{}, err
	}
	ids := make([]string, len(target.services))
	for i, service := range target.services {
		ids[i] = service.ID
	}
	failed := e.supervisor.Stop(ids)
	result := api.ActionResult{Workspace: e.view(target), Failures: []api.Failure{}}
	for _, service := range target.services {
		if err := failed[service.ID]; err != nil {
			result.Failures = append(result.Failures, api.Failure{Service: service.Name, Message: err.Error()})
		}
	}
	return result, nil
}

// launch starts services, then gives them a moment before it answers. The end
// of the context only ends this moment, not the services.
func (e *Engine) launch(
	ctx context.Context, id string, request api.ActionRequest, start func(asked, needed []supervisor.Spec) error,
) (api.ActionResult, error) {
	target, err := e.selection(id, request.Services, false)
	if err != nil {
		return api.ActionResult{}, err
	}
	if target.problem != nil {
		return api.ActionResult{}, translate(target.problem)
	}
	asked := target.services
	target.services = withNeeds(target.definition, asked)
	var askedSpecs, neededSpecs []supervisor.Spec
	ids := make([]string, len(target.services))
	for i, service := range target.services {
		ids[i] = service.ID
		spec := e.spec(target.definition, service, request.Env)
		if slices.Contains(asked, service) {
			askedSpecs = append(askedSpecs, spec)
		} else {
			neededSpecs = append(neededSpecs, spec)
		}
	}
	if err := start(askedSpecs, neededSpecs); err != nil {
		return api.ActionResult{}, stopping()
	}
	return e.answer(ctx, target, ids, request.WaitMS)
}

// answer gives the started services a moment, then tells where they are.
func (e *Engine) answer(ctx context.Context, target selection, started []string, waitMS *int) (api.ActionResult, error) {
	wait := defaultWait
	if waitMS != nil {
		wait = time.Duration(*waitMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	e.supervisor.Settle(ctx, started)
	if e.supervisor.Stopping() {
		return api.ActionResult{}, stopping()
	}
	result := api.ActionResult{Workspace: e.view(target), Failures: []api.Failure{}}
	for i, service := range result.Workspace.Services {
		if message := failure(service); message != "" && slices.Contains(started, target.services[i].ID) {
			result.Failures = append(result.Failures, api.Failure{Service: service.Name, Message: message})
		}
	}
	return result, nil
}

func stopping() error {
	return &api.Error{Code: api.CodeStopping, Message: supervisor.ErrStopping.Error()}
}

// failure says why a service that was started is down, or "".
func failure(service api.Service) string {
	switch {
	case service.State == api.StateStopped:
		return "stopped by another request"
	case service.State != api.StateFailed:
		return ""
	case service.Error == "" && service.ExitCode != nil:
		return fmt.Sprintf("ended with exit code %d", *service.ExitCode)
	default:
		return service.Error
	}
}

// image is nil for a service that runs a command of this machine.
func image(s *workspace.Service) *supervisor.Image {
	if !s.IsImage() {
		return nil
	}
	return &supervisor.Image{
		Name: s.Image.Value, Arguments: s.Arguments, Port: s.ContainerPort.Value, Data: s.DataPaths(),
	}
}

// spec is what the supervisor needs to run a service. given is the environment
// of the client, or nil when no client asked for this start.
func (e *Engine) spec(ws *workspace.Workspace, s *workspace.Service, given api.Environment) supervisor.Spec {
	return supervisor.Spec{
		Image:            image(s),
		ID:               s.ID,
		Label:            ws.Name + "/" + s.Name,
		Shell:            s.Shell.Value,
		Command:          s.Command.Value,
		Dir:              s.Dir,
		Inherited:        e.inherited(s, given),
		Env:              variables(s),
		Port:             s.Port.Value,
		Needs:            waitsFor(ws, s),
		Task:             s.IsTask(),
		Ready:            readiness(s),
		RestartOnFailure: s.RestartsOnFailure(),
	}
}
