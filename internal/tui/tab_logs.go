package tui

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// maxRows is how many rows of the screen a logs tab keeps. It loads the others
// again when the user goes there, so the length of the logs does not matter.
const maxRows = 10000

// logs shows what the selected service prints. It has a part of the logs
// without any hole in it. While it follows, a stream adds the new lines at the
// end. Once the user scrolls up, the stream stops and the text stays still:
// more lines are loaded when the user comes near one of the ends.
type logs struct {
	// about says whose logs these are, and which daemon gave them.
	about logSubject
	lines []logLine
	// rows are the lines cut to this width, and top is the first visible one. It
	// may be out of range while the lines that it needs are on their way.
	rows  []string
	width int
	top   int
	// unfinished has the rows of the last lines, which have no end yet.
	unfinished []string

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

	// turn changes when the answers on their way are no longer wanted.
	turn int
	// busy is true while a stream is open or a page is on its way, and cancel
	// ends it.
	busy   bool
	cancel context.CancelFunc
	// err is why the last request failed. Another one goes out after retry.
	err   error
	retry time.Time
}

type logSubject struct {
	client             *client.Client
	workspace, service string
}

type logLine struct {
	api.LogLine
	// rows is how many rows the line takes.
	rows int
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

func (l *logs) title() string   { return "Logs" }
func (l *logs) keys() []binding { return nil }

func (l *logs) scroll(_ *model, delta int) {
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

func (l *logs) draw(m *model, width, height int) content {
	t := m.theme
	total := len(l.rows) + len(l.unfinished)
	if total == 0 {
		_, found := m.service()
		switch {
		case !found:
			return content{lines: t.nothing(width, "Nothing is selected.")}
		case l.err != nil && !errors.Is(l.err, io.EOF):
			return content{lines: t.nothing(width, "Cannot read the logs.", "", l.err.Error())}
		case !l.loaded:
			return content{}
		}
		return content{lines: t.nothing(width, "No logs yet.", "",
			"What the service prints will be here, and stay after it ends.")}
	}
	c := content{offset: max(0, min(l.top, total-height)), total: total}
	for i := c.offset; i < min(total, c.offset+height); i++ {
		if i < len(l.rows) {
			c.lines = append(c.lines, l.rows[i])
		} else {
			c.lines = append(c.lines, l.unfinished[i-len(l.rows)])
		}
	}
	if l.paused {
		c.note = span{"Paused, scroll to the end to follow", t.busy}
		if m.focus.main {
			c.note.text = "Paused, > to follow"
		}
	}
	return c
}

// watch does what the last message calls for: it starts or stops a stream,
// fulfils the wish of the user, and loads the lines that come next.
func (l *logs) watch(m *model, open bool) tea.Cmd {
	area := m.layout().main
	width, height := area.w-2, area.h-2
	ws, _ := m.workspace()
	service, found := m.service()
	if !open || !found || m.link.state != online || width < 1 || height < 1 {
		l.stop()
		return nil
	}
	if about := (logSubject{m.link.client, ws.ID, service.Name}); about != l.about {
		l.stop()
		*l = logs{about: about, width: width, turn: l.turn}
	}
	l.resize(m.theme, width)

	end := max(0, len(l.rows)+len(l.unfinished)-height)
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
	case l.busy || time.Now().Before(l.retry):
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

// stop forgets the stream or the page on its way. The lines stay, and the next
// request goes on from them.
func (l *logs) stop() {
	if l.busy {
		l.cancel()
		l.busy = false
		l.turn++
	}
}

// start returns the context of a new request, and a function that tells
// whether its answer is still wanted.
func (l *logs) start(m *model) (ctx context.Context, wanted func() bool) {
	l.stop()
	l.turn++
	l.busy = true
	ctx, l.cancel = context.WithCancel(m.ctx)
	turn := l.turn
	return ctx, func() bool { return turn == l.turn }
}

func (l *logs) failed(err error) {
	l.stop()
	l.err, l.retry = err, time.Now().Add(time.Second)
}

// read asks for one page.
func (l *logs) read(m *model, query api.LogQuery, use func(page api.LogPage)) tea.Cmd {
	ctx, wanted := l.start(m)
	about := l.about
	query.Services = []string{about.service}
	return func() tea.Msg {
		page, err := about.client.Logs(ctx, about.workspace, query)
		return update(func(*model) tea.Cmd {
			switch {
			case !wanted():
			case err != nil:
				l.failed(err)
			default:
				l.stop()
				l.err = nil
				use(page)
			}
			return nil
		})
	}
}

// follow opens a stream from the last line on.
func (l *logs) follow(m *model) tea.Cmd {
	ctx, wanted := l.start(m)
	about := l.about
	query := api.LogQuery{Services: []string{about.service}, After: l.cursor}
	return func() tea.Msg {
		stream, err := about.client.FollowLogs(ctx, about.workspace, query)
		return update(func(*model) tea.Cmd {
			switch {
			case err == nil && wanted():
				return l.next(stream, wanted)
			case err == nil:
				stream.Close()
			case wanted():
				l.failed(err)
			}
			return nil
		})
	}
}

// next waits for a page of the stream. The daemon sends at most 20 of them per
// second, whatever the service prints, and skips what does not fit. So the UI
// always has time for the keys.
func (l *logs) next(stream *client.LogStream, wanted func() bool) tea.Cmd {
	return func() tea.Msg {
		page, err := stream.Next()
		return update(func(m *model) tea.Cmd {
			switch {
			case !wanted():
				stream.Close()
				return nil
			case err != nil:
				stream.Close()
				l.failed(err)
				return nil
			}
			l.err = nil
			l.append(m.theme, page)
			return l.next(stream, wanted)
		})
	}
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
	_, l.unfinished = l.cut(t, nil, nil, page.Unfinished)
	// The oldest lines make room.
	count, rows := 0, 0
	for len(l.rows)-rows > maxRows && count < len(l.lines)-1 {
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
		l.rows = l.rows[:len(l.rows)-l.lines[last].rows]
		l.lines = l.lines[:last]
		l.cursor, l.newer, l.unfinished = l.lines[last-1].Seq, true, nil
	}
}

// resize cuts the lines again for another width. The first visible line stays
// the first.
func (l *logs) resize(t theme, width int) {
	if width == l.width {
		return
	}
	l.width = width
	first, rows := 0, 0
	for first < len(l.lines) && rows+l.lines[first].rows <= l.top {
		rows += l.lines[first].rows
		first++
	}
	lines := make([]api.LogLine, len(l.lines))
	for i, line := range l.lines {
		lines[i] = line.LogLine
	}
	l.lines, l.rows = l.cut(t, nil, nil, lines)
	l.unfinished = nil // they come again with the next page
	l.top = 0
	for _, line := range l.lines[:first] {
		l.top += line.rows
	}
	if !l.paused {
		l.stop()
	}
}

// cut adds lines, and the rows that they make.
func (l *logs) cut(t theme, lines []logLine, rows []string, more []api.LogLine) ([]logLine, []string) {
	for _, line := range more {
		before := len(rows)
		rows = append(rows, t.logRows(line, l.width)...)
		lines = append(lines, logLine{line, len(rows) - before})
	}
	return lines, rows
}
