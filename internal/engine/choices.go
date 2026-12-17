package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// choice is a request for other modes or other configs. Every client and every
// kind of choice takes this one road.
type choice struct {
	// names has the services that it is about. Without any, it is about all.
	names []string
	// moves tells that it can change where they run.
	moves bool
	// change returns the new choices, or an error that refuses the request.
	change func(target selection) (choices.Workspace, error)
}

// about tells whether the choice is about a service.
func (c choice) about(name string) bool { return len(c.names) == 0 || slices.Contains(c.names, name) }

// decided is a choice that was made.
type decided struct {
	selection
	// work has the ids of the services that it reaches, see shift.
	work map[string]bool
}

// choose makes a choice and brings it to what runs. The answer comes at the end
// of the switch, or after a moment while it goes on.
func (e *Engine) choose(ctx context.Context, id string, c choice, options api.SwitchOptions) (api.ActionResult, error) {
	release := e.hold(id)
	e.received(id, options.Env)
	now, err := e.decide(id, c)
	if err != nil {
		release()
		return api.ActionResult{}, err
	}
	if options.NoRestart {
		defer release()
		failures, err := e.keepRunning(now, c, options.Env)
		if err != nil {
			return api.ActionResult{}, err
		}
		return resultOf(e.view(e.again(now.selection)), failures, now.kept), nil
	}
	t := e.begins(id, &turn{given: options.Env, work: now.work})
	release()
	return e.outcome(ctx, now.selection, t, options.WaitMS)
}

// again returns a selection as it is now.
func (e *Engine) again(target selection) selection {
	now, err := e.selection(target.plan.ID, nil, true)
	if err != nil { // the list forgot the workspace
		return target
	}
	now.services = slices.DeleteFunc(now.services, func(s *workspace.Service) bool {
		return !slices.ContainsFunc(target.services, func(before *workspace.Service) bool { return before.ID == s.ID })
	})
	now.kept = target.kept
	return now
}

// decide makes a choice and remembers it. Nothing that runs is touched yet. The
// selection has as kept the services that stay local for another workspace in
// spite of the choice. The caller holds the workspace.
//
// A file with mistakes refuses it: what runs could not start again with this
// file, and the last valid version of it is not what the user sees.
func (e *Engine) decide(id string, c choice) (decided, error) {
	target, err := e.selection(id, c.names, false)
	if err != nil {
		return decided{}, err
	}
	if target.problem != nil {
		return decided{}, workspace.Public(target.problem)
	}
	all, err := c.change(target)
	if err != nil {
		return decided{}, err
	}
	all.File = target.plan.File
	if err := e.remember(id, all); err != nil {
		return decided{}, err
	}
	var held []*workspace.Service
	if c.moves {
		held = e.take(id, target.services)
	}
	now, err := e.selection(id, nil, true)
	if err != nil {
		return decided{}, err
	}
	var gone []*workspace.Service
	for _, s := range now.plan.Services {
		if !c.about(s.Name) {
			continue
		}
		e.log.Info("choice made", "service", now.plan.Name+"/"+s.Name, "mode", now.plan.mode(s), "config", s.Using.Name)
		if !now.plan.local(s) && !e.supervisor.Status(s.ID).State.Active() {
			gone = append(gone, s)
		}
	}
	// This forgets a past failure, which says nothing about a service that is
	// elsewhere.
	e.leave(id, gone)
	now.kept = e.kept(id, held, func(name, users string) string {
		return fmt.Sprintf("stays local, because %s. The mode %s applies once it has stopped", users, now.plan.wanted(now.plan.Service(name)))
	})
	return decided{now, e.shift(target.plan, now.plan, c)}, nil
}

// keepRunning is all that a choice without a restart does. What only waits has
// received nothing yet, so it goes on with the new choices. What has nothing to
// do on this machine any more stops. The caller holds the workspace.
func (e *Engine) keepRunning(now decided, c choice, given api.Environment) ([]api.Failure, error) {
	p := now.plan
	e.lookForGit(p, p.Services)
	// What waits for a service that leaves must know it before the stop, or it
	// would fail.
	if err := e.refresh(p, now.work, given); err != nil {
		return nil, err
	}
	var leaving []*workspace.Service
	for _, s := range e.usedBy(p.ID, p.Services) {
		if c.moves && c.about(s.Name) && !p.local(s) || now.work[s.ID] && e.pending(s) && !p.starts(s) {
			leaving = append(leaving, s)
		}
	}
	return e.leave(p.ID, leaving), nil
}

// pending tells whether a service waits, for another one or for its next
// automatic restart.
func (e *Engine) pending(s *workspace.Service) bool {
	state := e.supervisor.Status(s.ID).State
	return state == api.StateWaiting || state == api.StateRestarting
}

// recall returns the choices that an earlier daemon may have kept.
func (e *Engine) recall(id string) choices.Workspace {
	chosen, err := e.choices.Load(id)
	if err != nil {
		e.log.Error("cannot read the choices for a workspace, its defaults apply", "workspace", id, "error", err)
	}
	return chosen
}

// remember keeps the choices for a workspace, on disk first.
func (e *Engine) remember(id string, chosen choices.Workspace) error {
	if err := e.choices.Save(id, chosen); err != nil {
		return fmt.Errorf("cannot remember the choice: %w", err)
	}
	e.mu.Lock()
	e.opened[id].choices = chosen
	e.mu.Unlock()
	e.changed(id)
	return nil
}
