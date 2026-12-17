package tui

import (
	"fmt"
	"slices"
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
		for i, file := range ws.LocalFiles {
			title := ""
			if i == 0 {
				title = "Local file"
			}
			add(title, span{short(file), t.plain})
		}
		for i, include := range ws.Includes {
			title := ""
			if i == 0 {
				title = "Includes"
			}
			add(title, span{include.Name, t.plain})
			add("", span{short(include.File), t.path})
		}
		add("Services", span{summary(ws), t.plain})
		if ws.Preset != "" || len(ws.Presets) > 0 {
			add("Preset", t.presetInFull(ws))
		}
		opened := ""
		if ws.OpenedAt != nil {
			opened = ws.OpenedAt.Local().Format("2006-01-02 15:04")
		}
		add("Last opened", t.optional(opened))
		for _, warning := range slices.Concat(ws.Warnings, ws.GitWarnings) {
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
			lines = append(lines, wrap(shorts(ws.Error), width)...)
		}
		return lines
	}}
}

// summary counts the services by state, in the order of the first of each.
func summary(ws api.Workspace) string {
	counts := map[string]int{}
	var order []string
	for _, service := range ws.Services {
		state := string(service.State)
		if !ws.Uses(service) {
			state += " for others"
		}
		if counts[state] == 0 {
			order = append(order, state)
		}
		counts[state]++
	}
	parts := make([]string, len(order))
	for i, state := range order {
		parts[i] = fmt.Sprintf("%d %s", counts[state], state)
	}
	return strings.Join(parts, ", ")
}
