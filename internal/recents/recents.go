// Package recents remembers the workspaces that were opened last. This belongs
// to one machine, so it lives with the state of the daemon.
package recents

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Limit is how many workspaces are remembered.
const Limit = 20

// Entry is one workspace that was opened.
type Entry struct {
	File string `json:"file"`
	// Name is the last one that the workspace had, for a file that is gone.
	Name     string    `json:"name"`
	OpenedAt time.Time `json:"opened_at"`
}

// List has the last opened first. It is not safe for use by several goroutines.
type List struct {
	path    string
	entries []Entry
}

// Load reads the list of an earlier daemon. After an error the list is empty,
// and works.
func Load(path string) (*List, error) {
	l := &List{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(data, &l.entries); err != nil {
		l.entries = nil
		return l, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

// All returns the entries, the last opened first.
func (l *List) All() []Entry { return l.entries }

// Add puts a workspace at the top, and drops the oldest ones over the limit.
func (l *List) Add(ws *workspace.Workspace) error {
	rest := without(l.entries, ws.ID)
	l.entries = append([]Entry{{File: ws.File, Name: ws.Name, OpenedAt: time.Now()}}, rest[:min(len(rest), Limit-1)]...)
	return l.save()
}

// Remove drops a workspace, if it is there.
func (l *List) Remove(id string) error {
	l.entries = without(l.entries, id)
	return l.save()
}

// without compares the ids and not the paths: a folder may have become a link
// to the place of another entry.
func without(entries []Entry, id string) []Entry {
	return slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool {
		other, err := workspace.ID(e.File)
		return err == nil && other == id
	})
}

// save replaces the file in one step, so that a crash never leaves half of it.
func (l *List) save() error {
	data, err := json.MarshalIndent(l.entries, "", "  ")
	if err != nil {
		return err
	}
	temporary := l.path + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, l.path)
}
