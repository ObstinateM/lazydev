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
		return api.ActionResult{}, workspace.Public(target.problem)
	}
	p, database := target.plan, target.services[0]
	if reason := notEmptied(p, database); reason != "" {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: reason}
	}

	e.received(id, request.Env)
	with := p.with(request.Env)
	e.lookForGit(with, p.Services)
	if err := with.complete([]*workspace.Service{database}); err != nil {
		return api.ActionResult{}, err
	}
	var tasks []supervisor.Spec
	var idle []string
	for _, service := range p.Services {
		if !service.IsTask() || service == database || !needsHere(p, service, database) {
			continue
		}
		target.services = append(target.services, service)
		if p.starts(service) {
			if err := with.complete([]*workspace.Service{service}); err != nil {
				return api.ActionResult{}, err
			}
			tasks = append(tasks, e.spec(p, service, request.Env))
		} else {
			idle = append(idle, service.ID)
		}
	}
	idle = append(idle, e.tasksElsewhere(id, database)...)
	started, err := e.empty(p, database, tasks, idle, request.Env)
	var refused *api.Error
	if errors.As(err, &refused) {
		return api.ActionResult{}, refused
	}
	if errors.Is(err, supervisor.ErrStopping) {
		return api.ActionResult{}, errStopping
	}
	if err != nil {
		return resultOf(e.view(target), []api.Failure{{Service: database.Name, Message: err.Error()}}, nil), nil
	}
	ctx, cancel := moment(ctx, request.WaitMS)
	defer cancel()
	return e.answer(ctx, target, started)
}

// empty destroys the data, unless another workspace that runs uses it. The data
// is the same one for all, and its owner may not even see this workspace. A
// question would not be enough: who answers it knows this workspace, and cannot
// tell what the other one loses.
func (e *Engine) empty(p plan, database *workspace.Service, tasks []supervisor.Spec, idle []string, given api.Environment) ([]string, error) {
	launching := func(delta int) {
		e.mu.Lock()
		e.opened[p.ID].launching += delta
		e.mu.Unlock()
	}
	launching(1)
	defer launching(-1)
	return e.supervisor.Empty(e.spec(p, database, given), tasks, idle, func() error {
		e.mu.Lock()
		defer e.mu.Unlock()
		if others := e.others(p.ID, database.ID); len(others) > 0 {
			return &api.Error{Code: api.CodeInUse, Message: fmt.Sprintf(
				"%s keeps its data, because %s too. Stop it there first, then empty it", database.Name, e.called(others))}
		}
		if e.supervisor.Status(database.ID).State.Active() {
			// It starts again, and so do the tasks that had run.
			e.renew(database.ID, p.ID)
			for _, task := range tasks {
				e.renew(task.ID, p.ID)
			}
		}
		return nil
	})
}

// tasksElsewhere returns the ids of the tasks of the other workspaces that need a
// database. What they did is gone with the data.
func (e *Engine) tasksElsewhere(id string, database *workspace.Service) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	here := e.opened[id].definition
	var ids []string
	for _, o := range e.opened {
		if o.definition.ID == id || !has(o.definition, database) {
			continue
		}
		p := e.planOf(o)
		for _, s := range p.Services {
			if s.IsTask() && !has(here, s) && !slices.Contains(ids, s.ID) && needsHere(p, s, p.Service(database.Name)) {
				ids = append(ids, s.ID)
			}
		}
	}
	return ids
}

// notEmptied says why a service has no data to empty, or "". The local data of
// a database that is elsewhere is still there. But who asks for a reset then
// means the database in use, and that one is out of reach.
func notEmptied(p plan, s *workspace.Service) string {
	if len(s.Data) == 0 {
		return fmt.Sprintf("service %q has no data in the workspace file, so LazyDev keeps nothing that it could empty", s.Name)
	}
	where := elsewhere(p, s)
	if where == "" {
		return ""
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
