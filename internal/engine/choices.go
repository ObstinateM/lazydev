package engine

import (
	"fmt"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/choices"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// decide changes what the user chose for services, or for all of them when
// there are no names, and remembers it. check refuses the whole request before
// anything changes. chosen gets these services before the new plan is made.
//
// What only waits has received nothing yet, so it goes on with the new choices.
// Those that have nothing to do here any more are returned as leaving: the
// caller stops them. It must hold the workspace until then.
func (e *Engine) decide(
	id string, names []string, check func(*workspace.Service) error, change func(*choices.Service), chosen func([]*workspace.Service),
) (now selection, leaving []*workspace.Service, err error) {
	target, err := e.selection(id, names, false)
	if err != nil {
		return selection{}, nil, err
	}
	concerned := make([]string, len(target.services))
	for i, service := range target.services {
		if err := check(service); err != nil {
			return selection{}, nil, err
		}
		concerned[i] = service.Name
	}
	if len(names) == 0 {
		// Also those that the file does not have now.
		for name := range target.plan.choices.Services {
			if !slices.Contains(concerned, name) {
				concerned = append(concerned, name)
			}
		}
	}
	all := target.plan.choices
	all.File = target.plan.File
	for _, name := range concerned {
		choice := all.Services[name]
		change(&choice)
		all = all.With(name, choice)
	}
	if err := e.remember(id, all); err != nil {
		return selection{}, nil, err
	}
	chosen(target.services)

	if now, err = e.selection(id, nil, true); err != nil {
		return selection{}, nil, err
	}
	for _, service := range now.plan.Services {
		if slices.Contains(concerned, service.Name) {
			e.log.Info("choice made", "service", now.plan.Name+"/"+service.Name,
				"mode", now.plan.mode(service), "config", service.Using.Name)
		}
	}
	// What waits for a service that leaves must know it before the stop, or it
	// would fail.
	var waiting []*workspace.Service
	for _, service := range e.led(id, now.plan.Services) {
		switch state := e.supervisor.Status(service.ID).State; {
		case state != api.StateWaiting && state != api.StateRestarting:
		case now.plan.starts(service):
			waiting = append(waiting, service)
		default:
			leaving = append(leaving, service)
		}
	}
	_, err = e.start(now.plan, waiting, nil, false, nil)
	return now, leaving, err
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
	e.changed(id)
	return nil
}
