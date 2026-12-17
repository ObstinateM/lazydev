package tui

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/nametag"
)

// maxRows is how many rows of the screen a logs tab keeps. It loads the others
// again when the user goes there, so the length of the logs does not matter.
// Those that are less than nearRows from the screen stay in any case.
const maxRows, nearRows = 10000, 500

// logs shows what the selected service prints, or all of them together. It has a
// part of the logs without any hole in it. While it follows, a stream adds the
// new lines at the end. Once the user scrolls up, the stream stops and the text
// stays still: more lines are loaded when the user comes near one of the ends.
type logs struct {
	// errand is the stream or the page on its way.
	errand
	// about says whose logs these are, and which daemon gave them.
	about logSubject
	lines []logLine
	// rows are the lines cut to this width, and top is the first visible one. It
	// may be out of range while the lines that it needs are on their way.
	rows  []string
	width int
	top   int
	// unfinished has the last lines, which have no end yet, and their rows.
	unfinished     []logLine
	unfinishedRows []string
	// names are in front of the lines when they come from several services. full
	// is the width with them.
	names nametag.Tags
	full  int
	// place keeps what the user was reading when the width changes.
	place *logPlace

	// loaded is true after the first answer.
	loaded bool
	// paused is true when the tab does not follow.
	paused bool
	// older is true when there are lines before the first one, and newer when
	// there surely are some after the last one.
	older, newer bool
	// cursor is the place after the last line.
	cursor uint64
	// wish is where the user wants to go. The next watch does it.
	wish logWish
	// search is nil when there is none.
	search *logSearch
}

// logSubject is one service, or all those of the workspace, without a name. ids
// tells when it is not about the same ones any more: the lines of a new one may
// belong between those that are here, and a service that moves to another file
// is another one.
type logSubject struct {
	client                  *client.Client
	workspace, service, ids string
}

// services are the names for a request, which takes none for all of them.
func (s logSubject) services() []string {
	if s.service == "" {
		return nil
	}
	return []string{s.service}
}

type logLine struct {
	api.LogLine
	// rows is how many rows the line takes.
	rows int
}

// logPlace is the first row on the screen: one of those that a line had at some
// width. It stays the same until the user moves, so that another width and back
// changes nothing.
type logPlace struct {
	line       uint64
	row, width int
}

type logWish int

const (
	stay logWish = iota
	// goUp and goDown follow a move of top, which may be out of range.
	goUp
	goDown
	goFirst
	goLast
)

func logsTab() tab { return &logs{} }

func (l *logs) title() string { return "Logs" }

func (l *logs) scroll(_ *model, delta int) {
	l.place = nil
	if l.search != nil {
		l.search.coming = false
	}
	switch {
	case delta <= -far:
		l.wish = goFirst
	case delta >= far:
		l.wish = goLast
	case delta < 0:
		l.wish = goUp
		l.top += delta
	default:
		l.wish = goDown
		l.top += delta
	}
}

// logSubject is what the logs tab of the current panel is about.
func (m *model) logSubject() (logSubject, bool) {
	ws, _ := m.workspace()
	if m.onAll() {
		ids := make([]string, len(ws.Services))
		for i, service := range ws.Services {
			ids[i] = service.ID
		}
		return logSubject{client: m.link.client, workspace: ws.ID, ids: strings.Join(ids, " ")}, true
	}
	service, found := m.service()
	return logSubject{client: m.link.client, workspace: ws.ID, service: service.Name, ids: service.ID}, found
}

func (l *logs) count() int { return len(l.rows) + len(l.unfinishedRows) }

func (l *logs) draw(m *model, width, height int) content {
	t := m.theme
	// The lines of the last selection stay for its return, out of sight.
	if _, found := m.logSubject(); !found {
		return content{lines: t.nothing(width, "Nothing is selected.")}
	}
	total := l.count()
	if total == 0 {
		switch {
		case l.err != nil && !errors.Is(l.err, io.EOF):
			return content{lines: t.nothing(width, "Cannot read the logs.", "", l.err.Error())}
		case !l.loaded:
			return content{}
		case m.onAll():
			return content{lines: t.nothing(width, "No logs yet.", "",
				"What the services and the databases print will be here, and stay after they end.")}
		}
		return content{lines: t.nothing(width, "No logs yet.", "",
			"What the service prints will be here, and stay after it ends.")}
	}
	c := content{offset: max(0, min(l.top, total-height)), total: total}
	l.visit(c.offset, c.offset+height, func(line logLine, row int, rows []string) {
		if found := l.search.matches(line.LogLine); len(found.all) > 0 {
			rows = t.logRows(line.LogLine, l.width, found)
		}
		for i := max(0, c.offset-row); i < min(len(rows), c.offset+height-row); i++ {
			c.lines = append(c.lines, l.prefix(t, line.Service, i == 0)+rows[i])
		}
	})
	if l.paused {
		c.note = span{"Paused, scroll to the end to follow", t.busy}
		if m.focus.main {
			c.note.text = "Paused, > to follow"
		}
	}
	return c
}

// prefix is the name of the service. The other rows of a long line only have
// its colour.
func (l *logs) prefix(t theme, service string, first bool) string {
	if l.names.Width == 0 {
		return ""
	}
	tag := l.names.Of(service)
	if !first {
		tag.Label = strings.Repeat(" ", l.names.Width)
	}
	return tag.Style(t.profile).Render(tag.Label+" │") + " "
}

// prefixGap is what prefix adds to the name.
const prefixGap = 3

// visit gives the lines that have a row between two places, with the place of
// their first one.
func (l *logs) visit(from, to int, visit func(line logLine, row int, rows []string)) {
	row := 0
	for _, part := range []struct {
		lines []logLine
		rows  []string
	}{{l.lines, l.rows}, {l.unfinished, l.unfinishedRows}} {
		start := row
		for _, line := range part.lines {
			if row >= to {
				return
			}
			if row+line.rows > from {
				visit(line, row, part.rows[row-start:row-start+line.rows])
			}
			row += line.rows
		}
	}
}

// watch does what the last message calls for: it starts or stops a stream,
// fulfils the wish of the user, and loads the lines that come next.
func (l *logs) watch(m *model, open bool) tea.Cmd {
	area := m.layout().main
	width, height := area.w-2, area.h-2
	about, found := m.logSubject()
	if !open || !found || m.link.state != online || width < 1 || height < 1 {
		l.stop()
		if l.search != nil {
			l.search.stop()
		}
		return nil
	}
	if about != l.about {
		l.stop()
		l.endSearch()
		*l = logs{about: about, errand: errand{turn: l.errand.turn}}
	}
	l.resize(m, width)
	if !l.paused && l.wish == stay {
		l.top = max(0, l.count()-height)
	}
	return tea.Batch(l.watchSearch(m), l.watchLines(m, height))
}

func (l *logs) watchLines(m *model, height int) tea.Cmd {
	end := max(0, l.count()-height)
	wish := l.wish
	l.wish = stay
	switch {
	case !l.loaded:
		// There is nothing to move in yet.
	case wish == goFirst && l.older:
		l.pause()
		return l.read(m, api.LogQuery{First: true}, func(page api.LogPage) {
			l.replace(m.theme, page)
			l.older, l.newer = false, page.More
		})
	case wish == goFirst:
		l.top = 0
	case wish == goLast:
		if l.paused {
			l.stop()
			l.paused, l.newer = false, false
		}
	}
	if (wish == goUp || wish == goFirst) && l.top < end {
		l.pause()
	}
	if !l.paused {
		l.top = end
	}
	reached := wish == goDown && l.top >= end
	// Near an end that has more to load, the user may already be past it. The
	// text then moves once the lines are there.
	lowest, highest := 0, end
	if l.older {
		lowest = -height
	}
	if l.newer {
		highest += height
	}
	l.top = max(lowest, min(l.top, highest))

	switch {
	case !l.free():
		return nil
	case !l.paused:
		return l.follow(m)
	case l.older && l.top < height:
		query := api.LogQuery{}
		if len(l.lines) > 0 {
			query.Before = l.lines[0].Seq
		}
		return l.read(m, query, func(page api.LogPage) { l.prepend(m.theme, page) })
	case reached, l.newer && l.top > end-height:
		// What came in the meantime may be more than one page. The user goes
		// through it, and the tab follows again after the last line.
		return l.read(m, api.LogQuery{After: l.cursor, First: true}, func(page api.LogPage) {
			l.append(m.theme, page)
			l.newer = page.More
			l.paused = page.More || !reached
		})
	}
	return nil
}

func (l *logs) pause() {
	if !l.paused {
		l.stop()
		l.paused = true
	}
}

// read asks for one page.
func (l *logs) read(m *model, query api.LogQuery, use func(page api.LogPage)) tea.Cmd {
	about := l.about
	query.Services = about.services()
	return fetch(&l.errand, m.ctx, func(ctx context.Context) (api.LogPage, error) {
		return about.client.Logs(ctx, about.workspace, query)
	}, func(_ *model, page api.LogPage) { use(page) })
}

// follow opens a stream from the last line on. The daemon sends at most 20
// pages per second, whatever the services print, and skips what does not fit.
// So the UI always has time for the keys.
func (l *logs) follow(m *model) tea.Cmd {
	about, query := l.about, api.LogQuery{Services: l.about.services(), After: l.cursor}
	return listenTo(&l.errand, m.ctx, func(ctx context.Context) (*client.LogStream, error) {
		return about.client.FollowLogs(ctx, about.workspace, query)
	}, func(m *model, page api.LogPage) { l.append(m.theme, page) })
}

// replace shows a page instead of what was there.
func (l *logs) replace(t theme, page api.LogPage) {
	l.lines, l.rows, l.top = nil, nil, 0
	l.older = page.More
	l.add(t, page)
}

// append adds the lines that come after the last one.
func (l *logs) append(t theme, page api.LogPage) {
	skipped := page.Lost || page.More && !l.paused
	if !l.loaded || skipped {
		// The lines in between would make a hole.
		l.replace(t, page)
		l.older = page.More || page.Lost
		return
	}
	l.add(t, page)
}

func (l *logs) add(t theme, page api.LogPage) {
	l.loaded, l.cursor = true, page.Cursor
	l.lines, l.rows = l.cut(t, l.lines, l.rows, page.Lines)
	l.unfinished, l.unfinishedRows = l.cut(t, nil, nil, page.Unfinished)
	// The oldest lines make room.
	count, rows := 0, 0
	for len(l.rows)-rows > maxRows && count < len(l.lines)-1 {
		if l.paused && rows+l.lines[count].rows > l.top-nearRows {
			break
		}
		rows += l.lines[count].rows
		count++
	}
	if count > 0 {
		l.lines, l.rows = slices.Clone(l.lines[count:]), slices.Clone(l.rows[rows:])
		l.top -= rows
		l.older = true
	}
}

// prepend adds the lines that come before the first one. The text on the
// screen does not move.
func (l *logs) prepend(t theme, page api.LogPage) {
	l.older = page.More
	lines, rows := l.cut(t, nil, nil, page.Lines)
	l.top += len(rows)
	l.lines, l.rows = append(lines, l.lines...), append(rows, l.rows...)
	// The last lines make room. They are loaded again on the way back.
	for len(l.rows) > maxRows && len(l.lines) > 1 {
		last := len(l.lines) - 1
		rest := len(l.rows) - l.lines[last].rows
		if rest < l.top+nearRows {
			break
		}
		l.lines, l.rows = l.lines[:last], l.rows[:rest]
		l.cursor, l.newer = l.lines[last-1].Seq, true
		l.unfinished, l.unfinishedRows = nil, nil
	}
}

// resize cuts the lines again for another width. What is at the top of the
// screen stays there.
func (l *logs) resize(m *model, full int) {
	if full == l.full {
		return
	}
	place := l.place
	if place == nil {
		l.visit(l.top, l.top+1, func(line logLine, row int, _ []string) {
			if place = (&logPlace{line.Seq, max(0, l.top-row), l.width}); line.Seq == 0 {
				place.line = beyond
			}
		})
	}
	l.full, l.width, l.names = full, full, nametag.Tags{}
	if l.about.service == "" {
		ws, _ := m.workspace()
		l.names = nametag.New(ws.Services, ws.Services, nametag.Limit(full))
		l.width -= l.names.Width + prefixGap
	}
	again := func(lines []logLine) ([]logLine, []string) {
		plain := make([]api.LogLine, len(lines))
		for i, line := range lines {
			plain[i] = line.LogLine
		}
		return l.cut(m.theme, nil, nil, plain)
	}
	l.lines, l.rows = again(l.lines)
	l.unfinished, l.unfinishedRows = again(l.unfinished)
	if !l.paused {
		return
	}
	if l.place = place; place != nil {
		l.top = 0
		for _, line := range l.lines {
			if line.Seq >= place.line {
				l.top += min(place.row*place.width/l.width, line.rows-1)
				break
			}
			l.top += line.rows
		}
	}
}

// cut adds lines, and the rows that they make.
func (l *logs) cut(t theme, lines []logLine, rows []string, more []api.LogLine) ([]logLine, []string) {
	for _, line := range more {
		before := len(rows)
		rows = append(rows, t.logRows(line, l.width, matches{})...)
		lines = append(lines, logLine{line, len(rows) - before})
	}
	return lines, rows
}
