package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// databasesPanel lists the services that run a Docker image.
func databasesPanel() *panel {
	return &panel{
		title:  "Databases",
		weight: 1,
		rows:   func(m *model) []row { return m.serviceRows(true) },
		empty:  func(*model) string { return "No databases" },
		keys: append(serviceKeys(), binding{
			keys: []string{"D"}, label: "Empty", hint: true, off: (*model).noData, run: (*model).askEmpty,
		}),
		enter: enterMain,
		tabs:  serviceTabs(),
	}
}

// noData is why the selected database cannot be emptied.
func (m *model) noData() string {
	if reason := m.noService(); reason != "" {
		return reason
	}
	ws, _ := m.workspace()
	service, _ := m.service()
	others := ws.Others(service)
	switch {
	case len(service.Data) == 0:
		return service.Name + " keeps no data"
	case service.Mode == api.ModeOff:
		return service.Name + " is off, D only empties a local database"
	case service.Mode != api.ModeLocal:
		return service.Name + " is remote, D only empties a local database"
	case len(others) > 0:
		return service.Name + " also runs for " + workspaceNames(others) + ", stop it there first"
	}
	return ""
}

// askEmpty destroys the data of the selected database once the user agrees.
// The lists can change while the question is open, so the answer is about the
// database that the question names, and not about the selected one.
func (m *model) askEmpty() tea.Cmd {
	ws, _ := m.workspace()
	service, _ := m.service()
	seed := ""
	if service.Seed != nil {
		seed = "\n\nIts seed runs again at its next start."
	}
	shared := ""
	if len(service.SharedWith) > 0 {
		shared = " It is the same data in " + workspaceNames(service.SharedWith) + "."
	}
	m.ask("Empty "+service.Name, fmt.Sprintf("This destroys all the data of %s in %s, for good.%s\n\n"+
		"If it runs, it stops first and starts again after. "+
		"The tasks that need it, such as migrations, run again once it is up.%s", service.Name, ws.Name, shared, seed),
		func(m *model) tea.Cmd {
			return m.actOn(ws, "Emptying "+service.Name, fresh(empty), service.Name)
		})
	return nil
}

func empty(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error) {
	return c.Reset(ctx, id, services[0])
}
