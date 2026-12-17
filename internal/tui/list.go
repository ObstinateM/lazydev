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
	// tag has a column of its own, between the two. When there is no room for all
	// of the row, brief takes its place, and may be empty.
	tag, brief []span
	// rather tells that the right side says more than the tag, for a panel that is
	// too small for both.
	rather bool
}

// leastRight is enough for the short details, such as an exit code. In a very
// small panel, leastLeft keeps the beginning of the name.
const leastRight, leastLeft = 13, 8

// Next to a tag, the two are cut further. Below leastDetail columns, nothing
// of the right side can be understood, and it is left out.
const leastTag, leastDetail = 5, 4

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

	column := tagColumn(rows, width)
	var lines []string
	for i := l.offset; i < min(len(rows), l.offset+height); i++ {
		style := mark{}
		if rows[i].id != "" && i == l.index {
			style = selected
		}
		lines = append(lines, rows[i].draw(t, width, column, style))
	}
	return lines
}

// tagColumn is where the tags of some rows begin, so that they are aligned. A
// long tag takes at most half of the width from what comes before.
func tagColumn(rows []row, width int) int {
	left, tag := 0, 0
	for _, r := range rows {
		if len(r.tag) == 0 {
			continue
		}
		left = max(left, lipgloss.Width(drawSpans(r.left, mark{}))+1)
		if least := r.brief; len(least) > 0 {
			tag = max(tag, lipgloss.Width(drawSpans(least, mark{})))
		} else {
			tag = max(tag, lipgloss.Width(drawSpans(r.tag, mark{})))
		}
	}
	return min(left, max(width/2, width-tag))
}

func (r row) draw(t theme, width, column int, style mark) string {
	left, tag, right := drawSpans(r.left, style), drawSpans(r.tag, style), drawSpans(r.right, style)
	space := func(width int) string { return style.on(t.plain).Render(strings.Repeat(" ", max(0, width))) }
	if len(r.right) > 0 {
		right = space(1) + right
	}
	least := min(leastRight, max(0, width-leastLeft))
	rest := func() int { return lipgloss.Width(tag) + lipgloss.Width(right) }
	if lipgloss.Width(left) >= column || column+rest() > width {
		tag = drawSpans(r.brief, style)
		if r.rather && width-width/2 < leastTag+leastDetail {
			tag = ""
		}
	}
	if tag != "" {
		if half := width / 2; lipgloss.Width(left) >= column || column+rest() > width {
			// The row leaves the column, so that a long name or tag costs nothing to
			// the other rows.
			if width-half < leastTag+leastDetail {
				right = ""
			}
			column = min(lipgloss.Width(left)+1, max(half, width-rest()))
		}
		left = ansi.Truncate(left, column-1, "…")
		tag = ansi.Truncate(tag, max(leastTag, width-column-lipgloss.Width(right)), "…")
		left += space(column-lipgloss.Width(left)) + tag
		least = 0
	}
	right = ansi.Truncate(right, min(width, max(least, width-lipgloss.Width(left))), "…")
	left = ansi.Truncate(left, width-lipgloss.Width(right), "…")
	return left + space(width-lipgloss.Width(left)-lipgloss.Width(right)) + right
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
