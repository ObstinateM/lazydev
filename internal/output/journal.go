package output

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// journal is the output of one service.
type journal struct {
	store   *Store
	service string
	dir     string

	mu sync.Mutex
	// files are the oldest first. Only the last one grows.
	files []file
	// last is the open last file, nil until something is written.
	last *os.File
	// pending has the records that are not in the last file yet. It is empty
	// each time the lock is free.
	pending    []byte
	pendingSeq uint64
	// removed is the Seq of the last line that went away to make room.
	removed uint64
	runs    map[*Run]bool
	// failing is true after a write that failed, to say it only once.
	failing  bool
	watchers map[chan struct{}]bool
}

// file is one file of a journal, as far as it was written.
type file struct {
	path        string
	first, last uint64
	size        int64
}

const extension = ".log"

func (j *journal) path(first uint64) string {
	return filepath.Join(j.dir, fmt.Sprintf("%016d%s", first, extension))
}

// load finds what an earlier daemon wrote, and returns the Seq of the last
// line.
func (j *journal) load() uint64 {
	entries, err := os.ReadDir(j.dir)
	if err != nil {
		j.report(err)
	}
	for _, entry := range entries {
		name, isLog := strings.CutSuffix(entry.Name(), extension)
		first, err := strconv.ParseUint(name, 10, 64)
		info, infoErr := entry.Info()
		if isLog && err == nil && infoErr == nil && info.Mode().IsRegular() {
			j.files = append(j.files, file{path: j.path(first), first: first, last: first, size: info.Size()})
		}
	}
	slices.SortFunc(j.files, func(a, b file) int { return cmp.Compare(a.first, b.first) })
	for i := range j.files {
		if i+1 < len(j.files) {
			j.files[i].last = j.files[i+1].first - 1
			continue
		}
		if err := j.files[i].repair(); err != nil {
			j.report(err)
		}
		return j.files[i].last
	}
	return 0
}

// repair finds the last line of a file, and removes the part of a line that a
// power cut may have left after it.
func (f *file) repair() error {
	content, err := os.OpenFile(f.path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer content.Close()
	block, err := blockBefore(content, f.size)
	if err != nil {
		return err
	}
	if f.size != block.end() {
		f.size = block.end()
		if err := content.Truncate(f.size); err != nil {
			return err
		}
	}
	if count := len(block.lines); count > 0 {
		f.last = block.lines[count-1].Seq
	}
	return nil
}

func (j *journal) begin(r *Run) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.runs[r] = true
	r.seq = j.add(Line{Service: j.service, Time: time.Now(), Source: r.source, Kind: Start})
	j.publish()
}

func (j *journal) end(r *Run, how string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, s := range r.outputs {
		if text := s.cleaner.current(); len(text) > 0 {
			s.changed = time.Now() // the dates follow the order
			j.add(s.line(text, false))
		}
	}
	delete(j.runs, r)
	j.add(Line{Service: j.service, Time: time.Now(), Run: r.seq, Source: r.source, Kind: End, Text: r.secrets.Hide(how)})
	j.publish()
	if len(j.runs) == 0 && j.last != nil {
		j.last.Close()
		j.last = nil
	}
}

// add gives a line its place in the order, and returns it. The line is only
// visible after publish. Both need the lock, taken once for the two, see
// Store.Read.
func (j *journal) add(line Line) uint64 {
	line.Seq = j.store.seq.Add(1)
	if line.Kind == Start {
		line.Run = line.Seq
	}
	before := len(j.pending)
	j.pending = line.appendTo(j.pending)
	if full := j.size()+int64(len(j.pending)) > fileLimit; full || len(j.files) == 0 {
		// The record goes to the next file.
		record := bytes.Clone(j.pending[before:])
		j.pending = j.pending[:before]
		j.write()
		j.turn(line.Seq)
		j.pending = append(j.pending, record...)
	}
	j.pendingSeq = line.Seq
	return line.Seq
}

// size is the one of the last file.
func (j *journal) size() int64 {
	if len(j.files) == 0 {
		return 0
	}
	return j.files[len(j.files)-1].size
}

// turn starts a new file, and removes the oldest ones to make room for it. A
// reader that has one of them open can finish it.
func (j *journal) turn(first uint64) {
	if j.last != nil {
		j.last.Close()
		j.last = nil
	}
	for len(j.files) >= maxFiles {
		if err := os.Remove(j.files[0].path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			j.report(err)
		}
		j.removed = j.files[0].last
		j.files = slices.Delete(j.files, 0, 1)
	}
	j.files = append(j.files, file{path: j.path(first), first: first, last: first})
}

// publish writes the new lines and wakes those who follow the service.
func (j *journal) publish() {
	j.write()
	for watcher := range j.watchers {
		select {
		case watcher <- struct{}{}:
		default:
		}
	}
}

// write adds the pending records to the last file. They are lost when that
// fails, for example on a full disk: the service matters more.
func (j *journal) write() {
	if len(j.pending) == 0 {
		return
	}
	last := &j.files[len(j.files)-1]
	err := j.open(last.path)
	if err == nil {
		if _, err = j.last.Write(j.pending); err != nil {
			// Half of a line may be there.
			_ = j.last.Truncate(last.size)
		}
	}
	if err == nil {
		last.size += int64(len(j.pending))
		last.last = j.pendingSeq
		j.failing = false
	} else {
		j.report(err)
	}
	j.pending = j.pending[:0]
}

func (j *journal) open(path string) error {
	if j.last != nil {
		return nil
	}
	if err := os.MkdirAll(j.dir, 0o700); err != nil {
		return err
	}
	opened, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	j.last = opened
	return nil
}

func (j *journal) report(err error) {
	if !j.failing {
		j.failing = true
		j.store.log.Error("the output of a service is not kept as it should", "service", j.service, "error", err)
	}
}

// view is what a reader needs. The files in it may be removed at any time.
type view struct {
	service string
	files   []file
	removed uint64
	// unfinished has the lines without an end yet.
	unfinished []Line
}

func (j *journal) view() view {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := view{service: j.service, files: slices.Clone(j.files), removed: j.removed}
	for r := range j.runs {
		for _, s := range r.outputs {
			if text := s.cleaner.current(); len(text) > 0 {
				v.unfinished = append(v.unfinished, s.line(text, false))
			}
		}
	}
	return v
}

func (j *journal) watch(watcher chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.watchers[watcher] = true
}

func (j *journal) unwatch(watcher chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.watchers, watcher)
}
