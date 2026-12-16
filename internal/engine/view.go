package engine

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// view is the public form of a workspace and of its live state.
func (e *Engine) view(target selection) api.Workspace {
	ws := api.Workspace{
		ID:       target.definition.ID,
		Name:     target.definition.Name,
		File:     target.definition.File,
		Services: make([]api.Service, len(target.services)),
	}
	if target.problem != nil {
		ws.Error = target.problem.Error()
	}
	for i, service := range target.services {
		ws.Services[i] = e.viewService(service)
	}
	return ws
}

func (e *Engine) viewService(s *workspace.Service) api.Service {
	status := e.supervisor.Status(s.ID)
	view := api.Service{
		Name:      s.Name,
		Type:      api.TypeService,
		State:     status.State,
		Ready:     status.Ready,
		NotReady:  status.NotReady,
		DependsOn: declared(s),
		Missing:   append([]string{}, status.Missing...),
		PID:       optional(status.PID),
		Image:     s.Image.Value,
		Container: status.Container,
		Data:      s.DataPaths(),
		Port:      optional(s.Port.Value),
		Command:   s.Command.Value,
		Path:      s.Dir,
		StartedAt: optional(status.StartedAt),
		StoppedAt: optional(status.StoppedAt),
		ExitCode:  status.ExitCode,
		Error:     status.Error,
		Restarts:  status.Restarts,
		RestartAt: optional(status.RestartAt),
	}
	if s.IsTask() {
		view.Type = api.TypeTask
	}
	if status.State.Active() {
		view.Port, view.Command, view.Path = optional(status.Spec.Port), status.Spec.Command, status.Spec.Dir
		view.Image, view.Data = "", []string{}
		if image := status.Spec.Image; image != nil {
			view.Image, view.Data = image.Name, image.Data
		}
	}
	return view
}

// optional turns a zero value into null.
func optional[T int | time.Time](value T) *T {
	if value == *new(T) {
		return nil
	}
	return &value
}

func sortWorkspaces(all []api.Workspace) {
	slices.SortFunc(all, func(a, b api.Workspace) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.File, b.File))
	})
}

func joinNames(names []string) string { return strings.Join(names, ", ") }
