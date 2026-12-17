package engine

import (
	"maps"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// shift is what the choices of the user changed for a service, as long as it has
// not reached the service. It comes from comparing two plans made from the same
// file, so an edit of the file never makes one.
type shift struct {
	// changed tells that a start would give the service something else, or that
	// it has nothing to run on this machine any more.
	changed bool
	// appeared tells that what the user started needs the service now, and did not
	// before. vanished is the other way round.
	appeared, vanished bool
	// causes has the names of the services whose choices did it.
	causes []string
}

// then is a shift followed by a later one.
func (s shift) then(next shift) shift {
	return shift{
		changed:  s.changed || next.changed,
		appeared: next.appeared || s.appeared && !next.vanished,
		vanished: next.vanished || s.vanished && !next.appeared,
		causes:   slices.Compact(slices.Sorted(slices.Values(slices.Concat(s.causes, next.causes)))),
	}
}

// shift notes what a choice changed, and returns the ids of the services that it
// reaches. These are not only those of this very change: what an earlier choice
// could not do, or was asked not to do, comes back when the same choice is made
// again.
func (e *Engine) shift(before, now plan, c choice) map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[now.ID]
	all, work := e.shifts(o, before, now, c)
	o.shifts = all
	return work
}

// shifts returns those that a workspace would have after a choice, and the ids
// of the services that the choice reaches. e.mu is held.
func (e *Engine) shifts(o *opened, before, now plan, c choice) (all map[string]shift, work map[string]bool) {
	all, work = map[string]shift{}, map[string]bool{}
	if !e.running(o) { // what starts later gets everything at once
		return all, work
	}
	maps.Copy(all, o.shifts)
	causes := c.names
	if len(causes) == 0 {
		for i, s := range now.Services {
			if before.settled(before.Services[i]) != now.settled(s) {
				causes = append(causes, s.Name)
			}
		}
	}
	// The file may have moved a service since it started, which touches nothing
	// by itself. Who makes the same choice as the file asks for it.
	var moved []string
	for _, s := range now.Services {
		if c.about(s.Name) && e.up(o, s) &&
			(!now.starts(s) || e.supervisor.Status(s.ID).Spec.Written[configKey] != s.Using.Name) {
			moved = append(moved, s.Name)
		}
	}
	roots := e.roots(o, before, all)
	was, is := needed(before, roots), needed(now, roots)
	for i, s := range now.Services {
		next := shift{
			changed: !sameStart(before, now, before.Services[i], s) || slices.Contains(moved, s.Name) ||
				slices.ContainsFunc(mentioned(now, s), func(name string) bool { return slices.Contains(moved, name) }),
			appeared: is[s.Name] && !was[s.Name],
			vanished: was[s.Name] && !is[s.Name],
			causes:   causes,
		}
		if next.changed || next.appeared || next.vanished {
			all[s.ID] = all[s.ID].then(next)
			work[s.ID] = true
			continue
		}
		last := all[s.ID]
		work[s.ID] = last.changed && (c.about(s.Name) || slices.ContainsFunc(mentioned(now, s), c.about)) ||
			(last.appeared || last.vanished) && slices.ContainsFunc(last.causes, c.about)
	}
	maps.DeleteFunc(work, func(_ string, reached bool) bool { return !reached })
	return all, work
}

// mentioned returns the names that the definition of a service has: what it
// depends on, and those whose address it receives, wherever they are.
func mentioned(p plan, s *workspace.Service) []string {
	names := declared(s)
	for _, r := range references(p, s) {
		if r.Name != s.Name {
			names = append(names, r.Name)
		}
	}
	return names
}

// sameStart tells whether a start would do the same in two plans. How a service
// says that it is ready counts too, although its process receives nothing of it.
func sameStart(before, now plan, was, is *workspace.Service) bool {
	if before.starts(was) != now.starts(is) {
		return false
	}
	return !now.starts(is) || maps.Equal(settingsByName(was), settingsByName(is)) &&
		slices.Equal(environment(variables(before, was)), environment(variables(now, is))) &&
		files.Same(written(before, was), written(now, is)) && unresolved(before, was) == unresolved(now, is)
}

// act is what a switch does to a service.
type act int

const (
	nothing act = iota
	// start: what runs needs it now.
	start
	// restart: it would receive something else.
	restart
	// update: its files change while it runs.
	update
	// leave: it has nothing to run on this machine any more.
	leave
	// idle: nothing needs it any more.
	idle
	// spare: it should restart or stop, and that is left to the user.
	spare
)

// deed is an act with its reason.
type deed struct {
	act
	// old names what changes for a service that runs, as outdated does. rest is
	// the part of it that is left to a restart by the user.
	old, rest []string
}

// deeds says what a switch does to the services that a choice reaches, by id.
// The preview of a choice and the switch itself both ask it, so that the first
// one tells the truth. e.mu is held.
func (e *Engine) deeds(o *opened, p plan, shifts map[string]shift, work map[string]bool) map[string]deed {
	all := map[string]deed{}
	if len(work) == 0 {
		return all
	}
	wanted := needed(p, e.roots(o, p, shifts))
	var again []string
	for _, s := range p.Services {
		if work[s.ID] {
			all[s.ID] = e.deed(o, p, s, shifts[s.ID], wanted[s.Name])
			if all[s.ID].act == restart {
				again = append(again, s.Name)
			}
		}
	}
	// They could not start again without what they need, whatever the reason why
	// it is down.
	for _, s := range withNeeds(p, p.named(again)) {
		if all[s.ID].act == nothing && !e.up(o, s) && !e.done(p, s) {
			all[s.ID] = deed{act: start}
		}
	}
	return all
}

func (e *Engine) deed(o *opened, p plan, s *workspace.Service, shifted shift, wanted bool) deed {
	status, up := e.supervisor.Status(s.ID), e.up(o, s)
	switch {
	case !p.starts(s):
		if up && shifted.changed {
			return deed{act: leave}
		}
		return deed{}
	case !up:
		// One that failed with the old choices gets another chance with the new ones.
		failed := status.State == api.StateFailed && shifted.changed && e.uses(p.ID, s.ID)
		if wanted && (shifted.appeared || failed) && !e.done(p, s) {
			return deed{act: start}
		}
		return deed{}
	case shifted.vanished && !wanted:
		if s.Volatile() {
			return deed{act: spare}
		}
		return deed{act: idle}
	case !shifted.changed || e.pending(s) || !e.leads(p.ID, s.ID):
		return deed{}
	}
	old := received(outdated(p, s, status.Spec))
	if len(old) == 0 {
		return deed{}
	}
	if s.RestartsOnChange() {
		return deed{act: restart, old: old}
	}
	targets := outdatedFiles(p, s, status.Spec.Files)
	if len(targets) == 0 {
		return deed{act: spare, old: old, rest: old}
	}
	return deed{act: update, old: old, rest: slices.DeleteFunc(slices.Clone(old), func(name string) bool {
		return slices.Contains(targets, name)
	})}
}

// done tells whether a task already did what it would do now. Then nobody has to
// run it again.
func (e *Engine) done(p plan, s *workspace.Service) bool {
	status := e.supervisor.Status(s.ID)
	return status.State == api.StateDone && len(received(outdated(p, s, status.Spec))) == 0
}

// received takes away what a process does not receive. How LazyDev finds out
// that it is ready is no reason to restart it.
func received(outdated []string) []string {
	return slices.DeleteFunc(slices.Clone(outdated), func(name string) bool { return name == "ready" })
}

// leads tells whether the choices of a workspace decide about the current run of
// a service. It restarts for everybody, so this is for the workspace that started
// it, or the only one that is left. e.mu is held.
func (e *Engine) leads(workspace, service string) bool {
	return e.uses(workspace, service) && (e.usages[service].starter == workspace || len(e.others(workspace, service)) == 0)
}

// inUse returns the ids of what some services that run count on, directly or
// not, with the needs and the addresses that they started with.
func (e *Engine) inUse(ids []string) map[string]bool {
	all := map[string]bool{}
	var add func(spec supervisor.Spec)
	add = func(spec supervisor.Spec) {
		for _, id := range spec.Uses {
			if !all[id] {
				all[id] = true
				add(e.supervisor.Status(id).Spec)
			}
		}
	}
	for _, id := range ids {
		add(e.supervisor.Status(id).Spec)
	}
	return all
}
