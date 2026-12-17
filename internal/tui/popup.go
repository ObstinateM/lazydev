package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// popup is a box above the others. While one is open, only its own keys work.
// There are two kinds: menu to choose one thing, and message to say or to ask
// something.
type popup interface {
	keys(m *model) []binding
	// draw returns a box with at most height lines inside.
	draw(m *model, width, height int) box
	// click is told the line inside the box.
	click(m *model, line int) tea.Cmd
	scroll(delta int)
}

func (m *model) open(p popup) { m.popups = append(m.popups, p) }

func (m *model) close(p popup) {
	m.popups = slices.DeleteFunc(m.popups, func(other popup) bool { return other == p })
}

// popup returns the one on top, or nil.
func (m *model) popup() popup {
	if len(m.popups) == 0 {
		return nil
	}
	return m.popups[len(m.popups)-1]
}

// place centers a popup, with about the width that LazyGit would give it.
func (m *model) place(p popup) (box, rect) {
	width := min(m.width-4, max(60, 4*m.width/7))
	b := p.draw(m, width-2, m.height-5)
	height := len(b.lines) + 2
	whole := height
	if b.input != nil {
		height += inputHeight
	}
	if b.input != nil || b.room {
		whole += inputHeight
	}
	return b, rect{(m.width - width) / 2, (m.height - whole) / 2, width, height}
}
