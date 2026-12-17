// Package engine is the behaviour of the daemon: it opens workspaces and acts
// on their services. The HTTP layer only translates requests for it.
package engine

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/git"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/output"
	"github.com/ObstinateM/lazydev/internal/recents"
	"github.com/ObstinateM/lazydev/internal/suggest"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/sweep"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Options configure an Engine.
type Options struct {
	Home home.Home
	// ConfigDir is the folder of the personal workspaces, or "".
	ConfigDir    string
	StopGrace    time.Duration
	RestartDelay time.Duration
	DockerLimit  time.Duration
	Log          *slog.Logger
	// Now is the clock of the sweep of vanished workspaces, time.Now by
	// default.
	Now func() time.Time
}

// Engine holds the workspaces that it read, for a client or for the list.
type Engine struct {
	supervisor *supervisor.Supervisor
	output     *output.Store
	changes    *changes
	choices    choices.Store
	files      *files.Store
	list       list
	known      *sweep.Known
	now        func() time.Time
	// home is the folder of the daemon, as the labels of Docker have it.
	home        string
	dockerLimit time.Duration
	log         *slog.Logger

	mu     sync.Mutex
	opened map[string]*opened
	// usages says who needs each service, by its id.
	usages map[string]*usage
	// git has what git does with the generated files and the local ones, by path.
	git map[string]git.State
	// followers carry out the switches. None begins once closing is true.
	followers sync.WaitGroup
	closing   bool
	// latest is the environment of the last client of all, for a workspace that
	// none has opened.
	latest api.Environment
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
	// starting is held while services start or the choices change, so that a start
	// never uses the choices of a moment ago.
	starting sync.Mutex
	// launching counts the starts that the supervisor does not know yet.
	launching int
	// taken has the services that already ran for another workspace when this one
	// started, by id. It uses them as they are until it stops.
	taken map[string]bool
	// latest is the environment of the last client that opened the workspace or
	// started something in it. It stays in memory.
	latest api.Environment
	// problem is why the current content of the file was refused, or nil.
	problem error
	// wishes is what the user started, and switching is what the choices made
	// since have to do with it.
	wishes
	switching
	listed
}

// New returns an Engine, after it cleaned up what a crashed daemon left.
func New(options Options) (*Engine, error) {
	// Two routes to the same folder must give the same containers and data.
	dir, err := filepath.EvalSymlinks(options.Home.Dir)
	if err != nil {
		return nil, err
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	remembered, err := recents.Load(options.Home.Recents())
	if err != nil {
		options.Log.Error("cannot read the list of recent workspaces, it starts again", "error", err)
	}
	known, err := sweep.Load(options.Home.Known())
	if err != nil {
		options.Log.Error("cannot read the list of known workspaces, it starts again", "error", err)
	}
	// Before the logs are read.
	sweep.Run(sweep.Options{
		Home: options.Home, Known: known, Recents: remembered.All(), Now: options.Now(), Log: options.Log,
	})
	printed, err := output.New(options.Home.Logs(), options.Log)
	if err != nil {
		return nil, err
	}
	generated, err := files.Open(files.Options{Dir: options.Home.Files(), Log: options.Log})
	if err != nil {
		return nil, err
	}
	e := &Engine{
		opened:      map[string]*opened{},
		usages:      map[string]*usage{},
		git:         map[string]git.State{},
		files:       generated,
		output:      printed,
		changes:     newChanges(),
		choices:     choices.Store{Dir: options.Home.Choices()},
		known:       known,
		now:         options.Now,
		home:        dir,
		dockerLimit: options.DockerLimit,
		log:         options.Log,
		list:        list{configDir: options.ConfigDir, recents: remembered, glances: map[string]glance{}},
	}
	e.supervisor = supervisor.New(supervisor.Options{
		Records:      options.Home.Runs(),
		Seeds:        options.Home.Seeds(),
		Output:       printed,
		Files:        generated,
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
func (e *Engine) Shutdown() {
	e.mu.Lock()
	e.closing = true
	for _, o := range e.opened {
		o.interrupt()
	}
	e.mu.Unlock()
	e.supervisor.StopAll()
	e.followers.Wait()
}

// replace takes a new content of the file, and keeps track of the services
// that are no longer in it.
func (o *opened) replace(definition *workspace.Workspace) {
	o.removed = slices.DeleteFunc(slices.Concat(o.removed, o.definition.Services), func(s *workspace.Service) bool {
		return has(definition, s)
	})
	o.definition, o.problem = definition, nil
}

// has tells whether a workspace has this very service, and not another one with
// the same name in another file.
func has(w *workspace.Workspace, s *workspace.Service) bool {
	same := w.Service(s.Name)
	return same != nil && same.ID == s.ID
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
	listed   listed
	// kept has the services that the request left to other workspaces.
	kept []api.Kept
}

// listed is what the list knows about a workspace.
type listed struct {
	// missing tells that there is no file any more.
	missing bool
	// personal is the name of the file in the folder of the personal ones, which
	// may be a link to another name. It is "" for a file that is elsewhere.
	personal string
	// openedAt is zero for one that is not among the recent ones.
	openedAt time.Time
}

// hold keeps the other starts and changes of the choices of a workspace away,
// until release is called.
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
	p := e.planOf(o)
	all := slices.Clone(p.Services)
	for _, service := range p.withConfigs(o.removed) {
		if withRemoved && e.uses(id, service.ID) && e.supervisor.Status(service.ID).State.Active() {
			all = append(all, service)
		}
	}
	chosen, err := choose(o.definition.Name, all, names)
	return selection{plan: p, services: chosen, problem: o.problem, listed: o.listed}, err
}

// meant is the hint of an error about a name that does not exist, or "".
func meant(typed string, known []string) string {
	if near := suggest.Nearest(typed, known); near != "" {
		return fmt.Sprintf("Did you mean %q?", near)
	}
	return ""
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
				Hint:    meant(name, known),
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(all), func(s *workspace.Service) bool {
		return !slices.Contains(names, s.Name)
	}), nil
}
