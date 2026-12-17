package tui

import (
	"cmp"
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ObstinateM/lazydev/internal/api"
)

// workspacesPanel lists the workspaces of the daemon. The other panels show the
// content of the selected one.
func workspacesPanel() *panel {
	return &panel{
		title:  "Workspaces",
		weight: 1,
		rows: func(m *model) []row {
			rows, ends := make([]row, len(m.workspaces)), endings(m.workspaces)
			for i, ws := range m.workspaces {
				rows[i] = workspaceRow(m.theme, ws, ends[ws.ID])
			}
			return rows
		},
		empty: func(*model) string { return "No workspace yet" },
		keys:  workspaceKeys(),
		enter: binding{
			keys: []string{"enter"}, label: "Go to its services", hint: true,
			now: unless((*model).noServices, "Go to its services"),
			run: func(m *model) tea.Cmd {
				ws, _ := m.workspace()
				return m.goIn(m.inside(ws))
			},
		},
		tabs:   []tab{workspaceTab()},
		steady: true,
	}
}

// workspaceKeys act on the whole selected workspace.
func workspaceKeys() []binding {
	return []binding{
		toggleAllKey(),
		{
			keys: []string{"d"}, label: "Remove from the list", hint: true,
			now: (*model).forgetLabel, off: (*model).noForget, run: (*model).forget,
		},
		{keys: []string{"S"}, label: "Stop every workspace", off: (*model).noDownAll, run: (*model).downAll},
	}
}

func toggleAllKey() binding {
	return binding{
		keys: []string{"space"}, label: "Start/stop all", hint: true,
		now: (*model).toggleAllLabel, off: (*model).noToggleAll, run: (*model).toggleAll,
	}
}

// inside is the panel to go to from a workspace: the databases when it has
// nothing else, and the workspaces when it has nothing at all.
func (m *model) inside(ws api.Workspace) focus {
	side := slices.Index(m.panels, m.workspacesPanel)
	switch {
	case len(ws.Services) == 0:
		return focus{side: side}
	case !slices.ContainsFunc(ws.Services, func(s api.Service) bool { return s.Image == "" }):
		return focus{side: side + 2}
	}
	return focus{side: side + 1}
}

// workspaceRow shows where the workspace is only when its name is not enough.
func workspaceRow(t theme, ws api.Workspace, ending string) row {
	up, total := ws.Count()
	symbol, count := t.state(api.StateStopped), span{fmt.Sprintf("%d/%d", up, total), t.muted}
	switch {
	case up > 0:
		symbol, count.style = t.state(api.StateRunning), t.plain
	case ws.Active():
		symbol = t.state(api.StateStarting)
	}
	switch {
	case ws.Missing:
		count = span{"missing", t.bad}
	case ws.Error != "":
		count = span{"invalid file", t.bad}
	}
	right := []span{count}
	if warnings := len(ws.Warnings) + len(ws.GitWarnings); warnings == 1 {
		right = append(right, span{", 1 warning", t.busy})
	} else if warnings > 1 {
		right = append(right, span{fmt.Sprintf(", %d warnings", warnings), t.busy})
	}
	r := row{id: ws.ID, left: []span{symbol, {" " + ws.Name, t.plain}}, right: right}
	if ending != "" {
		r.left = append(r.left, span{" " + ending, t.muted})
	}
	if ws.Preset != "" {
		name := t.preset(ws)
		r.tag, r.brief, r.rather = []span{name}, []span{name}, true
		if ws.PresetModified { // the star must stay
			r.brief = []span{{ansi.Truncate(ws.Preset, leastTag-1, "…") + "*", name.style}}
		}
	}
	return r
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
func (m *model) noWorkspace() string { return cmp.Or(m.away(), m.noServices()) }

// noServices is why nothing can be done with the services of the workspace,
// whatever the state of the daemon.
func (m *model) noServices() string {
	ws, found := m.workspace()
	switch {
	case !found:
		return "no workspace is selected"
	case ws.Missing:
		return missingFile
	case len(ws.Services) == 0:
		return "this workspace has no valid service"
	}
	return ""
}

func (m *model) noFile() string {
	ws, found := m.workspace()
	switch {
	case !found:
		return "no workspace is selected"
	case ws.Missing:
		return missingFile
	}
	return ""
}

const missingFile = "its file is missing"
