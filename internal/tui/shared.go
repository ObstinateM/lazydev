package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
)

// byOrigin puts the rows of the services of each included file under a headline
// with its name. A row has no room for it, and the name of the service is worth
// more. The services of the workspace itself come first, without a headline.
func (m *model) byOrigin(ws api.Workspace, services []api.Service) []row {
	// Two files may have the same name, as two workspaces may.
	files := []api.Workspace{{ID: ws.File, Name: ws.Name, File: ws.File}}
	for _, service := range ws.Services {
		if !slices.ContainsFunc(files, func(file api.Workspace) bool { return file.ID == service.File }) {
			files = append(files, api.Workspace{ID: service.File, Name: service.Origin, File: service.File})
		}
	}
	ends := endings(files)
	var rows []row
	for _, file := range files {
		headline := file.File != ws.File
		for _, service := range services {
			if service.File != file.File {
				continue
			}
			if headline {
				headline = false
				left := []span{{"─── " + file.Name, m.theme.muted}}
				if end := ends[file.ID]; end != "" {
					left = append(left, span{" " + end, m.theme.muted})
				}
				rows = append(rows, row{left: left})
			}
			rows = append(rows, serviceRow(m.theme, ws, service))
		}
	}
	return rows
}

// here is the state of a service for this workspace, in words. A shared one may
// only run for others.
func here(ws api.Workspace, service api.Service) string {
	if ws.Uses(service) {
		return situation(service)
	}
	return string(service.State) + " for " + workspaceNames(service.UsedBy)
}

func workspaceNames(all []api.WorkspaceRef) string {
	list := make([]string, len(all))
	for i, ws := range all {
		list[i] = ws.Name
	}
	return strings.Join(list, ", ")
}

// left says which services an action left to other workspaces. Somebody who
// asked for one of them expects something else, so a popup explains why. After an
// action on the whole workspace, a remark is enough.
func left(label string, kept []api.Kept, named bool) update {
	if len(kept) == 0 {
		return nil
	}
	return func(m *model) tea.Cmd {
		if named {
			var lines []string
			for _, service := range kept {
				lines = append(lines, service.Service+" "+service.Message+".")
			}
			m.open(&message{title: label, text: strings.Join(lines, "\n")})
			return nil
		}
		m.notice = fmt.Sprintf("%d services are left to other workspaces", len(kept))
		if len(kept) == 1 {
			m.notice = kept[0].Service + " is left to " + workspaceNames(kept[0].UsedBy)
		}
		return nil
	}
}
