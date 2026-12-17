package tui

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// job is work in progress, shown in the bottom line.
type job struct{ label string }

// background runs something slow without blocking the UI. What it returns
// changes the model once it ends, and may be nil.
func (m *model) background(label string, run func() update) tea.Cmd {
	j := &job{label}
	m.jobs = append(m.jobs, j)
	return func() tea.Msg {
		done := run()
		return update(func(m *model) tea.Cmd {
			m.jobs = slices.DeleteFunc(m.jobs, func(other *job) bool { return other == j })
			if done == nil {
				return nil
			}
			return done(m)
		})
	}
}

func (m *model) toggle() tea.Cmd {
	ws, _ := m.workspace()
	service, _ := m.service()
	// One that only runs for others is there to be used here too.
	if service.State.Active() && ws.Uses(service) {
		return m.act("Stopping "+service.Name, (*client.Client).Down, service.Name)
	}
	return m.act("Starting "+service.Name, fresh((*client.Client).Up), service.Name)
}

func (m *model) restart() tea.Cmd {
	service, _ := m.service()
	return m.act("Restarting "+service.Name, fresh((*client.Client).Restart), service.Name)
}

func (m *model) restartAll() tea.Cmd {
	ws, _ := m.workspace()
	return m.act("Restarting "+ws.Name, fresh((*client.Client).Restart))
}

// request asks the daemon to act on services, or on the whole workspace when
// there are none.
type request func(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error)

// fresh makes the daemon read the file before it starts something, as the
// command line does.
func fresh(do request) request {
	return func(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error) {
		ws, err := c.Workspace(ctx, id)
		if err == nil {
			_, err = c.Open(ctx, fileRequest(ws.File))
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		return do(c, ctx, id, services...)
	}
}

// untilTheEnd is how long the answer to a switch may take. The bottom line and
// the rows follow it, and a single popup says what failed, at the end.
func untilTheEnd() api.SwitchOptions {
	const tenMinutes = 10 * 60 * 1000
	wait := tenMinutes
	return api.SwitchOptions{WaitMS: &wait}
}

// act sends a request for the selected workspace, and shows what went wrong.
func (m *model) act(label string, do request, services ...string) tea.Cmd {
	ws, _ := m.workspace()
	return m.actOn(ws, label, do, services...)
}

func (m *model) actOn(ws api.Workspace, label string, do request, services ...string) tea.Cmd {
	return m.send(label, func(c *client.Client) update {
		var problems []string
		result, err := do(c, m.ctx, ws.ID, services...)
		if err != nil {
			problems = append(problems, err.Error())
		}
		for _, failure := range result.Failures {
			problems = append(problems, failure.Service+": "+failure.Message)
		}
		if len(problems) > 0 {
			return failed(label, problems)
		}
		return left(label, result.Kept, len(services) > 0)
	})
}

// send makes a request, which returns what to tell about it, or nil.
func (m *model) send(label string, do func(c *client.Client) update) tea.Cmd {
	if m.link.state == stopped {
		m.askStart()
		return nil
	}
	// The daemon may have gone while a question was open.
	if reason := m.away(); reason != "" {
		m.notice = "Disabled: " + reason
		return nil
	}
	c := m.link.client
	return m.background(label, func() update { return do(c) })
}

// failed says what went wrong with a job, or nothing when nothing did.
func failed(label string, problems []string) update {
	if len(problems) == 0 {
		return nil
	}
	return func(m *model) tea.Cmd {
		m.alert("Error", label+" failed.\n\n"+strings.Join(problems, "\n"))
		return nil
	}
}

// edit opens the file of the workspace in the editor of the user, then reads it
// again. A mistake, or else the selected service, may be in an included file,
// which then opens. The value of EDITOR may have arguments, so a shell runs it.
func (m *model) edit() tea.Cmd {
	ws, _ := m.workspace()
	file := ws.File
	if service, found := m.service(); len(ws.Problems) > 0 {
		file = ws.Problems[0].File
	} else if found {
		file = service.File
	}
	editor := cmp.Or(os.Getenv("EDITOR"), os.Getenv("VISUAL"), "vi")
	command := exec.Command("sh", "-c", editor+` "$1"`, "sh", file)
	return tea.ExecProcess(command, func(err error) tea.Msg {
		return update(func(m *model) tea.Cmd {
			if err != nil {
				m.alert("Error", "The editor "+editor+" failed: "+err.Error())
				return nil
			}
			return m.read(ws.File)
		})
	})
}

// read makes the daemon read a file again.
func (m *model) read(file string) tea.Cmd {
	if m.link.state != online {
		return nil
	}
	ctx, c := m.ctx, m.link.client
	return m.background("Reading "+filepath.Base(file), func() update {
		ws, err := c.Open(ctx, fileRequest(file))
		var refused *api.Error
		return func(m *model) tea.Cmd {
			switch {
			case errors.As(err, &refused) && refused.Code == api.CodeInvalidWorkspace:
				m.alert("Invalid file", refused.Message)
			case err != nil:
				m.alert("Error", err.Error())
			case ws.Error != "":
				m.alert("Invalid file", ws.Error)
			}
			return nil
		}
	})
}
