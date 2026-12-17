package tui

import (
	"fmt"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
)

// workspaceTab describes the selected workspace.
func workspaceTab() tab {
	return &page{name: "Info", text: func(m *model, width int) []string {
		ws, found := m.workspace()
		if !found {
			return m.theme.nothing(width, "Nothing is selected.")
		}
		t := m.theme
		var lines []string
		add := func(name string, value span) { lines = append(lines, t.field(name, value, width)...) }
		add("Name", span{ws.Name, t.strong})
		add("File", span{short(ws.File), t.plain})
		add("Services", span{summary(ws.Services), t.plain})
		opened := ""
		if ws.OpenedAt != nil {
			opened = ws.OpenedAt.Local().Format("2006-01-02 15:04")
		}
		add("Last opened", t.optional(opened))
		for _, warning := range ws.Warnings {
			add("Warning", span{warning, t.busy})
		}
		switch {
		case ws.Missing:
			lines = append(lines, "")
			lines = append(lines, paragraph(t.bad, "The file is gone. Only what still runs is left.", width)...)
		case ws.Error != "":
			lines = append(lines, "")
			lines = append(lines, paragraph(t.bad, "The file is invalid, so this is its last valid version:", width)...)
			lines = append(lines, "")
			lines = append(lines, wrap(ws.Error, width)...)
		}
		return lines
	}}
}

// summary counts the services by state, in the order of the first of each.
func summary(services []api.Service) string {
	counts := map[api.State]int{}
	var order []api.State
	for _, service := range services {
		if counts[service.State] == 0 {
			order = append(order, service.State)
		}
		counts[service.State]++
	}
	parts := make([]string, len(order))
	for i, state := range order {
		parts[i] = fmt.Sprintf("%d %s", counts[state], state)
	}
	return strings.Join(parts, ", ")
}
