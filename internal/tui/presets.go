package tui

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// choosePreset opens the menu with the presets of the selected workspace. What
// the selected one would change is below the list.
func (m *model) choosePreset() tea.Cmd {
	ws, _ := m.workspace()
	width := 0
	for _, preset := range ws.Presets {
		width = max(width, len(preset.Name))
	}
	t := m.theme
	var items []menuItem
	for _, preset := range ws.Presets {
		current, modified := preset.Name == ws.Preset, span{"   ", t.plain}
		if current && ws.PresetModified {
			modified = span{"   modified, ", t.busy}
		}
		items = append(items, menuItem{
			label: fmt.Sprintf("%-*s", width, preset.Name), current: current,
			details: []span{modified, {summaryOf(preset.Changes), t.muted}},
			note:    t.changes("What "+preset.Name+" changes", preset.Changes),
			run: func(m *model) tea.Cmd {
				return m.act("Applying "+preset.Name, applying(preset.Name))
			},
		})
	}
	everything := "every service of " + ws.Name
	if ws.DefaultPreset != "" {
		everything += " to " + ws.DefaultPreset
	}
	return m.openMenu("Presets of "+ws.Name, append(items, menuItem{
		section: "Back to the file", label: everything,
		details: []span{{"   " + summaryOf(ws.DefaultChanges), t.muted}},
		note:    t.changes("What this changes", ws.DefaultChanges),
		run: func(m *model) tea.Cmd {
			return m.act("Switching every service back", applying(""))
		},
	}))
}

// applying is the request for a preset, or for what the file says when it is "".
func applying(preset string) request {
	return fresh(func(c *client.Client, ctx context.Context, id string, _ ...string) (api.ActionResult, error) {
		return c.SetPreset(ctx, id, api.PresetRequest{Preset: preset, SwitchOptions: untilTheEnd()})
	})
}

// noPresets is why there is no preset to choose. One that was chosen and left
// the file still has a way back.
func (m *model) noPresets() string {
	if reason := cmp.Or(m.away(), m.noServices()); reason != "" {
		return reason
	}
	if ws, _ := m.workspace(); len(ws.Presets) == 0 && ws.Preset == "" {
		return ws.Name + " has no presets, add them under presets in the file"
	}
	return ""
}

// summaryOf counts the services that get another mode or config, then what
// happens to those that run.
func summaryOf(changes []api.Change) string {
	var parts []string
	add := func(one, many string, counts func(api.Change) bool) {
		count := 0
		for _, change := range changes {
			if counts(change) {
				count++
			}
		}
		switch count {
		case 0:
		case 1:
			parts = append(parts, "1 "+one)
		default:
			parts = append(parts, fmt.Sprintf("%d %s", count, many))
		}
	}
	add("change", "changes", func(c api.Change) bool { return c.String() != "" })
	add("starts", "start", func(c api.Change) bool { return c.Starts })
	add("restarts", "restart", func(c api.Change) bool { return c.Restarts && c.Problem == "" })
	add("cannot restart", "cannot restart", func(c api.Change) bool { return c.Problem != "" })
	add("gets new files", "get new files", func(c api.Change) bool { return c.Updates && c.Problem == "" })
	add("needs a restart", "need a restart", func(c api.Change) bool { return len(c.Keeps) > 0 })
	add("stops", "stop", func(c api.Change) bool { return c.Stops })
	add("stays", "stay", func(c api.Change) bool { return len(c.StaysFor) > 0 })
	add("skipped", "skipped", func(c api.Change) bool { return c.Skips != "" })
	if len(parts) == 0 {
		return "nothing changes"
	}
	return strings.Join(parts, ", ")
}

// changes has one line for each service to which something happens.
func (t theme) changes(title string, changes []api.Change) *note {
	const most = 24
	n, width := &note{title: title}, 0
	for _, change := range changes {
		width = min(most, max(width, lipgloss.Width(change.Service)))
	}
	for _, change := range changes {
		name := shorten(change.Service, width)
		r := row{left: []span{{name + strings.Repeat(" ", width-lipgloss.Width(name)+2), t.plain}}}
		if text := change.String(); change.Problem != "" {
			r.left = append(r.left, span{strings.ReplaceAll(change.Problem, "\n", " "), t.muted})
		} else if text != "" {
			r.left = append(r.left, span{text, t.changed})
		} else if len(change.Outdated) > 0 {
			verb := " changes"
			if len(change.Outdated) > 1 {
				verb = " change"
			}
			r.left = append(r.left, span{strings.Join(change.Outdated, ", ") + verb, t.muted})
		} else if change.Skips == "seed" {
			r.left = append(r.left, span{"if its data is new", t.muted})
		}
		if effect := change.Effect(); effect != "" {
			style := t.busy
			switch {
			case change.Stops:
				style = t.bad
			case change.Starts:
				style = t.good
			case change.Problem != "":
				effect = "stays as is" // short, because the reason needs the room
			}
			r.right = []span{{effect, style}}
		}
		n.rows = append(n.rows, r)
	}
	if len(changes) == 0 {
		n.rows = []row{{left: []span{{"Nothing changes", t.muted}}}}
	}
	return n
}

// preset is the one in force in the list of the workspaces. The star marks a
// later change by hand.
func (t theme) preset(ws api.Workspace) span {
	switch {
	case ws.PresetModified:
		return span{ws.Preset + "*", t.busy}
	case ws.Preset == ws.DefaultPreset:
		return span{ws.Preset, t.muted}
	}
	return span{ws.Preset, t.changed}
}

// presetInFull also says what the file has, when it is something else.
func (t theme) presetInFull(ws api.Workspace) span {
	if ws.Preset == "" {
		return t.optional("")
	}
	text, style := ws.Preset, t.plain
	if ws.PresetModified {
		text, style = text+", modified", t.busy
	}
	if ws.DefaultPreset != "" && ws.DefaultPreset != ws.Preset {
		text += ", and " + ws.DefaultPreset + " in the file"
	}
	return span{text, style}
}
