package engine

import (
	"fmt"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// sharing is what a workspace shows about the others that have one of its
// services.
type sharing struct {
	// uses tells whether the service is there for this workspace, as far as it is
	// there at all.
	uses bool
	// users has the workspaces that need it, this one included.
	users []api.WorkspaceRef
	// with has the other known workspaces that have it, running or not.
	with []api.WorkspaceRef
	// starter is who started the current run, if that workspace still uses the
	// service, and plan is its plan when it is not this one.
	starter *api.WorkspaceRef
	plan    *plan
	// called names the other users, as in "the workspace shop uses it".
	called string
	// next is what the switch of this workspace will do with the service, and
	// stuck why the last one left it as it was. Both may be "".
	next  api.Next
	stuck string
}

// sharing returns it for each service of a selection, by id.
func (e *Engine) sharing(target selection) map[string]sharing {
	e.mu.Lock()
	defer e.mu.Unlock()
	id, all := target.plan.ID, map[string]sharing{}
	plans := map[*opened]*plan{}
	for _, s := range target.services {
		users := e.users(s.ID)
		others := e.others(id, s.ID)
		now := sharing{uses: e.uses(id, s.ID) || len(users) == 0, users: refs(users)}
		if len(others) > 0 {
			now.called = e.called(others)
		}
		if o := e.opened[id]; o != nil {
			now.stuck = o.stuck[s.ID]
			if o.turn != nil {
				now.next = o.turn.next[s.ID]
			}
		}
		for _, o := range users {
			if e.usages[s.ID].starter != o.definition.ID || !e.supervisor.Status(s.ID).State.Active() {
				continue
			}
			now.starter = &refs([]*opened{o})[0]
			if o.definition.ID != id && has(o.definition, s) {
				if plans[o] == nil {
					p := e.planOf(o)
					plans[o] = &p
				}
				now.plan = plans[o]
			}
		}
		var with []*opened
		for other, o := range e.opened {
			if other != id && e.lists(o) && has(o.definition, s) {
				with = append(with, o)
			}
		}
		now.with = refs(sorted(with))
		all[s.ID] = now
	}
	return all
}

// changes compares what a service was started with and the plan of who started
// it: what is outdated is so for every workspace. Where the plan of this
// workspace says something else again, the service only differs, because each
// workspace has its own modes and configs.
func (s sharing) changes(p plan, service *workspace.Service, received supervisor.Spec) (old, differs []string) {
	here := outdated(p, service, received)
	if s.plan == nil {
		return here, nil
	}
	old = outdated(*s.plan, s.plan.Service(service.Name), received)
	return old, slices.DeleteFunc(here, func(name string) bool { return slices.Contains(old, name) })
}

// sharedWarnings says where a service is not as this workspace wants it, because
// another one runs it.
func (e *Engine) sharedWarnings(p plan, s *workspace.Service, shared sharing) []string {
	var all []string
	status := e.supervisor.Status(s.ID)
	if wanted := p.wanted(s); wanted != p.mode(s) {
		reason := "it already ran when " + p.Name + " started"
		if shared.called != "" {
			reason = shared.called
		}
		all = append(all, fmt.Sprintf("%s is local here too, because %s. Its mode %s applies once it has stopped", s.Name, reason, wanted))
	}
	if !shared.uses || !status.State.Active() || status.State == api.StateStopping {
		return all
	}
	_, differs := shared.changes(p, s, status.Spec)
	switch config := status.Spec.Written[configKey]; {
	case len(differs) == 0:
	case config != s.Using.Name:
		all = append(all, fmt.Sprintf("%s keeps its config %s, because the workspace %s started it. To restart it with %s, for all: lazydev restart %[1]s",
			s.Name, config, shared.starter.Name, s.Using.Name))
	default:
		all = append(all, fmt.Sprintf("%s runs as the workspace %s started it, with another %s than here. To restart it as here, for all: lazydev restart %[1]s",
			s.Name, shared.starter.Name, joinNames(differs)))
	}
	return all
}
