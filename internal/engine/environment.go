package engine

import (
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// personal tells whether a variable only makes sense for the client itself.
// Everything else goes through, because LazyDev cannot know what a service
// needs.
func personal(name string) bool {
	switch name {
	case "COLUMNS", "LINES":
		// The size of the terminal of the client. A service has no terminal, and
		// would cut its lines at a width that nothing has.
		return true
	}
	// LAZYDEV_HOME chooses the daemon that a client talks to, and LAZYDEV_RUN
	// marks the processes of a service: a client started by a service has the
	// mark of that service.
	return strings.HasPrefix(name, "LAZYDEV_")
}

// inherited returns what a service gets from outside its workspace: the
// environment that the client gave with its request. A start that no client
// asked for, such as a restart after a crash, gives nil and gets the one of
// the last start. The daemon's own is left for a first start without any.
func (e *Engine) inherited(s *workspace.Service, given api.Environment) api.Environment {
	if given == nil {
		if given = e.supervisor.Status(s.ID).Spec.Inherited; given == nil {
			given = os.Environ()
		}
	}
	return slices.DeleteFunc(slices.Clone(given), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return personal(name)
	})
}

// variables returns those that the workspace sets for a service.
func variables(s *workspace.Service) api.Environment {
	var all api.Environment
	for _, name := range slices.Sorted(maps.Keys(s.Env)) {
		all = append(all, name+"="+s.Env[name].Value)
	}
	return all
}
