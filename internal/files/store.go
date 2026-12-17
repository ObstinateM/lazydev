package files

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/ObstinateM/lazydev/internal/git"
)

// maxAttempts is how often a write begins again because somebody saves the file
// at the same time. Each one takes a few hundredths of a second.
const maxAttempts = 10

// Options configure a Store.
type Options struct {
	// Dir is the folder of the originals and of the other copies.
	Dir string
	Log *slog.Logger
}

// Store writes the generated files of every service.
type Store struct {
	options Options

	// writing is held by whoever changes a file or a record.
	writing sync.Mutex
	// mu protects records, by the path of the file.
	mu      sync.Mutex
	records map[string]record
}

// Open reads what an earlier daemon did.
func Open(options Options) (*Store, error) {
	s := &Store{options: options, records: map[string]record{}}
	return s, s.load()
}

func (s *Store) record(path string) record {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, found := s.records[path]; found {
		return r
	}
	return record{Path: path}
}

// Check says why some files cannot be written now, or nil. It changes nothing.
func (s *Store) Check(all []File) error {
	for _, f := range all {
		if _, _, err := s.prepare(f); err != nil {
			return err
		}
	}
	return nil
}

// prepare returns where a file is and what it must have. next is nil when there
// is nothing to change.
func (s *Store) prepare(f File) (at place, next []byte, err error) {
	if f.Original {
		return at, nil, nil
	}
	if at, err = find(f.Dir, f.Target); err != nil {
		return at, nil, err
	}
	if next, err = f.next(at, s.base(f, at)); err != nil {
		return at, nil, err
	}
	if at.current != nil && string(next) == string(at.current.text) {
		return at, nil, nil
	}
	if next == nil {
		next = []byte{}
	}
	return at, next, at.writable()
}

// base is the text that `set` changes: the original while the file only has what
// LazyDev wrote for this service. Otherwise a key that the service does not set
// any more would stay for ever. Once somebody else changed the file, it is what
// the file has.
func (s *Store) base(f File, at place) []byte {
	r := s.record(at.path)
	if r.origin(at.current) == ours && r.onlyFor(f.Service) {
		if r.Original.Absent {
			return nil
		}
		if text, err := s.originalText(r); err == nil {
			return text
		}
	}
	if at.current == nil {
		return nil
	}
	return at.current.text
}

// Write gives their content to the files of a service, before it starts. When
// one of them cannot be written, the error names it, and those that were not
// reached yet stay as they are.
func (s *Store) Write(all []File) error {
	if len(all) == 0 {
		return nil
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if err := s.Check(all); err != nil {
		return err
	}
	for _, f := range all {
		err := s.write(f)
		for left := maxAttempts - 1; left > 0 && errors.Is(err, errChanged); left-- {
			err = s.write(f)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) write(f File) error {
	if f.Original {
		return s.undo(f)
	}
	at, next, err := s.prepare(f)
	if err != nil {
		return err
	}
	r := s.record(at.path)
	if next == nil {
		if r.Original != nil && (r.Replaced != "" || !slices.Contains(r.Services, f.Service)) {
			r.Replaced = "" // by an earlier start
			return s.remember(r.usedBy(f.Service))
		}
		return nil
	}

	whole := f.Content != nil
	r.Replaced = ""
	from := r.origin(at.current)
	if from == unknown && (r.Original == nil || git.Unmodified(context.Background(), at.path)) {
		// This is the first time, or a new version that came with git.
		if err := s.adopt(&r, at.current); err != nil {
			return err
		}
		from = untouched
	}
	if from == unknown || (from == shared && whole) {
		name, err := s.keep(&r, at.current.text)
		if err != nil {
			return err
		}
		if whole {
			r.Replaced = name
			s.options.Log.Warn("changes in a generated file are replaced", "file", at.path, "copy", s.copyPath(r, name))
		}
	}
	edited := !whole && (from == unknown || from == shared)
	// The record comes first. After a crash in between, it knows one content
	// that the file never had, which does no harm. The other way round, the next
	// start would take what LazyDev wrote for the work of somebody.
	if err := s.remember(r.usedBy(f.Service).with(next, edited)); err != nil {
		return err
	}
	var rights *access
	if at.current != nil {
		rights = at.current.access()
	} else if f.Private {
		rights = private
	}
	if err := replace(at.path, next, rights, at.current); err != nil {
		return err
	}
	s.options.Log.Info("file written", "service", f.Service, "file", at.path)
	return nil
}

// undo gives a file its original back, unless somebody changed it or another
// service uses it. What another config wrote is no reason to prevent a start.
func (s *Store) undo(f File) error {
	at, err := find(f.Dir, f.Target)
	if err != nil {
		return nil
	}
	if r := s.record(at.path); r.origin(at.current) != ours || !r.onlyFor(f.Service) {
		return nil
	}
	_, err = s.restore(at.path, false)
	if err != nil && !errors.Is(err, errChanged) {
		s.options.Log.Warn("a file keeps what another config wrote", "file", at.path, "error", err)
		return nil
	}
	return err
}

// adopt makes the current content the one that a restore gives back.
func (s *Store) adopt(r *record, current *content) error {
	r.Written, r.Services = nil, nil
	if current == nil {
		r.Original = &original{Absent: true}
		return nil
	}
	if _, err := s.keep(r, current.text); err != nil {
		return err
	}
	r.Original = &original{Sum: sumOf(current.text), Mode: current.mode()}
	return nil
}

// State says what became of a generated file.
type State string

const (
	// Untouched: the file has nothing from LazyDev.
	Untouched State = "untouched"
	// Generated: the file is as LazyDev wrote it.
	Generated State = "generated"
	// Edited: somebody changed the file since LazyDev first wrote it, and these
	// changes are still there.
	Edited State = "edited"
	// Deleted: somebody removed the file after LazyDev wrote it.
	Deleted State = "deleted"
)

// Status describes a file of a project.
type Status struct {
	// Path has no symbolic link. It is "" when the target cannot be found.
	Path  string
	State State
	// Replaced is the copy of the changes that the last start replaced, or "".
	Replaced string
}

// Status returns the state of a target.
func (s *Store) Status(dir, target string) Status {
	path, err := locate(dir, target)
	if err != nil {
		return Status{State: Untouched}
	}
	return s.status(s.record(path))
}

func (s *Store) status(r record) Status {
	status := Status{Path: r.Path, State: Untouched}
	if r.Original == nil {
		return status
	}
	current, err := read(r.Path)
	if err != nil {
		status.State = Edited
		return status
	}
	status.State = map[origin]State{
		untouched: Untouched, ours: Generated, shared: Edited, unknown: Edited, gone: Deleted,
	}[r.origin(current)]
	if r.Replaced != "" && status.State == Generated {
		status.Replaced = s.copyPath(r, r.Replaced)
	}
	return status
}

// Changed returns the files that still have something from LazyDev, among those
// written for a service that the condition accepts, by its id.
func (s *Store) Changed(service func(id string) bool) []Status {
	var changed []Status
	for _, r := range s.all() {
		if r.Original == nil || !slices.ContainsFunc(r.Services, service) {
			continue
		}
		if status := s.status(r); status.State != Untouched {
			changed = append(changed, status)
		}
	}
	slices.SortFunc(changed, func(a, b Status) int { return strings.Compare(a.Path, b.Path) })
	return changed
}

// Sharing returns the ids of the other services that a file of this one was
// written for too.
func (s *Store) Sharing(service string) []string {
	var others []string
	for _, r := range s.all() {
		if !slices.Contains(r.Services, service) {
			continue
		}
		for _, id := range r.Services {
			if id != service && !slices.Contains(others, id) {
				others = append(others, id)
			}
		}
	}
	slices.Sort(others)
	return others
}

func (s *Store) all() []record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Values(s.records))
}

// ErrEdited means that a restore would destroy the changes of somebody.
var ErrEdited = errors.New("it was changed since LazyDev first wrote it")

// Restored is what a restore did.
type Restored struct {
	// Removed is true when the file did not exist before LazyDev.
	Removed bool
	// Copy is where the changes that the restore replaced are, or "".
	Copy string
}

// Restore gives the original content back to a file. Without force, it returns
// ErrEdited when that would replace the changes of somebody. With force, it
// keeps a copy of them.
func (s *Store) Restore(path string, force bool) (Restored, error) {
	s.writing.Lock()
	defer s.writing.Unlock()
	return s.restore(path, force)
}

func (s *Store) restore(path string, force bool) (Restored, error) {
	r, result := s.record(path), Restored{}
	if r.Original == nil {
		return result, nil
	}
	current, err := read(path)
	if err != nil {
		return result, err
	}
	from := r.origin(current)
	if from == unknown || from == shared {
		if !force {
			return result, ErrEdited
		}
		name, err := s.keep(&r, current.text)
		if err == nil {
			err = s.remember(r)
		}
		if err != nil {
			return result, err
		}
		result.Copy = s.copyPath(r, name)
	}

	result.Removed = r.Original.Absent
	switch {
	case from == untouched:
	case r.Original.Absent && current != nil:
		if err := remove(path, current); err != nil {
			return result, err
		}
	case !r.Original.Absent:
		text, err := s.originalText(r)
		if err != nil {
			return result, err
		}
		rights := &access{r.Original.Mode, -1, -1}
		if current != nil {
			rights = current.access()
			rights.mode = r.Original.Mode
		}
		if err := replace(path, text, rights, current); err != nil {
			return result, err
		}
	}
	// The copies stay: they cost little.
	r.Original, r.Written, r.Services, r.Replaced = nil, nil, nil, ""
	s.options.Log.Info("original restored", "file", path)
	return result, s.remember(r)
}

func (s *Store) originalText(r record) ([]byte, error) {
	for _, c := range r.Copies {
		if c.Sum != r.Original.Sum {
			continue
		}
		text, err := os.ReadFile(s.copyPath(r, c.Name))
		if err == nil && sumOf(text) == c.Sum {
			return text, nil
		}
	}
	return nil, fmt.Errorf("the copy of the original of %s is missing or damaged in %s, so the file stays as it is", r.Path, s.folder(r.Path))
}
