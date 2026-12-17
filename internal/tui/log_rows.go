package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/find"
)

// logRows cuts a line of the logs into rows that fit. Long lines wrap, as in
// LazyGit, so that nothing is hidden: the end of an error often matters most.
// The matches of a search stand out, and do not change the number of rows. They
// are only in the text, so what the line comes from is put before it last.
func (t theme) logRows(line api.LogLine, width int, found matches) []string {
	if line.Type == api.LogOutput {
		source := ""
		if line.Source != api.LogSourceService {
			source = line.Source + " | "
		}
		return wrapLog(source+found.paint(t, strings.TrimRight(line.Text, " "), ""), width)
	}
	text, style := line.Text, t.muted
	switch {
	case line.Type == api.LogStart:
		text = strings.TrimSpace(api.LogStarted + " " + text)
	case line.Text != "stopped" && !strings.HasSuffix(line.Text, "exit code 0"):
		style = t.bad
	}
	before := "── "
	if line.Source != api.LogSourceService {
		before += line.Source + " "
	}
	after := ", " + line.Time.Local().Format("2006-01-02 15:04:05")
	if rest := width - lipgloss.Width(before+text+after); rest > 0 {
		after += " " + strings.Repeat("─", rest-1)
	}
	open := opening(style)
	return wrapLog(open+before+found.paint(t, text, open)+after+noStyle, width)
}

// opening is the sequence that begins a style.
func opening(style lipgloss.Style) string {
	before, _, _ := strings.Cut(style.Render("x"), "x")
	return before
}

// matches are the parts of a line that a search found.
type matches struct {
	all []find.Match
	// current is the index of the one that the user is on, or -1.
	current int
}

// paint makes the matches stand out in a text that begins with a style. The
// colours inside a match are dropped, and those after it stay as they are.
func (m matches) paint(t theme, text, style string) string {
	if len(m.all) == 0 {
		return text
	}
	var out strings.Builder
	// add writes a part of the text, and keeps its last colour sequence.
	add := func(part string, colours bool) {
		for len(part) > 0 {
			start := strings.IndexByte(part, '\x1b')
			if start < 0 {
				out.WriteString(part)
				return
			}
			end := start + strings.IndexByte(part[start:], 'm') + 1
			out.WriteString(part[:start])
			if style = part[start:end]; colours {
				out.WriteString(style)
			}
			part = part[end:]
		}
	}
	at := 0
	for i, match := range wholeMatches(text, m.all) {
		// The spaces at the end of a line are not shown.
		start, end := max(at, min(match.Start, len(text))), min(match.End, len(text))
		add(text[at:start], true)
		if i == m.current {
			out.WriteString(opening(t.current))
		} else {
			out.WriteString(opening(t.match))
		}
		add(text[start:end], false)
		out.WriteString(noStyle + style)
		at = end
	}
	add(text[at:], true)
	return out.String()
}

// wholeMatches widens those that begin or end inside a character, as a search
// for "e" in a text whose accents are apart. A colour sequence there would cut
// the character in two.
func wholeMatches(text string, all []find.Match) []find.Match {
	if isPlain(text) {
		return all
	}
	all = slices.Clone(all)
	from := 0 // the first match that ends after this place
	for at, state := 0, byte(0); at < len(text) && from < len(all); {
		_, _, length, after := ansi.DecodeSequence(text[at:], state, nil)
		end := at + length
		for i := from; i < len(all) && all[i].Start < end; i++ {
			match := &all[i]
			match.Start = min(match.Start, at)
			if match.End > at {
				match.End = max(match.End, end)
			}
			if match.End <= end {
				from = i + 1
			}
		}
		at, state = end, after
	}
	return all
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
