package tui

import (
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// filter keeps the items of a menu that match what the user types. It works as
// the one of LazyGit: until the first letter, the keys that move keep moving.
type filter struct {
	// typing starts with the first letter, and then every letter is text.
	typing bool
	text   string
}

// typist is a popup that takes text.
type typist interface {
	// typed tells whether the key was text. The others do what keys says.
	typed(m *model, key tea.KeyPressMsg) bool
	paste(m *model, text string)
}

// openFilteredMenu shows a menu that the user can narrow by typing.
func (m *model) openFilteredMenu(title string, items []menuItem) tea.Cmd {
	m.openMenu(title, items)
	m.popup().(*menu).filter = &filter{}
	return nil
}

func (p *menu) typed(m *model, key tea.KeyPressMsg) bool {
	if p.filter == nil {
		return false
	}
	name, text := key.String(), key.Text
	if name == "space" {
		text = " "
	}
	bound := slices.ContainsFunc(p.keys(m), func(b binding) bool { return slices.Contains(b.keys, name) })
	letters := []rune(p.filter.text)
	switch {
	case text != "" && (p.filter.typing || !bound):
		p.narrow(m, p.filter.text+text)
	case !p.filter.typing:
		return false
	case name == "backspace":
		p.narrow(m, string(letters[:max(0, len(letters)-1)]))
	case name == "ctrl+w" || name == "alt+backspace":
		words := strings.TrimRightFunc(p.filter.text, unicode.IsSpace)
		p.narrow(m, words[:strings.LastIndexFunc(words, unicode.IsSpace)+1])
	case name == "ctrl+u":
		p.narrow(m, "")
	default:
		return false
	}
	return true
}

// paste takes the text on one line, whatever it has.
func (p *menu) paste(m *model, text string) {
	if text = strings.Join(strings.Fields(text), " "); p.filter != nil && text != "" {
		p.narrow(m, p.filter.text+text)
	}
}

// narrow changes the filter, and selects the first item that is left.
func (p *menu) narrow(m *model, text string) {
	*p.filter = filter{typing: true, text: text}
	p.list = list{}
	p.list.follow(p.rows(m.theme))
}

// endFilter shows every item again, and keeps the selected one.
func (p *menu) endFilter(m *model) {
	*p.filter = filter{}
	p.list.follow(p.rows(m.theme))
}

// shows tells whether an item matches: it has every word, in any order. Only a
// word with a capital letter has to match the case.
func (p *menu) shows(item menuItem) bool {
	if p.filter == nil {
		return true
	}
	text := item.filter
	if text == "" {
		text = item.label
	}
	for word := range strings.FieldsSeq(p.filter.text) {
		in := text
		if !strings.ContainsFunc(word, unicode.IsUpper) {
			in = strings.ToLower(in)
		}
		if !strings.Contains(in, word) {
			return false
		}
	}
	return true
}
