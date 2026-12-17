// Package output keeps what the services print.
//
// Each service has a folder, with files that only grow. Once the last one is
// full, a new one follows it and the oldest is removed, so a service never
// takes more than Limit. A file has the Seq of its first line as its name.
//
// A reader never holds a writer back: it only takes the list of the files under
// the lock, and reads them without it.
package output

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/ObstinateM/lazydev/internal/secret"
)

const (
	// Limit is the space that the files of one service may take, in bytes.
	Limit = 20 << 20
	// fileLimit is the space of one file. What is lost at once when the limit is
	// reached is one file.
	fileLimit = 2 << 20
	maxFiles  = Limit / fileLimit
)

// Store keeps the output of all the services. Services are named by their id,
// which is safe as a file name.
type Store struct {
	dir string
	log *slog.Logger
	// seq is the one of the last line of all.
	seq atomic.Uint64

	mu       sync.Mutex
	journals map[string]*journal
}

// New returns the store of a folder, with what earlier daemons wrote there.
func New(dir string, log *slog.Logger) (*Store, error) {
	s := &Store{dir: dir, log: log, journals: map[string]*journal{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			last := s.journal(entry.Name()).load()
			s.seq.Store(max(s.seq.Load(), last))
		}
	}
	return s, nil
}

// journal returns the output of one service, which may be empty.
func (s *Store) journal(service string) *journal {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.journals[service]
	if j == nil {
		j = &journal{
			store: s, service: service, dir: filepath.Join(s.dir, service),
			runs: map[*Run]bool{}, watchers: map[chan struct{}]bool{},
		}
		s.journals[service] = j
	}
	return j
}

// Run is one program while it prints. A service may have several at once, for
// example a database and the script that fills it.
type Run struct {
	journal *journal
	seq     uint64
	source  string
	// secrets can grow while the program runs. The mu of the journal protects it.
	secrets secret.Values
	outputs [2]*stream
}

// Open starts a new run of a service. source says what runs when it is not the
// service itself, in one word. The secrets are hidden before a line goes to the
// disk, so nothing that reads the logs can show them. It cannot fail: a service
// must not stop because its output cannot be kept, so the log of the daemon gets
// the reason.
func (s *Store) Open(service, source string, secrets secret.Values) *Run {
	r := &Run{journal: s.journal(service), source: source, secrets: secrets}
	for i, kind := range []Kind{Output, Errors} {
		r.outputs[i] = &stream{run: r, kind: kind}
	}
	r.journal.begin(r)
	return r
}

// Hide adds secrets to those of the programs of a service that print now. They
// count from the next line on.
func (s *Store) Hide(service string, secrets secret.Values) {
	j := s.journal(service)
	j.mu.Lock()
	defer j.mu.Unlock()
	for r := range j.runs {
		r.secrets = r.secrets.And(secrets)
	}
}

// Output receives the standard output of the program. Writing never fails.
func (r *Run) Output() io.Writer { return r.outputs[0] }

// Errors receives its standard error.
func (r *Run) Errors() io.Writer { return r.outputs[1] }

// End writes how the run ended, after the lines that were not finished. how
// may quote a program, so it is cleaned, and fits in one line without colours.
func (r *Run) End(how string) {
	var c cleaner
	c.feed([]byte(strings.Join(strings.Fields(how), " ")), func([]byte, bool) {})
	r.journal.end(r, ansi.Strip(string(c.current())))
}

// stream is one of the two outputs of a run.
type stream struct {
	run     *Run
	kind    Kind
	cleaner cleaner
	// changed is when the current line got its last part.
	changed time.Time
}

func (s *stream) Write(output []byte) (int, error) {
	j := s.run.journal
	j.mu.Lock()
	defer j.mu.Unlock()
	s.changed = time.Now()
	s.cleaner.feed(output, func(text []byte, cut bool) { j.add(s.line(text, cut)) })
	j.publish()
	return len(output), nil
}

// line completes a text. The journal gives it its place in the order.
func (s *stream) line(text []byte, cut bool) Line {
	return Line{
		Service: s.run.journal.service, Time: s.changed, Run: s.run.seq, Source: s.run.source,
		Kind: s.kind, Cut: cut, Text: s.run.secrets.Hide(string(text)),
	}
}
