package tui

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// config is the tab with the variables and the files that a service receives
// from its workspace. The daemon only gives their values on demand, so the tab
// asks for them when it opens, and again after each change of the workspace.
type config struct {
	page
	// asked is what the last question was about. Other answers come too late.
	asked question
	// again is when to ask without such a change. It is zero for never.
	again time.Time
	// answer is nil until the daemon has answered about this service.
	answer *api.Config
	err    error
	// reveal is true while the user looks at the secrets. Nothing keeps it: it
	// ends with the first look at something else. visible is true once the answer
	// has them.
	reveal, visible bool
}

type question struct {
	client             *client.Client
	workspace, service string
	revision           int
	reveal             bool
}

// filesInterval is how long what the tab says about files may be old. A
// template, a target and git change without a word from the daemon.
const filesInterval = 2 * time.Second

func configTab() tab {
	c := &config{}
	c.page = page{name: "Config", text: c.text}
	return c
}

func (c *config) watch(m *model, open bool) tea.Cmd {
	ws, _ := m.workspace()
	service, found := m.service()
	if !open || !found || m.popup() != nil || ws.ID != c.asked.workspace || service.Name != c.asked.service {
		c.hide()
	}
	now := question{m.link.client, ws.ID, service.Name, m.revision, c.reveal}
	if !open {
		c.again = time.Now()
		return nil
	}
	late := !c.again.IsZero() && !time.Now().Before(c.again)
	if !found || now.client == nil || now == c.asked && !late {
		return nil
	}
	if now.workspace != c.asked.workspace || now.service != c.asked.service {
		c.answer, c.err = nil, nil
	}
	c.asked, c.again = now, time.Time{}
	ctx := m.ctx
	return func() tea.Msg {
		ask := now.client.Config
		if now.reveal {
			ask = now.client.Reveal
		}
		answer, err := ask(ctx, now.workspace, now.service)
		return update(func(*model) tea.Cmd {
			if c.asked == now {
				c.answer, c.err, c.visible = &answer, err, now.reveal && err == nil
				if err != nil || len(answer.Files) > 0 {
					c.again = time.Now().Add(filesInterval)
				}
			}
			return nil
		})
	}
}

// keys also work from the list of the services, like those of the logs.
func (c *config) keys() []binding {
	label := func(*model) string {
		switch {
		case c.reveal:
			return "Hide the secrets"
		case c.hides():
			return "Show the secrets"
		}
		return ""
	}
	keys := []string{"v"}
	if c.reveal {
		keys = append(keys, "esc")
	}
	return []binding{{
		keys: keys, label: "Show or hide the secrets", now: label, hint: true,
		off: func(*model) string {
			if !c.reveal && !c.hides() {
				return "nothing is hidden here"
			}
			return ""
		},
		run: func(*model) tea.Cmd {
			if c.reveal {
				c.hide()
			} else {
				c.reveal = true
			}
			return nil
		},
	}}
}

// hides tells whether a value has a mask.
func (c *config) hides() bool {
	if c.answer == nil {
		return false
	}
	secret := func(v api.Variable) bool { return v.Secret }
	return slices.ContainsFunc(slices.Concat(c.answer.Variables, c.answer.Removed), secret) ||
		slices.ContainsFunc(c.answer.Files, func(f api.ConfigFile) bool { return slices.ContainsFunc(f.Values, secret) })
}

// hide forgets an answer with secrets, also one that is still on its way.
func (c *config) hide() {
	if c.reveal {
		c.reveal, c.visible, c.answer, c.err, c.asked = false, false, nil, nil, question{}
	}
}

func (c *config) draw(m *model, width, height int) content {
	drawn := c.page.draw(m, width, height)
	if c.visible {
		drawn.note = span{"The secrets are visible", m.theme.busy}
	}
	return drawn
}

func (c *config) text(m *model, width int) []string {
	t := m.theme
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
	case len(c.answer.Variables)+len(c.answer.Removed)+len(c.answer.Files) == 0 && !service.HasConfigs():
		return t.nothing(width, "No variables.", "",
			service.Name+" only gets those of the terminal that starts it. Add others under env in the file.")
	}
	return append(t.values(service, *c.answer, width), t.files(service, *c.answer, width)...)
}

// values lists what a service receives. With configs, it also has the other
// keys that they can change, and a column says where each value comes from.
func (t theme) values(service api.Service, config api.Config, width int) []string {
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
	rows := values{theme: t, names: min(names, width/3), origins: min(origins, width/4), width: width}
	if service.HasConfigs() {
		rows.lines = append(t.entry("Config", t.configInFull(service), rows.names, width), "")
	}
	for _, s := range config.Settings {
		rows.add(s.Name, s.From, t.optional(s.Value))
		if s.Running != nil && *s.Running == "" {
			s.Running = nil
		}
		rows.old(s.Running, why(service, s.Name))
	}
	for _, v := range config.Variables {
		rows.variable(v, why(service, v.Name))
	}
	for _, v := range config.Removed {
		rows.add(v.Name, v.From, span{"removed", t.muted})
		rows.old(v.Running, why(service, v.Name))
	}
	return rows.lines
}

// values is a list of names with their values.
type values struct {
	theme
	// names and origins are the widths of their columns. Without the second one,
	// nothing says which config gives a value.
	names, origins, width int
	lines                 []string
}

func (r *values) add(name, from string, value span) {
	origin := ""
	if r.origins > 0 {
		style := r.muted
		if from != api.DefaultConfig {
			style = r.changed
		}
		origin = style.Render(ansi.Truncate(from, r.origins-1, "…"))
	}
	r.lines = append(r.lines, r.sourced(name, origin, value, r.names, r.origins, r.width)...)
}

// why says why a service runs with something else than what the workspace
// gives it now, as the end of a sentence. It is "" when it does not.
func why(service api.Service, name string) string {
	switch {
	case slices.Contains(service.Outdated, name):
		return " until a restart"
	case slices.Contains(service.Differs, name) && service.StartedBy != nil:
		return ", as " + service.StartedBy.Name + " started it"
	}
	return ""
}

// old says what the service has instead of the value above, unless why is "".
func (r *values) old(running *string, why string) {
	now := "runs without it"
	if running != nil {
		now = "runs with " + visible(*running)
	}
	if why != "" {
		r.add("", "", span{now + why, r.busy})
	}
}

func (r *values) variable(v api.Variable, why string) {
	if v.Error != "" {
		r.add(v.Name, v.From, span{"no value: " + v.Error, r.bad})
	} else {
		r.add(v.Name, v.From, span{visible(v.Value), r.plain})
	}
	if v.Source != v.Value && v.Source != v.Name {
		r.add("", "", span{"from " + visible(v.Source), r.muted})
	}
	if v.Secret && v.Running != nil && *v.Running == v.Value {
		if v.Changed && why != "" { // two masks look the same
			r.add("", "", span{"runs with another value" + why, r.busy})
		}
		return
	}
	r.old(v.Running, why)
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
