package tui

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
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
	// restarting: the user asked for a daemon of this version, see version.go.
	restarting linkState = "Restarting the daemon..."
)

const firstPause, maxPause = 200 * time.Millisecond, 2 * time.Second

// away is why nothing can be asked to the daemon, "" when it is there. A
// stopped daemon is not a reason: an action then offers to start it.
func (m *model) away() string {
	switch m.link.state {
	case connecting, lost:
		return "the daemon does not answer yet"
	case restarting:
		return "the daemon restarts"
	}
	return ""
}

// connection is what a successful attempt brings.
type connection struct {
	client *client.Client
	events *client.Events
	daemon api.Daemon
	list   []api.Workspace
	// opened is the id of the workspace that this UI is for, or "".
	opened string
	// refused is why the daemon did not open it.
	refused *api.Error
}

// connect reaches a daemon, follows its events and takes its list. The first
// time, it also opens the workspace that the user asked for. Without start, it
// only finds a daemon that somebody else started.
func (m *model) connect(start bool) tea.Cmd {
	m.link.attempt++
	ctx, options, attempt, ask := m.ctx, m.options, m.link.attempt, !m.asked
	return func() tea.Msg {
		found, err := reach(ctx, options, start, ask)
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

func fileRequest(file string) api.OpenRequest {
	return api.OpenRequest{Dir: filepath.Dir(file), File: file}
}

func reach(ctx context.Context, options Options, start, ask bool) (found connection, err error) {
	found.client = client.New(options.Home)
	if start {
		if found.client, err = client.Connect(ctx, options.Home, options.Program); err != nil {
			return found, err
		}
	}
	if found.daemon, err = found.client.Daemon(ctx); err != nil {
		return found, err
	}
	// Before the events, so that the first list has the workspace.
	if ask {
		ws, err := found.client.Open(ctx, options.Workspace)
		found.opened = ws.ID
		if errors.As(err, &found.refused) {
			// A file with mistakes is in the list with them.
			found.opened = found.refused.Workspace
		} else if err != nil {
			return found, err
		}
	}
	if found.events, err = found.client.Events(ctx); err != nil {
		return found, err
	}
	if found.list, err = first(found.events); err != nil {
		found.events.Close()
	}
	return found, err
}

// first reads the list that begins the events. Everything that comes later is
// newer, which a request aside could not tell.
func first(events *client.Events) ([]api.Workspace, error) {
	known := map[string]api.Workspace{}
	for {
		event, err := events.Next()
		switch {
		case err != nil:
			return nil, err
		case event.Type == api.EventWorkspace && event.Workspace != nil:
			known[event.Workspace.ID] = *event.Workspace
		case event.Type == api.EventOrder:
			list := make([]api.Workspace, 0, len(event.Order))
			for _, id := range event.Order {
				list = append(list, known[id])
			}
			return list, nil
		}
	}
}

func (m *model) connected(found connection) tea.Cmd {
	m.closeQuestion()
	if m.link.state == lost {
		// Every service is stopped now, and nothing else on the screen says why.
		m.alert("Daemon lost", "The daemon ended unexpectedly, and a new one took its place. "+
			"It stopped the services that the first one left running.\n\nThe log is in "+short(m.options.Home.DaemonLog()))
	}
	m.link = link{state: online, client: found.client, events: found.events, attempt: m.link.attempt}
	m.configDir = found.daemon.ConfigDir
	m.revision++
	m.workspaces, m.order = found.list, nil
	for _, ws := range found.list {
		m.order = append(m.order, ws.ID)
	}
	m.compareVersions(found.daemon)
	if m.asked {
		return listen(found.events)
	}

	m.asked = true
	m.workspacesPanel.list.selected = found.opened
	if found.opened != "" {
		if ws, opened := m.workspace(); opened {
			m.showFilled(ws)
		}
		return listen(found.events)
	}
	// Nothing here is a normal place to start from: the list is then what the
	// user needs. Any other refusal must be said, because the rest of the screen
	// may look fine.
	m.focus = focus{side: slices.Index(m.panels, m.workspacesPanel)}
	named := m.options.Workspace.File != "" || m.options.Workspace.Name != ""
	m.awaiting = !named && found.refused.Code == api.CodeWorkspaceNotFound
	if !m.awaiting {
		m.alert("Cannot open the workspace", found.refused.Message)
	}
	return tea.Batch(listen(found.events), m.await())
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
			switch {
			case event.Type == api.EventWorkspace && event.Workspace != nil:
				m.show(*event.Workspace)
			case event.Type == api.EventOrder:
				m.reorder(event.Order)
			}
			return listen(events)
		})
	}
}

// disconnected tells a daemon that ended its streams, because it was asked to
// stop, from one that died.
func (m *model) disconnected(err error) tea.Cmd {
	m.link.client, m.link.events = nil, nil
	if m.link.state == restarting {
		// The restart connects again once the new daemon is there.
		return nil
	}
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
// cannot be reached, or there is no workspace that can be used.
func (m *model) trouble() (title string, text func(width int) []string) {
	say := func(text, advice string) func(width int) []string {
		return func(width int) []string { return m.theme.nothing(width, text, "", advice) }
	}
	ws, found := m.workspace()
	switch {
	case m.link.err != nil:
		return "Cannot reach the daemon", say(m.link.err.Error(), "LazyDev keeps trying.")
	case !found && m.link.state != online:
		return "LazyDev", say(string(m.link.state), "")
	case !found:
		return "Getting started", m.firstUse
	case ws.Missing && len(ws.Services) == 0:
		return "Missing file", say("There is no file any more at "+short(ws.File), "It was moved or deleted. "+
			"Press d to remove it from the list, or open LazyDev where the file is now.")
	case ws.Error != "" && len(ws.Services) == 0:
		return "Invalid file", say(shorts(ws.Error), "Press e to edit the file.")
	}
	return "", nil
}

func problemPage() page {
	return page{text: func(m *model, width int) []string {
		_, text := m.trouble()
		return text(width)
	}}
}
