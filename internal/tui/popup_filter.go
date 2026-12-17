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

// typist is what takes the text that the user types: a popup or the prompt.
type typist interface {
	// typed tells whether the key was text. The others do what keys says.
	typed(m *model, key tea.KeyPressMsg) bool
	paste(m *model, text string)
}

// typist returns the one that is open, or nil.
func (m *model) typist() typist {
	if m.prompt != nil && m.popup() == nil {
		return m.prompt
	}
	t, _ := m.popup().(typist)
	return t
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
	name := key.String()
	bound := slices.ContainsFunc(p.keys(m), func(b binding) bool { return slices.Contains(b.keys, name) })
	if !p.filter.typing && (bound || key.Text == "") {
		return false
	}
	text, typed := typeIn(p.filter.text, key)
	if typed {
		p.narrow(m, text)
	}
	return typed
}

// typeIn changes a text as a key asks, and tells whether the key is one for
// this: a character, or one that deletes some.
func typeIn(text string, key tea.KeyPressMsg) (string, bool) {
	switch key.String() {
	case "space":
		return text + " ", true
	case "backspace":
		letters := []rune(text)
		return string(letters[:max(0, len(letters)-1)]), true
	case "ctrl+w", "alt+backspace":
		words := strings.TrimRightFunc(text, unicode.IsSpace)
		return words[:strings.LastIndexFunc(words, unicode.IsSpace)+1], true
	case "ctrl+u":
		return "", true
	}
	return text + key.Text, key.Text != ""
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
