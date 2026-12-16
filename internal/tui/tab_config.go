package tui

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// config is the tab with the variables that a service receives from its
// workspace. The daemon only gives their values on demand, so the tab asks for
// them while it is open, again after each change of the workspace.
type config struct {
	page
	// asked is what the last question was about. Other answers come too late.
	asked question
	// answer is nil until the daemon has answered about this service.
	answer *api.Config
	err    error
}

type question struct {
	client             *client.Client
	workspace, service string
	revision           int
}

func configTab() tab {
	c := &config{}
	c.page = page{name: "Config", text: c.text}
	return c
}

func (c *config) watch(m *model, open bool) tea.Cmd {
	ws, _ := m.workspace()
	service, found := m.service()
	now := question{m.link.client, ws.ID, service.Name, m.revision}
	if !open || !found || now == c.asked || now.client == nil {
		return nil
	}
	if now.workspace != c.asked.workspace || now.service != c.asked.service {
		c.answer, c.err = nil, nil
	}
	c.asked = now
	ctx := m.ctx
	return func() tea.Msg {
		answer, err := now.client.Config(ctx, now.workspace, now.service)
		return update(func(*model) tea.Cmd {
			if c.asked == now {
				c.answer, c.err = &answer, err
			}
			return nil
		})
	}
}

func (c *config) text(m *model, width int) []string {
	t := m.theme
	service, found := m.service()
	switch {
	case !found:
		return t.nothing(width, "Nothing is selected.")
	case c.err != nil:
		return paragraph(t.bad, c.err.Error(), width)
	case c.answer == nil: // it comes at once, so a text would only flicker
		return nil
	case len(c.answer.Variables) == 0:
		return t.nothing(width, "No variables.", "",
			service.Name+" only gets those of the terminal that starts it. Add others under env in the file.")
	}

	column := 0
	for _, v := range c.answer.Variables {
		column = max(column, len(v.Name)+2)
	}
	column = min(column, width/3)
	var lines []string
	for _, v := range c.answer.Variables {
		add := func(name string, value span) { lines = append(lines, t.entry(name, value, column, width)...) }
		if v.Error != "" {
			add(v.Name, span{"no value: " + v.Error, t.bad})
		} else {
			add(v.Name, span{visible(v.Value), t.plain})
		}
		if v.Source != v.Value {
			add("", span{"from " + visible(v.Source), t.muted})
		}
		if slices.Contains(service.Outdated, v.Name) {
			now := "runs without it until a restart"
			if v.Running != nil {
				now = "runs with " + visible(*v.Running) + " until a restart"
			}
			add("", span{now, t.busy})
		}
	}
	return lines
}

// visible quotes a value that would not show as it is, such as an empty one or
// one with several lines.
func visible(value string) string {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
		return strconv.Quote(value)
	}
	return value
}
