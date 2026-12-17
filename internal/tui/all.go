package tui

// allServices is the id of the row that stands for every service and database
// of the workspace. No service can have this name.
const allServices = "*"

// withAll puts this row before those of the services, unless there is nothing
// to bring together.
func (m *model) withAll(rows []row) []row {
	if ws, _ := m.workspace(); len(ws.Services) == 0 {
		return rows
	}
	return append([]row{{id: allServices, left: []span{{"≡", m.theme.plain}, {" All", m.theme.plain}}}}, rows...)
}

func (m *model) onAll() bool { return m.panel().list.selected == allServices }

// rowKeys are those of the selected row. On the row of all the services, the
// same keys act on the whole workspace.
func (m *model) rowKeys() []binding {
	if !m.onAll() {
		return m.panel().keys
	}
	own := func(what string) func(*model) string {
		return func(*model) string { return "each service has its own " + what + ", select one" }
	}
	return []binding{
		toggleAllKey(),
		{keys: []string{"r"}, label: "Restart all", off: (*model).noWorkspace, run: (*model).restartAll},
		{keys: []string{"m"}, label: "Mode", off: own("mode")},
		{keys: []string{"c"}, label: "Config", off: own("config")},
	}
}

// allInfo is the Info tab of the row: the workspace, then a line per service.
// The databases of a file come after its other services, under the same headline.
func (m *model) allInfo(width int) []string {
	lines := append(workspaceTab().(*page).text(m, width), "")
	ws, _ := m.workspace()
	rows := m.byOrigin(ws, append(servicesOf(ws, false), servicesOf(ws, true)...))
	return append(lines, (&list{free: true, index: -1}).draw(m.theme, rows, min(width, 60), len(rows), mark{})...)
}

// allConfig is its Config tab.
func (m *model) allConfig(width int) []string {
	return m.theme.nothing(width, "Each service has its own configuration.", "", "Select one to see what it receives.")
}
