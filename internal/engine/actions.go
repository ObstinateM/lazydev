package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/secret"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// defaultWait is how long the answer to a start waits for the services, unless
// the client says otherwise. It is enough to report what fails at once, and
// short enough for a person who looks at the terminal.
const defaultWait = 2 * time.Second

// Up starts the services that do not run yet, with what they need. When the
// request has a preset, it applies first.
func (e *Engine) Up(ctx context.Context, id string, request api.UpRequest) (api.ActionResult, error) {
	return e.launch(ctx, id, request, false)
}

// Restart stops the services that run, then starts all the selected ones with
// the current content of the file. What they need only starts if it does not
// run.
func (e *Engine) Restart(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	return e.launch(ctx, id, api.UpRequest{ActionRequest: request}, true)
}

// Down stops the services and all their processes, except for what other
// workspaces use. It also works when the file became invalid. It ends what a
// switch had left to do with them: the last request wins.
func (e *Engine) Down(_ context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	release := e.hold(id)
	// A service that left the file can be stopped, not started.
	target, err := e.selection(id, request.Services, true)
	if err != nil {
		release()
		return api.ActionResult{}, err
	}
	// Without names, what only runs for others is none of this request.
	concerned := target.services
	if len(request.Services) == 0 {
		concerned = e.usedBy(id, concerned)
		e.abandon(id, nil)
	} else {
		e.abandon(id, target.services)
		e.unwish(id, target.services)
	}
	release()
	failures := e.leave(id, target.services)
	target.plan = e.plan(id)
	return resultOf(e.view(target), failures, e.kept(id, concerned, stillRuns)), nil
}

// resultOf completes an answer with empty lists, which a client reads like any
// other.
func resultOf(ws api.Workspace, failures []api.Failure, kept []api.Kept) api.ActionResult {
	return api.ActionResult{
		Workspace: ws, Failures: append([]api.Failure{}, failures...), Kept: append([]api.Kept{}, kept...),
		Steps: []api.Step{}, Replaced: []string{},
	}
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
func (e *Engine) launch(ctx context.Context, id string, request api.UpRequest, restart bool) (api.ActionResult, error) {
	target, started, failures, err := e.begin(id, request, restart)
	if err != nil {
		return api.ActionResult{}, err
	}
	var result api.ActionResult
	if started.turn != nil {
		result, err = e.outcome(ctx, target, started.turn, request.WaitMS)
	} else {
		ctx, cancel := moment(ctx, request.WaitMS)
		defer cancel()
		result, err = e.answer(ctx, target, started.ids)
	}
	result.Failures = append(failures, result.Failures...)
	return result, err
}

// moment limits how long an answer waits. The client may say it.
func moment(ctx context.Context, waitMS *int) (context.Context, context.CancelFunc) {
	wait := defaultWait
	if waitMS != nil {
		wait = time.Duration(*waitMS) * time.Millisecond
	}
	return context.WithTimeout(ctx, wait)
}

// answer waits for the started services as long as the context lasts, then tells
// where they are.
func (e *Engine) answer(ctx context.Context, target selection, started []string) (api.ActionResult, error) {
	e.supervisor.Settle(ctx, started)
	if e.supervisor.Stopping() {
		return api.ActionResult{}, errStopping
	}
	e.askGit(target.services, target.plan.Locals...)
	result := resultOf(e.view(target), nil, target.kept)
	for i, service := range result.Workspace.Services {
		if !slices.Contains(started, target.services[i].ID) {
			continue
		}
		if service.State == api.StateStopped {
			result.Replaced = append(result.Replaced, service.Name)
		} else if message := failure(service); message != "" {
			result.Failures = append(result.Failures, api.Failure{Service: service.Name, Message: message})
		}
	}
	return result, nil
}

var errStopping = &api.Error{Code: api.CodeStopping, Message: supervisor.ErrStopping.Error()}

// begun is what a request started: these services by their ids, or a switch that
// starts them in its order.
type begun struct {
	ids  []string
	turn *turn
}

// begin starts what a request asks for. It returns what the answer is about, and
// what cannot be done.
func (e *Engine) begin(id string, request api.UpRequest, restart bool) (
	target selection, started begun, failures []api.Failure, err error,
) {
	defer e.hold(id)()
	e.received(id, request.Env)
	if target, err = e.selection(id, request.Services, false); err != nil {
		return target, started, nil, err
	}
	if target.problem != nil {
		return target, started, nil, workspace.Public(target.problem)
	}
	if err := e.incomplete(target, request, restart); err != nil {
		return target, started, nil, err
	}
	failures = []api.Failure{}
	var chosen decided
	if request.Preset != "" {
		if chosen, err = e.decide(id, choiceOfPreset(request.Preset)); err != nil {
			return target, started, nil, err
		}
		if target, err = e.selection(id, request.Services, false); err != nil {
			return target, started, nil, err
		}
		target.kept = chosen.kept
	}
	p := target.plan.with(request.Env)
	e.lookForGit(p, p.Services)
	runs := func(s *workspace.Service) bool { return e.supervisor.Status(s.ID).State.Active() }

	// joined has what is up for other workspaces too. It stays as it is, unless
	// the request names it.
	var asked, joined, elsewhere, left []*workspace.Service
	whole, together := len(request.Services) == 0, useful(p)
	for _, service := range target.services {
		again := restart && runs(service)
		reason, skipped := e.unstartable(p, service), p.skipped(service)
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
		case p.shared[service.ID] && (whole || !restart && runs(service)):
			if !whole || slices.Contains(together, service) {
				joined = append(joined, service)
			}
			if again {
				left = append(left, service)
			}
		case again && reason != "":
			// It would stop and not start again.
			failures = append(failures, api.Failure{Service: service.Name, Message: "not restarted: " + reason})
		case again || !whole || slices.Contains(together, service):
			asked = append(asked, service)
		}
	}
	e.wish(id, request.Services, asked, restart)
	if restart {
		e.abandon(id, asked)
		// They may still run, when the file changed and not a person.
		failures = append(failures, e.leave(id, append(elsewhere, e.replaced(id, target.services)...))...)
		target.kept = e.kept(id, e.usedBy(id, left), notRestarted)
	}

	if !whole {
		target.services = withSkipped(p, withNeeds(p, target.services))
	}
	if request.Preset != "" {
		started.turn = e.begins(id, &turn{given: request.Env, work: chosen.work, asked: set(asked), joined: set(joined)})
		return target, started, failures, nil
	}
	started.ids, err = e.start(p, launch{asked: asked, joined: joined, given: request.Env, restart: restart})
	return target, started, failures, err
}

// launch says what to start. The joined services only have to be there: they
// start if they are down.
type launch struct {
	asked, joined []*workspace.Service
	// given is the environment of the client, or nil.
	given api.Environment
	// restart stops the asked services first. With keep, they start again with the
	// environment that they had.
	restart, keep bool
}

// start gives services and what they need to the supervisor. It returns the ids
// of all.
func (e *Engine) start(p plan, l launch) (started []string, err error) {
	all := withNeeds(p, slices.Concat(l.asked, l.joined))
	settled, done := e.join(p, all, l.asked, l.restart)
	defer done()
	var asked, needed []supervisor.Spec
	for _, service := range all {
		started = append(started, service.ID)
		if settled[service.ID] {
			continue
		}
		given := l.given
		if !slices.Contains(l.asked, service) {
			// In a switch, a task that is done keeps its environment like the services
			// that it ran for. With the one of another terminal, it would run again.
			if p.keeps != nil && p.keeps(service.ID) {
				given = nil
			}
			needed = append(needed, e.spec(p, service, given))
			continue
		}
		if l.keep {
			given = nil
		}
		asked = append(asked, e.spec(p, service, given))
	}
	start := e.supervisor.Start
	if l.restart {
		start = e.supervisor.Restart
	}
	if start(asked, needed) != nil {
		return nil, errStopping
	}
	return started, nil
}

// failure says why a service that was started failed, or "".
func failure(service api.Service) string {
	switch {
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
	p = p.with(given)
	shown, secrets := hidden(p, s)
	if s.Seed != nil {
		_, more := hidden(p, s.Seed)
		secrets = append(secrets, more...)
	}
	return supervisor.Spec{
		Image:            image(s),
		Seed:             e.seed(p, s, given),
		ID:               s.ID,
		Label:            s.Origin + "/" + s.Name,
		Shell:            s.Shell.Value,
		Command:          s.Command.Value,
		Dir:              s.Dir,
		Inherited:        p.environment(s.ID),
		Secrets:          secret.NewValues(secrets),
		Shown:            shown,
		Env:              environment(variables(p, s)),
		Files:            written(p, s),
		Problem:          cmp.Or(unresolved(p, s), e.exposed(p, s)),
		Written:          settingsByName(s),
		Port:             s.Port.Value,
		Needs:            waitsFor(p, s),
		Uses:             usedIDs(p, s),
		Task:             s.IsTask(),
		Ready:            readiness(s),
		RestartOnFailure: s.RestartsOnFailure(),
	}
}
