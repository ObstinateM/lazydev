package tui

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
)

// show replaces what is known about a workspace. A new one goes to the end until
// the daemon says where it belongs.
func (m *model) show(ws api.Workspace) {
	m.revision++
	same := func(other api.Workspace) bool { return other.ID == ws.ID }
	if i := slices.IndexFunc(m.workspaces, same); i >= 0 {
		m.workspaces[i] = ws
		return
	}
	m.workspaces = append(m.workspaces, ws)
}

// reorder takes the list of the daemon. A workspace that is not in it is gone.
func (m *model) reorder(order []string) {
	m.order = order
	m.workspaces = slices.DeleteFunc(m.workspaces, func(ws api.Workspace) bool { return !slices.Contains(order, ws.ID) })
}

// arrange puts the rows in the order of the daemon, except while the user moves
// among them: a row must not leave the cursor because it starts.
func (m *model) arrange() {
	if m.panel() == m.workspacesPanel {
		return
	}
	place := func(ws api.Workspace) int {
		if i := slices.Index(m.order, ws.ID); i >= 0 {
			return i
		}
		return len(m.order)
	}
	slices.SortStableFunc(m.workspaces, func(a, b api.Workspace) int { return place(a) - place(b) })
}

// location is where a workspace is, for a person: its folder, or its file when the
// name of the file says something.
func location(ws api.Workspace) string {
	dir, name := filepath.Split(ws.File)
	if strings.TrimSuffix(name, filepath.Ext(name)) == "lazydev" {
		return filepath.Clean(dir)
	}
	return ws.File
}

// endings returns what tells apart the workspaces that share a name, by id: the
// end of their path, as short as it can be.
func endings(all []api.Workspace) map[string]string {
	named := map[string][]api.Workspace{}
	for _, ws := range all {
		named[ws.Name] = append(named[ws.Name], ws)
	}
	ends := map[string]string{}
	for _, same := range named {
		if len(same) < 2 {
			continue
		}
		// A single part would often repeat the name.
		for length := 2; ; length++ {
			seen, longest := map[string]bool{}, true
			for _, ws := range same {
				path := strings.Split(location(ws), string(filepath.Separator))
				longest = longest && length >= len(path)
				ends[ws.ID] = filepath.Join(path[max(0, len(path)-length):]...)
				seen[ends[ws.ID]] = true
			}
			if len(seen) == len(same) || longest {
				break
			}
		}
	}
	return ends
}
