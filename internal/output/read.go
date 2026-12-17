package output

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"
)

// maxPage is about how much text one page carries, whatever the limit of
// lines. A page always has at least one line.
const maxPage = 1 << 20

// Query selects lines. The zero value of a field does not select.
type Query struct {
	// Services are the ids of those to read. Their lines come together, in the
	// order in which they arrived.
	Services []string
	// After and Before exclude the line that they name.
	After, Before uint64
	Since         time.Time
	// Limit is how many lines a page has at most. When there are more, the page
	// has the last ones, or with First the first ones.
	Limit int
	First bool
	// Keep leaves out the lines for which it returns false. nil keeps them all.
	Keep func(Line) bool
}

// Page is a part of the output, the oldest line first.
type Page struct {
	Lines []Line
	// Cursor goes into Query.After to continue. Every line of the past is
	// before it, and every line to come after.
	Cursor uint64
	// More tells that the limit left some lines out, on the side that First
	// says.
	More bool
	// Lost tells that lines which came after Query.After were removed.
	Lost bool
	// Unfinished has the lines that have no end yet. They come again, whole,
	// once they have one.
	Unfinished []Line
}

// Read returns the lines that are there now.
func (s *Store) Read(q Query) (Page, error) {
	// A line gets its Seq and becomes visible while its journal is locked. So
	// once every journal was free for a moment after this point, all the lines
	// up to it are visible, and what came later waits for the next page. This
	// is why one number is enough to continue with several services.
	upto := s.seq.Load()
	if q.Before > 0 {
		upto = min(upto, q.Before-1)
	}
	page := Page{Cursor: max(upto, q.After)}
	date := q.Since.UnixMicro()
	below := func(seq uint64, micro int64) bool { return seq <= q.After || !q.Since.IsZero() && micro < date }

	var sources []*source
	defer func() {
		for _, from := range sources {
			from.close()
		}
	}()
	for _, service := range q.Services {
		v := s.journal(service).view()
		page.Lost = page.Lost || q.After > 0 && v.removed > q.After
		for _, line := range v.unfinished {
			if q.Keep == nil || q.Keep(line) {
				page.Unfinished = append(page.Unfinished, line)
			}
		}
		sources = append(sources, &source{view: v, below: below, upto: upto, forward: q.First})
	}
	slices.SortStableFunc(page.Unfinished, func(a, b Line) int { return a.Time.Compare(b.Time) })

	size := 0
	for {
		next, err := nearest(sources, q.First)
		if err != nil {
			return Page{}, err
		}
		if next == nil {
			break
		}
		if len(page.Lines) > 0 && (len(page.Lines) >= q.Limit || size >= maxPage) {
			page.More = true
			break
		}
		line := next.take()
		if q.Keep != nil && !q.Keep(line) {
			continue
		}
		size += len(line.Text)
		page.Lines = append(page.Lines, line)
	}
	for _, from := range sources {
		page.Lost = page.Lost || q.After > 0 && from.missing
	}
	if !q.First {
		slices.Reverse(page.Lines)
	} else if page.More {
		page.Cursor = page.Lines[len(page.Lines)-1].Seq
	}
	return page, nil
}

// nearest returns the source of the next line, nil when there is none left.
func nearest(sources []*source, forward bool) (*source, error) {
	var found *source
	for _, from := range sources {
		there, err := from.ready()
		if err != nil {
			return nil, err
		}
		if there && (found == nil || (cmp.Compare(from.peek().Seq, found.peek().Seq) < 0) == forward) {
			found = from
		}
	}
	return found, nil
}

// source gives the lines of one service one by one, in one direction. It reads
// them block by block.
type source struct {
	view
	below   func(seq uint64, date int64) bool
	upto    uint64
	forward bool

	open *os.File
	size int64
	// at is where the next block starts, or ends when going back.
	at    int64
	lines []Line
	// missing is true when a file was removed before it could be read.
	missing bool
}

func (s *source) peek() Line {
	if s.forward {
		return s.lines[0]
	}
	return s.lines[len(s.lines)-1]
}

func (s *source) take() Line {
	line := s.peek()
	line.Service = s.service
	if s.forward {
		s.lines = s.lines[1:]
	} else {
		s.lines = s.lines[:len(s.lines)-1]
	}
	return line
}

// ready makes sure that peek has a line, and returns false at the end.
func (s *source) ready() (bool, error) {
	for len(s.lines) == 0 {
		if s.open == nil {
			if there, err := s.next(); !there || err != nil {
				return false, err
			}
			continue
		}
		if err := s.fill(); err != nil {
			return false, err
		}
	}
	return true, nil
}

// next opens the next file that may have something, at the right place. It
// returns false when there is none.
func (s *source) next() (bool, error) {
	for len(s.files) > 0 {
		index := 0
		if !s.forward {
			index = len(s.files) - 1
		}
		f := s.files[index]
		s.files = slices.Delete(s.files, index, index+1)
		if f.first > s.upto || s.below(f.last, latest) {
			continue
		}
		opened, err := os.Open(f.path)
		if errors.Is(err, fs.ErrNotExist) {
			s.missing = true
			continue
		}
		if err != nil {
			return false, err
		}
		s.open, s.size = opened, f.size
		if s.forward {
			s.at, err = search(opened, f.size, s.below)
		} else if f.last <= s.upto {
			s.at = f.size
		} else {
			s.at, err = search(opened, f.size, func(seq uint64, _ int64) bool { return seq <= s.upto })
		}
		return true, err
	}
	return false, nil
}

// latest is a date after any other.
const latest = 1<<63 - 1

// fill reads the next block of the open file, and closes it at its end.
func (s *source) fill() error {
	keep := func(seq uint64, date int64) bool { return seq <= s.upto && !s.below(seq, date) }
	var b block
	var err error
	if s.forward {
		b, err = blockAfter(s.open, s.at, s.size, keep)
		s.at = b.end()
	} else {
		b, err = readBlock(s.open, s.at, keep)
		s.at = b.start
	}
	if err != nil {
		return err
	}
	s.lines = b.lines
	// Blocks without any wanted line are at the far end, as those before were
	// skipped by the search.
	if len(b.content) == 0 || len(b.lines) == 0 || !s.forward && s.at == 0 {
		s.close()
		if len(b.lines) == 0 && len(b.content) > 0 {
			s.files = nil
		}
	}
	return nil
}

func (s *source) close() {
	if s.open != nil {
		s.open.Close()
		s.open = nil
	}
}

// pace is the shortest time between two pages of Follow. A person does not see
// it, and it makes fast output cheap to send and to show.
const pace = 50 * time.Millisecond

// Follow reads, then reads again each time there is something new, and gives
// each page to send. Nothing is missing and nothing comes twice between two
// pages. When more lines than the limit arrived in between, for example
// because send is slow, the page has only the last ones and More is true. With
// First they all come, in several pages.
//
// It returns at the end of the context, or after a last page once end is
// closed, or when send fails.
func (s *Store) Follow(ctx context.Context, end <-chan struct{}, q Query, send func(Page) error) error {
	wake := make(chan struct{}, 1)
	for _, service := range q.Services {
		j := s.journal(service)
		j.watch(wake)
		defer j.unwatch(wake)
	}
	var unfinished []Line
	for first, ended := true, false; ; first = false {
		page, err := s.Read(q)
		if err != nil {
			return err
		}
		if first || len(page.Lines) > 0 || page.Lost || !slices.Equal(page.Unfinished, unfinished) {
			if err := send(page); err != nil {
				return err
			}
		}
		unfinished = page.Unfinished
		q.After, q.Since = page.Cursor, time.Time{}
		if page.More && q.First {
			continue
		}
		if ended {
			return nil
		}
		select {
		case <-time.After(pace):
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
			ended = true
		}
	}
}
