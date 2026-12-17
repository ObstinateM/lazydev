package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// alone tells whether the main panel takes the whole screen.
func (m *model) alone() bool { return m.focus.main && (m.full || m.zoom != zoomNone) }

// fullKeys are those of the main panel about the full screen. Inside, the keys
// that go from one panel to another go from one service to another, since there
// is no other panel to see.
func (m *model) fullKeys() []binding {
	resize := binding{keys: []string{"+", "_"}, label: "Full screen", run: (*model).toggleFull}
	if !m.alone() {
		resize.keys = []string{"enter", "+", "_"}
		return []binding{resize}
	}
	resize.label = "Leave the full screen"
	if m.panel().logs() == nil {
		return []binding{resize}
	}
	return []binding{
		{
			keys: []string{"left", "h", "shift+tab"}, label: "Previous service", hint: true,
			run: func(m *model) tea.Cmd { return m.turnService(-1) },
		},
		{
			keys: []string{"right", "l", "tab"}, label: "Next service", hint: true,
			run: func(m *model) tea.Cmd { return m.turnService(1) },
		},
		resize,
	}
}

func (m *model) toggleFull() tea.Cmd {
	if m.alone() {
		m.full, m.zoom = false, zoomNone
	} else {
		m.full = true
	}
	return nil
}

// place is a row of one of the views of a panel.
type place struct{ side, view, row int }

// places are the rows that have logs, through all the panels and their tabs,
// and the index of the current one. A headline has none.
func (m *model) places() (places []place, current int) {
	for side, p := range m.panels {
		if p.logs() == nil {
			continue
		}
		for v, view := range p.views {
			for i, r := range view.rows(m) {
				if r.id == "" {
					continue
				}
				if side == m.focus.side && v == p.shown && r.id == p.list.selected {
					current = len(places)
				}
				places = append(places, place{side, v, i})
			}
		}
	}
	return places, current
}

// turnService selects the previous or the next service. Esc then comes back to
// that one.
func (m *model) turnService(step int) tea.Cmd {
	places, current := m.places()
	if len(places) == 0 {
		return nil
	}
	next := places[(current+step+len(places))%len(places)]
	from, to := m.panel(), m.panels[next.side]
	to.show(next.view)
	to.list.choose(to.rows(m), next.row, 1)
	to.open = from.open
	for i, f := range m.back {
		if f.side == m.focus.side {
			m.back[i].side = next.side
		}
	}
	m.focus.side = next.side
	return nil
}

// fullTitle names what the main panel shows, when the list next to it cannot.
func (m *model) fullTitle() []span {
	p := m.panel()
	rows := p.rows(m)
	if !m.alone() || p.list.index >= len(rows) {
		return nil
	}
	footer := p.list.footer(rows)
	if p.logs() != nil {
		places, current := m.places()
		footer = position(current+1, len(places))
	}
	return append(slices.Clone(rows[p.list.index].left), span{"  " + footer, m.theme.muted})
}

// logs returns the tab with the logs of the selected row, or nil.
func (p *panel) logs() *logs {
	for _, t := range p.tabs {
		if l, ok := t.(*logs); ok {
			return l
		}
	}
	return nil
}
