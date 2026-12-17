package tui

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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
	ws, _ := m.workspace()
	service, found := m.service()
	switch {
	case m.onAll():
		return m.allConfig(width)
	case !found:
		return t.nothing(width, "Nothing is selected.")
	case c.err != nil:
		return paragraph(t.bad, c.err.Error(), width)
	case c.answer == nil: // it comes at once, so a text would only flicker
		return nil
	case len(c.answer.Variables)+len(c.answer.Removed) == 0 && !service.HasConfigs():
		return t.nothing(width, "No variables.", "",
			service.Name+" only gets those of the terminal that starts it. Add others under env in the file.")
	}
	return t.values(ws, service, *c.answer, width)
}

// values lists what a service receives. With configs, it also has the other
// keys that they can change, and a column says where each value comes from.
func (t theme) values(ws api.Workspace, service api.Service, config api.Config, width int) []string {
	if !service.HasConfigs() {
		config.Settings = nil // the Info tab has them
	}
	names, origins := 0, 0
	measure := func(name, from string) {
		names = max(names, len(name)+2)
		if service.HasConfigs() {
			origins = max(origins, len(from)+2)
		}
	}
	for _, s := range config.Settings {
		measure(s.Name, s.From)
	}
	for _, v := range slices.Concat(config.Variables, config.Removed) {
		measure(v.Name, v.From)
	}
	names, origins = min(names, width/3), min(origins, width/4)

	var lines []string
	if service.HasConfigs() {
		lines = append(t.entry("Config", t.configInFull(service), names, width), "")
	}
	add := func(name, from string, value span) {
		origin := ""
		if origins > 0 {
			style := t.muted
			if from != api.DefaultConfig {
				style = t.changed
			}
			origin = style.Render(ansi.Truncate(from, origins-1, "…"))
		}
		lines = append(lines, t.sourced(name, origin, value, names, origins, width)...)
	}
	old := func(name string, value, running *string) {
		now := "runs without it"
		if running != nil {
			now = "runs with " + visible(*running)
		}
		same := value == nil && running == nil || value != nil && running != nil && *value == *running
		switch others := ws.Others(service); {
		case slices.Contains(service.Outdated, name):
			add("", "", span{now + " until a restart", t.busy})
		case !same && len(others) > 0 && service.State.Active():
			// One of them started it, with its own choices.
			add("", "", span{now + ", for " + workspaceNames(others), t.busy})
		}
	}
	some := func(value string) *string {
		if value == "" {
			return nil
		}
		return &value
	}

	for _, s := range config.Settings {
		add(s.Name, s.From, t.optional(s.Value))
		if s.Running != nil {
			s.Running = some(*s.Running)
		}
		old(s.Name, some(s.Value), s.Running)
	}
	for _, v := range config.Variables {
		var value *string
		if v.Error != "" {
			add(v.Name, v.From, span{"no value: " + v.Error, t.bad})
		} else {
			value = &v.Value
			add(v.Name, v.From, span{visible(v.Value), t.plain})
		}
		if v.Source != v.Value {
			add("", "", span{"from " + visible(v.Source), t.muted})
		}
		old(v.Name, value, v.Running)
	}
	for _, v := range config.Removed {
		add(v.Name, v.From, span{"removed", t.muted})
		old(v.Name, nil, v.Running)
	}
	return lines
}

// sourced is an entry with a word between its name and its value.
func (t theme) sourced(name, word string, value span, names, words, width int) []string {
	head := []string{t.key.Render(name)}
	if lipgloss.Width(name) >= names {
		head = append(paragraph(t.key, name, width), "")
	}
	pad := func(text string, width int) string {
		return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
	}
	first := pad(pad(head[len(head)-1], names)+word, names+words)
	lines := wrap(value.text, width-names-words)
	for i, text := range lines {
		lines[i] = first + value.style.Render(text)
		first = strings.Repeat(" ", names+words)
	}
	return append(head[:len(head)-1], lines...)
}

// visible quotes a value that would not show as it is, such as an empty one or
// one with several lines.
func visible(value string) string {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
		return strconv.Quote(value)
	}
	return value
}
