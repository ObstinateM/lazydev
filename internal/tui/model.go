package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
)

// model is the whole state of the UI. Only the loop of Bubble Tea touches it:
// commands run aside, and change it through an update.
type model struct {
	ctx     context.Context
	options Options

	width, height int
	dark          bool
	profile       colorprofile.Profile
	theme         theme

	link link
	// workspaces is the list of the daemon. order has their ids as the daemon
	// puts them, see arrange.
	workspaces []api.Workspace
	order      []string
	// revision counts what the daemon said about them.
	revision int
	// configDir is the folder of the personal workspaces.
	configDir string
	// asked tells that the daemon has answered for the workspace of this UI.
	asked bool
	// compared is the daemon whose version was compared with this one.
	compared api.Daemon
	// awaiting is true while the folder of this UI has no workspace.
	awaiting bool
	// problem takes the main panel when there is one, see trouble.
	problem page

	panels          []*panel
	workspacesPanel *panel
	servicesPanel   *panel
	focus           focus
	// back is where esc returns, the last one first.
	back []focus
	zoom zoom
	// full gives the whole screen to the main panel until it loses the focus.
	full   bool
	popups []popup
	// prompt is the text that the user types, or nil.
	prompt *prompt
	// marks are the services that x picked, see marks.go.
	marks marks

	// notice is a short remark about the last key.
	notice string
	jobs   []*job
}

// update is a message that changes the model. Background work ends with one,
// so that a feature keeps its messages in its own file.
type update func(m *model) tea.Cmd

// focus is the box that gets the keys: a panel of the left, or the main panel
// which shows the selected row of that panel.
type focus struct {
	side int
	main bool
}

func newModel(ctx context.Context, options Options) *model {
	workspaces, services := workspacesPanel(), servicesPanel()
	m := &model{
		ctx: ctx, options: options,
		dark: true, profile: colorprofile.TrueColor,
		workspacesPanel: workspaces,
		servicesPanel:   services,
		panels:          []*panel{workspaces, services},
		focus:           focus{side: 1},
		link:            link{state: connecting},
		problem:         problemPage(),
	}
	for _, p := range m.panels {
		p.show(p.shown)
	}
	m.theme = newTheme(m.dark, m.profile)
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.connect(true), clock())
}

// clock draws the screen again each second, for the uptime.
func clock() tea.Cmd {
	return tea.Every(time.Second, func(time.Time) tea.Msg {
		return update(func(*model) tea.Cmd { return clock() })
	})
}

// Update only knows the messages of the terminal. Everything else is an
// update.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case update:
		cmd = msg(m)
	case tea.KeyPressMsg:
		if t := m.typist(); t == nil || !t.typed(m, msg) {
			cmd = m.press(msg.String())
		}
	case tea.PasteMsg:
		if t := m.typist(); t != nil {
			t.paste(m, msg.Content)
		}
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			cmd = m.click(msg.X, msg.Y)
		}
	case tea.MouseWheelMsg:
		cmd = m.wheel(msg.X, msg.Y, msg.Button)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.theme = newTheme(m.dark, m.profile)
	case tea.ColorProfileMsg:
		m.profile = msg.Profile
		m.theme = newTheme(m.dark, m.profile)
	}
	// The rows may have changed. The workspaces come first, because the others
	// depend on the selected one.
	m.arrange()
	for _, p := range m.panels {
		p.list.follow(p.rows(m))
	}
	ws, _ := m.workspace()
	m.marks.follow(ws)
	return m, tea.Batch(cmd, m.watch())
}

func (m *model) View() tea.View {
	view := tea.NewView(m.draw())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	return view
}

func (m *model) draw() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	if m.tooSmall() {
		text := fmt.Sprintf("LazyDev needs a terminal of at least %dx%d.\nThis one is %dx%d.", minWidth, minHeight, m.width, m.height)
		lines := wrap(text, m.width)
		return strings.Join(lines[:min(len(lines), m.height)], "\n")
	}

	l := m.layout()
	var layers []*lipgloss.Layer
	add := func(area rect, draw func(area rect) string) {
		if area.w > 0 {
			layers = append(layers, lipgloss.NewLayer(draw(area)).X(area.x).Y(area.y).Z(len(layers)))
		}
	}
	for i, area := range l.side {
		add(area, func(area rect) string { return m.drawPanel(i, area) })
	}
	add(l.main, m.drawMain)
	add(l.hints, func(area rect) string { return m.drawHints(area.w) })
	for _, p := range m.popups {
		b, area := m.place(p)
		add(area, func(area rect) string { return b.draw(m.theme, area) })
	}
	return lipgloss.NewCanvas(m.width, m.height).Compose(lipgloss.NewCompositor(layers...)).Render()
}

// panel returns the panel of the left that has the focus, or that the main
// panel shows.
func (m *model) panel() *panel { return m.panels[m.focus.side] }

// jump gives the focus to a box. Esc does not come back from it.
func (m *model) jump(to focus) tea.Cmd {
	m.focus, m.back = to, nil
	m.full = m.full && to.main
	return nil
}

// goIn gives the focus to a box, and esc comes back.
func (m *model) goIn(to focus) tea.Cmd {
	m.back = append(m.back, m.focus)
	m.focus = to
	return nil
}

// leave ends the full screen, undoes goIn, or leaves the main panel.
func (m *model) leave() tea.Cmd {
	if m.full {
		m.full = false
		return nil
	}
	if last := len(m.back) - 1; last >= 0 {
		m.focus, m.back = m.back[last], slices.Clip(m.back[:last])
		return nil
	}
	return m.jump(focus{side: m.focus.side})
}

// turnPanel goes round the panels of the left. From the main panel, it first
// comes back to them.
func (m *model) turnPanel(step int) tea.Cmd {
	side := m.focus.side
	if !m.focus.main {
		side = (side + step + len(m.panels)) % len(m.panels)
	}
	return m.jump(focus{side: side})
}

func (m *model) enlarge(step int) tea.Cmd {
	m.zoom = (m.zoom + zoom(step) + zoomCount) % zoomCount
	return nil
}

// status is what the bottom line says before the hints.
func (m *model) status() span {
	switch {
	case m.notice != "":
		return span{m.notice, m.theme.bad}
	case m.link.state != online:
		return span{string(m.link.state), m.theme.bad}
	case len(m.jobs) > 0:
		return span{m.jobs[len(m.jobs)-1].label + "...", m.theme.busy}
	case m.focus.main:
		if l, ok := m.tab().(*logs); ok && l.search != nil {
			return l.search.status(m.theme)
		}
	}
	return span{}
}
