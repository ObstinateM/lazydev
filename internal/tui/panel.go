package tui

import (
	"strconv"

	tea "charm.land/bubbletea/v2"
)

// panel is a numbered box on the left. Each one is described by a function in
// its own file, and newModel lists them.
//
// The rows of the panels that show services have the id of the service: this is
// how the tabs know what to show.
type panel struct {
	title string
	// weight is the part of the height that the panel takes.
	weight int
	rows   func(m *model) []row
	// empty is shown when there are no rows.
	empty func(m *model) string
	// keys act on the selected row. They also work from the main panel, which
	// shows that row.
	keys []binding
	// enter goes into the selected row.
	enter binding
	// tabs are what the main panel can show about the selected row.
	tabs []tab
	open int
	// steady keeps the selected row marked when the focus is elsewhere, for a
	// panel that decides what the others show.
	steady bool

	list list
}

func panelNumber(index int) string { return strconv.Itoa(index + 1) }

// drawPanel returns a panel of the left.
func (m *model) drawPanel(index int, area rect) string {
	p, t := m.panels[index], m.theme
	focused := index == m.focus.side && !m.focus.main && m.popup() == nil
	selected := mark{}
	switch {
	case focused:
		selected = t.selected
	case index == m.focus.side || p.steady:
		selected = t.parked
	}

	rows := m.withMarkSigns(p, p.rows(m))
	b := box{
		number: panelNumber(index), titles: []string{p.title}, focused: focused,
		footer: p.list.footer(rows), total: len(rows),
	}
	b.lines = p.list.draw(t, m.fade(rows), area.w-2, area.h-2, selected)
	b.offset = p.list.offset
	if len(rows) == 0 {
		b.lines = []string{t.muted.Render(p.empty(m))}
	}
	return b.draw(t, area)
}

// fade mutes the rows while the daemon is away: they show the last known
// state, which may be wrong by now.
func (m *model) fade(rows []row) []row {
	if m.link.state == online {
		return rows
	}
	for _, r := range rows {
		for _, spans := range [][]span{r.left, r.tag, r.brief, r.right} {
			for i := range spans {
				spans[i].style = m.theme.muted
			}
		}
	}
	return rows
}

func (m *model) moveRow(delta int) tea.Cmd {
	p := m.panel()
	p.list.move(p.rows(m), delta)
	return nil
}

// page is how many rows the focused box shows.
func (m *model) page() int {
	l := m.layout()
	if m.focus.main {
		return max(1, l.main.h-2)
	}
	return max(1, l.side[m.focus.side].h-2)
}
