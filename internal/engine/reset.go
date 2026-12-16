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
	ws, database := target.definition, target.services[0]
	if len(database.Data) == 0 {
		return api.ActionResult{}, &api.Error{Code: api.CodeBadRequest, Message: fmt.Sprintf(
			"service %q has no data in the workspace file, so LazyDev keeps nothing that it could empty", database.Name)}
	}

	var tasks []supervisor.Spec
	for _, service := range ws.Services {
		if service.IsTask() && service != database && slices.Contains(withNeeds(ws, []*workspace.Service{service}), database) {
			target.services = append(target.services, service)
			tasks = append(tasks, e.spec(ws, service, request.Env))
		}
	}
	started, err := e.supervisor.Empty(e.spec(ws, database, request.Env), tasks)
	if errors.Is(err, supervisor.ErrStopping) {
		return api.ActionResult{}, stopping()
	}
	if err != nil {
		return api.ActionResult{
			Workspace: e.view(target), Failures: []api.Failure{{Service: database.Name, Message: err.Error()}},
		}, nil
	}
	return e.answer(ctx, target, started, request.WaitMS)
}
