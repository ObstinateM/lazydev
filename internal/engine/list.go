package engine

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/recents"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// list says which of the known workspaces are shown: those that run, those
// opened lately, and the personal ones.
type list struct {
	// mu is held while files are read, and taken before the one of the engine.
	// Without it, an older content could replace a newer one.
	mu        sync.Mutex
	configDir string
	recents   *recents.List
	// glances has what each listed path gave when it was last read.
	glances map[string]glance
}

// glance is the workspace that was read from a path, and the state of its files
// at that time.
type glance struct {
	id      string
	sources workspace.Sources
}

// Refresh brings the list up to date with the disk. It only reads the files
// that changed, so it is cheap to call often.
func (e *Engine) Refresh() {
	e.list.mu.Lock()
	defer e.list.mu.Unlock()
	for _, recent := range e.list.recents.All() {
		e.look(recent.File, recent.Name)
	}
	for _, path := range e.personalFiles() {
		e.look(path, "")
	}
	e.arrange()
}

func (e *Engine) personalFiles() []string {
	if e.list.configDir == "" {
		return nil
	}
	return workspace.Files(e.list.configDir)
}

// look reads a workspace if one of its files changed since the last time.
func (e *Engine) look(path, lastName string) {
	if before := e.list.glances[path]; before.id == "" || before.sources.Changed() {
		_, _ = e.read(path, lastName)
	}
}

// arrange marks the workspaces that the list must have even when they do not
// run. e.list.mu is held.
func (e *Engine) arrange() {
	idOf := func(path string) string {
		if seen := e.list.glances[path]; seen.id != "" {
			return seen.id
		}
		id, _ := workspace.ID(path)
		return id
	}
	openedAt, personal := map[string]time.Time{}, map[string]string{}
	for _, recent := range e.list.recents.All() {
		if id := idOf(recent.File); openedAt[id].IsZero() {
			openedAt[id] = recent.OpenedAt
		}
	}
	for _, path := range e.personalFiles() {
		personal[idOf(path)] = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}

	e.mu.Lock()
	var changed []string
	for id, o := range e.opened {
		if !o.openedAt.Equal(openedAt[id]) || o.personal != personal[id] {
			o.openedAt, o.personal = openedAt[id], personal[id]
			changed = append(changed, id)
		}
	}
	e.mu.Unlock()
	for _, id := range changed {
		e.changed(id)
	}
}

// read loads a file, whatever its state. It returns the id of its workspace, and
// why the file cannot be used. lastName is the name of a workspace that only the
// list remembers. e.list.mu is held.
func (e *Engine) read(path, lastName string) (id string, problem error) {
	definition, sources, problem := workspace.Read(path)
	if problem != nil {
		id, err := workspace.ID(path)
		if err != nil {
			return "", err
		}
		e.mu.Lock()
		if o := e.opened[id]; o != nil {
			lastName = o.definition.Name
		}
		e.mu.Unlock()
		if definition, err = workspace.Identify(path, lastName); err != nil {
			return "", err
		}
	}
	missing := errors.Is(problem, workspace.ErrNotFound)

	e.mu.Lock()
	o := e.opened[definition.ID]
	switch {
	case o == nil && missing && lastName == "":
		// Nobody has heard of it.
		e.mu.Unlock()
		return "", problem
	case o == nil:
		o = &opened{definition: definition, choices: e.recall(definition.ID), taken: map[string]bool{}}
		o.forget()
		e.opened[definition.ID] = o
	case problem == nil || missing || len(o.definition.Services) == 0:
		o.replace(definition)
	}
	// Otherwise the last valid version stays. Nothing is left of a file that is
	// gone, except what still runs.
	o.problem, o.missing = problem, missing
	e.mu.Unlock()
	e.list.glances[path] = glance{definition.ID, sources}
	if problem == nil {
		e.askGit(nil, definition.Locals...)
	}
	e.changed(definition.ID)
	return definition.ID, problem
}

// lists tells whether a workspace is in the list. The others are known from
// earlier, and nobody sees them. e.mu is held.
func (e *Engine) lists(o *opened) bool {
	return e.active(o) || o.personal != "" || !o.openedAt.IsZero()
}

// order returns the ids of the list: first what runs, then the last opened,
// then the rest by name.
func (e *Engine) order() []string {
	type place struct {
		id string
		// rank is 0 for what runs.
		rank int
		*opened
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var all []place
	for id, o := range e.opened {
		switch {
		case e.active(o):
			all = append(all, place{id, 0, o})
		case e.lists(o):
			all = append(all, place{id, 1, o})
		}
	}
	slices.SortFunc(all, func(a, b place) int {
		return cmp.Or(a.rank-b.rank, b.openedAt.Compare(a.openedAt),
			strings.Compare(a.definition.Name, b.definition.Name), strings.Compare(a.definition.File, b.definition.File))
	})
	ids := make([]string, len(all))
	for i, p := range all {
		ids[i] = p.id
	}
	return ids
}

// Workspaces returns the list, in order.
func (e *Engine) Workspaces() []api.Workspace {
	all := []api.Workspace{}
	for _, id := range e.order() {
		if ws, err := e.Workspace(id, nil); err == nil {
			all = append(all, ws)
		}
	}
	return all
}

// Open reads the workspace that a client asks for, again if it is known, and
// puts it at the top of the recent ones. When a known file became invalid, the
// last valid version stays and the answer says what is wrong.
func (e *Engine) Open(request api.OpenRequest) (api.Workspace, error) {
	path, err := e.locate(request)
	if err != nil {
		return api.Workspace{}, err
	}
	e.Refresh()
	id, problem := e.open(path)
	if id == "" {
		return api.Workspace{}, workspace.Public(problem)
	}
	e.received(id, request.Env)
	if target, err := e.selection(id, nil, false); err == nil {
		e.askGit(target.services, target.plan.Locals...)
	}
	ws, err := e.Workspace(id, nil)
	if err == nil && problem != nil && len(ws.Services) == 0 {
		public := workspace.Public(problem)
		if public.Code == api.CodeInvalidWorkspace {
			public.Workspace = id
		}
		return api.Workspace{}, public
	}
	return ws, err
}

func (e *Engine) open(path string) (id string, problem error) {
	e.list.mu.Lock()
	defer e.list.mu.Unlock()
	id, problem = e.read(path, "")
	// A file with mistakes is worth remembering, unlike one that is gone or that
	// is not a file.
	if problem != nil && !errors.As(problem, &workspace.Problems{}) {
		return id, problem
	}
	e.mu.Lock()
	definition := e.opened[id].definition
	e.mu.Unlock()
	if err := e.list.recents.Add(definition); err != nil {
		e.log.Error("cannot write the list of recent workspaces", "error", err)
	}
	if err := e.known.Use(definition, e.now()); err != nil {
		e.log.Error("cannot write the list of known workspaces", "error", err)
	}
	e.arrange()
	return id, problem
}

// locate returns the file that a client asks for.
func (e *Engine) locate(request api.OpenRequest) (string, error) {
	if !filepath.IsAbs(request.Dir) {
		return "", &api.Error{Code: api.CodeBadRequest, Message: "dir must be an absolute path"}
	}
	if request.File == "" && request.Name != "" {
		return e.named(request.Name)
	}
	path, err := workspace.Find(workspace.Query{Dir: request.Dir, File: request.File})
	if err != nil {
		return "", workspace.Public(err)
	}
	return path, nil
}

// named finds a workspace of the list by its name, or a personal one by the name
// of its file. It never chooses between two.
func (e *Engine) named(name string) (string, error) {
	if strings.ContainsRune(name, filepath.Separator) {
		return "", notFound("%q is not a workspace name, use -f for a path", name)
	}
	e.Refresh()
	var files, gone, known []string
	for _, id := range e.order() {
		target, err := e.selection(id, nil, true)
		if err != nil {
			continue
		}
		ws := target.plan
		switch {
		case ws.Name != name && target.listed.personal != name:
			if !slices.Contains(known, ws.Name) {
				known = append(known, ws.Name)
			}
		case target.listed.missing && len(target.services) == 0:
			gone = append(gone, ws.File)
		default:
			files = append(files, ws.File)
		}
	}
	if len(files) == 0 {
		// Nothing can be done with a file that is gone, except to forget it.
		files = gone
	}
	switch {
	case len(files) == 1:
		return files[0], nil
	case len(files) > 1:
		return "", &api.Error{Code: api.CodeAmbiguousName, Message: fmt.Sprintf(
			"%d workspaces have the name %q. Choose one with -f:\n  %s", len(files), name, strings.Join(files, "\n  "))}
	case len(known) > 0:
		return "", notFound("no workspace is named %q. The known ones are: %s", name, joinNames(known))
	default:
		return "", notFound("no workspace is named %q, and none is known yet", name)
	}
}

func notFound(format string, args ...any) error {
	return &api.Error{Code: api.CodeWorkspaceNotFound, Message: fmt.Sprintf(format, args...)}
}

// Forget takes a workspace out of the list. Its file stays.
func (e *Engine) Forget(request api.OpenRequest) (api.Workspace, error) {
	path, err := e.locate(request)
	if err != nil {
		return api.Workspace{}, err
	}
	id, err := workspace.ID(path)
	if err != nil {
		return api.Workspace{}, err
	}
	e.Refresh()
	if !slices.Contains(e.order(), id) {
		return api.Workspace{}, notFound("the list has no workspace at %s", path)
	}
	ws, err := e.Workspace(id, nil)
	if err != nil {
		return api.Workspace{}, err
	}
	refuse := func(code api.ErrorCode, format string, args ...any) (api.Workspace, error) {
		return ws, &api.Error{Code: code, Message: fmt.Sprintf(format, args...)}
	}
	switch {
	case ws.Active():
		return refuse(api.CodeInUse, "services of %s still run: stop them first", ws.Name)
	case ws.Personal:
		return refuse(api.CodeBadRequest, "%s is always listed, because its file is in %s", ws.Name, e.list.configDir)
	}

	e.list.mu.Lock()
	defer e.list.mu.Unlock()
	if err := e.list.recents.Remove(id); err != nil {
		return ws, fmt.Errorf("cannot change the list of recent workspaces: %w", err)
	}
	e.arrange()
	return ws, nil
}

// DownAll stops everything that runs, in every workspace. The result has one
// entry for each workspace that had something to stop.
func (e *Engine) DownAll() []api.ActionResult {
	var targets []selection
	var ids []string
	for _, id := range e.order() {
		// What a switch had left to do there must not start anything again.
		release := e.hold(id)
		e.abandon(id, nil)
		release()
		target, err := e.selection(id, nil, true)
		if err != nil {
			continue
		}
		e.mu.Lock()
		target.services = slices.DeleteFunc(target.services, func(s *workspace.Service) bool {
			return !e.uses(id, s.ID) || !e.supervisor.Status(s.ID).State.Active()
		})
		e.mu.Unlock()
		for _, service := range target.services {
			ids = append(ids, service.ID)
		}
		if len(target.services) > 0 {
			targets = append(targets, target)
		}
	}
	// All at once, so that one that resists does not delay the others. Nobody
	// needs a shared one any more, since every workspace stops.
	slices.Sort(ids)
	failed := e.supervisor.Stop(slices.Compact(ids))
	results := make([]api.ActionResult, len(targets))
	for i, target := range targets {
		target.plan = e.plan(target.plan.ID)
		results[i] = resultOf(e.view(target), failuresOf(target.services, failed), nil)
	}
	return results
}
