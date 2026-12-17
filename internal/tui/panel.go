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
	// views are what the panel can show, one at a time, see view. A panel
	// without tabs has one.
	views []*view
	shown int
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

	// list is the one of the shown view.
	list *list
}

func panelNumber(index int) string { return strconv.Itoa(index + 1) }

// drawPanel returns a panel of the left.
func (m *model) drawPanel(index int, area rect) string {
	p, t, b := m.panels[index], m.theme, m.sideBox(index)
	selected := mark{}
	switch {
	case b.focused:
		selected = t.selected
	case index == m.focus.side || p.steady:
		selected = t.parked
	}

	rows := m.withMarkSigns(p, p.rows(m))
	b.footer, b.total = p.list.footer(rows), len(rows)
	b.lines = p.list.draw(t, m.fade(rows), area.w-2, area.h-2, selected)
	b.offset = p.list.offset
	if len(rows) == 0 {
		b.lines = paragraph(t.muted, p.empty(m), area.w-2)
	}
	return b.draw(t, area)
}

// sideBox is the frame of a panel of the left, which the mouse uses too.
func (m *model) sideBox(index int) box {
	p := m.panels[index]
	return box{
		number: panelNumber(index), titles: m.viewTitles(p), open: p.shown,
		focused: index == m.focus.side && !m.focus.main && m.popup() == nil,
	}
}

func (p *panel) rows(m *model) []row   { return p.views[p.shown].rows(m) }
func (p *panel) empty(m *model) string { return p.views[p.shown].empty(m) }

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
