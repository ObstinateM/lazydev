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
	return e.launch(ctx, id, request, false)
}

// Restart stops the services that run, then starts all the selected ones with
// the current content of the file. What they need only starts if it does not
// run.
func (e *Engine) Restart(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.launch(ctx, id, request, true)
}

// Down stops the services and all their processes. It also works when the
// file became invalid.
func (e *Engine) Down(_ context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	// A service that left the file can be stopped, not started.
	target, err := e.selection(id, request.Services, true)
	if err != nil {
		return api.ActionResult{}, err
	}
	failures := e.stop(target.services)
	return api.ActionResult{Workspace: e.view(target), Failures: failures}, nil
}

// stop ends services, and returns those that could not be.
func (e *Engine) stop(services []*workspace.Service) []api.Failure {
	ids := make([]string, len(services))
	for i, service := range services {
		ids[i] = service.ID
	}
	return failuresOf(services, e.supervisor.Stop(ids))
}

// failuresOf lists the services that could not be stopped.
func failuresOf(services []*workspace.Service, failed map[string]error) []api.Failure {
	failures := []api.Failure{}
	for _, service := range services {
		if err := failed[service.ID]; err != nil {
			failures = append(failures, api.Failure{Service: service.Name, Message: err.Error()})
		}
	}
	return failures
}

// launch starts services, then gives them a moment before it answers. The end
// of the context only ends this moment, not the services.
func (e *Engine) launch(ctx context.Context, id string, request api.ActionRequest, restart bool) (api.ActionResult, error) {
	target, started, failures, err := e.begin(id, request, restart)
	if err != nil {
		return api.ActionResult{}, err
	}
	result, err := e.answer(ctx, target, started, request.WaitMS)
	result.Failures = append(failures, result.Failures...)
	return result, err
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
		return api.ActionResult{}, errStopping
	}
	result := api.ActionResult{Workspace: e.view(target), Failures: []api.Failure{}}
	for i, service := range result.Workspace.Services {
		if message := failure(service); message != "" && slices.Contains(started, target.services[i].ID) {
			result.Failures = append(result.Failures, api.Failure{Service: service.Name, Message: message})
		}
	}
	return result, nil
}

var errStopping = &api.Error{Code: api.CodeStopping, Message: supervisor.ErrStopping.Error()}

// begin starts what a request asks for. It returns what the answer is about,
// the ids of the services that start, and what cannot be done.
func (e *Engine) begin(id string, request api.ActionRequest, restart bool) (
	target selection, started []string, failures []api.Failure, err error,
) {
	defer e.hold(id)()
	if target, err = e.selection(id, request.Services, false); err != nil {
		return target, nil, nil, err
	}
	if target.problem != nil {
		return target, nil, nil, translate(target.problem)
	}
	p, failures := target.plan, []api.Failure{}
	runs := func(s *workspace.Service) bool { return e.supervisor.Status(s.ID).State.Active() }

	var asked, elsewhere []*workspace.Service
	whole, together := len(request.Services) == 0, useful(p)
	for _, service := range target.services {
		again := restart && runs(service)
		reason, skipped := unresolved(variables(p, service)), p.skipped(service)
		switch {
		case !p.local(service):
			elsewhere = append(elsewhere, service)
			if !whole && p.mode(service) == workspace.Off {
				failures = append(failures, api.Failure{Service: service.Name, Message: "not started, because its mode is off"})
			}
		case skipped != "":
			if !whole {
				failures = append(failures, api.Failure{Service: service.Name, Message: "not started, because " + skipped})
			}
		case again && reason != "":
			// It would stop and not start again.
			failures = append(failures, api.Failure{Service: service.Name, Message: "not restarted: " + reason})
		case again || !whole || slices.Contains(together, service):
			asked = append(asked, service)
		}
	}
	if restart {
		// They may still run, when the file changed and not a person.
		failures = append(failures, e.stop(elsewhere)...)
	}

	if !whole {
		target.services = withSkipped(p, withNeeds(p, target.services))
	}
	start := e.supervisor.Start
	if restart {
		start = e.supervisor.Restart
	}
	if started, err = e.start(start, p, asked, request.Env); err != nil {
		return target, nil, nil, err
	}
	return target, started, failures, nil
}

// start gives services and what they need to the supervisor. It returns their
// ids.
func (e *Engine) start(start func(asked, needed []supervisor.Spec) error, p plan, services []*workspace.Service, given api.Environment) (
	started []string, err error,
) {
	var asked, needed []supervisor.Spec
	for _, service := range withNeeds(p, services) {
		started = append(started, service.ID)
		spec := e.spec(p, service, given)
		if slices.Contains(services, service) {
			asked = append(asked, spec)
		} else {
			needed = append(needed, spec)
		}
	}
	if start(asked, needed) != nil {
		return nil, errStopping
	}
	return started, nil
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
func (e *Engine) spec(p plan, s *workspace.Service, given api.Environment) supervisor.Spec {
	own := variables(p, s)
	return supervisor.Spec{
		Image:            image(s),
		ID:               s.ID,
		Label:            p.Name + "/" + s.Name,
		Shell:            s.Shell.Value,
		Command:          s.Command.Value,
		Dir:              s.Dir,
		Inherited:        e.inherited(s, given),
		Env:              environment(own),
		Problem:          unresolved(own),
		Written:          settingsByName(s),
		Port:             s.Port.Value,
		Needs:            waitsFor(p, s),
		Task:             s.IsTask(),
		Ready:            readiness(s),
		RestartOnFailure: s.RestartsOnFailure(),
	}
}
