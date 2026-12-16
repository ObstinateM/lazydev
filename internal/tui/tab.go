package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// tab is one thing that the main panel can show about the selected row. Each
// one has its own file, and the panels say which ones they offer.
type tab interface {
	title() string
	// keys work while the main panel has the focus.
	keys() []binding
	// draw returns what is visible in an area of this size.
	draw(m *model, width, height int) content
	// scroll moves by this number of lines, down when it is positive. It may go
	// too far: draw brings it back.
	scroll(m *model, delta int)
}

// content is the visible part of a longer text.
type content struct {
	lines         []string
	offset, total int
}

// page is a tab for a text that is made again at each drawing. A long or
// streamed content needs a tab of its own.
type page struct {
	name string
	text func(m *model, width int) []string

	offset int
	// about is what the offset belongs to. Another selection starts at the top.
	about string
}

func (p *page) title() string              { return p.name }
func (p *page) keys() []binding            { return nil }
func (p *page) scroll(_ *model, delta int) { p.offset += delta }

func (p *page) draw(m *model, width, height int) content {
	if about := m.panel().title + "/" + m.panel().list.selected; about != p.about {
		p.about, p.offset = about, 0
	}
	lines := p.text(m, width)
	p.offset = max(0, min(p.offset, len(lines)-height))
	return content{lines[p.offset:min(len(lines), p.offset+height)], p.offset, len(lines)}
}

// wrap cuts a text into lines that fit, between words when it can. Ansi also
// cuts after a hyphen, which would split paths and options for no reason.
func wrap(text string, width int) []string {
	const hyphen, unbreakable = "-", "\u2011"
	text = ansi.Wrap(strings.ReplaceAll(text, hyphen, unbreakable), max(1, width), "")
	return strings.Split(strings.ReplaceAll(text, unbreakable, hyphen), "\n")
}

// field is a line of a page: a name, then a value that wraps under itself.
func (t theme) field(name string, value span, width int) []string {
	const column = 16
	lines := wrap(value.text, width-column)
	for i, text := range lines {
		label := strings.Repeat(" ", column)
		if i == 0 {
			label = t.key.Render(name) + strings.Repeat(" ", column-lipgloss.Width(name))
		}
		lines[i] = label + value.style.Render(text)
	}
	return lines
}

// nothing is a page that has no content yet.
func (t theme) nothing(width int, title string, more ...string) []string {
	lines := wrap(title, width)
	for _, text := range more {
		for _, l := range wrap(text, width) {
			lines = append(lines, t.muted.Render(l))
		}
	}
	return lines
}

func (m *model) tab() tab { return m.panel().tabs[m.panel().open] }

func (m *model) tabKeys() []binding { return m.tab().keys() }

func (m *model) mainTitle() string { return m.tab().title() }

func (m *model) turnTab(step int) tea.Cmd {
	p := m.panel()
	p.open = (p.open + step + len(p.tabs)) % len(p.tabs)
	return nil
}

func (m *model) scrollMain(delta int) tea.Cmd {
	m.tab().scroll(m, delta)
	return nil
}

func (m *model) drawMain(area rect) string {
	b := m.mainBox()
	width, height := area.w-2, area.h-2
	if title, lines := m.trouble(width); title != "" {
		b.titles, b.lines = []string{title}, lines
		return b.draw(m.theme, area)
	}
	c := m.tab().draw(m, width, height)
	b.lines, b.offset, b.total = c.lines, c.offset, c.total
	return b.draw(m.theme, area)
}

func (m *model) mainBox() box {
	p := m.panel()
	b := box{number: "0", open: p.open, focused: m.focus.main && m.popup() == nil}
	for _, t := range p.tabs {
		b.titles = append(b.titles, t.title())
	}
	return b
}
