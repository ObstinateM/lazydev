package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// menu is the popup to choose one thing in a list.
type menu struct {
	title string
	items []menuItem
	list  list
	// filter is nil for a menu that the user cannot narrow.
	filter *filter
	notes  notes
}

type menuItem struct {
	// section is a headline. It is shown when it differs from the one of the
	// item before.
	section string
	// key is shown before the label, or "".
	key   string
	label string
	// details come after the label.
	details []span
	// filter is what the filter looks in, the label by default.
	filter string
	// current marks the choice that is in force. The menu opens on it.
	current bool
	// off says why the item cannot be chosen, "" when it can.
	off string
	// note is shown below the list while the item is selected, or nil.
	note *note
	run  func(m *model) tea.Cmd
}

// openMenu shows a menu with its current item selected, or the first one.
func (m *model) openMenu(title string, items []menuItem) tea.Cmd {
	p := &menu{title: title, items: items}
	p.list.selected = strconv.Itoa(max(0, p.current()))
	p.list.follow(p.rows(m.theme))
	m.open(p)
	return nil
}

// current is the index of the current item, or -1.
func (p *menu) current() int {
	return slices.IndexFunc(p.items, func(item menuItem) bool { return item.current })
}

func (p *menu) keys(*model) []binding {
	move := func(delta int) func(*model) tea.Cmd {
		return func(m *model) tea.Cmd {
			p.list.move(p.rows(m.theme), delta)
			return nil
		}
	}
	const page = 10
	return append([]binding{
		{keys: []string{"enter", "space"}, label: "Execute", hint: true, run: p.choose},
		{keys: []string{"esc"}, label: "Close/Cancel", hint: true, run: func(m *model) tea.Cmd {
			if p.filter != nil && p.filter.typing {
				p.endFilter(m)
				return nil
			}
			m.close(p)
			return nil
		}},
		{keys: []string{"j", "down"}, run: move(1)},
		{keys: []string{"k", "up"}, run: move(-1)},
		{keys: []string{".", "pgdown"}, run: move(page)},
		{keys: []string{",", "pgup"}, run: move(-page)},
		{keys: []string{">", "end"}, run: move(far)},
		{keys: []string{"<", "home"}, run: move(-far)},
	}, p.noteKeys()...)
}

func (p *menu) choose(m *model) tea.Cmd {
	item := p.selected()
	if item == nil {
		return nil
	}
	if item.off != "" {
		m.notice = "Disabled: " + item.off
		return nil
	}
	m.close(p)
	return item.run(m)
}

func (p *menu) rows(t theme) []row {
	width := 0
	for _, item := range p.items {
		width = max(width, lipgloss.Width(item.key))
	}
	var rows []row
	current := ""
	for i, item := range p.items {
		if !p.shows(item) {
			continue
		}
		if item.section != current {
			current = item.section
			if i > 0 {
				rows = append(rows, row{})
			}
			rows = append(rows, row{left: []span{{strings.Repeat(" ", width+1) + "─── " + current, t.active}}})
		}
		label := span{item.label, t.plain}
		if item.off != "" {
			label.style = label.style.Strikethrough(true)
		}
		left := []span{label}
		switch {
		case width > 0:
			left = []span{{strings.Repeat(" ", width-lipgloss.Width(item.key)) + item.key + " ", t.key}, label}
		case item.current:
			left = []span{{"* ", t.good}, label}
		case p.current() >= 0:
			left = []span{{"  ", t.plain}, label}
		}
		rows = append(rows, row{id: strconv.Itoa(i), left: append(left, item.details...)})
	}
	return rows
}

func (p *menu) draw(m *model, width, height int) box {
	rows := p.rows(m.theme)
	b := box{titles: []string{p.title}, focused: true, footer: p.list.footer(rows), total: len(rows)}
	if p.filter != nil {
		// The box keeps its place and its height while the filter changes.
		height -= inputHeight
		b.input, b.room = &p.filter.text, !p.filter.typing
		if b.room {
			b.hint, b.input = "(Type to filter)", nil
		}
	}
	height, below := p.share(len(rows), height)
	b.lines = p.list.draw(m.theme, rows, width, height, m.theme.selected)
	if below > 0 {
		p.notes.list, b.total = len(b.lines), 0 // the scroll bar would be as high as both
		b.lines = append(b.lines, p.drawNote(m.theme, width, below)...)
	}
	if p.filter != nil {
		b.lines = append(b.lines, make([]string, min(len(p.items), height)-len(b.lines))...)
	}
	b.offset = p.list.offset
	return b
}

// click selects an item, and a click on the selected one chooses it.
func (p *menu) click(m *model, line int) tea.Cmd {
	rows, index := p.rows(m.theme), p.list.at(line)
	if index >= len(rows) || rows[index].id == "" || p.longest() > 0 && line >= p.notes.list {
		return nil
	}
	if rows[index].id == p.list.selected {
		return p.choose(m)
	}
	p.list.choose(rows, index, 1)
	return nil
}

func (p *menu) scroll(delta int) {
	if p.longest() > 0 {
		p.notes.offset += delta
		return
	}
	p.list.scroll(delta)
}
