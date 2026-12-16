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

// wrapLog cuts a text between words, or inside of one that would leave half of
// a row empty. The space at the cut goes away. It relies on what the daemon
// promises, see api.LogPage: the last colour sequence is the only one to repeat
// in the next row.
func wrapLog(text string, width int) []string {
	if isPlain(text) {
		return wrapPlain(text, width)
	}

	var rows []string
	// row is the current one, used its width, and style the last sequence.
	row, used, style := "", 0, ""
	// space is the last one of the row, where it can be cut.
	var space struct {
		at, used int
		style    string
	}
	next := func(at int, styled, rest string) {
		if styled != "" {
			rows = append(rows, row[:at]+noStyle)
		} else {
			rows = append(rows, row[:at])
		}
		row = styled + rest
		space.used = 0
	}
	for state := byte(0); len(text) > 0; {
		part, size, length, after := ansi.DecodeSequence(text, state, nil)
		text, state = text[length:], after
		if strings.HasPrefix(part, "\x1b") {
			if style = part; part == noStyle {
				style = ""
			}
			row += part
			continue
		}
		if part == "\t" && used < width {
			size = min(tabStop-used%tabStop, width-used)
			part = strings.Repeat(" ", size)
		}
		if used+size > width {
			if part == " " || part == "\t" {
				next(len(row), style, "")
				used = 0
				continue
			}
			if space.used > width/2 {
				used -= space.used + 1
				next(space.at, space.style, row[space.at+1:])
			} else {
				next(len(row), style, "")
				used = 0
			}
		}
		if part == " " {
			space.at, space.used, space.style = len(row), used, style
		}
		row += part
		used += size
	}
	return append(rows, row)
}

// wrapPlain is the same for a text of simple characters, which most lines are.
func wrapPlain(text string, width int) []string {
	text = strings.TrimRight(text, " ")
	rows := make([]string, 0, 1+len(text)/width)
	for len(text) > width {
		cut, space := width, 0
		if last := strings.LastIndexByte(text[:width+1], ' '); last > width/2 {
			cut, space = last, 1
		}
		rows = append(rows, text[:cut])
		text = text[cut+space:]
	}
	return append(rows, text)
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
