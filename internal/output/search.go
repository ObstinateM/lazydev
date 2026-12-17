package output

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/find"
)

// Search looks for a text in everything that is kept.
type Search struct {
	// Services are the ids of those to look in.
	Services []string
	Text     string
	// Started is the word that people see for the mark of a start.
	Started string
	// Near is a Seq. The result has at most Limit lines before it, and as many
	// from it on.
	Near  uint64
	Limit int
}

// Matches is what a search found.
type Matches struct {
	// Total counts every match, and Before those that are older than Lines.
	Total, Before int
	// Lines are those that have a match, the oldest first.
	Lines []Match
}

// Match is a line and the number of matches in it.
type Match struct {
	Seq   uint64
	Count int
}

// Search returns what is there now. Lines without an end do not count yet.
func (s *Store) Search(q Search) (Matches, error) {
	var files []file
	for _, service := range q.Services {
		files = append(files, s.journal(service).view().files...)
	}
	// Half of the processors at most, because the services need them too.
	waiting, parts := make(chan file), make(chan part)
	var workers sync.WaitGroup
	for range min(len(files), max(1, runtime.NumCPU()/2)) {
		workers.Go(func() {
			text, buffer := find.New(q.Text), []byte(nil)
			for f := range waiting {
				var p part
				p, buffer = f.search(q, text, buffer)
				parts <- p
			}
		})
	}
	go func() {
		for _, f := range files {
			waiting <- f
		}
		close(waiting)
		workers.Wait()
		close(parts)
	}()

	var all part
	for p := range parts {
		all.err = cmp.Or(all.err, p.err)
		all.total += p.total
		all.before += p.before
		all.older = append(all.older, p.older...)
		all.newer = append(all.newer, p.newer...)
	}
	bySeq := func(a, b Match) int { return cmp.Compare(a.Seq, b.Seq) }
	slices.SortFunc(all.older, bySeq)
	slices.SortFunc(all.newer, bySeq)
	all.older = all.older[max(0, len(all.older)-q.Limit):]
	found := Matches{Total: all.total, Before: all.before}
	for _, line := range all.older {
		found.Before -= line.Count
	}
	found.Lines = append(all.older, all.newer[:min(len(all.newer), q.Limit)]...)
	return found, all.err
}

// part is what one file has.
type part struct {
	// total counts all the matches, and before those in front of Search.Near.
	total, before int
	// older and newer are the nearest lines on each side.
	older, newer []Match
	err          error
}

// search reads a file as far as it was written. It uses the buffer again and
// returns it, maybe longer.
func (f file) search(q Search, text *find.Text, buffer []byte) (part, []byte) {
	var p part
	content, err := os.Open(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, buffer // it made room for new lines in the meantime
	}
	if err != nil {
		return part{err: err}, buffer
	}
	defer content.Close()
	buffer = slices.Grow(buffer[:0], int(f.size))[:f.size]
	length, err := content.ReadAt(buffer, 0)
	if length < len(buffer) && !errors.Is(err, io.EOF) {
		return part{err: err}, buffer
	}
	started := []byte(q.Started)
	whole := block{content: buffer[:length]}
	whole.each(func(_ int64, record []byte) bool {
		seq, _, rest, ok := parseHead(record)
		if !ok {
			return true
		}
		_, rest, _ = bytes.Cut(rest, []byte(" ")) // the run
		kind, line, _ := bytes.Cut(rest, []byte(" "))
		if string(kind) == string(Start) {
			line = started
		}
		count := text.Count(line)
		if count == 0 {
			return true
		}
		p.total += count
		switch {
		case seq < q.Near:
			p.before += count
			if len(p.older) >= 2*q.Limit {
				p.older = append(p.older[:0], p.older[q.Limit:]...)
			}
			p.older = append(p.older, Match{seq, count})
		case len(p.newer) < q.Limit:
			p.newer = append(p.newer, Match{seq, count})
		}
		return true
	})
	return p, buffer
}

// searchPace is the shortest time between two answers of FollowSearch, and
// searchShare the part of the time that it may spend on searching.
const (
	searchPace  = 500 * time.Millisecond
	searchShare = 10
)

// FollowSearch searches, then again each time there is something new, and gives
// each different result to send. It ends as Follow does.
func (s *Store) FollowSearch(ctx context.Context, end <-chan struct{}, q Search, send func(Matches) error) error {
	wake := make(chan struct{}, 1)
	for _, service := range q.Services {
		j := s.journal(service)
		j.watch(wake)
		defer j.unwatch(wake)
	}
	var last Matches
	for first := true; ; first = false {
		began := time.Now()
		found, err := s.Search(q)
		if err != nil {
			return err
		}
		if first || found.Total != last.Total || found.Before != last.Before || !slices.Equal(found.Lines, last.Lines) {
			if err := send(found); err != nil {
				return err
			}
		}
		last = found
		select {
		case <-time.After(max(searchPace, searchShare*time.Since(began))):
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
			return nil
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
			return nil
		}
	}
}
