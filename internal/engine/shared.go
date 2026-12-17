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
	// starter is who started it with its own modes, when that is another workspace
	// which still uses it.
	starter *plan
	// called names the other users, as in "shop uses it".
	called string
}

// sharing returns it for each service of a selection, by id.
func (e *Engine) sharing(target selection) map[string]sharing {
	e.mu.Lock()
	defer e.mu.Unlock()
	id, all := target.plan.ID, map[string]sharing{}
	for _, s := range target.services {
		users := e.users(s.ID)
		others := e.others(id, s.ID)
		now := sharing{uses: e.uses(id, s.ID) || len(users) == 0, users: refs(users)}
		if len(others) > 0 {
			now.called = e.called(others)
		}
		for _, o := range others {
			if starter := e.usages[s.ID].starter; starter == o.definition.ID && has(o.definition, s) {
				p := e.planOf(o)
				now.starter = &p
			}
		}
		var with []*opened
		for other, o := range e.opened {
			listed := e.active(o) || o.personal != "" || !o.openedAt.IsZero()
			if other != id && listed && has(o.definition, s) {
				with = append(with, o)
			}
		}
		now.with = refs(sorted(with))
		all[s.ID] = now
	}
	return all
}

// outdated is what a restart would change for the workspace that started the
// service. The choices of another one are no change: see sharedWarnings.
func (s sharing) outdated(p plan, service *workspace.Service, received supervisor.Spec) []string {
	if s.starter != nil {
		return outdated(*s.starter, s.starter.Service(service.Name), received)
	}
	return outdated(p, service, received)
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
	if shared.starter == nil || !shared.uses || !status.State.Active() || status.State == api.StateStopping {
		return all
	}
	before := shared.outdated(p, s, status.Spec)
	here := slices.DeleteFunc(outdated(p, s, status.Spec), func(name string) bool { return slices.Contains(before, name) })
	if len(here) > 0 {
		all = append(all, fmt.Sprintf("%s runs as %s started it, with another %s than here. To restart it as here, for all: lazydev restart %[1]s",
			s.Name, shared.starter.Name, joinNames(here)))
	}
	return all
}
