package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
)

// theme holds the styles of the UI. As in LazyGit, the colours are the 16 of
// the terminal, so that they follow the palette that the user chose for a light
// or a dark background. Only the background of the selected row needs to know
// which of the two it is.
type theme struct {
	plain  lipgloss.Style
	strong lipgloss.Style
	// muted is for what matters less. It is not a grey: some palettes give the
	// grey of the 16 colours the same value as the background.
	muted lipgloss.Style
	// active is the border of the box that has the focus, tab the open tab.
	active lipgloss.Style
	tab    lipgloss.Style
	key    lipgloss.Style
	path   lipgloss.Style
	hint   lipgloss.Style

	good lipgloss.Style
	busy lipgloss.Style
	bad  lipgloss.Style
	// away is for what is not on this machine, changed for what a config sets.
	away    lipgloss.Style
	changed lipgloss.Style

	// selected marks the row that keys act on, parked the same row while the
	// focus is elsewhere.
	selected, parked mark
}

// mark is what a selected row adds to the style of its text.
type mark struct {
	background    color.Color
	bold, reverse bool
	// flat drops the colours of the text, which are hard to read on a strong
	// background. The symbols and the words still tell the state.
	flat bool
}

func (m mark) on(style lipgloss.Style) lipgloss.Style {
	if m.flat {
		style = style.UnsetForeground().UnsetFaint()
	}
	if m.background != nil {
		style = style.Background(m.background)
	}
	if m.bold {
		style = style.Bold(true)
	}
	if m.reverse {
		style = style.Reverse(true)
	}
	return style
}

func newTheme(dark bool, profile colorprofile.Profile) theme {
	plain := lipgloss.NewStyle()
	t := theme{
		plain:    plain,
		strong:   plain.Bold(true),
		muted:    plain.Faint(true),
		active:   plain.Foreground(lipgloss.Green).Bold(true),
		tab:      plain.Foreground(lipgloss.Green),
		key:      plain.Foreground(lipgloss.Cyan),
		path:     plain.Foreground(lipgloss.Magenta),
		hint:     plain.Foreground(lipgloss.Blue),
		good:     plain.Foreground(lipgloss.Green),
		busy:     plain.Foreground(lipgloss.Yellow),
		bad:      plain.Foreground(lipgloss.Red),
		away:     plain.Foreground(lipgloss.Magenta),
		changed:  plain.Foreground(lipgloss.Cyan),
		selected: mark{bold: true, background: lipgloss.Blue, flat: true},
		parked:   mark{bold: true, background: lipgloss.Color("#4d4d4d")},
	}
	if !dark {
		t.selected = mark{bold: true, background: lipgloss.Color("#b9d3ff")}
		t.parked.background = lipgloss.Color("#dcdcdc")
	}
	if profile <= colorprofile.Ascii {
		t.selected = mark{bold: true, reverse: true, flat: true}
		t.parked = mark{bold: true}
		t.tab = plain.Underline(true)
	}
	return t
}

// state returns the symbol of a state and its style. The symbols differ, because
// colours do not reach everybody. Only done and exited share one, and the list
// adds the word. The usual half circles and round arrows are missing from common
// fonts such as JetBrains Mono.
func (t theme) state(state api.State) span {
	switch state {
	case api.StateRunning:
		return span{"●", t.good}
	case api.StateWaiting:
		return span{"◌", t.busy}
	case api.StateStarting:
		return span{"◔", t.busy}
	case api.StateStopping:
		return span{"◕", t.busy}
	case api.StateRestarting:
		return span{"△", t.bad}
	case api.StateFailed:
		return span{"✗", t.bad}
	case api.StateDone:
		return span{"✓", t.good}
	case api.StateExited:
		return span{"✓", t.plain}
	case api.StateStopped:
		return span{"○", t.plain}
	case api.StateRemote:
		return span{"◇", t.away}
	case api.StateOff:
		return span{"–", t.muted}
	case api.StateSkipped:
		return span{"»", t.busy}
	default:
		return span{"?", t.busy}
	}
}
