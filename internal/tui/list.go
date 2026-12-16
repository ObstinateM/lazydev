package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// span is a piece of text with one style. Rows are made of spans, because the
// selected one changes the style of each of them.
type span struct {
	text  string
	style lipgloss.Style
}

// row is one line of a list. When both sides do not fit, right is cut first,
// down to leastRight columns, then left.
type row struct {
	// id keeps the selection on the same thing while the list changes. A row
	// without one is a headline and cannot be selected.
	id          string
	left, right []span
}

// leastRight is enough for the short details, such as an exit code.
const leastRight = 13

// list is the selection and the scrolling of a panel or of a menu. It does not
// own its rows: they are made again from the state each time.
type list struct {
	selected string
	// index is where the selected row was, to select a neighbour once it is
	// gone.
	index  int
	offset int
	// free lets the mouse wheel show other rows than the selected one, until
	// the selection moves.
	free bool
}

// follow finds the selected row again after a change.
func (l *list) follow(rows []row) {
	for i, r := range rows {
		if r.id != "" && r.id == l.selected {
			l.index = i
			return
		}
	}
	l.selected = ""
	l.move(rows, 0)
}

// move selects another row. At the ends it stays where it is.
func (l *list) move(rows []row, delta int) {
	target, step := min(max(0, l.index+delta), max(0, len(rows)-1)), 1
	if delta < 0 {
		step = -1
	}
	if !l.choose(rows, target, step) {
		l.choose(rows, target, -step)
	}
}

// choose selects the first row that can be, from an index on.
func (l *list) choose(rows []row, index, step int) bool {
	for ; index >= 0 && index < len(rows); index += step {
		if rows[index].id != "" {
			l.selected, l.index, l.free = rows[index].id, index, false
			return true
		}
	}
	return false
}

func (l *list) scroll(delta int) { l.offset, l.free = l.offset+delta, true }

// at returns the index of the row drawn on a line.
func (l *list) at(line int) int { return l.offset + line }

// draw returns the visible rows, and adjusts the offset to this height.
func (l *list) draw(t theme, rows []row, width, height int, selected mark) []string {
	if !l.free {
		top := l.index
		for top > 0 && top <= len(rows) && rows[top-1].id == "" {
			top--
		}
		l.offset = max(min(l.offset, top), l.index-height+1)
	}
	l.offset = max(0, min(l.offset, len(rows)-height))

	var lines []string
	for i := l.offset; i < min(len(rows), l.offset+height); i++ {
		style := mark{}
		if rows[i].id != "" && i == l.index {
			style = selected
		}
		lines = append(lines, rows[i].draw(t, width, style))
	}
	return lines
}

func (r row) draw(t theme, width int, style mark) string {
	left, right := drawSpans(r.left, style), drawSpans(r.right, style)
	if len(r.right) > 0 {
		right = style.on(t.plain).Render(" ") + right
	}
	right = ansi.Truncate(right, min(width, max(leastRight, width-lipgloss.Width(left))), "…")
	left = ansi.Truncate(left, width-lipgloss.Width(right), "…")
	space := strings.Repeat(" ", width-lipgloss.Width(left)-lipgloss.Width(right))
	return left + style.on(t.plain).Render(space) + right
}

func drawSpans(spans []span, style mark) string {
	var out strings.Builder
	for _, s := range spans {
		out.WriteString(style.on(s.style).Render(s.text))
	}
	return out.String()
}

// footer is the place of the selection among the rows that can be selected.
func (l *list) footer(rows []row) string {
	current, total := 0, 0
	for i, r := range rows {
		if r.id == "" {
			continue
		}
		total++
		if i == l.index {
			current = total
		}
	}
	return position(current, total)
}
