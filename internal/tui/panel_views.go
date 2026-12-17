package tui

import tea "charm.land/bubbletea/v2"

// view is one thing that a panel of the left can show, as the tabs of a panel in
// LazyGit: Apps, Infra and Tasks in Services. Each one has its own rows and its
// own selection. "[" and "]" switch them while the panel has the focus, and the
// title of the panel has their names.
type view struct {
	name string
	rows func(m *model) []row
	// empty is shown when there are no rows.
	empty func(m *model) string
	// keys act on the selected row, after those of the panel.
	keys []binding
	// alert is what the title says while the view is hidden, such as a failure,
	// or nothing.
	alert func(m *model) span

	list list
}

// show changes the view of a panel. The others keep their selection.
func (p *panel) show(index int) {
	p.shown = index
	p.list = &p.views[index].list
}

// turnView shows the previous or the next view of the focused panel.
func (m *model) turnView(step int) tea.Cmd {
	p := m.panel()
	p.show((p.shown + step + len(p.views)) % len(p.views))
	return nil
}

// viewKeys switch the views of the focused panel, when it has several. They
// take "[" and "]" from the tabs of the main panel.
func (m *model) viewKeys() []binding {
	if len(m.panel().views) < 2 {
		return nil
	}
	return []binding{
		{keys: []string{"]"}, label: "Next tab", run: func(m *model) tea.Cmd { return m.turnView(1) }},
		{keys: []string{"["}, label: "Previous tab", run: func(m *model) tea.Cmd { return m.turnView(-1) }},
	}
}

// viewTitles are the names of the views, or the title of a panel that has only
// one. A hidden view tells what went wrong in it, so that nothing fails out of
// sight.
func (m *model) viewTitles(p *panel) []string {
	if len(p.views) < 2 {
		return []string{p.title}
	}
	titles := make([]string, len(p.views))
	for i, v := range p.views {
		titles[i] = v.name
		if i == p.shown || v.alert == nil {
			continue
		}
		if alert := v.alert(m); alert.text != "" {
			titles[i] += " " + alert.style.Render(alert.text)
		}
	}
	return titles
}
