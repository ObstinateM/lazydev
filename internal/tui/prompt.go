package tui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// prompt is the line where the user types a text. As in LazyGit it takes the
// place of the hints, so that it hides nothing of what the text is about.
type prompt struct {
	label, text string
	// done gets the text, which is not empty.
	done func(m *model, text string)
}

// typed takes every key, so that none of them does something else meanwhile.
func (p *prompt) typed(m *model, key tea.KeyPressMsg) bool {
	switch key.String() {
	case "enter":
		m.prompt = nil
		if p.text != "" {
			p.done(m, p.text)
		}
	case "esc", "ctrl+c":
		m.prompt = nil
	default:
		p.text, _ = typeIn(p.text, key)
	}
	return true
}

// paste takes the first line of a text, because a line of the logs has no other.
func (p *prompt) paste(_ *model, text string) {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	p.text += strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
}

func (p *prompt) draw(t theme, width int) string {
	// The end of a long text is what the user is typing.
	text, room := []rune(p.text), width-lipgloss.Width(p.label)-1
	for len(text) > 0 && lipgloss.Width(string(text)) > room {
		text = text[1:]
	}
	r := row{left: []span{{p.label, t.hint}, {string(text), t.plain}, {" ", t.plain.Reverse(true)}}}
	if keys := "Confirm: <enter> | Cancel: <esc>"; lipgloss.Width(string(text))+len(keys) < room {
		r.right = []span{{keys, t.hint}}
	}
	return r.draw(t, width, 0, mark{})
}
