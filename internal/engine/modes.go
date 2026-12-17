package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/docker"
	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// plan is a workspace with the choices of the user: what would run if
// everything started now. It never changes, so it is safe to keep.
type plan struct {
	*workspace.Workspace
	choices choices.Workspace
}

// mode is where a service runs. A choice that left the file does not count.
func (p plan) mode(s *workspace.Service) string {
	if chosen := p.choices.Services[s.Name].Mode; slices.Contains(s.Modes(), chosen) {
		return chosen
	}
	return s.DefaultMode()
}

// local tells whether a service has a process on this machine when it runs.
func (p plan) local(s *workspace.Service) bool { return p.mode(s) == workspace.Local }

// skipped says why a task must not run in the current modes, or "". A migration
// would change a database that other people use, so a task that uses something
// remote only runs when the file allows it.
//
// What a task needs counts for those that come after it, as in waitsFor: the
// one that fills a table needs the database of the one that creates it.
func (p plan) skipped(s *workspace.Service) string {
	if !s.IsTask() || s.AllowRemote.Value || !p.local(s) {
		return ""
	}
	used := declared(s)
	for _, r := range references(s) {
		used = append(used, r.Name)
	}
	var remote []string
	for _, other := range p.reach(used, func(name string) []string {
		if p.Service(name).IsTask() {
			return declared(p.Service(name))
		}
		return nil
	}) {
		if mode := p.mode(other); mode != workspace.Local && mode != workspace.Off {
			remote = append(remote, fmt.Sprintf("%s is remote (%s)", other.Name, mode))
		}
	}
	if len(remote) == 0 {
		return ""
	}
	return joinNames(remote) + ", and the task has no allow_remote: true"
}

// starts tells whether a service has something to run on this machine.
func (p plan) starts(s *workspace.Service) bool { return p.local(s) && p.skipped(s) == "" }

// lookup gives the value that a reference of a service has in the current
// modes.
func (p plan) lookup(from *workspace.Service, r expand.Reference) (string, error) {
	target := p.Service(r.Name)
	if target == nil { // the reading of the file refuses this
		return "", fmt.Errorf("no service is named %s", r.Name)
	}
	mode := p.mode(target)
	address := target.Address(mode)
	if mode == workspace.Local && from.IsImage() && from != target {
		// In a container, localhost is the container. But its own address is what
		// it tells the others, so that one stays.
		address = address.At(docker.Host)
	}
	if value := address.Field(r.Field); value != "" {
		return value, nil
	}
	switch mode {
	case workspace.Off:
		return "", errors.New(r.Name + " is off: choose another mode for it")
	case workspace.Local:
		return "", errors.New(r.Name + " runs locally without a port: add one, or choose another mode for it")
	default:
		return "", fmt.Errorf("the address of %s has no %s in its mode %s: add it to the remote", r.Name, r.Field, mode)
	}
}

// SetMode chooses where services run, and remembers it. Those that leave this
// machine stop. The others keep running as they are: the answer shows which
// ones received something that changed. Those that only wait have received
// nothing yet, so they go on with the new modes.
func (e *Engine) SetMode(id string, request api.ModeRequest) (api.ActionResult, error) {
	if len(request.Services) == 0 && request.Mode != "" {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: "name the services that get this mode"}
	}
	defer e.hold(id)()
	target, err := e.selection(id, request.Services, false)
	if err != nil {
		return api.ActionResult{}, err
	}
	chosen := target.plan.choices
	chosen.File = target.plan.File
	if len(request.Services) == 0 {
		// Also those of the services that the file does not have now.
		for name, service := range target.plan.choices.Services {
			service.Mode = ""
			chosen = chosen.With(name, service)
		}
	}
	for _, service := range target.services {
		if request.Mode != "" && !slices.Contains(service.Modes(), request.Mode) {
			return api.ActionResult{}, &api.Error{Code: api.CodeModeNotFound, Message: fmt.Sprintf(
				"%s has no mode %q, it has: %s", service.Name, request.Mode, strings.Join(service.Modes(), ", "))}
		}
		choice := chosen.Services[service.Name]
		choice.Mode = request.Mode
		chosen = chosen.With(service.Name, choice)
	}
	if err := e.remember(id, chosen); err != nil {
		return api.ActionResult{}, err
	}

	now, err := e.selection(id, nil, true)
	if err != nil {
		return api.ActionResult{}, err
	}
	for _, service := range target.services {
		e.log.Info("mode chosen", "service", now.plan.Name+"/"+service.Name, "mode", now.plan.mode(service))
	}
	// What waits for a service that leaves must know it before the stop, or it
	// would fail.
	var leaving, waiting []*workspace.Service
	for _, service := range now.plan.Services {
		switch state := e.supervisor.Status(service.ID).State; {
		case state != api.StateWaiting && state != api.StateRestarting:
		case now.plan.starts(service):
			waiting = append(waiting, service)
		default:
			leaving = append(leaving, service)
		}
	}
	if _, err := e.start(e.supervisor.Start, now.plan, waiting, nil); err != nil {
		return api.ActionResult{}, err
	}
	// The stop also forgets a past failure, which says nothing about a service
	// that is elsewhere.
	for _, service := range target.services {
		if !now.plan.local(service) && !slices.Contains(leaving, service) {
			leaving = append(leaving, service)
		}
	}
	failures := e.stop(leaving)
	return api.ActionResult{Workspace: e.view(now), Failures: failures}, nil
}

// recall returns the choices that an earlier daemon may have kept.
func (e *Engine) recall(id string) choices.Workspace {
	chosen, err := e.choices.Load(id)
	if err != nil {
		e.log.Error("cannot read the choices for a workspace, its defaults apply", "workspace", id, "error", err)
	}
	return chosen
}

// remember keeps the choices for a workspace, on disk first.
func (e *Engine) remember(id string, chosen choices.Workspace) error {
	if err := e.choices.Save(id, chosen); err != nil {
		return fmt.Errorf("cannot remember the choice: %w", err)
	}
	e.mu.Lock()
	e.opened[id].choices = chosen
	e.mu.Unlock()
	e.changes.add(id)
	return nil
}

// viewMode fills the part of a service that depends on its modes.
func viewMode(p plan, s *workspace.Service, view *api.Service) {
	view.Mode, view.DefaultMode = p.mode(s), s.DefaultMode()
	view.URL = s.Address(view.Mode).URL
	for _, mode := range s.Modes() {
		view.Modes = append(view.Modes, api.Mode{Name: mode, URL: s.Address(mode).URL})
	}
	if view.State.Active() || p.starts(s) {
		return
	}
	// Nothing is left of the last run on this machine. While something is, the
	// state says so.
	view.Port, view.Error = nil, ""
	switch view.Mode {
	case workspace.Local:
		view.State, view.Ready, view.Skipped = api.StateSkipped, true, p.skipped(s)
	case workspace.Off:
		view.State, view.Ready = api.StateOff, false
	default:
		view.State, view.Ready = api.StateRemote, true
	}
}
