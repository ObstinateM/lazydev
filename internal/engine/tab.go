package engine

import (
	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// tab is where the clients show a service. It depends on the file only, so a
// service keeps its place while it runs.
func tab(s *workspace.Service) api.Tab {
	switch {
	case s.IsTask():
		return api.TabTasks
	case s.IsInfra():
		return api.TabInfra
	}
	return api.TabApps
}
