package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/find"
)

// logSearch is a search in a logs tab. The daemon looks in everything that it
// keeps, so old lines are found and the total is right. It tells where the
// matches nearest to one place are, and again when new lines change that.
type logSearch struct {
	errand
	text string
	find *find.Text

	// near is the place that the daemon is asked about. found is its last
	// answer, nil at first, and answered the place that this one is about.
	near, answered uint64
	found          *api.LogMatches

	// line is the Seq of the line where the user is, 0 before the first match,
	// and index the match in this line.
	line  uint64
	index int
	// coming is true while the text around this line is on its way.
	coming bool
	// step is where the user wants to go, nil once it is done.
	step *logStep
}

// logStep goes to the first match after a place, or with up to the last one
// before it. There may be no match at the place itself.
type logStep struct {
	line  uint64
	index int
	up    bool
}

// beyond is after every line.
const beyond = math.MaxInt64

// searchKey begins a search from the list of the services.
var searchKey = binding{
	keys: []string{"/"}, label: "Search the logs", off: (*model).noLogs,
	run: func(m *model) tea.Cmd {
		l := m.panel().logs()
		m.openTab(slices.Index(m.panel().tabs, tab(l)))
		m.goIn(focus{side: m.focus.side, main: true})
		return l.ask(m)
	},
}

// noLogs is why there is nothing to search in.
func (m *model) noLogs() string {
	if m.link.state == stopped {
		return "the daemon is stopped"
	}
	if m.onAll() {
		return m.away()
	}
	return m.noService()
}

// keys are first those of the search, so that esc ends it before anything else.
func (l *logs) keys() []binding {
	open := binding{keys: []string{"/"}, label: "Search", hint: true, off: (*model).noLogs, run: l.ask}
	if l.search == nil {
		return []binding{open}
	}
	open.hint = false
	return []binding{
		{keys: []string{"n"}, label: "Next match", hint: true, run: func(m *model) tea.Cmd { return l.next(m, false) }},
		{keys: []string{"esc"}, label: "End the search", hint: true, run: func(*model) tea.Cmd { l.endSearch(); return nil }},
		{keys: []string{"N"}, label: "Previous match", hint: true, run: func(m *model) tea.Cmd { return l.next(m, true) }},
		open,
	}
}

// ask lets the user type what to look for. The newest lines matter most in a
// log, so the search begins with the last match on the screen, or with the one
// before when the screen has none.
func (l *logs) ask(m *model) tea.Cmd {
	m.prompt = &prompt{label: "Search: ", done: func(m *model, text string) {
		l.endSearch()
		_, last := l.seen(m)
		l.search = &logSearch{text: text, find: find.New(text), near: last + 1, step: &logStep{line: last + 1, up: true}}
	}}
	return nil
}

func (l *logs) endSearch() {
	if l.search != nil {
		l.search.stop()
		l.search = nil
	}
}

// next goes to the next match or to the one before. It counts from the match
// where the user is, or from the screen when that one is out of sight.
func (l *logs) next(m *model, up bool) tea.Cmd {
	s := l.search
	first, last := l.seen(m)
	switch {
	case s.coming, s.line > 0 && s.line >= first && s.line <= last:
		s.step = &logStep{s.line, s.index, up}
	case up:
		s.step = &logStep{last + 1, 0, up}
	default:
		s.step = &logStep{first, -1, up}
	}
	return nil
}

// seen returns the Seq of the first and of the last line on the screen.
func (l *logs) seen(m *model) (first, last uint64) {
	// What has no end yet comes after all the rest, as what is about to come.
	first, last = beyond-1, beyond-1
	l.visit(l.top, l.top+m.layout().main.h-2, func(line logLine, _ int, _ []string) {
		if line.Seq > 0 {
			first, last = min(first, line.Seq), line.Seq
		}
	})
	if !l.paused {
		last = beyond - 1
	}
	return first, last
}

// watchSearch asks the daemon, then goes where the user wants.
func (l *logs) watchSearch(m *model) tea.Cmd {
	s := l.search
	if s == nil {
		return nil
	}
	var show tea.Cmd
	if s.walk() {
		show = l.show(m)
	}
	if s.answered == s.near && s.step == nil && s.line > 0 && s.line != s.near && s.number() == 0 {
		// So many matches came since that the current one is not in the answer.
		s.stop()
		s.near = s.line
	}
	if !s.free() {
		return show
	}
	about, near := l.about, s.near
	search := api.LogSearch{Services: about.services(), Text: s.text, Near: near}
	return tea.Batch(show, listenTo(&s.errand, m.ctx, func(ctx context.Context) (*client.Stream[api.LogMatches], error) {
		return about.client.SearchLogs(ctx, about.workspace, search)
	}, func(_ *model, found api.LogMatches) { s.found, s.answered = &found, near }))
}

// walk does the step of the user, and tells whether there is another match to
// show. After the last match comes the first one, as in LazyGit. The daemon only
// gave the matches around one place, so the step may have to wait for others.
func (s *logSearch) walk() bool {
	if s.step == nil || s.found == nil || s.answered != s.near {
		return false
	}
	step, lines, count := *s.step, s.found.Lines, 0
	s.step = nil
	if len(lines) == 0 {
		return false
	}
	for _, line := range lines {
		count += line.Count
	}
	oldest, newest := lines[0], lines[len(lines)-1]
	isFirst, isLast := s.found.Before == 0, s.found.Before+count == s.found.Total
	if isFirst || step.line >= oldest.Seq {
		if isLast || step.line <= newest.Seq {
			if s.reach(step, lines) {
				return true
			}
			// There is nothing on this side, so the step goes on from the other end.
			if step.up && isFirst {
				step.line, step.index = beyond, 0
				if isLast {
					return s.reach(step, lines)
				}
			} else if !step.up && isLast {
				step.line, step.index = 0, 0
				if isFirst {
					return s.reach(step, lines)
				}
			}
		}
	}
	s.stop()
	s.near, s.step = step.line, &step
	return false
}

// reach finds the match of a step in some lines.
func (s *logSearch) reach(step logStep, lines []api.LogMatch) bool {
	if step.up {
		for _, line := range slices.Backward(lines) {
			if line.Seq == step.line && step.index > 0 {
				s.line, s.index = line.Seq, min(step.index, line.Count)-1
				return true
			}
			if line.Seq < step.line {
				s.line, s.index = line.Seq, line.Count-1
				return true
			}
		}
		return false
	}
	for _, line := range lines {
		if line.Seq == step.line && step.index+1 < line.Count {
			s.line, s.index = line.Seq, step.index+1
			return true
		}
		if line.Seq > step.line {
			s.line, s.index = line.Seq, 0
			return true
		}
	}
	return false
}

// number is the place of the current match among all of them, 0 without one.
func (s *logSearch) number() int {
	before := s.found.Before
	for _, line := range s.found.Lines {
		if line.Seq == s.line {
			return before + s.index + 1
		}
		before += line.Count
	}
	return 0
}

func (s *logSearch) status(t theme) span {
	text := "'" + ansi.Truncate(s.text, 24, "…") + "'"
	switch {
	case s.err != nil && !errors.Is(s.err, io.EOF):
		return span{"Cannot search: " + s.err.Error(), t.bad}
	case s.found == nil:
		return span{"Searching " + text + "...", t.busy}
	case s.found.Total == 0:
		return span{"No match for " + text, t.busy}
	}
	if number := s.number(); number > 0 {
		return span{fmt.Sprintf("Matches for %s (%d of %d)", text, number, s.found.Total), t.strong}
	}
	return span{fmt.Sprintf("Matches for %s (%d)", text, s.found.Total), t.strong}
}

// matches returns those of a line. One without an end has none yet: the daemon
// counts it once it is whole.
func (s *logSearch) matches(line api.LogLine) matches {
	if s == nil || line.Seq == 0 {
		return matches{}
	}
	text, current := line.Text, -1
	if line.Type == api.LogStart {
		text = api.LogStarted
	}
	if line.Seq == s.line {
		current = s.index
	}
	return matches{s.find.All(text), current}
}

// show brings the current match on the screen. The text only moves when the
// match is not there yet. What surrounds it may have to be loaded.
func (l *logs) show(m *model) tea.Cmd {
	l.pause()
	s := l.search
	if count := len(l.lines); count > 0 && l.lines[0].Seq <= s.line && s.line <= l.lines[count-1].Seq {
		l.center(m)
		return nil
	}
	s.coming = true
	about, line := l.about, s.line
	type pages struct{ before, after api.LogPage }
	return fetch(&l.errand, m.ctx, func(ctx context.Context) (both pages, err error) {
		both.before, err = about.client.Logs(ctx, about.workspace, api.LogQuery{Services: about.services(), Before: line})
		if err == nil {
			both.after, err = about.client.Logs(ctx, about.workspace, api.LogQuery{Services: about.services(), After: line - 1, First: true})
		}
		return both, err
	}, func(m *model, both pages) {
		l.replace(m.theme, both.after)
		l.newer = both.after.More
		l.prepend(m.theme, both.before)
		l.center(m)
	})
}

// center puts the current match in the middle, unless it is on the screen.
func (l *logs) center(m *model) {
	s, row := l.search, 0
	if s == nil {
		return
	}
	s.coming = false
	for _, line := range l.lines {
		if line.Seq >= s.line {
			// The row of the match is the one that it changes.
			with := s.matches(line.LogLine)
			painted := m.theme.logRows(line.LogLine, l.width, with)
			with.current = -1
			for i, text := range m.theme.logRows(line.LogLine, l.width, with) {
				if text != painted[i] {
					row += i
					break
				}
			}
			break
		}
		row += line.rows
	}
	if height := m.layout().main.h - 2; row < l.top || row >= l.top+height {
		l.top = row - height/2
	}
	l.place = nil
}
