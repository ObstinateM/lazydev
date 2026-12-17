package engine

import (
	"slices"

	"github.com/ObstinateM/lazydev/internal/graph"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// needs returns the names of what a service needs directly. It alone decides
// what starts with a service, and in which order.
//
// A service that does not run here needs nothing. One that is remote counts as
// ready, and one that is off is done without: only a reference to its address
// is an error. A skipped task is done without too.
func needs(p plan, name string) []string {
	if !p.starts(p.Service(name)) {
		return nil
	}
	return slices.DeleteFunc(declared(p.Service(name)), func(need string) bool { return !p.starts(p.Service(need)) })
}

// useful returns the services that make sense together on this machine, in the
// order of the file. A service that only serves others, such as a database, is
// left out when none of these runs here. Here the use of an address counts too.
func useful(p plan) []*workspace.Service {
	var first []string
	for _, service := range p.Services {
		if !service.Serves && p.starts(service) {
			first = append(first, service.Name)
		}
	}
	return p.reach(first, func(name string) []string { return used(p, name) })
}

// named returns the services that have these names, in the order of the file.
func (p plan) named(names []string) []*workspace.Service {
	return slices.DeleteFunc(slices.Clone(p.Services), func(s *workspace.Service) bool { return !slices.Contains(names, s.Name) })
}

// usedIDs is used, as ids.
func usedIDs(p plan, s *workspace.Service) []string {
	var ids []string
	for _, name := range used(p, s.Name) {
		if id := p.Service(name).ID; !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// used returns the names of what a service needs here, or whose address it
// receives while that one is local.
func used(p plan, name string) []string {
	all := needs(p, name)
	for _, r := range references(p, p.Service(name)) {
		if p.local(p.Service(r.Name)) && r.Name != name {
			all = append(all, r.Name)
		}
	}
	return all
}

// declared returns the names written in the file.
func declared(s *workspace.Service) []string {
	names := make([]string, len(s.DependsOn))
	for i, need := range s.DependsOn {
		names[i] = need.Value
	}
	return names
}

// withNeeds returns the services and everything that they need, directly or
// not, in the order of the file.
func withNeeds(p plan, services []*workspace.Service) []*workspace.Service {
	names := make([]string, len(services))
	for i, service := range services {
		names[i] = service.Name
	}
	return p.reach(names, func(name string) []string { return needs(p, name) })
}

// withSkipped adds to services the tasks that they need and that are skipped.
func withSkipped(p plan, services []*workspace.Service) []*workspace.Service {
	return slices.DeleteFunc(slices.Clone(p.Services), func(s *workspace.Service) bool {
		return !slices.Contains(services, s) && (p.skipped(s) == "" || !slices.ContainsFunc(services, func(other *workspace.Service) bool {
			return slices.Contains(declared(other), s.Name)
		}))
	})
}

// reach returns the named services and all that they lead to, in the order of
// the file.
func (p plan) reach(names []string, next func(name string) []string) []*workspace.Service {
	all, _ := graph.Sort(names, next)
	return slices.DeleteFunc(slices.Clone(p.Services), func(s *workspace.Service) bool {
		return !slices.Contains(all, s.Name)
	})
}

// waitsFor returns what must be ready when a service starts. A task that is
// done says nothing about what it needed, such as the database that it filled.
// So whoever needs a task needs that too.
func waitsFor(p plan, s *workspace.Service) []supervisor.Need {
	names, _ := graph.Sort(needs(p, s.Name), func(name string) []string {
		if p.Service(name).IsTask() {
			return needs(p, name)
		}
		return nil
	})
	all := make([]supervisor.Need, len(names))
	for i, name := range names {
		all[i] = supervisor.Need{ID: p.Service(name).ID, Name: name}
	}
	return all
}
