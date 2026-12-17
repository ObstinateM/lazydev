package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// marks are the services that x picked in the workspace that the panels show,
// by name, whatever the panel that shows them. s, S, space and r act on them
// all with one request, so that the daemon starts what they need once and in
// order. They go when another workspace is shown.
type marks struct {
	workspace string
	names     map[string]bool
}

// follow forgets the marks of another workspace, and those of the services
// that left this one.
func (k *marks) follow(ws api.Workspace) {
	if ws.ID != k.workspace {
		k.workspace, k.names = ws.ID, nil
		return
	}
	for name := range k.names {
		if !slices.ContainsFunc(ws.Services, func(s api.Service) bool { return s.Name == name }) {
			delete(k.names, name)
		}
	}
}

// marked returns the marked services, in the order of the workspace.
func (m *model) marked() []api.Service {
	ws, _ := m.workspace()
	if ws.ID != m.marks.workspace {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(ws.Services), func(s api.Service) bool { return !m.marks.names[s.Name] })
}

// showsServices tells whether the panel lists services, which can be marked.
func (m *model) showsServices() bool { return m.panel() != m.workspacesPanel }

// withMarks adds the keys of the marks to those of the selected row. With marks,
// space and r act on them, and esc forgets them, so these come first.
func (m *model) withMarks(own []binding) []binding {
	if !m.showsServices() {
		return own
	}
	if len(m.marked()) == 0 {
		return slices.Concat(own, []binding{markKey(), startKey(false), stopKey(false)})
	}
	return slices.Concat(
		[]binding{toggleMarkedKey(), stopKey(true), restartMarkedKey(), markKey(), clearMarksKey()},
		own, []binding{startKey(true)},
	)
}

func markKey() binding {
	return binding{
		keys: []string{"x"}, label: "Mark or unmark", hint: true,
		now: func(m *model) string {
			service, found := m.service()
			switch {
			case !found:
				return ""
			case slices.ContainsFunc(m.marked(), func(s api.Service) bool { return s.ID == service.ID }):
				return "Unmark"
			}
			return "Mark"
		},
		off: func(m *model) string {
			if m.onAll() {
				return "x marks a service, select one"
			}
			if _, found := m.service(); !found {
				return "no service is selected"
			}
			return ""
		},
		run: (*model).toggleMark,
	}
}

func clearMarksKey() binding {
	return binding{
		keys: []string{"esc"}, label: "Clear the marks", hint: true,
		run: func(m *model) tea.Cmd {
			m.marks.names = nil
			return nil
		},
	}
}

// startKey and stopKey act on the marks, or else on the selected row, which may
// stand for every service.
func startKey(marks bool) binding {
	b := binding{keys: []string{"s"}, label: "Start the marks", off: (*model).noStartChosen, run: (*model).startChosen}
	if !marks {
		b.label, b.now = "Start", allRowLabel("Start all")
	}
	return b
}

func stopKey(marks bool) binding {
	b := binding{
		keys: []string{"S"}, label: "Stop the marks", hint: true,
		// space says what it does with the marks. S is worth a hint when space
		// starts them, and some of them run.
		now: func(m *model) string {
			ws, _ := m.workspace()
			if marked := m.marked(); slices.ContainsFunc(marked, startable(ws)) && slices.ContainsFunc(marked, stoppable) {
				return "Stop the marks"
			}
			return ""
		},
		off: (*model).noStopChosen, run: (*model).stopChosen,
	}
	if !marks {
		b.label, b.hint, b.now = "Stop", false, allRowLabel("Stop all")
	}
	return b
}

// allRowLabel gives another label on the row of all the services.
func allRowLabel(label string) func(m *model) string {
	return func(m *model) string {
		if m.onAll() {
			return label
		}
		return ""
	}
}

// toggleMarkedKey starts the marks when one of them is stopped, and stops them
// otherwise.
func toggleMarkedKey() binding {
	return binding{
		keys: []string{"space"}, label: "Start or stop the marked services", hint: true,
		now: func(m *model) string {
			marked := m.marked()
			if m.stopsMarked() {
				return fmt.Sprintf("Stop %d marked", len(marked))
			}
			return fmt.Sprintf("Start %d marked", len(marked))
		},
		off: func(m *model) string {
			ws, _ := m.workspace()
			if marked := m.marked(); !slices.ContainsFunc(marked, startable(ws)) && !slices.ContainsFunc(marked, stoppable) {
				return cmp.Or(m.away(), "the marked services are remote or off, m chooses another mode")
			}
			return m.away()
		},
		run: func(m *model) tea.Cmd {
			if m.stopsMarked() {
				return m.stopChosen()
			}
			return m.startChosen()
		},
	}
}

func restartMarkedKey() binding {
	return binding{
		keys: []string{"r"}, label: "Restart the marks", hint: true,
		off: func(m *model) string {
			if !slices.ContainsFunc(m.marked(), func(s api.Service) bool { return elsewhere(s) == "" }) {
				return cmp.Or(m.away(), "the marked services are remote or off, m chooses another mode")
			}
			return m.away()
		},
		run: func(m *model) tea.Cmd {
			marked := m.marked()
			return m.act("Restarting "+named(marked), fresh((*client.Client).Restart), names(marked)...)
		},
	}
}

// startAllKey and stopAllKey do what lazydev up and lazydev down do, from any
// panel.
var startAllKey = binding{
	keys: []string{"a"}, label: "Start all",
	off: func(m *model) string { return cmp.Or(m.away(), m.noStart()) },
	run: func(m *model) tea.Cmd {
		ws, _ := m.workspace()
		return m.act("Starting "+ws.Name, fresh((*client.Client).Up))
	},
}

var stopAllKey = binding{
	keys: []string{"A"}, label: "Stop all",
	off: func(m *model) string { return cmp.Or(m.noWorkspace(), m.idle()) },
	run: func(m *model) tea.Cmd {
		ws, _ := m.workspace()
		return m.act("Stopping "+ws.Name, (*client.Client).Down)
	},
}

// idle is why the workspace has nothing to stop, or "".
func (m *model) idle() string {
	if ws, _ := m.workspace(); !ws.Active() {
		return "nothing runs in " + ws.Name
	}
	return ""
}

func (m *model) toggleMark() tea.Cmd {
	ws, _ := m.workspace()
	service, _ := m.service()
	m.marks.follow(ws)
	if m.marks.names == nil {
		m.marks.names = map[string]bool{}
	}
	if m.marks.names[service.Name] {
		delete(m.marks.names, service.Name)
	} else {
		m.marks.names[service.Name] = true
	}
	return nil
}

// chosen returns the services that s and S act on: the marks, or else the
// selected service. whole tells that the selected row stands for every service.
func (m *model) chosen() (services []api.Service, whole bool) {
	if marked := m.marked(); len(marked) > 0 {
		return marked, false
	}
	if m.onAll() {
		return nil, true
	}
	if service, found := m.service(); found {
		return []api.Service{service}, false
	}
	return nil, false
}

// startable tells whether a start would change something for a service: it does
// not run for the workspace, and it is on this machine.
func startable(ws api.Workspace) func(api.Service) bool {
	return func(s api.Service) bool { return elsewhere(s) == "" && !(s.State.Active() && ws.Uses(s)) }
}

func stoppable(s api.Service) bool { return s.State.Active() }

// stopsMarked tells whether space stops the marks: none of them is left to start.
func (m *model) stopsMarked() bool {
	ws, _ := m.workspace()
	marked := m.marked()
	return !slices.ContainsFunc(marked, startable(ws)) && slices.ContainsFunc(marked, stoppable)
}

func (m *model) noStartChosen() string {
	if reason := m.away(); reason != "" {
		return reason
	}
	ws, _ := m.workspace()
	services, whole := m.chosen()
	switch {
	case whole:
		return m.noStart()
	case len(services) == 0:
		return "no service is selected"
	case slices.ContainsFunc(services, startable(ws)):
		return ""
	case len(services) == 1 && services[0].State == api.StateStopping:
		return services[0].Name + " is stopping"
	case len(services) == 1:
		return cmp.Or(elsewhere(services[0]), services[0].Name+" runs already")
	}
	return "the marked services run already, or are not on this machine"
}

func (m *model) noStopChosen() string {
	if reason := m.away(); reason != "" {
		return reason
	}
	services, whole := m.chosen()
	switch {
	case whole:
		return cmp.Or(m.noServices(), m.idle())
	case len(services) == 0:
		return "no service is selected"
	case slices.ContainsFunc(services, stoppable):
		return ""
	case len(services) == 1:
		return services[0].Name + " does not run"
	}
	return "none of the marked services runs"
}

func (m *model) startChosen() tea.Cmd {
	ws, _ := m.workspace()
	services, whole := m.chosen()
	if whole {
		return m.act("Starting "+ws.Name, fresh((*client.Client).Up))
	}
	return m.act("Starting "+named(services), fresh((*client.Client).Up), names(services)...)
}

func (m *model) stopChosen() tea.Cmd {
	ws, _ := m.workspace()
	services, whole := m.chosen()
	if whole {
		return m.act("Stopping "+ws.Name, (*client.Client).Down)
	}
	return m.act("Stopping "+named(services), (*client.Client).Down, names(services)...)
}

func names(services []api.Service) []string {
	names := make([]string, len(services))
	for i, service := range services {
		names[i] = service.Name
	}
	return names
}

// named writes the services for the bottom line, which has little room.
func named(services []api.Service) string {
	if len(services) > 3 {
		return fmt.Sprintf("%d services", len(services))
	}
	return strings.Join(names(services), ", ")
}

// withMarkSigns makes room for a sign before each row of a panel of services,
// while some are marked.
func (m *model) withMarkSigns(p *panel, rows []row) []row {
	marked := m.marked()
	if p == m.workspacesPanel || len(marked) == 0 {
		return rows
	}
	for i, r := range rows {
		sign := span{" ", m.theme.plain}
		if slices.ContainsFunc(marked, func(s api.Service) bool { return s.ID == r.id }) {
			sign = span{markSign, m.theme.marked}
		}
		rows[i].left = append([]span{sign}, r.left...)
	}
	return rows
}

// markSign stands before a marked service. The colour does not reach
// everybody, and the selected row has none.
const markSign = "▌"
