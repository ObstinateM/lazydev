package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// view is the public form of a workspace and of its live state.
func (e *Engine) view(target selection) api.Workspace {
	sharing := e.sharing(target)
	ws := api.Workspace{
		ID:         target.plan.ID,
		Name:       target.plan.Name,
		File:       target.plan.File,
		Missing:    target.listed.missing,
		Personal:   target.listed.personal != "",
		OpenedAt:   optional(target.listed.openedAt),
		Problems:   []api.Problem{},
		LocalFiles: append([]string{}, target.plan.Locals...),
		Includes:   make([]api.WorkspaceRef, len(target.plan.Includes)),
		Services:   make([]api.Service, len(target.services)),

		PresetState: e.viewPresets(target.plan),
	}
	ws.Warnings, ws.GitWarnings = e.warnings(target, sharing)
	if target.problem != nil {
		ws.Error = target.problem.Error()
		ws.Problems = append(ws.Problems, workspace.Public(target.problem).Problems...)
	}
	for i, include := range target.plan.Includes {
		ws.Includes[i] = api.WorkspaceRef(include)
	}
	for i, service := range target.services {
		ws.Services[i] = e.viewService(target.plan, service, sharing[service.ID])
	}
	return ws
}

func (e *Engine) viewService(p plan, s *workspace.Service, shared sharing) api.Service {
	status := e.supervisor.Status(s.ID)
	if !shared.uses && !p.starts(s) {
		// It runs for others, and this workspace has it somewhere else.
		status = supervisor.Status{State: api.StateStopped}
	}
	view := api.Service{
		ID:         s.ID,
		Name:       s.Name,
		File:       s.File,
		Origin:     s.Origin,
		UsedBy:     []api.WorkspaceRef{},
		SharedWith: shared.with,
		Type:       api.TypeService,
		Tab:        tab(s),
		State:      status.State,
		Ready:      status.Ready,
		NotReady:   status.NotReady,
		DependsOn:  declared(s),
		Missing:    append([]string{}, status.Missing...),
		PID:        optional(status.PID),
		Image:      s.Image.Value,
		Container:  status.Container,
		Data:       s.DataPaths(),
		Files:      e.viewFiles(s),
		Port:       optional(s.Port.Value),
		Command:    s.Command.Value,
		Path:       s.Dir,
		StartedAt:  optional(status.StartedAt),
		StoppedAt:  optional(status.StoppedAt),
		ExitCode:   status.ExitCode,
		Error:      status.Error,
		Outdated:   []string{},
		Differs:    []string{},
		Next:       shared.next,
		OnChange:   api.OnChangeNone,
		Restarts:   status.Restarts,
		RestartAt:  optional(status.RestartAt),
	}
	if s.RestartsOnChange() {
		view.OnChange = api.OnChangeRestart
	}
	if s.IsTask() {
		view.Type = api.TypeTask
	}
	if status.State != api.StateStopped {
		view.UsedBy, view.StartedBy = append(view.UsedBy, shared.users...), shared.starter
	}
	if status.State.Active() {
		view.Port, view.Command, view.Path = optional(status.Spec.Port), status.Spec.Command, status.Spec.Dir
		view.Image, view.Data = "", []string{}
		if image := status.Spec.Image; image != nil {
			view.Image, view.Data = image.Name, image.Data
		}
		if status.State != api.StateStopping && has(p.Workspace, s) {
			old, differs := shared.changes(p, s, status.Spec)
			view.Outdated, view.Differs = append(view.Outdated, old...), append(view.Differs, differs...)
		}
		// It may have started with a service that has left this machine since.
		view.Missing = slices.DeleteFunc(view.Missing, func(name string) bool {
			other := p.Service(name)
			return other != nil && !p.local(other)
		})
	}
	view.Seed = viewSeed(p, s, status)
	viewMode(p, s, &view)
	viewConfig(p, s, &view)
	return view
}

// optional turns a zero value into null.
func optional[T int | time.Time](value T) *T {
	if value == *new(T) {
		return nil
	}
	return &value
}

func joinNames(names []string) string { return strings.Join(names, ", ") }
