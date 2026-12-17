package tui

import tea "charm.land/bubbletea/v2"

// openHelp lists the keys in use in the focused box. Choosing one does the same
// as pressing it.
func (m *model) openHelp() tea.Cmd {
	var items []menuItem
	for _, s := range m.sections() {
		for _, b := range s.bindings {
			label, _ := m.labelOf(b)
			items = append(items, menuItem{
				section: s.title, key: keyNames(b.keys), label: label, off: m.why(b),
				run: func(m *model) tea.Cmd { return m.use(b) },
			})
		}
	}
	return m.openMenu("Keybindings", items)
}
