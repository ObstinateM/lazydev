package tui

import tea "charm.land/bubbletea/v2"

// wheelStep is how many lines one notch of the wheel scrolls, as in LazyGit.
const wheelStep = 2

func (m *model) click(x, y int) tea.Cmd {
	m.notice, m.prompt = "", nil
	if p := m.popup(); p != nil {
		b, area := m.place(p)
		switch {
		case !area.contains(x, y):
			m.close(p)
		case y > area.y && y <= area.y+len(b.lines):
			return p.click(m, y-area.y-1)
		}
		return nil
	}
	l := m.layout()
	if l.main.contains(x, y) {
		if tab := m.mainBox().titleAt(x - l.main.x); y == l.main.y && tab >= 0 {
			m.openTab(tab)
		}
		return m.jump(focus{side: m.focus.side, main: true})
	}
	for i, area := range l.side {
		if !area.contains(x, y) {
			continue
		}
		p := m.panels[i]
		if view := m.sideBox(i).titleAt(x - area.x); y == area.y && view >= 0 {
			p.show(view)
		}
		list, rows := p.list, p.rows(m)
		if index := list.at(y - area.y - 1); y > area.y && y < area.y+area.h-1 && index < len(rows) {
			list.choose(rows, index, 1)
		}
		return m.jump(focus{side: i})
	}
	return nil
}

func (m *model) wheel(x, y int, button tea.MouseButton) tea.Cmd {
	delta := wheelStep
	switch button {
	case tea.MouseWheelUp:
		delta = -wheelStep
	case tea.MouseWheelDown:
	default:
		return nil
	}
	if p := m.popup(); p != nil {
		p.scroll(delta)
		return nil
	}
	l := m.layout()
	if l.main.contains(x, y) {
		return m.scrollMain(delta)
	}
	for i, area := range l.side {
		if area.contains(x, y) {
			m.panels[i].list.scroll(delta)
		}
	}
	return nil
}
