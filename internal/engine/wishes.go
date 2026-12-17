package engine

import (
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// wishes is what the user started in a workspace, as opposed to what runs
// because something else needs it. A switch only stops the latter.
type wishes struct {
	// whole tells that the workspace was started as a whole.
	whole bool
	// asked has the ids of the services started by their names, and dismissed
	// those stopped by their names since.
	asked, dismissed map[string]bool
}

// forget is for a workspace that has nothing running.
func (o *opened) forget() {
	o.wishes = wishes{asked: map[string]bool{}, dismissed: map[string]bool{}}
	o.halted, o.shifts, o.stuck = map[string]bool{}, map[string]shift{}, map[string]string{}
}

// wish notes what a start is for, before it happens. The restart of a service
// that runs says nothing new: it may be there because another one needs it.
func (e *Engine) wish(id string, names []string, services []*workspace.Service, restart bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[id]
	if !e.running(o) {
		o.forget()
	}
	if len(names) == 0 {
		o.whole, o.dismissed = true, map[string]bool{}
		return
	}
	for _, s := range services {
		if !restart || !e.up(o, s) {
			o.asked[s.ID] = true
			delete(o.dismissed, s.ID)
		}
	}
}

// unwish notes that the user stopped services by their names.
func (e *Engine) unwish(id string, services []*workspace.Service) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[id]
	for _, s := range services {
		delete(o.asked, s.ID)
		o.dismissed[s.ID] = true
	}
}

// roots returns the names of the services that run for themselves: those that
// the user started by their names, and those that the start of a whole workspace
// is for.
//
// Some services may run without being reached from these, once the user stopped
// the only one that needed them. A switch must leave them alone, so they count
// too, but not what they need themselves. e.mu is held.
func (e *Engine) roots(o *opened, p plan, shifts map[string]shift) []string {
	var names []string
	for _, s := range p.Services {
		if o.asked[s.ID] || o.whole && !s.Serves && !o.dismissed[s.ID] {
			names = append(names, s.Name)
		}
	}
	reached := needed(p, names)
	var rest []string
	for _, s := range p.Services {
		if !reached[s.Name] && !shifts[s.ID].vanished && e.up(o, s) {
			rest = append(rest, s.Name)
		}
	}
	for _, name := range rest {
		if !slices.ContainsFunc(rest, func(other string) bool {
			return other != name && needed(p, []string{other})[name]
		}) {
			names = append(names, name)
		}
	}
	return names
}

// needed returns the names of what has to run on this machine for some services,
// these included. The use of an address counts, as for the start of a whole
// workspace.
func needed(p plan, names []string) map[string]bool {
	var first []string
	for _, name := range names {
		if p.starts(p.Service(name)) {
			first = append(first, name)
		}
	}
	all := map[string]bool{}
	for _, s := range p.reach(first, func(name string) []string { return used(p, name) }) {
		all[s.Name] = p.starts(s)
	}
	return all
}

// up tells whether a service runs for a workspace, or is about to. One that a
// switch stopped starts again, so it counts, unlike any other that is ending.
// e.mu is held.
func (e *Engine) up(o *opened, s *workspace.Service) bool {
	state := e.supervisor.Status(s.ID).State
	return e.uses(o.definition.ID, s.ID) && state.Active() && (state != api.StateStopping || o.halted[s.ID])
}

func (e *Engine) isUp(id string, s *workspace.Service) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.up(e.opened[id], s)
}
