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

// watcher is a tab that has work of its own, such as loading what becomes
// visible. watch is called after each message, also for the tabs that are not
// open, so that they can stop.
type watcher interface {
	watch(m *model, open bool) tea.Cmd
}

// content is the visible part of a longer text.
type content struct {
	lines         []string
	offset, total int
	// note stands out in the bottom border.
	note span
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
	return content{lines: lines[p.offset:min(len(lines), p.offset+height)], offset: p.offset, total: len(lines)}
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
	return t.entry(name, value, 16, width)
}

// entry is a field whose values begin at another column. A name that is too
// long gets a line of its own.
func (t theme) entry(name string, value span, column, width int) []string {
	lines, space := wrap(value.text, width-column), strings.Repeat(" ", column)
	for i, text := range lines {
		lines[i] = space + value.style.Render(text)
	}
	if length := lipgloss.Width(name); length < column {
		lines[0] = t.key.Render(name) + strings.TrimPrefix(lines[0], space[:length])
		return lines
	}
	return append(paragraph(t.key, name, width), lines...)
}

// nothing is a page that has no content yet.
func (t theme) nothing(width int, title string, more ...string) []string {
	lines := wrap(title, width)
	for _, text := range more {
		lines = append(lines, paragraph(t.muted, text, width)...)
	}
	return lines
}

func paragraph(style lipgloss.Style, text string, width int) []string {
	lines := wrap(text, width)
	for i := range lines {
		lines[i] = style.Render(lines[i])
	}
	return lines
}

// tabs returns what the main panel offers, and the index of the open one. A
// problem takes the place of the tabs.
func (m *model) tabs() (tabs []tab, open int) {
	if title, _ := m.trouble(); title != "" {
		m.problem.name = title
		return []tab{&m.problem}, 0
	}
	return m.panel().tabs, m.panel().open
}

func (m *model) tab() tab {
	tabs, open := m.tabs()
	return tabs[open]
}

func (m *model) turnTab(step int) tea.Cmd {
	tabs, open := m.tabs()
	m.openTab((open + step + len(tabs)) % len(tabs))
	return nil
}

// openTab leaves the choice of the panel alone while a problem hides its tabs.
func (m *model) openTab(index int) {
	if title, _ := m.trouble(); title == "" {
		m.panel().open = index
	}
}

// watch lets the tabs do their work.
func (m *model) watch() tea.Cmd {
	var work []tea.Cmd
	for _, p := range m.panels {
		for _, t := range p.tabs {
			if w, ok := t.(watcher); ok {
				work = append(work, w.watch(m, t == m.tab()))
			}
		}
	}
	return tea.Batch(work...)
}

func (m *model) scrollMain(delta int) tea.Cmd {
	m.tab().scroll(m, delta)
	return nil
}

func (m *model) drawMain(area rect) string {
	b, c := m.mainBox(), m.tab().draw(m, area.w-2, area.h-2)
	b.lines, b.offset, b.total, b.note = c.lines, c.offset, c.total, c.note
	return b.draw(m.theme, area)
}

func (m *model) mainBox() box {
	tabs, open := m.tabs()
	b := box{number: "0", open: open, subject: m.fullTitle(), focused: m.focus.main && m.popup() == nil}
	for _, t := range tabs {
		b.titles = append(b.titles, t.title())
	}
	return b
}
