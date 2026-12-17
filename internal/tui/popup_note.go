package tui

import (
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"
)

// note is a text about an item of a menu. The one of the selected item is shown
// below the list.
type note struct {
	title string
	rows  []row
}

// notes are the state of that part of the menu.
type notes struct {
	// about is the id of the item that the offset belongs to.
	about  string
	offset int
	// list is how many lines the items took, and visible how many rows the note.
	list, visible int
}

// longest is the number of rows of the longest note, or 0 without any.
func (p *menu) longest() int {
	rows := 0
	for _, item := range p.items {
		if item.note != nil {
			rows = max(rows, len(item.note.rows))
		}
	}
	return rows
}

// share divides the height between the items and the notes. The box keeps its
// height whatever the selected item is.
func (p *menu) share(items, height int) (list, below int) {
	longest := p.longest()
	if longest == 0 {
		return height, 0
	}
	// The note comes after an empty line and a title.
	list, below = items, longest+2
	if list+below > height {
		list = max(min(items, height/2), height-below)
		below = max(0, height-list)
	}
	return list, below
}

// drawNote returns the note of the selected item, on exactly this many lines.
func (p *menu) drawNote(t theme, width, height int) []string {
	if height == 0 {
		return nil
	}
	if p.notes.about != p.list.selected {
		p.notes.about, p.notes.offset = p.list.selected, 0
	}
	item := p.selected()
	if item == nil || item.note == nil {
		return make([]string, height)
	}
	lines := make([]string, 0, height)
	if height >= p.longest()+2 {
		lines = append(lines, "")
	}
	rows := item.note.rows
	visible := max(0, height-len(lines)-1)
	p.notes.visible = visible
	p.notes.offset = max(0, min(p.notes.offset, len(rows)-visible))
	first, last := p.notes.offset, min(len(rows), p.notes.offset+visible)

	title := row{left: []span{{"─── " + item.note.title, t.active}}}
	if len(rows) > visible {
		title.right = []span{{fmt.Sprintf("J/K: %d-%d of %d", first+1, last, len(rows)), t.muted}}
	}
	lines = append(lines, title.draw(t, width, 0, mark{}))
	for _, r := range rows[first:last] {
		lines = append(lines, r.draw(t, width, 0, mark{}))
	}
	return append(lines, make([]string, max(0, height-len(lines)))...)
}

// noteKeys scroll the note when it is longer than its place.
func (p *menu) noteKeys() []binding {
	if p.longest() == 0 {
		return nil
	}
	scroll := func(direction int) func(*model) tea.Cmd {
		return func(*model) tea.Cmd {
			p.notes.offset += direction * max(1, p.notes.visible/2)
			return nil
		}
	}
	return []binding{
		{keys: []string{"J", "ctrl+d"}, run: scroll(1)},
		{keys: []string{"K", "ctrl+u"}, run: scroll(-1)},
	}
}

// selected is the item that enter would choose, or nil.
func (p *menu) selected() *menuItem {
	index, err := strconv.Atoi(p.list.selected)
	if err != nil {
		return nil
	}
	return &p.items[index]
}
