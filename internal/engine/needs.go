package engine

import (
	"slices"

	"github.com/ObstinateM/lazydev/internal/graph"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// needs returns the names of what a service needs directly. It alone decides
// what starts with a service, and in which order.
func needs(ws *workspace.Workspace, name string) []string { return declared(ws.Service(name)) }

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
func withNeeds(ws *workspace.Workspace, services []*workspace.Service) []*workspace.Service {
	names := make([]string, len(services))
	for i, service := range services {
		names[i] = service.Name
	}
	all, _ := graph.Sort(names, func(name string) []string { return needs(ws, name) })
	return slices.DeleteFunc(slices.Clone(ws.Services), func(s *workspace.Service) bool {
		return !slices.Contains(all, s.Name)
	})
}

// waitsFor returns what must be ready when a service starts. A task that is
// done says nothing about what it needed, such as the database that it filled.
// So whoever needs a task needs that too.
func waitsFor(ws *workspace.Workspace, s *workspace.Service) []supervisor.Need {
	names, _ := graph.Sort(needs(ws, s.Name), func(name string) []string {
		if ws.Service(name).IsTask() {
			return needs(ws, name)
		}
		return nil
	})
	all := make([]supervisor.Need, len(names))
	for i, name := range names {
		all[i] = supervisor.Need{ID: ws.Service(name).ID, Name: name}
	}
	return all
}
