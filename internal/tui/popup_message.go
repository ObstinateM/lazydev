package tui

import tea "charm.land/bubbletea/v2"

// message is the popup that says something, or asks for a confirmation.
type message struct {
	title, text string
	// alert draws it as an error.
	alert bool
	// confirm makes it a question: enter runs it, and esc does not.
	confirm func(m *model) tea.Cmd
	offset  int
}

// ask opens a question. Nothing happens unless the user presses enter.
func (m *model) ask(title, text string, confirm func(m *model) tea.Cmd) *message {
	p := &message{title: title, text: text, confirm: confirm}
	m.open(p)
	return p
}

// alert opens an error.
func (m *model) alert(title, text string) {
	m.open(&message{title: title, text: text, alert: true})
}

func (p *message) keys(*model) []binding {
	dismiss := func(m *model) tea.Cmd { m.close(p); return nil }
	scroll := func(delta int) func(*model) tea.Cmd {
		return func(*model) tea.Cmd { p.scroll(delta); return nil }
	}
	keys := []binding{{keys: []string{"esc", "enter"}, label: "Close", hint: true, run: dismiss}}
	if p.confirm != nil {
		keys = []binding{
			{keys: []string{"enter"}, label: "Confirm", hint: true, run: func(m *model) tea.Cmd {
				m.close(p)
				return p.confirm(m)
			}},
			{keys: []string{"esc"}, label: "Close/Cancel", hint: true, run: dismiss},
		}
	}
	return append(keys,
		binding{keys: []string{"j", "down"}, run: scroll(1)},
		binding{keys: []string{"k", "up"}, run: scroll(-1)},
	)
}

func (p *message) draw(_ *model, width, height int) box {
	lines := wrap(p.text, width)
	p.offset = max(0, min(p.offset, len(lines)-height))
	return box{
		titles: []string{p.title}, focused: true, alert: p.alert,
		lines:  lines[p.offset:min(len(lines), p.offset+height)],
		offset: p.offset, total: len(lines),
	}
}

func (p *message) click(*model, int) tea.Cmd { return nil }
func (p *message) scroll(delta int)          { p.offset += delta }
