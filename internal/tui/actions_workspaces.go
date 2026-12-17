package tui

import (
	"cmp"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// toggleAll stops the workspace as soon as something of it runs. To start the
// rest would be wrong for the most common case: a workspace left running, in
// which one service failed since.
func (m *model) toggleAll() tea.Cmd {
	ws, _ := m.workspace()
	if ws.Active() {
		return m.act("Stopping "+ws.Name, (*client.Client).Down)
	}
	return m.act("Starting "+ws.Name, fresh((*client.Client).Up))
}

// toggleAllLabel says what toggleAll would do now.
func (m *model) toggleAllLabel() string {
	ws, _ := m.workspace()
	active, down := 0, 0
	for _, service := range ws.Services {
		switch service.State {
		// Nothing to start: it succeeded, or it has nothing to run here.
		case api.StateDone, api.StateRemote, api.StateOff, api.StateSkipped:
			continue
		}
		if service.State.Active() && ws.Uses(service) {
			active++
		} else {
			down++
		}
	}
	switch {
	case active == 0 && m.noStart() != "":
		return ""
	case active == 0:
		return "Start all"
	case down == 0:
		return "Stop all"
	case active == 1:
		return "Stop the one that runs"
	}
	return fmt.Sprintf("Stop the %d that run", active)
}

// noStart is why the workspace has nothing to start, or "".
func (m *model) noStart() string {
	if reason := m.noServices(); reason != "" {
		return reason
	}
	ws, _ := m.workspace()
	if _, total := ws.Count(); total == 0 {
		return "none of its services runs on this machine"
	}
	return ""
}

func (m *model) noToggleAll() string {
	ws, _ := m.workspace()
	if !ws.Active() {
		return cmp.Or(m.away(), m.noStart())
	}
	for _, service := range ws.Services {
		if service.State.Active() && service.State != api.StateStopping && ws.Uses(service) {
			return m.away()
		}
	}
	return ws.Name + " is stopping"
}

// forgetLabel gives a hint for the only thing to do with a file that is gone.
func (m *model) forgetLabel() string {
	if ws, _ := m.workspace(); !ws.Missing || ws.Active() {
		return ""
	}
	return "Remove from the list"
}

func (m *model) noForget() string {
	ws, found := m.workspace()
	switch reason := m.away(); {
	case reason != "":
		return reason
	case !found:
		return "no workspace is selected"
	case ws.Active():
		return "stop it first"
	case ws.Personal:
		return "its file is in " + short(m.configDir)
	}
	return ""
}

func (m *model) forget() tea.Cmd {
	ws, _ := m.workspace()
	file := "The file stays: " + short(ws.File)
	if ws.Missing {
		file = "Its file is gone: " + short(ws.File)
	}
	m.ask("Remove from the list", "Remove "+ws.Name+" from the list?\n\n"+file, func(m *model) tea.Cmd {
		label := "Removing " + ws.Name
		return m.send(label, func(c *client.Client) update {
			if _, err := c.Forget(m.ctx, fileRequest(ws.File)); err != nil {
				return failed(label, []string{err.Error()})
			}
			return nil
		})
	})
	return nil
}

func (m *model) noDownAll() string {
	if reason := m.away(); reason != "" {
		return reason
	}
	if len(m.active()) == 0 {
		return "nothing runs"
	}
	return ""
}

// active returns the names of the workspaces that run.
func (m *model) active() []string {
	var names []string
	for _, ws := range m.workspaces {
		if ws.Active() {
			names = append(names, ws.Name)
		}
	}
	return names
}

func (m *model) downAll() tea.Cmd {
	m.ask("Stop everything", "Stop every workspace?\n\n"+strings.Join(m.active(), ", "), func(m *model) tea.Cmd {
		const label = "Stopping everything"
		return m.send(label, func(c *client.Client) update {
			results, err := c.DownAll(m.ctx)
			if err != nil {
				return failed(label, []string{err.Error()})
			}
			var problems []string
			for _, result := range results {
				for _, failure := range result.Failures {
					problems = append(problems, failure.Service+" of "+result.Workspace.Name+": "+failure.Message)
				}
			}
			return failed(label, problems)
		})
	})
	return nil
}
