package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
)

// workspacesPanel lists the open workspaces. The other panels show the content
// of the selected one.
func workspacesPanel() *panel {
	return &panel{
		title:  "Workspaces",
		weight: 1,
		rows: func(m *model) []row {
			rows := make([]row, len(m.workspaces))
			for i, ws := range m.workspaces {
				rows[i] = workspaceRow(m.theme, ws)
			}
			return rows
		},
		empty: func(*model) string { return "No workspace" },
		enter: binding{
			keys: []string{"enter"}, label: "Go to its services", hint: true,
			run: func(m *model) tea.Cmd { return m.goIn(focus{side: m.focus.side + 1}) },
		},
		tabs:   []tab{workspaceTab()},
		steady: true,
	}
}

func workspaceRow(t theme, ws api.Workspace) row {
	// A task that succeeded counts too, and what has nothing to run here does
	// not, or the count could never be full.
	up, total := 0, 0
	for _, service := range ws.Services {
		switch service.State {
		case api.StateRemote, api.StateOff, api.StateSkipped:
			continue
		case api.StateRunning, api.StateDone:
			up++
		}
		total++
	}
	symbol, count := t.state(api.StateStopped), span{fmt.Sprintf("%d/%d", up, total), t.muted}
	if up > 0 {
		symbol, count.style = t.state(api.StateRunning), t.plain
	}
	if ws.Error != "" {
		count = span{"invalid file", t.bad}
	}
	right := []span{count}
	if warnings := len(ws.Warnings); warnings == 1 {
		right = append(right, span{", 1 warning", t.busy})
	} else if warnings > 1 {
		right = append(right, span{fmt.Sprintf(", %d warnings", warnings), t.busy})
	}
	return row{id: ws.ID, left: []span{symbol, {" " + ws.Name, t.plain}}, right: right}
}

// workspace returns the selected workspace, which every other panel is about.
func (m *model) workspace() (api.Workspace, bool) {
	for _, ws := range m.workspaces {
		if ws.ID == m.workspacesPanel.list.selected {
			return ws, true
		}
	}
	return api.Workspace{}, false
}

// noWorkspace is why an action on the whole workspace cannot run.
func (m *model) noWorkspace() string {
	if reason := m.away(); reason != "" {
		return reason
	}
	ws, found := m.workspace()
	switch {
	case !found:
		return "no workspace is open"
	case len(ws.Services) == 0:
		return "this workspace has no valid service"
	}
	return ""
}

func (m *model) noFile() string {
	if _, found := m.workspace(); !found {
		return "no workspace is open"
	}
	return ""
}
