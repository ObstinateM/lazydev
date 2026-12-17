package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// box is a bordered area, drawn as in LazyGit:
//
//	╭─[0]─Logs - Config───────╮
//	│                         ▐
//	╰──────────────────1 of 3─╯
type box struct {
	// number is the key that gives the focus to the box, or "".
	number string
	// titles has one title, or the names of the tabs. open is the current one.
	titles []string
	open   int
	// hint is at the other end of the top border, and subject takes its place.
	hint    string
	subject []span
	footer  string
	// note takes the place of the footer, with a style of its own.
	note span
	// lines are the visible ones. Those that are too long are cut.
	lines []string
	// offset and total place the visible lines in the whole content, for the
	// scroll bar.
	offset, total int
	focused       bool
	alert         bool
	// input is a text that the user types, on a line of its own below the others.
	// room keeps the place of that line when there is none yet.
	input *string
	room  bool
}

// inputHeight is the line of the input and the border above it.
const inputHeight = 2

const tabSeparator = " - "

// hintMargin is what LazyGit leaves between a hint and the corner.
const hintMargin = 5

func (b box) draw(t theme, area rect) string {
	width, height := max(0, area.w-2), max(0, area.h-2)
	if b.input != nil {
		height = max(0, height-inputHeight)
	}
	border := t.plain
	switch {
	case b.alert:
		border = t.bad.Bold(true)
	case b.focused:
		border = t.active
	}

	var out strings.Builder
	titles := ansi.Truncate(b.drawTitles(t, border), max(0, width-lipgloss.Width(b.prefix())), "")
	out.WriteString(border.Render("╭" + b.prefix()))
	out.WriteString(titles)
	rest := width - lipgloss.Width(b.prefix()) - lipgloss.Width(titles)
	end, margin := border.Render(b.hint), hintMargin
	if len(b.subject) > 0 {
		end, margin = " "+drawSpans(b.subject, mark{})+" ", 1
	}
	if size := lipgloss.Width(end); size == 0 || size+margin >= rest {
		end, margin = "", 0
	}
	out.WriteString(border.Render(line(rest-lipgloss.Width(end)-margin)) + end + border.Render(line(margin)+"╮"))

	first, last := thumb(b.offset, b.total, height)
	for i := range height {
		content := ""
		if i < len(b.lines) {
			content = ansi.Truncate(b.lines[i], width, "")
		}
		right := "│"
		if i >= first && i < last {
			right = "▐"
		}
		out.WriteString("\n" + border.Render("│") + content)
		out.WriteString(strings.Repeat(" ", width-lipgloss.Width(content)) + border.Render(right))
	}

	if b.input != nil {
		const label = "Filter: "
		// The end of a long text is what the user is typing.
		text := []rune(*b.input)
		for len(text) > 0 && lipgloss.Width(label+string(text)) >= width {
			text = text[1:]
		}
		typed := label + string(text)
		out.WriteString("\n" + border.Render("├"+line(width)+"┤") + "\n" + border.Render("│"))
		out.WriteString(typed + t.plain.Reverse(true).Render(" "))
		out.WriteString(strings.Repeat(" ", max(0, width-lipgloss.Width(typed)-1)) + border.Render("│"))
	}

	footer := b.note
	if footer.text == "" {
		footer = span{b.footer, border}
	}
	corner := "─╯"
	if size := lipgloss.Width(footer.text); size == 0 || size+1 > width {
		footer.text, corner = "", "╯"
	}
	start := "╰" + line(width+1-lipgloss.Width(footer.text)-lipgloss.Width(corner))
	out.WriteString("\n" + border.Render(start) + footer.style.Render(footer.text) + border.Render(corner))
	return out.String()
}

// prefix is what stands between the corner and the titles.
func (b box) prefix() string {
	if b.number == "" {
		return "─"
	}
	return "─[" + b.number + "]─"
}

func (b box) drawTitles(t theme, border lipgloss.Style) string {
	if len(b.titles) < 2 {
		return border.Render(strings.Join(b.titles, ""))
	}
	open := t.tab
	if b.focused {
		open = open.Bold(true)
	}
	names := make([]string, len(b.titles))
	for i, name := range b.titles {
		names[i] = name
		if i == b.open {
			names[i] = open.Render(name)
		}
	}
	return strings.Join(names, tabSeparator)
}

// titleAt returns the tab drawn at a column of the top border, or -1.
func (b box) titleAt(x int) int {
	start := 1 + lipgloss.Width(b.prefix())
	for i, name := range b.titles {
		end := start + lipgloss.Width(name)
		if x >= start && x < end {
			return i
		}
		start = end + len(tabSeparator)
	}
	return -1
}

func line(width int) string { return strings.Repeat("─", max(0, width)) }

// thumb returns the rows of the scroll bar, none when everything is visible.
func thumb(offset, total, height int) (first, last int) {
	if total <= height || height == 0 {
		return 0, 0
	}
	size := max(1, height*height/total)
	first = offset * (height - size) / (total - height)
	return first, first + size
}

// position is the footer of a list.
func position(index, total int) string { return fmt.Sprintf("%d of %d", index, total) }
