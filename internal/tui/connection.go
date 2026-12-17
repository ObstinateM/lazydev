package tui

import (
	"cmp"
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// link is the connection to the daemon.
type link struct {
	state  linkState
	client *client.Client
	events *client.Events
	// attempt makes the answer of an abandoned connection harmless.
	attempt int
	// err is why the last attempt failed, and pause the delay before the next.
	err   error
	pause time.Duration
	// question is the popup that offers to start the daemon again.
	question *message
}

type linkState string

// The values are what the bottom line says.
const (
	connecting linkState = "Connecting to the daemon..."
	online     linkState = ""
	// lost: the daemon went away without a word. The UI starts another one,
	// which stops the services that the first one left behind.
	lost linkState = "Daemon lost, reconnecting..."
	// stopped: somebody stopped the daemon. Starting it again behind their back
	// would be wrong, so the UI asks, and watches for another client to do it.
	stopped linkState = "Daemon stopped"
)

const firstPause, maxPause = 200 * time.Millisecond, 2 * time.Second

// away is why nothing can be asked to the daemon, "" when it is there. A
// stopped daemon is not a reason: an action then offers to start it.
func (m *model) away() string {
	if m.link.state == connecting || m.link.state == lost {
		return "the daemon does not answer yet"
	}
	return ""
}

// connection is what a successful attempt brings.
type connection struct {
	client *client.Client
	events *client.Events
	opened []api.Workspace
	// refused is why the daemon did not open one of the workspaces.
	refused error
}

// connect reaches a daemon, follows its events and opens the workspaces again.
// Without start, it only finds a daemon that somebody else started.
func (m *model) connect(start bool) tea.Cmd {
	m.link.attempt++
	ctx, options, attempt, requests := m.ctx, m.options, m.link.attempt, m.requests()
	return func() tea.Msg {
		found, err := reach(ctx, options, start, requests)
		return update(func(m *model) tea.Cmd {
			switch {
			case err != nil && attempt == m.link.attempt:
				return m.retry(start, err)
			case err != nil:
				return nil
			case attempt != m.link.attempt:
				found.events.Close()
				return nil
			}
			return m.connected(found)
		})
	}
}

// requests are the workspaces to open: those on the screen, or at first the one
// that the user asked for.
func (m *model) requests() []api.OpenRequest {
	if len(m.workspaces) == 0 {
		return []api.OpenRequest{m.options.Workspace}
	}
	requests := make([]api.OpenRequest, len(m.workspaces))
	for i, ws := range m.workspaces {
		requests[i] = fileRequest(ws.File)
	}
	return requests
}

func fileRequest(file string) api.OpenRequest {
	return api.OpenRequest{Dir: filepath.Dir(file), File: file}
}

func reach(ctx context.Context, options Options, start bool, requests []api.OpenRequest) (connection, error) {
	found := connection{client: client.New(options.Home)}
	var err error
	if start {
		found.client, err = client.Connect(ctx, options.Home, options.Program)
	} else {
		_, err = found.client.Daemon(ctx)
	}
	if err != nil {
		return connection{}, err
	}
	if found.events, err = found.client.Events(ctx); err != nil {
		return connection{}, err
	}
	for _, request := range requests {
		ws, err := open(ctx, found.client, request)
		var refused *api.Error
		switch {
		case err == nil:
			found.opened = append(found.opened, ws)
		case errors.As(err, &refused):
			found.refused = cmp.Or(found.refused, err)
		default:
			found.events.Close()
			return connection{}, err
		}
	}
	return found, nil
}

// open returns a workspace even when its file is invalid, without services, so
// that the user can see what is wrong and edit it.
func open(ctx context.Context, c *client.Client, request api.OpenRequest) (api.Workspace, error) {
	ws, err := c.Open(ctx, request)
	var refused *api.Error
	if errors.As(err, &refused) && refused.Code == api.CodeInvalidWorkspace && len(refused.Problems) > 0 {
		file := refused.Problems[0].File
		return api.Workspace{ID: file, Name: filepath.Base(filepath.Dir(file)), File: file, Error: refused.Message}, nil
	}
	return ws, err
}

func (m *model) connected(found connection) tea.Cmd {
	m.closeQuestion()
	if m.link.state == lost {
		// Every service is stopped now, and nothing else on the screen says why.
		m.alert("Daemon lost", "The daemon ended unexpectedly, and a new one took its place. "+
			"It stopped the services that the first one left running.\n\nThe log is in "+short(m.options.Home.DaemonLog()))
	}
	m.link = link{state: online, client: found.client, events: found.events, attempt: m.link.attempt}
	// A folder without a workspace is a normal place to start from. Any other
	// refusal must be said, because the rest of the screen may look fine.
	asked := m.options.Workspace.File != "" || m.options.Workspace.Name != ""
	if found.refused != nil && (asked || len(m.workspaces) > 0) {
		m.alert("Cannot open the workspace", found.refused.Error())
	}
	first := m.workspacesPanel.list.selected == ""
	m.workspaces, m.openError = nil, found.refused
	for _, ws := range found.opened {
		m.show(ws)
	}
	if first && len(found.opened) > 0 {
		m.workspacesPanel.list.selected = found.opened[0].ID
	}
	return listen(found.events)
}

// listen waits for the next event.
func listen(events *client.Events) tea.Cmd {
	return func() tea.Msg {
		event, err := events.Next()
		return update(func(m *model) tea.Cmd {
			if m.link.events != events {
				return nil
			}
			if err != nil {
				events.Close()
				return m.disconnected(err)
			}
			if event.Type == api.EventWorkspace && event.Workspace != nil {
				m.show(*event.Workspace)
			}
			return listen(events)
		})
	}
}

// show replaces what is known about a workspace.
func (m *model) show(ws api.Workspace) {
	m.revision++
	// A file that was invalid until now had no real id.
	if selected, found := m.workspace(); found && selected.File == ws.File {
		m.workspacesPanel.list.selected = ws.ID
	}
	m.workspaces = slices.DeleteFunc(m.workspaces, func(old api.Workspace) bool { return old.File == ws.File })
	m.workspaces = append(m.workspaces, ws)
	slices.SortFunc(m.workspaces, func(a, b api.Workspace) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.File, b.File))
	})
}

// disconnected tells a daemon that ended its streams, because it was asked to
// stop, from one that died.
func (m *model) disconnected(err error) tea.Cmd {
	m.link.client, m.link.events = nil, nil
	if errors.Is(err, io.EOF) {
		m.link.state = stopped
		m.askStart()
		return m.connect(false)
	}
	m.link.state = lost
	return m.connect(true)
}

// retry waits a moment before the next attempt, longer each time.
func (m *model) retry(start bool, err error) tea.Cmd {
	m.link.pause = min(max(firstPause, 2*m.link.pause), maxPause)
	if start {
		m.link.err = err
	}
	attempt := m.link.attempt
	return tea.Tick(m.link.pause, func(time.Time) tea.Msg {
		return update(func(m *model) tea.Cmd {
			if attempt != m.link.attempt {
				return nil
			}
			return m.connect(start)
		})
	})
}

func (m *model) askStart() {
	m.closeQuestion()
	m.link.question = m.ask("Daemon stopped",
		"The daemon and its services were stopped. Start it again?",
		func(m *model) tea.Cmd {
			m.link.state, m.link.pause = connecting, 0
			return m.connect(true)
		})
}

func (m *model) closeQuestion() {
	if m.link.question != nil {
		m.close(m.link.question)
		m.link.question = nil
	}
}

// trouble is what the main panel shows when it has nothing better: the daemon
// cannot be reached, or there is no valid workspace.
func (m *model) trouble() (title, text, advice string) {
	ws, found := m.workspace()
	switch {
	case m.link.err != nil:
		return "Cannot reach the daemon", m.link.err.Error(), "LazyDev keeps trying."
	case !found && m.link.state != online:
		return "LazyDev", string(m.link.state), ""
	case !found && m.openError != nil:
		return "No workspace", m.openError.Error(), "Describe your services in a lazydev.yaml at the root of your project, " +
			"or open another file with: lazydev -f <file>"
	case ws.Error != "" && len(ws.Services) == 0:
		return "Invalid file", ws.Error, "Press e to edit the file."
	}
	return "", "", ""
}

func problemPage() page {
	return page{text: func(m *model, width int) []string {
		_, text, advice := m.trouble()
		return m.theme.nothing(width, text, "", advice)
	}}
}
