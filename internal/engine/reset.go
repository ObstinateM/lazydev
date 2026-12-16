package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Reset destroys the data of one database, and starts it again if it ran. The
// tasks that need it, such as migrations, run again too. A request without a
// name is refused: a mistake must not empty every database.
func (e *Engine) Reset(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error) {
	if len(request.Services) != 1 {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: "a reset needs the name of one service"}
	}
	target, err := e.selection(id, request.Services, false)
	if err != nil {
		return api.ActionResult{}, err
	}
	if target.problem != nil {
		return api.ActionResult{}, translate(target.problem)
	}
	p, database := target.plan, target.services[0]
	if reason := notEmptied(p, database); reason != "" {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: reason}
	}

	var tasks []supervisor.Spec
	var idle []string
	for _, service := range p.Services {
		if !service.IsTask() || service == database || !needsHere(p, service, database) {
			continue
		}
		target.services = append(target.services, service)
		if p.starts(service) {
			tasks = append(tasks, e.spec(p, service, request.Env))
		} else {
			idle = append(idle, service.ID)
		}
	}
	started, err := e.supervisor.Empty(e.spec(p, database, request.Env), tasks, idle)
	if errors.Is(err, supervisor.ErrStopping) {
		return api.ActionResult{}, errStopping
	}
	if err != nil {
		return api.ActionResult{
			Workspace: e.view(target), Failures: []api.Failure{{Service: database.Name, Message: err.Error()}},
		}, nil
	}
	return e.answer(ctx, target, started, request.WaitMS)
}

// notEmptied says why a service has no data to empty, or "". The local data of
// a database that is elsewhere is still there. But who asks for a reset then
// means the database in use, and that one is out of reach.
func notEmptied(p plan, s *workspace.Service) string {
	if len(s.Data) == 0 {
		return fmt.Sprintf("service %q has no data in the workspace file, so LazyDev keeps nothing that it could empty", s.Name)
	}
	where := "remote (" + p.mode(s) + ")"
	switch p.mode(s) {
	case workspace.Local:
		return ""
	case workspace.Off:
		where = "off"
	}
	return fmt.Sprintf("%s is %s, and LazyDev only empties a database that runs on this machine. Choose its mode local first", s.Name, where)
}

// needsHere tells whether a service needs another one, directly or through
// those of this machine. It does not matter whether the service can start now.
func needsHere(p plan, s, other *workspace.Service) bool {
	return slices.Contains(p.reach(declared(s), func(name string) []string {
		if !p.local(p.Service(name)) {
			return nil
		}
		return declared(p.Service(name))
	}), other)
}
