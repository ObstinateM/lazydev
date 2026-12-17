package files

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// maxCopies is how many versions of one file are kept, with the original.
	maxCopies = 20
	// maxWritten is how many of its own contents LazyDev recognizes.
	maxWritten = 50
)

// record is what LazyDev knows about one file of a project. Treat it as a
// constant: with returns a changed copy.
type record struct {
	// Path has no symbolic link.
	Path string `json:"path"`
	// Services has the ids of those that the file was written for.
	Services []string `json:"services"`
	// Original is what the file had before LazyDev, or nil while LazyDev has
	// nothing in the file.
	Original *original `json:"original"`
	// Written has the contents that LazyDev gave to the file since then, with the
	// last one at the end.
	Written []written `json:"written"`
	// Replaced is the copy of somebody's changes that the last start replaced,
	// or "".
	Replaced string `json:"replaced"`
	// Copies has every version that is kept, from the oldest.
	Copies []saved `json:"copies"`
}

type original struct {
	// Absent is true when there was no file. The rest is then empty.
	Absent bool        `json:"absent"`
	Sum    string      `json:"sum"`
	Mode   fs.FileMode `json:"mode"`
}

type written struct {
	Sum string `json:"sum"`
	// Edited is true when the content also has changes of somebody else that the
	// original does not have.
	Edited bool `json:"edited"`
}

type saved struct {
	// Name is the one of the copy, in the folder of the record.
	Name string `json:"name"`
	Sum  string `json:"sum"`
}

// onlyFor tells whether no other service uses what LazyDev wrote.
func (r record) onlyFor(service string) bool {
	return !slices.ContainsFunc(r.Services, func(other string) bool { return other != service })
}

// usedBy adds a service.
func (r record) usedBy(service string) record {
	if !slices.Contains(r.Services, service) {
		r.Services = append(slices.Clone(r.Services), service)
	}
	return r
}

func sumOf(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// origin says where the current content of a file comes from.
type origin int

const (
	// unknown: somebody changed the file, or LazyDev never did.
	unknown origin = iota
	// untouched: it is the original.
	untouched
	// ours: LazyDev wrote it.
	ours
	// shared: LazyDev wrote it, and it has changes of somebody else.
	shared
	// gone: somebody removed the file.
	gone
)

func (r record) origin(current *content) origin {
	switch {
	case r.Original == nil:
		return unknown
	case current == nil && r.Original.Absent:
		return untouched
	case current == nil:
		return gone
	}
	sum := sumOf(current.text)
	if !r.Original.Absent && sum == r.Original.Sum {
		return untouched
	}
	for _, w := range r.Written {
		if w.Sum == sum && w.Edited {
			return shared
		} else if w.Sum == sum {
			return ours
		}
	}
	return unknown
}

// with adds a content that LazyDev is about to write.
func (r record) with(text []byte, edited bool) record {
	sum := sumOf(text)
	r.Written = slices.DeleteFunc(slices.Clone(r.Written), func(w written) bool { return w.Sum == sum })
	r.Written = append(r.Written, written{sum, edited})
	r.Written = r.Written[max(0, len(r.Written)-maxWritten):]
	return r
}

var notInNames = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// folder returns where the record and the copies of a file are. The readable
// part is for a person who looks for a copy.
func (s *Store) folder(path string) string {
	name := strings.TrimLeft(notInNames.ReplaceAllString(filepath.Base(path), "-"), ".")
	return filepath.Join(s.options.Dir, name[:min(len(name), 60)]+"-"+sumOf([]byte(path))[:10])
}

func (s *Store) copyPath(r record, name string) string { return filepath.Join(s.folder(r.Path), name) }

// keep copies a content, unless this version is there already. It returns the
// name of the copy.
func (s *Store) keep(r *record, text []byte) (string, error) {
	sum := sumOf(text)
	for _, c := range r.Copies {
		if kept, err := os.ReadFile(s.copyPath(*r, c.Name)); c.Sum == sum && err == nil && sumOf(kept) == sum {
			return c.Name, nil
		}
	}
	name := time.Now().Format("2006-01-02T15-04-05") + "-" + sum[:8] + filepath.Ext(r.Path)
	if err := s.save(filepath.Join(s.folder(r.Path), name), text); err != nil {
		return "", fmt.Errorf("cannot keep a copy of %s, so it stays as it is: %w", r.Path, err)
	}
	r.Copies = append(slices.DeleteFunc(slices.Clone(r.Copies), func(c saved) bool { return c.Sum == sum }), saved{name, sum})
	return name, nil
}

// save writes one of the files of LazyDev, for the eyes of the user only.
func (s *Store) save(path string, text []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fill(path+".tmp", path, text, private, nil)
}

// remember saves a record, and forgets the oldest copies once the record does
// not mention them.
func (s *Store) remember(r record) error {
	var dropped []saved
	for i := 0; len(r.Copies) > maxCopies && i < len(r.Copies); {
		if r.Original != nil && r.Copies[i].Sum == r.Original.Sum {
			i++
			continue
		}
		dropped = append(dropped, r.Copies[i])
		r.Copies = slices.Delete(slices.Clone(r.Copies), i, i+1)
	}
	text, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := s.save(filepath.Join(s.folder(r.Path), recordName), append(text, '\n')); err != nil {
		return fmt.Errorf("cannot remember the original of %s, so it stays as it is: %w", r.Path, err)
	}
	s.mu.Lock()
	s.records[r.Path] = r
	s.mu.Unlock()
	for _, c := range dropped {
		_ = os.Remove(s.copyPath(r, c.Name))
	}
	return nil
}

const recordName = "record.json"

// load reads the records that an earlier daemon left.
func (s *Store) load() error {
	folders, err := os.ReadDir(s.options.Dir)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		path := filepath.Join(s.options.Dir, folder.Name(), recordName)
		var r record
		text, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(text, &r)
		}
		if err == nil && s.folder(r.Path) != filepath.Dir(path) {
			err = errors.New("it is about another file")
		}
		if err != nil {
			// The copies are still in the folder, for a person.
			s.options.Log.Error("cannot read the record of a generated file", "record", path, "error", err)
			continue
		}
		s.records[r.Path] = r
	}
	return nil
}
