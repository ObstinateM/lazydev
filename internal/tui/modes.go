package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// chooseMode opens the menu with the modes of the selected service. It also
// leads back to the file, for this service or for all of them.
func (m *model) chooseMode() tea.Cmd {
	ws, _ := m.workspace()
	service, _ := m.service()
	width := 0
	for _, mode := range service.Modes {
		width = max(width, len(mode.Name))
	}
	var items []menuItem
	for _, mode := range service.Modes {
		address := mode.URL
		switch {
		case mode.Name == api.ModeOff:
			address = "nothing runs"
		case address == "":
			address = "runs here"
		}
		items = append(items, menuItem{
			label: fmt.Sprintf("%-*s   %s", width, mode.Name, address), current: mode.Name == service.Mode,
			run: func(m *model) tea.Cmd {
				return m.act("Switching "+service.Name+" to "+mode.Name, switchTo(mode.Name), service.Name)
			},
		})
	}
	const back = "Back to the file"
	return m.openMenu("Mode of "+service.Name, append(items,
		menuItem{
			section: back, label: service.Name + " to " + service.DefaultMode,
			run: func(m *model) tea.Cmd {
				return m.act("Switching "+service.Name+" back", switchTo(""), service.Name)
			},
		},
		menuItem{
			section: back, label: "every service of " + ws.Name,
			run: func(m *model) tea.Cmd {
				return m.act("Switching every service back", switchTo(""))
			},
		},
	))
}

// switchTo is the request for a mode, or for the one of the file when it is "".
func switchTo(mode string) request {
	return fresh(func(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error) {
		return c.SetMode(ctx, id, mode, services...)
	})
}

// elsewhere is why a service has nothing to start on this machine, or "".
func elsewhere(service api.Service) string {
	if service.State != api.StateRemote && service.State != api.StateOff {
		return ""
	}
	return fmt.Sprintf("%s is %s, m chooses another mode", service.Name, service.State)
}

// mode shows where a service runs. One that is not on this machine must catch
// the eye, because what the others send goes there.
func (t theme) mode(service api.Service) span {
	switch service.Mode {
	case api.ModeLocal, api.ModeOff:
		return span{service.Mode, t.muted}
	}
	return span{service.Mode, t.away}
}
