package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// binding is one thing that the user can do with a key. The same entry answers
// the key, shows the hint in the bottom line and fills the "?" menu.
type binding struct {
	// keys are the names that Bubble Tea gives. The first is shown in hints.
	keys  []string
	label string
	// now replaces the label when it depends on the state. It returns "" when the
	// key is not worth a hint: the "?" menu then shows the label.
	now func(m *model) string
	// hint shows the binding in the bottom line too.
	hint bool
	// off says why the binding cannot be used now, "" when it can.
	off func(m *model) string
	run func(m *model) tea.Cmd
}

// section is a part of the "?" menu.
type section struct {
	title    string
	bindings []binding
}

// sections returns the keys in use now. When two bindings want the same one,
// the first has it, so that the hints and the menu only say what is true.
func (m *model) sections() []section {
	sections, taken := m.bindings(), map[string]bool{}
	for i, s := range sections {
		sections[i].bindings = nil
		for _, b := range s.bindings {
			b.keys = slices.DeleteFunc(slices.Clone(b.keys), func(key string) bool { return taken[key] })
			for _, key := range b.keys {
				taken[key] = true
			}
			if len(b.keys) > 0 {
				sections[i].bindings = append(sections[i].bindings, b)
			}
		}
	}
	return sections
}

// bindings are those of the focused box, the most specific first. A popup hides
// all but its own.
func (m *model) bindings() []section {
	if p := m.popup(); p != nil {
		return []section{{"", p.keys(m)}, {"", []binding{quitKey}}}
	}
	panel := m.panel()
	if m.focus.main {
		return []section{
			{m.tab().title(), slices.Concat(m.tab().keys(), m.fullKeys(), mainKeys)},
			{panel.title, m.withMarks(m.rowKeys())},
			{"Global", globalKeys()},
			{"Navigation", append(m.jumpKeys(), scrollKeys...)},
		}
	}
	local := slices.Clone(m.withMarks(m.rowKeys()))
	if panel.enter.run != nil {
		local = append(local, panel.enter)
	}
	if panel.logs() != nil {
		local = append(local, searchKey)
	}
	if c, shown := m.tab().(*config); shown {
		local = append(local, c.keys()...)
	}
	local = append(local, m.viewKeys()...)
	return []section{
		{panel.title, local},
		{"Global", globalKeys()},
		{"Navigation", append(m.jumpKeys(), listKeys...)},
	}
}

func (m *model) press(key string) tea.Cmd {
	m.notice = ""
	for _, s := range m.sections() {
		for _, b := range s.bindings {
			if slices.Contains(b.keys, key) {
				return m.use(b)
			}
		}
	}
	return nil
}

// use runs a binding, or says why it cannot.
func (m *model) use(b binding) tea.Cmd {
	if reason := m.why(b); reason != "" {
		m.notice = "Disabled: " + reason
		return nil
	}
	return b.run(m)
}

func (m *model) why(b binding) string {
	if b.off == nil {
		return ""
	}
	return b.off(m)
}

// labelOf returns what a binding does now, and whether the bottom line shows it.
func (m *model) labelOf(b binding) (label string, hint bool) {
	if b.now == nil {
		return b.label, b.hint
	}
	if label = b.now(m); label == "" {
		return b.label, false
	}
	return label, b.hint
}

// unless hides the hint of a key that has no use for the selected workspace.
func unless(off func(m *model) string, label string) func(m *model) string {
	return func(m *model) string {
		if off(m) != "" {
			return ""
		}
		return label
	}
}

var quitKey = binding{
	keys: []string{"q", "ctrl+c"}, label: "Quit, the services keep running",
	run: func(*model) tea.Cmd { return tea.Quit },
}

// globalKeys is a function because the "?" menu lists it too.
func globalKeys() []binding {
	return []binding{
		{
			keys: []string{"p"}, label: "Preset", hint: true, off: (*model).noPresets,
			now: unless((*model).noPresets, "Preset"), run: (*model).choosePreset,
		},
		{
			keys: []string{"R"}, label: "Restart all", hint: true, off: (*model).noWorkspace,
			now: unless((*model).noServices, "Restart all"), run: (*model).restartAll,
		},
		startAllKey, stopAllKey,
		{
			keys: []string{"e"}, label: "Edit file", hint: true, off: (*model).noFile,
			now: unless((*model).noFile, "Edit file"), run: (*model).edit,
		},
		{keys: []string{"ctrl+r"}, label: "Recent workspaces", off: (*model).away, run: (*model).openRecents},
		{keys: []string{"]"}, label: "Next tab", run: func(m *model) tea.Cmd { return m.turnTab(1) }},
		{keys: []string{"["}, label: "Previous tab", run: func(m *model) tea.Cmd { return m.turnTab(-1) }},
		{keys: []string{"+"}, label: "Next screen mode (half, full)", run: func(m *model) tea.Cmd { return m.enlarge(1) }},
		{keys: []string{"_"}, label: "Previous screen mode", run: func(m *model) tea.Cmd { return m.enlarge(-1) }},
		{keys: []string{"?"}, label: "Keybindings", hint: true, run: (*model).openHelp},
		quitKey,
	}
}

// jumpKeys go from one box to another.
func (m *model) jumpKeys() []binding {
	keys := []binding{
		{keys: []string{"l", "right", "tab"}, label: "Next panel", run: func(m *model) tea.Cmd { return m.turnPanel(1) }},
		{keys: []string{"h", "left", "shift+tab"}, label: "Previous panel", run: func(m *model) tea.Cmd { return m.turnPanel(-1) }},
	}
	for i, p := range m.panels {
		keys = append(keys, binding{
			keys: []string{panelNumber(i)}, label: "Go to " + p.title,
			run: func(m *model) tea.Cmd { return m.jump(focus{side: i}) },
		})
	}
	return append(keys, binding{
		keys: []string{"0"}, label: "Go to the main panel",
		run: func(m *model) tea.Cmd { return m.jump(focus{side: m.focus.side, main: true}) },
	})
}

// far is more than any content has, to reach an end.
const far = 1 << 30

// listKeys move in the panels of the left, and scroll the main one from there.
var listKeys = []binding{
	{keys: []string{"j", "down"}, label: "Next row", run: func(m *model) tea.Cmd { return m.moveRow(1) }},
	{keys: []string{"k", "up"}, label: "Previous row", run: func(m *model) tea.Cmd { return m.moveRow(-1) }},
	{keys: []string{"."}, label: "Next page", run: func(m *model) tea.Cmd { return m.moveRow(m.page()) }},
	{keys: []string{","}, label: "Previous page", run: func(m *model) tea.Cmd { return m.moveRow(-m.page()) }},
	{keys: []string{">", "end"}, label: "Last row", run: func(m *model) tea.Cmd { return m.moveRow(far) }},
	{keys: []string{"<", "home"}, label: "First row", run: func(m *model) tea.Cmd { return m.moveRow(-far) }},
	{keys: []string{"pgdown", "J", "ctrl+d"}, label: "Scroll the main panel down", run: func(m *model) tea.Cmd { return m.scrollMain(m.page() / 2) }},
	{keys: []string{"pgup", "K", "ctrl+u"}, label: "Scroll the main panel up", run: func(m *model) tea.Cmd { return m.scrollMain(-m.page() / 2) }},
}

// mainKeys are those of the main panel, whatever its tab.
var mainKeys = []binding{
	{keys: []string{"esc"}, label: "Back", hint: true, run: (*model).leave},
}

// scrollKeys move in the main panel when it has the focus.
var scrollKeys = []binding{
	{keys: []string{"j", "down"}, label: "Scroll down", run: func(m *model) tea.Cmd { return m.scrollMain(1) }},
	{keys: []string{"k", "up"}, label: "Scroll up", run: func(m *model) tea.Cmd { return m.scrollMain(-1) }},
	{keys: []string{".", "pgdown", "J", "ctrl+d"}, label: "Next page", run: func(m *model) tea.Cmd { return m.scrollMain(m.page()) }},
	{keys: []string{",", "pgup", "K", "ctrl+u"}, label: "Previous page", run: func(m *model) tea.Cmd { return m.scrollMain(-m.page()) }},
	{keys: []string{">", "end"}, label: "Bottom", run: func(m *model) tea.Cmd { return m.scrollMain(far) }},
	{keys: []string{"<", "home"}, label: "Top", run: func(m *model) tea.Cmd { return m.scrollMain(-far) }},
}

// keyName writes a key as LazyGit does: a character as it is, the others
// between brackets.
func keyName(key string) string {
	if len([]rune(key)) == 1 {
		return key
	}
	return "<" + key + ">"
}

func keyNames(keys []string) string {
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = keyName(key)
	}
	return strings.Join(names, ", ")
}

// drawHints draws the bottom line: what happens now, the hints, and the
// version. When the hints are too long, the last one stays, because it leads
// to all the others.
func (m *model) drawHints(width int) string {
	if m.prompt != nil {
		return m.prompt.draw(m.theme, width)
	}
	status, version := m.status(), m.options.Version
	if status.text != "" {
		status.text += " "
	}
	room := width - lipgloss.Width(status.text) - lipgloss.Width(version) - 1

	var hints []string
	for _, s := range m.sections() {
		for _, b := range s.bindings {
			if label, hint := m.labelOf(b); hint {
				hints = append(hints, label+": "+keyName(b.keys[0]))
			}
		}
	}
	const separator = " | "
	text := strings.Join(hints, separator)
	for count := len(hints) - 2; count >= 0 && lipgloss.Width(text) > room; count-- {
		shorter := append(slices.Clone(hints[:count]), "…", hints[len(hints)-1])
		text = strings.Join(shorter, separator)
	}
	return row{
		left:  []span{status, {text, m.theme.hint}},
		right: []span{{version, m.theme.plain}},
	}.draw(m.theme, width, 0, mark{})
}
