package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/docker"
	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/secret"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// plan is a workspace with the choices of the user: what would run if
// everything started now. Its services have the definition of their config. It
// never changes, so it is safe to keep. Make one with newPlan.
type plan struct {
	*workspace.Workspace
	choices   choices.Workspace
	templates *templates
	// taken has the services that already run here for another workspace, and that
	// this one uses as they are. shared has all those that another one uses. Both
	// are by id.
	taken, shared map[string]bool
	// fallback is the default preset of the file, or nil. It is also nil once the
	// user picked a preset: this one then means the same whatever the default is.
	fallback *workspace.Preset
	// environment returns what ${env.NAME} reads for a service, by its id. A plan
	// does not change, but this answer does: what runs keeps what it started with.
	environment func(service string) api.Environment
	// keeps tells whether that is the environment of an earlier start, and not the
	// one of the client. It is nil when every service gets the one of the client.
	keeps func(service string) bool
}

// mode is where a service runs.
func (p plan) mode(s *workspace.Service) string {
	if p.taken[s.ID] {
		return workspace.Local
	}
	return p.wanted(s)
}

// wanted is the mode that this workspace asks for. A choice that left the file
// does not count.
func (p plan) wanted(s *workspace.Service) string { return p.settled(s).Mode }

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
	for _, r := range references(p, s) {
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
	return fmt.Sprintf("%s, and the %s has no allow_remote: true", joinNames(remote), s.Type.Value)
}

// starts tells whether a service has something to run on this machine.
func (p plan) starts(s *workspace.Service) bool { return p.local(s) && p.skipped(s) == "" }

// lookup gives the value that a reference of a service has in the current
// modes.
func (p plan) lookup(from *workspace.Service, r expand.Reference) (string, error) {
	if r.IsEnvironment() {
		return p.outside(from.ID, r)
	}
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

// SetMode chooses where services run, and remembers it. The switch brings it to
// what runs.
//
// What another workspace runs here stays here, also for this one: the choice
// then applies once it has stopped.
func (e *Engine) SetMode(ctx context.Context, id string, request api.ModeRequest) (api.ActionResult, error) {
	if len(request.Services) == 0 && request.Mode != "" {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: "name the services that get this mode"}
	}
	return e.choose(ctx, id, choiceOfMode(request.Services, request.Mode), request.SwitchOptions)
}

func choiceOfMode(names []string, mode string) choice {
	return choice{names: names, moves: true, change: func(target selection) (choices.Workspace, error) {
		for _, s := range target.services {
			if mode != "" && !slices.Contains(s.Modes(), mode) {
				return choices.Workspace{}, &api.Error{Code: api.CodeModeNotFound, Message: fmt.Sprintf(
					"%s has no mode %q, it has: %s", s.Name, mode, strings.Join(s.Modes(), ", ")), Hint: meant(mode, s.Modes())}
			}
		}
		return target.plan.change(names, func(choice *choices.Service) *string { return &choice.Mode }, mode), nil
	}}
}

// viewMode fills the part of a service that depends on its modes.
func viewMode(p plan, s *workspace.Service, view *api.Service) {
	view.Mode, view.WantedMode, view.DefaultMode = p.mode(s), p.wanted(s), p.byFile(s).Mode
	view.URL = secret.Address(s.Address(view.Mode).URL)
	for _, mode := range s.Modes() {
		view.Modes = append(view.Modes, api.Mode{Name: mode, URL: secret.Address(s.Address(mode).URL)})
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
