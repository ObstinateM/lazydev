package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/secret"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Seed runs the seed of one database by hand, and answers once it is over. The
// end of the context only ends the wait, not the seed.
func (e *Engine) Seed(ctx context.Context, id string, request api.SeedRequest) (api.ActionResult, error) {
	target, result, err := e.beginSeed(id, request)
	if err != nil {
		return api.ActionResult{}, err
	}
	failures := []api.Failure{}
	select {
	case err := <-result:
		if err != nil {
			failures = append(failures, api.Failure{Service: request.Service, Message: err.Error()})
		}
	case <-ctx.Done(): // nobody reads this answer
	}
	return resultOf(e.view(target), failures, nil), nil
}

// beginSeed starts a seed, or refuses it. No mode changes in between, so a
// seed never gets the address of a moment ago.
func (e *Engine) beginSeed(id string, request api.SeedRequest) (target selection, result <-chan error, err error) {
	defer e.hold(id)()
	refused := func(code api.ErrorCode, format string, values ...any) (selection, <-chan error, error) {
		return selection{}, nil, &api.Error{Code: code, Message: fmt.Sprintf(format, values...)}
	}
	if request.Service == "" {
		return refused(api.CodeBadRequest, "a seed needs the name of one database")
	}
	if target, err = e.selection(id, []string{request.Service}, false); err != nil {
		return target, nil, err
	}
	if target.problem != nil {
		return target, nil, workspace.Public(target.problem)
	}
	e.received(id, request.Env)
	p, s := target.plan, target.services[0]
	if s.Seed == nil {
		return refused(api.CodeBadRequest, "service %q has no seed in the workspace file", s.Name)
	}
	if where := elsewhere(p, s); where != "" {
		return refused(api.CodeBadRequest, "%s is %s, and LazyDev only seeds a database that runs on this machine. Choose its mode local first", s.Name, where)
	}
	seed, status := e.seed(p, s, request.Env), e.supervisor.Status(s.ID)
	if reason := cmp.Or(seed.Skipped, seed.Problem); reason != "" {
		return refused(api.CodeBadRequest, "the seed of %s cannot run: %s", s.Name, reason)
	}
	if !status.State.Active() {
		return refused(api.CodeBadRequest, "%s does not run, and its seed needs it. Start it first: lazydev up %[1]s", s.Name)
	}
	if changed := outdated(p, s, status.Spec); status.Ready && len(changed) > 0 {
		// The seed would get the new address, and the database has the old one.
		return refused(api.CodeBadRequest, "%s started before a change of %s. Restart it first: lazydev restart %[1]s", s.Name, joinNames(changed))
	}
	result, err = e.supervisor.Seed(s.ID, seed, request.Again, func() error { return e.unseeded(p.ID, s) })
	shared := (*api.Error)(nil)
	switch {
	case errors.As(err, &shared):
		return target, nil, shared
	case errors.Is(err, supervisor.ErrStopping):
		return target, nil, errStopping
	case errors.Is(err, supervisor.ErrAlreadySeeded):
		return refused(api.CodeAlreadySeeded, "the data of %s was already seeded. Another seed may fail, or change what others wrote since", s.Name)
	case errors.Is(err, supervisor.ErrSeeding):
		return refused(api.CodeBadRequest, "a seed of %s already runs", s.Name)
	case err != nil:
		return refused(api.CodeBadRequest, "%s is not ready yet, and its seed needs it", s.Name)
	}
	return target, result, nil
}

// unseeded refuses a seed by hand while another workspace that runs uses the
// database, for the reason that keeps its data from a reset: a seed may change
// or remove what the other one works with.
func (e *Engine) unseeded(id string, s *workspace.Service) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if others := e.others(id, s.ID); len(others) > 0 {
		return &api.Error{Code: api.CodeInUse, Message: fmt.Sprintf(
			"%s keeps its data as it is, because %s too. Stop it there first, then seed it", s.Name, e.called(others))}
	}
	return nil
}

// seed is what the supervisor needs to fill a database, or nil. The seed gets
// the environment of the client like the database does.
func (e *Engine) seed(p plan, s *workspace.Service, given api.Environment) *supervisor.Seed {
	if s.Seed == nil {
		return nil
	}
	p = p.with(given)
	// Its ${env.NAME} read what the database gets.
	p = p.with(p.environment(s.ID))
	own := variables(p, s.Seed)
	shown, secrets := hidden(p, s.Seed)
	_, more := hidden(p, s)
	return &supervisor.Seed{
		Spec: supervisor.Spec{
			ID:        s.Seed.ID,
			Label:     s.Origin + "/" + s.Name + " (seed)",
			Shell:     s.Seed.Shell.Value,
			Command:   s.Seed.Command.Value,
			Dir:       s.Seed.Dir,
			Inherited: p.environment(s.ID),
			Secrets:   secret.NewValues(append(secrets, more...)),
			Shown:     shown,
			Env:       environment(own),
			Problem:   unresolved(p, s.Seed),
		},
		Database: s.Name,
		Skipped:  p.skipped(s.Seed),
	}
}

// seedAdvice completes the reason why a seed did not run by itself, when a
// person can run it. It is refused while another workspace uses the database.
func seedAdvice(p plan, s *workspace.Service, shared sharing) string {
	switch {
	case p.skipped(s.Seed) != "":
		return ""
	case shared.called != "":
		return ". To run it on this data, once no other workspace uses it: lazydev db seed " + s.Name
	}
	return ". To run it on this data: lazydev db seed " + s.Name
}

// elsewhere says where a service is when it is not on this machine, or "".
func elsewhere(p plan, s *workspace.Service) string {
	switch mode := p.mode(s); mode {
	case workspace.Local:
		return ""
	case workspace.Off:
		return "off"
	default:
		return "remote (" + mode + ")"
	}
}

// viewSeed is the public form of the seed that the file has now, with what is
// known of the data of the last run.
func viewSeed(p plan, s *workspace.Service, status supervisor.Status) *api.Seed {
	if s.Seed == nil {
		return nil
	}
	view := &api.Seed{Command: s.Seed.Command.Value, Path: s.Seed.Dir}
	if status.Seed.Known && (p.local(s) || status.State.Active()) {
		view.Done, view.Skipped, view.Error = &status.Seed.Done, status.Seed.Skipped, status.Seed.Error
	}
	return view
}
