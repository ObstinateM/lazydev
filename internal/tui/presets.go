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
		return c.SetPreset(ctx, id, preset)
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
func summaryOf(changes []api.PresetChange) string {
	changed, stopped, kept, outdated, skipped := 0, 0, 0, 0, 0
	for _, change := range changes {
		if change.String() != "" {
			changed++
		}
		if change.Stops {
			stopped++
		}
		if len(change.StaysFor) > 0 {
			kept++
		}
		if len(change.Outdated) > 0 {
			outdated++
		}
		if change.Skips != "" {
			skipped++
		}
	}
	var parts []string
	add := func(count int, one, many string) {
		switch count {
		case 0:
		case 1:
			parts = append(parts, "1 "+one)
		default:
			parts = append(parts, fmt.Sprintf("%d %s", count, many))
		}
	}
	add(changed, "change", "changes")
	add(stopped, "stops", "stop")
	add(kept, "stays", "stay")
	add(outdated, "outdated", "outdated")
	add(skipped, "skipped", "skipped")
	if len(parts) == 0 {
		return "nothing changes"
	}
	return strings.Join(parts, ", ")
}

// changes has one line for each service to which something happens.
func (t theme) changes(title string, changes []api.PresetChange) *note {
	const most = 24
	n, width := &note{title: title}, 0
	for _, change := range changes {
		width = min(most, max(width, lipgloss.Width(change.Service)))
	}
	for _, change := range changes {
		name := shorten(change.Service, width)
		r := row{left: []span{{name + strings.Repeat(" ", width-lipgloss.Width(name)+2), t.plain}}}
		if text := change.String(); text != "" {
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
		switch {
		case change.Stops:
			r.right = []span{{"stops", t.bad}}
		case len(change.StaysFor) > 0:
			r.right = []span{{"stays for " + strings.Join(change.StaysFor, ", "), t.busy}}
		case len(change.Outdated) > 0:
			r.right = []span{{"outdated", t.busy}}
		case change.RunsAs != "":
			r.right = []span{{"as in " + change.RunsAs, t.busy}}
		case change.Skips != "":
			r.right = []span{{change.Skips + " skipped", t.busy}}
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
