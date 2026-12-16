// Package engine is the behaviour of the daemon: it opens workspaces and acts
// on their services. The HTTP layer only translates requests for it.
package engine

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/output"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Options configure an Engine.
type Options struct {
	Home         home.Home
	StopGrace    time.Duration
	RestartDelay time.Duration
	DockerLimit  time.Duration
	Log          *slog.Logger
}

// Engine holds the workspaces that clients opened.
type Engine struct {
	supervisor *supervisor.Supervisor
	output     *output.Store
	changes    *changes
	choices    choices.Store
	log        *slog.Logger

	mu     sync.Mutex
	opened map[string]*opened
}

// opened is a workspace known to the daemon.
type opened struct {
	// definition is the last valid content of the file.
	definition *workspace.Workspace
	// removed has the services that left the file while they ran. They are shown
	// until they end, so that they can still be stopped.
	removed []*workspace.Service
	// choices are those of the user, for the definition above or an earlier one.
	choices choices.Workspace
	// starting is held while services start or change their mode, so that a start
	// never uses the modes of a moment ago.
	starting sync.Mutex
	// problem is why the current content of the file was refused, or nil.
	problem error
}

// New returns an Engine, after it cleaned up what a crashed daemon left.
func New(options Options) (*Engine, error) {
	// Two routes to the same folder must give the same containers and data.
	dir, err := filepath.EvalSymlinks(options.Home.Dir)
	if err != nil {
		return nil, err
	}
	printed, err := output.New(options.Home.Logs(), options.Log)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		opened:  map[string]*opened{},
		output:  printed,
		changes: newChanges(),
		choices: choices.Store{Dir: options.Home.Choices()},
		log:     options.Log,
	}
	e.supervisor = supervisor.New(supervisor.Options{
		Records:      options.Home.Runs(),
		Output:       printed,
		StopGrace:    options.StopGrace,
		RestartDelay: options.RestartDelay,
		Home:         dir,
		DockerLimit:  options.DockerLimit,
		Log:          options.Log,
		Changed:      e.serviceChanged,
	})
	return e, e.supervisor.Recover()
}

// Shutdown stops every service and refuses further starts.
func (e *Engine) Shutdown() { e.supervisor.StopAll() }

// Open reads the workspace that a client asks for, again if it is known. When
// a known file became invalid, the last valid version stays and the answer
// says what is wrong.
func (e *Engine) Open(request api.OpenRequest) (api.Workspace, error) {
	if !filepath.IsAbs(request.Dir) {
		return api.Workspace{}, &api.Error{Code: api.CodeBadRequest, Message: "dir must be an absolute path"}
	}
	configDir, err := home.ConfigDir()
	if err != nil {
		return api.Workspace{}, err
	}
	path, err := workspace.Find(workspace.Query{
		Dir: request.Dir, File: request.File, Name: request.Name, ConfigDir: configDir,
	})
	if err != nil {
		return api.Workspace{}, translate(err)
	}
	id, err := workspace.ID(path)
	if err != nil {
		return api.Workspace{}, err
	}

	definition, problem := workspace.Load(path)
	e.mu.Lock()
	known := e.opened[id]
	switch {
	case problem == nil && known == nil:
		e.opened[id] = &opened{definition: definition, choices: e.recall(id)}
	case problem == nil:
		known.replace(definition)
	case known == nil:
		e.mu.Unlock()
		return api.Workspace{}, translate(problem)
	default:
		known.problem = problem
	}
	e.mu.Unlock()
	e.changes.add(id)
	return e.Workspace(id, nil)
}

// replace takes a new content of the file, and keeps track of the services
// that are no longer in it.
func (o *opened) replace(definition *workspace.Workspace) {
	o.removed = slices.DeleteFunc(slices.Concat(o.removed, o.definition.Services), func(s *workspace.Service) bool {
		return definition.Service(s.Name) != nil
	})
	o.definition, o.problem = definition, nil
}

// Workspaces returns every opened workspace, by name.
func (e *Engine) Workspaces() []api.Workspace {
	e.mu.Lock()
	ids := slices.Collect(maps.Keys(e.opened))
	e.mu.Unlock()
	all := make([]api.Workspace, 0, len(ids))
	for _, id := range ids {
		if ws, err := e.Workspace(id, nil); err == nil {
			all = append(all, ws)
		}
	}
	sortWorkspaces(all)
	return all
}

// Workspace returns one opened workspace with the named services, or with all
// of them when there are no names.
func (e *Engine) Workspace(id string, names []string) (api.Workspace, error) {
	target, err := e.selection(id, names, true)
	if err != nil {
		return api.Workspace{}, err
	}
	return e.view(target), nil
}

// selection is a workspace and the services that a request is about.
type selection struct {
	plan     plan
	services []*workspace.Service
	problem  error
}

// hold keeps the other starts and changes of mode of a workspace away, until
// release is called.
func (e *Engine) hold(id string) (release func()) {
	e.mu.Lock()
	o := e.opened[id]
	e.mu.Unlock()
	if o == nil {
		return func() {}
	}
	o.starting.Lock()
	return o.starting.Unlock
}

// selection finds the services by name. The removed ones are only offered to
// the requests that can do something with them.
func (e *Engine) selection(id string, names []string, withRemoved bool) (selection, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o := e.opened[id]
	if o == nil {
		return selection{}, &api.Error{
			Code: api.CodeWorkspaceNotFound, Message: fmt.Sprintf("no open workspace has the id %q", id),
		}
	}
	all := slices.Clone(o.definition.Services)
	for _, service := range o.removed {
		if withRemoved && e.supervisor.Status(service.ID).State.Active() {
			all = append(all, service)
		}
	}
	chosen, err := choose(o.definition.Name, all, names)
	return selection{plan{o.definition, o.choices}, chosen, o.problem}, err
}

// choose keeps the order of the file, and refuses the request as a whole when
// a name is unknown.
func choose(workspaceName string, all []*workspace.Service, names []string) ([]*workspace.Service, error) {
	if len(names) == 0 {
		return all, nil
	}
	known := make([]string, len(all))
	for i, service := range all {
		known[i] = service.Name
	}
	for _, name := range names {
		if !slices.Contains(known, name) {
			return nil, &api.Error{
				Code:    api.CodeServiceNotFound,
				Message: fmt.Sprintf("no service named %q in %s, which has: %s", name, workspaceName, joinNames(known)),
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(all), func(s *workspace.Service) bool {
		return !slices.Contains(names, s.Name)
	}), nil
}

// translate gives the errors of the loader their public form.
func translate(err error) error {
	var problems workspace.Problems
	switch {
	case errors.As(err, &problems):
		public := &api.Error{Code: api.CodeInvalidWorkspace, Message: err.Error()}
		for _, p := range problems {
			public.Problems = append(public.Problems, api.Problem{
				File: p.Pos.File, Line: p.Pos.Line, Column: p.Pos.Column, Message: p.Message,
			})
		}
		return public
	case errors.Is(err, workspace.ErrNotFound):
		return &api.Error{Code: api.CodeWorkspaceNotFound, Message: err.Error()}
	default:
		return &api.Error{Code: api.CodeBadRequest, Message: err.Error()}
	}
}
