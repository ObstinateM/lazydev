package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/version"
)

// compareVersions offers to replace a daemon that is older than this UI, once
// for each daemon. A newer one is only told: replacing it would go back.
func (m *model) compareVersions(about api.Daemon) {
	if m.options.Version == "" || (about.PID == m.compared.PID && about.StartedAt.Equal(m.compared.StartedAt)) {
		return
	}
	m.compared = about
	mine := m.options.Version
	switch version.Compare(about.Version, mine) {
	case version.Same:
	case version.Newer:
		m.alert("Newer daemon", fmt.Sprintf("The daemon runs %s, newer than this lazydev %s. "+
			"This UI goes on with it, but may miss what is new: open the newer lazydev.", about.Version, mine))
	case version.Older:
		m.askReplace(fmt.Sprintf("The daemon runs %s, older than this lazydev %s.", about.Version, mine))
	default:
		m.askReplace(fmt.Sprintf("The daemon runs %s, and this lazydev is %s.", about.Version, mine))
	}
}

// askReplace offers the restart, and names what it would stop.
func (m *model) askReplace(said string) {
	running := client.RunningIn(m.workspaces)
	text := said + " Restart it with this version?\n\n"
	if len(running) == 0 {
		text += "Nothing runs, so nothing stops."
	} else {
		var parts []string
		for _, r := range running {
			parts = append(parts, strings.Join(r.Services, ", ")+" in "+r.Workspace.Name)
		}
		text += "These services stop, then start again with the variables of this terminal: " + strings.Join(parts, "; ") + "."
	}
	m.closeQuestion()
	m.link.question = m.ask("Daemon out of date", text, func(m *model) tea.Cmd { return m.replace(running) })
}

// replace stops the daemon with its services, starts the one of this lazydev
// and starts again what ran.
func (m *model) replace(running []client.Running) tea.Cmd {
	m.link.state = restarting
	ctx, options := m.ctx, m.options
	return func() tea.Msg {
		_, restarted, err := client.Replace(ctx, options.Home, options.Program, running)
		return update(func(m *model) tea.Cmd {
			m.link.state, m.link.pause = connecting, 0
			var failures []string
			if err != nil {
				failures = append(failures, err.Error())
			}
			for _, r := range restarted {
				if r.Err != nil {
					failures = append(failures, r.Workspace.Name+": "+r.Err.Error())
				}
				for _, failure := range r.Result.Failures {
					failures = append(failures, r.Workspace.Name+"/"+failure.Service+": "+failure.Message)
				}
			}
			if len(failures) > 0 {
				m.alert("Restart of the daemon", strings.Join(failures, "\n"))
			}
			return m.connect(true)
		})
	}
}
