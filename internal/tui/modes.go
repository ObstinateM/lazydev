package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// chooseMode opens the menu with the modes of the selected service.
func (m *model) chooseMode() tea.Cmd {
	service, _ := m.service()
	width := 0
	for _, mode := range service.Modes {
		width = max(width, len(mode.Name))
	}
	var options []option
	for _, mode := range service.Modes {
		address := mode.URL
		switch {
		case mode.Name == api.ModeOff:
			address = "nothing runs"
		case address == "":
			address = "runs here"
		}
		choice := option{name: mode.Name, label: fmt.Sprintf("%-*s   %s", width, mode.Name, address)}
		if mode.Name == service.WantedMode && mode.Name != service.Mode {
			choice.details = []span{{" once it has stopped", m.theme.busy}}
		}
		options = append(options, choice)
	}
	return m.openChoice("Mode of "+service.Name, options, service.Mode, service.DefaultMode, switchTo)
}

// option is a mode or a config that a service can have.
type option struct {
	name, label string
	details     []span
}

// openChoice opens a menu to choose an option for the selected service. It also
// leads back to the file, for this service or for all of them: set makes the
// request, with "" for what the file says.
func (m *model) openChoice(title string, options []option, current, byDefault string, set func(name string) request) tea.Cmd {
	ws, _ := m.workspace()
	service, _ := m.service()
	var items []menuItem
	for _, option := range options {
		items = append(items, menuItem{
			label: option.label, details: option.details, current: option.name == current,
			run: func(m *model) tea.Cmd {
				return m.act("Switching "+service.Name+" to "+option.name, set(option.name), service.Name)
			},
		})
	}
	const back = "Back to the file"
	return m.openMenu(title, append(items,
		menuItem{
			section: back, label: service.Name + " to " + byDefault,
			run: func(m *model) tea.Cmd { return m.act("Switching "+service.Name+" back", set(""), service.Name) },
		},
		menuItem{
			section: back, label: "every service of " + ws.Name,
			run: func(m *model) tea.Cmd { return m.act("Switching every service back", set("")) },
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
