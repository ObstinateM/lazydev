package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ObstinateM/lazydev/internal/api"
)

// logRows cuts a line of the logs into rows that fit. Long lines wrap, as in
// LazyGit, so that nothing is hidden: the end of an error often matters most.
func (t theme) logRows(line api.LogLine, width int) []string {
	if line.Type == api.LogOutput {
		return wrapLog(line.Text, width)
	}
	text, style := line.Text, t.muted
	switch {
	case line.Type == api.LogStart:
		text = strings.TrimSpace("started " + text)
	case line.Text != "stopped" && !strings.HasSuffix(line.Text, "exit code 0"):
		style = t.bad
	}
	text = "── " + text + ", " + line.Time.Local().Format("2006-01-02 15:04:05") + " "
	if rest := width - lipgloss.Width(text); rest >= 0 {
		return []string{style.Render(text + strings.Repeat("─", rest))}
	}
	return paragraph(style, text, width)
}

const (
	noStyle = "\x1b[0m"
	tabStop = 8
)

// wrapLog cuts a text at the width, inside words too. It relies on what the
// daemon promises, see api.LogPage: the last colour sequence is the only one to
// repeat in the next row.
func wrapLog(text string, width int) []string {
	if isPlain(text) {
		rows := make([]string, 0, 1+len(text)/width)
		for len(text) > width {
			rows = append(rows, text[:width])
			text = text[width:]
		}
		return append(rows, text)
	}

	var rows []string
	var row strings.Builder
	used, style := 0, ""
	next := func() {
		if style != "" {
			row.WriteString(noStyle)
		}
		rows = append(rows, row.String())
		row.Reset()
		row.WriteString(style)
		used = 0
	}
	for state := byte(0); len(text) > 0; {
		part, size, length, after := ansi.DecodeSequence(text, state, nil)
		text, state = text[length:], after
		switch {
		case strings.HasPrefix(part, "\x1b"):
			if style = part; part == noStyle {
				style = ""
			}
		case part == "\t":
			if used == width {
				next()
			}
			size = min(tabStop-used%tabStop, width-used)
			part = strings.Repeat(" ", size)
		case used+size > width:
			next()
		}
		row.WriteString(part)
		used += size
	}
	return append(rows, row.String())
}

// isPlain tells whether every byte is one column wide.
func isPlain(text string) bool {
	for i := range len(text) {
		if text[i] < ' ' || text[i] > '~' {
			return false
		}
	}
	return true
}
