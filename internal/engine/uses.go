package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/graph"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// usage says who needs a service that was started. Several workspaces may have
// the same service, and one instance runs for all of them.
//
// A workspace uses a service from the moment it starts it, or finds it up when
// it needs it. This lasts until it stops the service, or has nothing running any
// more. A crash of the service, its restart, or an edit of the file changes
// nothing: what the workspace runs may still count on it.
type usage struct {
	// by has the ids of the workspaces.
	by map[string]bool
	// starter is the workspace whose modes and variables the current run received.
	starter string
}

// uses tells whether a service was started for a workspace and not stopped
// since. e.mu is held.
func (e *Engine) uses(workspace, service string) bool {
	use := e.usages[service]
	return use != nil && use.by[workspace]
}

// active tells whether something runs for a workspace. A shared service that
// only runs for others does not count. e.mu is held.
func (e *Engine) active(o *opened) bool {
	return slices.ContainsFunc(slices.Concat(o.definition.Services, o.removed), func(s *workspace.Service) bool {
		return e.uses(o.definition.ID, s.ID) && e.supervisor.Status(s.ID).State.Active()
	})
}

// running is active, also in the short time before the supervisor has what
// starts. e.mu is held.
func (e *Engine) running(o *opened) bool { return o.launching > 0 || e.active(o) }

// users returns the workspaces that need a service, by name. A workspace with
// nothing running needs nothing. e.mu is held.
func (e *Engine) users(service string) []*opened {
	var all []*opened
	if use := e.usages[service]; use != nil {
		for id := range use.by {
			if o := e.opened[id]; o != nil && e.running(o) {
				all = append(all, o)
			}
		}
	}
	return sorted(all)
}

// sorted puts workspaces in the order of their names.
func sorted(all []*opened) []*opened {
	slices.SortFunc(all, func(a, b *opened) int {
		return cmp.Or(strings.Compare(a.definition.Name, b.definition.Name), strings.Compare(a.definition.File, b.definition.File))
	})
	return all
}

// others returns the users of a service besides one workspace. e.mu is held.
func (e *Engine) others(workspace, service string) []*opened {
	return slices.DeleteFunc(e.users(service), func(o *opened) bool { return o.definition.ID == workspace })
}

// planOf returns what would run for a workspace if it started now. e.mu is held.
//
// A service that already runs here for another workspace stays as it is, so one
// that starts takes it, whatever its own choice. One that runs already keeps
// what it has: what the others start changes nothing for it.
func (e *Engine) planOf(o *opened) plan { return e.planWith(o, o.definition, o.choices, o.taken) }

// planWith is planOf for other choices, and for what the workspace would take if
// it runs. e.mu is held.
func (e *Engine) planWith(o *opened, ws *workspace.Workspace, chosen choices.Workspace, taken map[string]bool) plan {
	p := newPlan(ws, chosen)
	p.taken, p.shared = map[string]bool{}, map[string]bool{}
	latest := o.latest
	if latest == nil {
		latest = e.latest
	}
	p.environment = func(service string) api.Environment { return e.environmentOf(service, latest) }
	p.keeps = func(service string) bool { return keepsItsOwn(e.supervisor.Status(service)) }
	running := e.running(o)
	for _, s := range ws.Services {
		if e.usages[s.ID] == nil {
			continue
		}
		p.shared[s.ID] = len(e.others(o.definition.ID, s.ID)) > 0
		takes := p.shared[s.ID]
		if running {
			takes = taken[s.ID]
		}
		p.taken[s.ID] = takes && e.supervisor.Status(s.ID).State.Active()
	}
	return p
}

func (e *Engine) plan(id string) plan {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.planOf(e.opened[id])
}

// join makes a workspace use the services that it is about to start, and those
// that it finds up. The named ones are those that this start is about, the others
// are only needed. It returns the ids of those that wait for something on behalf
// of another workspace, or are done for it: they must not get the plan of this
// one. done is for when the supervisor has the rest.
func (e *Engine) join(p plan, all, named []*workspace.Service, restart bool) (settled map[string]bool, done func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[p.ID]
	if !e.running(o) {
		o.taken = maps.Clone(p.taken)
	}
	settled = map[string]bool{}
	for _, s := range all {
		status := e.supervisor.Status(s.ID)
		asked, shared := slices.Contains(named, s), len(e.others(p.ID, s.ID)) > 0
		idle := status.State == api.StateWaiting || status.State == api.StateRestarting
		ends := status.State == api.StateStopping
		switch {
		case !asked && shared && status.State == api.StateDone && e.followsStarter(s, status.Spec):
			// It is done for all, also when this workspace would run it otherwise.
			settled[s.ID] = true
		case !status.State.Active(), asked && (restart || idle), (idle || ends) && !shared:
			e.renew(s.ID, p.ID)
		case shared:
			settled[s.ID] = idle
			e.joinNeeds(o, status.Spec)
		}
		e.usages[s.ID].by[p.ID] = true
	}
	o.launching++
	return settled, func() {
		e.mu.Lock()
		o.launching--
		e.mu.Unlock()
		for _, s := range all {
			e.serviceChanged(s.ID)
		}
	}
}

// followsStarter tells whether a task that another workspace started did what
// that one would still start it for. e.mu is held.
func (e *Engine) followsStarter(s *workspace.Service, received supervisor.Spec) bool {
	starter := e.opened[e.usages[s.ID].starter]
	if starter == nil || !has(starter.definition, s) || !e.uses(starter.definition.ID, s.ID) {
		return false
	}
	other := e.planOf(starter)
	return len(outdated(other, other.Service(s.Name), received)) == 0
}

// stays tells whether a service stays on this machine although a plan has it
// elsewhere, because it also runs for another workspace. A workspace that runs
// without such a service is free to use another address. e.mu is held.
func (e *Engine) stays(o *opened, p plan, s *workspace.Service) bool {
	id := o.definition.ID
	return p.wanted(s) != workspace.Local && len(e.others(id, s.ID)) > 0 &&
		e.supervisor.Status(s.ID).State.Active() && (!e.running(o) || e.uses(id, s.ID))
}

// planAfter returns the plan that a workspace would have with the choices that a
// request makes. e.mu is held.
func (e *Engine) planAfter(o *opened, now plan, c choice, chosen choices.Workspace) plan {
	p, taken := newPlan(now.Workspace, chosen), maps.Clone(o.taken)
	for _, s := range p.Services {
		if c.moves && c.about(s.Name) {
			taken[s.ID] = e.stays(o, p, s)
		}
	}
	after := e.planWith(o, now.Workspace, chosen, taken)
	after.templates = now.templates
	return after
}

// take decides what a new choice of modes means for the services that also run
// for another workspace. It returns those that stay local in spite of it.
func (e *Engine) take(id string, services []*workspace.Service) (held []*workspace.Service) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[id]
	running, p := e.running(o), newPlan(o.definition, o.choices)
	for _, s := range services {
		stays := e.stays(o, p, s)
		if stays {
			held = append(held, s)
		}
		if running {
			o.taken[s.ID] = stays
		}
	}
	return held
}

// led returns those among the services whose next run follows the modes of a
// workspace: it started them, or who did has left them.
func (e *Engine) led(id string, services []*workspace.Service) []*workspace.Service {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(services), func(s *workspace.Service) bool {
		return !e.uses(id, s.ID) || (e.usages[s.ID].starter != id && e.uses(e.usages[s.ID].starter, s.ID))
	})
}

// renew tells that the next run of a service is the one that a workspace asks
// for. It also forgets the users of a service that is down and that do not wait
// for its return: they have nothing running, or their file does not have it any
// more. Otherwise this start, for somebody else, would bring them back. e.mu is
// held.
func (e *Engine) renew(service, starter string) {
	use := e.usages[service]
	if use == nil {
		use = &usage{by: map[string]bool{}}
		e.usages[service] = use
	}
	if !e.supervisor.Status(service).State.Active() {
		maps.DeleteFunc(use.by, func(id string, _ bool) bool {
			o := e.opened[id]
			return !e.running(o) || !slices.ContainsFunc(o.definition.Services, func(s *workspace.Service) bool { return s.ID == service })
		})
	}
	use.by[starter], use.starter = true, starter
}

// joinNeeds makes a workspace use what a service that it takes as it is was
// started with. Its own modes may say something else. e.mu is held.
func (e *Engine) joinNeeds(o *opened, spec supervisor.Spec) {
	idsOf := func(needs []supervisor.Need) []string {
		ids := make([]string, len(needs))
		for i, need := range needs {
			ids[i] = need.ID
		}
		return ids
	}
	all, _ := graph.Sort(idsOf(spec.Needs), func(id string) []string { return idsOf(e.supervisor.Status(id).Spec.Needs) })
	for _, s := range o.definition.Services {
		if slices.Contains(all, s.ID) && e.usages[s.ID] != nil && e.supervisor.Status(s.ID).State.Active() {
			e.usages[s.ID].by[o.definition.ID] = true
			o.taken[s.ID] = true
		}
	}
}

// leave ends the use of services by a workspace, and stops those that no other
// one needs. It returns those that could not be stopped.
func (e *Engine) leave(id string, services []*workspace.Service) []api.Failure {
	ids := make([]string, len(services))
	e.mu.Lock()
	for i, service := range services {
		ids[i] = service.ID
		if e.uses(id, service.ID) {
			delete(e.usages[service.ID].by, id)
		}
	}
	e.mu.Unlock()
	failed := e.supervisor.StopUnless(ids, func(service string) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return len(e.users(service)) > 0
	})
	for _, service := range ids {
		e.serviceChanged(service)
	}
	return failuresOf(services, failed)
}

// usedBy returns those among the services that a workspace uses.
func (e *Engine) usedBy(id string, services []*workspace.Service) []*workspace.Service {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(services), func(s *workspace.Service) bool { return !e.uses(id, s.ID) })
}

// replaced returns what still runs for a workspace under the names of these
// services, but as another file defined it: somebody moved the definition. Both
// would want the same port.
func (e *Engine) replaced(id string, services []*workspace.Service) []*workspace.Service {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(e.opened[id].removed), func(old *workspace.Service) bool {
		return !e.uses(id, old.ID) || !slices.ContainsFunc(services, func(s *workspace.Service) bool { return s.Name == old.Name })
	})
}

// kept says which services still run for other workspaces. say makes the message
// about one, from its name and from who uses it.
func (e *Engine) kept(id string, services []*workspace.Service, say func(name, users string) string) []api.Kept {
	all := []api.Kept{}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range services {
		if others := e.others(id, s.ID); len(others) > 0 && e.supervisor.Status(s.ID).State.Active() {
			all = append(all, api.Kept{Service: s.Name, UsedBy: refs(others), Message: say(s.Name, e.called(others))})
		}
	}
	return all
}

func stillRuns(_, users string) string {
	return "still runs, because " + users + ". It stops with the last workspace that uses it"
}

func notRestarted(name, users string) string {
	return fmt.Sprintf("not restarted, because %s too. To restart it for all: lazydev restart %s", users, name)
}

// called names workspaces as the beginning of a sentence. It says that they are
// workspaces, because a service often has the name of its own. For example "the
// workspace shop uses it".
// When two workspaces of the list have the name, the file follows. e.mu is held.
func (e *Engine) called(users []*opened) string {
	names := make([]string, len(users))
	for i, o := range users {
		names[i] = o.definition.Name
		for _, other := range e.opened {
			if other != o && e.lists(other) && other.definition.Name == o.definition.Name {
				names[i] = fmt.Sprintf("%s (%s)", o.definition.Name, o.definition.File)
			}
		}
	}
	if last := len(names) - 1; last > 0 {
		return "the workspaces " + strings.Join(names[:last], ", ") + " and " + names[last] + " use it"
	}
	return "the workspace " + strings.Join(names, "") + " uses it"
}

func refs(all []*opened) []api.WorkspaceRef {
	result := make([]api.WorkspaceRef, len(all))
	for i, o := range all {
		result[i] = api.WorkspaceRef{ID: o.definition.ID, Name: o.definition.Name, File: o.definition.File}
	}
	return result
}

// changed marks a workspace, and those that share a service with it: they show
// its name, and what it does with that service.
func (e *Engine) changed(id string) {
	ids := []string{id}
	e.mu.Lock()
	if o := e.opened[id]; o != nil {
		for _, s := range slices.Concat(o.definition.Services, o.removed) {
			for other, o := range e.opened {
				if !slices.Contains(ids, other) && o.shows(s.ID) {
					ids = append(ids, other)
				}
			}
		}
	}
	e.mu.Unlock()
	for _, id := range ids {
		e.changes.add(id)
	}
}
