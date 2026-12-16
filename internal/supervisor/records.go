package supervisor

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ObstinateM/lazydev/internal/process"
)

// record is what the next daemon needs to clean up after a crash of this one.
// It exists on disk for as long as the service may have a process.
type record struct {
	Service string           `json:"service"`
	Label   string           `json:"label"`
	Command string           `json:"command"`
	Leader  process.Identity `json:"leader"`
	// Run is the value that marks the environment of the processes.
	Run string `json:"run"`
}

// records is a folder with one file per running service.
type records struct{ dir string }

const recordExtension = ".json"

func (r records) path(service string) string {
	return filepath.Join(r.dir, service+recordExtension)
}

// save replaces the file in one step, so that a crash never leaves half of it.
func (r records) save(rec record) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	temporary := r.path(rec.Service) + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, r.path(rec.Service))
}

func (r records) remove(service string) error {
	err := os.Remove(r.path(service))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// all returns the readable records. The path of each unreadable one goes to
// the callback.
func (r records) all(unreadable func(path string, err error)) ([]record, error) {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, err
	}
	var all []record
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), recordExtension) {
			continue
		}
		path := filepath.Join(r.dir, entry.Name())
		var rec record
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &rec)
		}
		if err != nil {
			unreadable(path, err)
			continue
		}
		// The name of the file is what remove needs.
		rec.Service = strings.TrimSuffix(entry.Name(), recordExtension)
		all = append(all, rec)
	}
	return all, nil
}
