package tui

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/ObstinateM/lazydev/internal/api"
)

// openRecents lists the other workspaces, the last opened first. As in LazyGit,
// the first one is then the one that the user comes from.
func (m *model) openRecents() tea.Cmd {
	current, _ := m.workspace()
	others := slices.DeleteFunc(slices.Clone(m.workspaces), func(ws api.Workspace) bool { return ws.ID == current.ID })
	slices.SortStableFunc(others, func(a, b api.Workspace) int { return openedAt(b).Compare(openedAt(a)) })

	const most, cancel = 30, "Cancel"
	width := len(cancel)
	for _, ws := range others {
		width = min(most, max(width, lipgloss.Width(ws.Name)))
	}
	t := m.theme
	var items []menuItem
	for _, ws := range others {
		state, style := "stopped", t.muted
		switch {
		case ws.Active():
			state, style = "running", t.good
		case ws.Missing:
			state, style = "missing", t.bad
		case ws.Error != "":
			state, style = "invalid", t.bad
		}
		items = append(items, menuItem{
			label:   shorten(ws.Name, width) + strings.Repeat(" ", max(0, width-lipgloss.Width(ws.Name))),
			details: []span{{" " + state, style}, {" " + short(location(ws)), t.path}},
			filter:  ws.Name + " " + state + " " + ws.File,
			run:     func(m *model) tea.Cmd { return m.goTo(ws) },
		})
	}
	items = append(items, menuItem{label: cancel, run: func(*model) tea.Cmd { return nil }})
	return m.openFilteredMenu("Recent workspaces", items)
}

func openedAt(ws api.Workspace) time.Time {
	if ws.OpenedAt == nil {
		return time.Time{}
	}
	return *ws.OpenedAt
}

// goTo selects a workspace and opens it, which puts it at the top of the recent
// ones. One that has no services has nothing to show but its problem.
func (m *model) goTo(ws api.Workspace) tea.Cmd {
	m.workspacesPanel.list.selected = ws.ID
	m.jump(m.inside(ws))
	if m.link.state != online || ws.Missing {
		return nil
	}
	ctx, c := m.ctx, m.link.client
	return m.background("Opening "+ws.Name, func() update {
		_, err := c.Open(ctx, fileRequest(ws.File))
		var refused *api.Error
		if err == nil || errors.As(err, &refused) && refused.Code == api.CodeInvalidWorkspace {
			return nil
		}
		return func(m *model) tea.Cmd {
			m.alert("Error", err.Error())
			return nil
		}
	})
}

// shorten cuts the middle of a text, because the beginning and the end of a path
// both say something.
func shorten(text string, width int) string {
	letters := []rune(text)
	if lipgloss.Width(text) <= width {
		return text
	}
	for keep := min(len(letters), cmp.Or(width, 1)-1); keep > 0; keep-- {
		cut := string(letters[:keep/2]) + "…" + string(letters[len(letters)-(keep-keep/2):])
		if lipgloss.Width(cut) <= width {
			return cut
		}
	}
	return "…"
}
