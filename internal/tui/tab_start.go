package tui

import (
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
)

// example is a complete workspace. It is narrow enough for a terminal of 80
// columns.
const example = `name: shop
services:
  api:
    path: apps/api
    command: npm run dev
    port: 3000         # ready when it answers
  web:
    path: apps/web
    command: npm start
    depends_on: [api]  # starts after api`

// firstUse is what the main panel shows while there is no workspace at all.
func (m *model) firstUse(width int) []string {
	t := m.theme
	var lines []string
	add := func(text string) { lines = append(append(lines, wrap(text, width)...), "") }

	add("A workspace is a YAML file that lists the services of a project. LazyDev starts them together and in the right " +
		"order, and they keep running when you close it.")
	text := "To create one, write a lazydev.yaml at the root of your project:"
	if dir := m.options.Workspace.Dir; m.awaiting {
		text = "There is none in " + short(dir) + " or in a parent folder. To create one, write a lazydev.yaml at the root of your project:"
	}
	add(text)
	for line := range strings.SplitSeq(example, "\n") {
		code, comment, commented := strings.Cut(line, "#")
		name, value, _ := strings.Cut(code, ":")
		line = "  " + t.key.Render(name) + ":" + value
		if commented {
			line += t.muted.Render("#" + comment)
		}
		lines = append(lines, line)
	}
	lines = append(lines, "")
	if m.awaiting {
		add("It appears here as soon as you save it. Then space starts it.")
	} else {
		add("Then open lazydev from there.")
	}
	if m.configDir != "" {
		lines = append(lines, paragraph(t.muted, "For a workspace that stays out of the project, put the file in "+
			short(m.configDir)+" under any name, with full paths. LazyDev lists it from every folder.", width)...)
	}
	return lines
}

// awaitInterval is how often a folder without a workspace is looked at again.
const awaitInterval = time.Second

// await opens the workspace of the folder as soon as it exists, so that somebody
// who writes the file sees it without doing anything else.
func (m *model) await() tea.Cmd {
	if !m.awaiting {
		return nil
	}
	ctx, c, request := m.ctx, m.link.client, m.options.Workspace
	return tea.Tick(awaitInterval, func(time.Time) tea.Msg {
		var err error
		if c != nil {
			_, err = c.Open(ctx, request)
		}
		return update(func(m *model) tea.Cmd {
			var refused *api.Error
			// The events of the daemon bring the new workspace, even a broken one.
			m.awaiting = c == nil || err != nil && !(errors.As(err, &refused) && refused.Code == api.CodeInvalidWorkspace)
			return m.await()
		})
	})
}
