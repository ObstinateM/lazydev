// Package sweep forgets the workspaces whose file is gone. When the daemon
// starts, it removes their logs and the choices made for them, once nobody used
// them for Age. Their database volumes stay: only a person removes data.
package sweep

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/recents"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// Age is how long the logs and the choices of a workspace whose file is gone
// stay after their last use.
const Age = 30 * 24 * time.Hour

// precision is how old a use must be before a new one is written down. A day
// is enough to count 30 of them, and spares a write at each command.
const precision = 24 * time.Hour

// Known remembers the file of each workspace that was opened, and when. The
// logs and the volumes only carry the id of a workspace, and the id cannot give
// the file back. It is safe for use by several goroutines.
type Known struct {
	path string

	mu      sync.Mutex
	entries map[string]Entry
}

// Entry is one workspace file, by the id of its workspace.
type Entry struct {
	File   string    `json:"file"`
	UsedAt time.Time `json:"used_at"`
}

// Load reads what an earlier daemon knew. After an error it knows nothing, and
// works.
func Load(path string) (*Known, error) {
	k := &Known{path: path, entries: map[string]Entry{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &k.entries)
	}
	if err != nil {
		k.entries = map[string]Entry{}
	}
	return k, err
}

// File returns the file of a workspace id, if it is known.
func (k *Known) File(id string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	entry, ok := k.entries[id]
	return entry.File, ok
}

// Use writes down that a workspace and the files it includes are in use.
func (k *Known) Use(ws *workspace.Workspace, at time.Time) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	changed := false
	note := func(id, file string) {
		if before, ok := k.entries[id]; !ok || before.File != file || at.Sub(before.UsedAt) >= precision {
			k.entries[id] = Entry{File: file, UsedAt: at}
			changed = true
		}
	}
	note(ws.ID, ws.File)
	for _, include := range ws.Includes {
		note(include.ID, include.File)
	}
	if !changed {
		return nil
	}
	return k.save()
}

// save replaces the file in one step, so that a crash never leaves half of it.
// k.mu is held.
func (k *Known) save() error {
	data, err := json.MarshalIndent(k.entries, "", "  ")
	if err != nil {
		return err
	}
	temporary := k.path + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, k.path)
}

// Options say what to sweep.
type Options struct {
	Home  home.Home
	Known *Known
	// Recents and the choices also know files, for what an older version kept
	// before Known existed.
	Recents []recents.Entry
	Now     time.Time
	Log     *slog.Logger
}

// Swept is a workspace whose logs or choices went away.
type Swept struct {
	File     string
	LastUsed time.Time
	// Logs is the number of services whose logs were removed.
	Logs    int
	Choices bool
}

// Run removes the logs and the choices of the workspaces whose file is gone and
// that nobody used since Age. A workspace whose file is not known is left
// alone. Run it before anything reads the logs.
func Run(o Options) []Swept {
	files := map[string]string{}
	lastUse := map[string]time.Time{}
	used := func(id string, at time.Time) {
		if at.After(lastUse[id]) {
			lastUse[id] = at
		}
	}
	o.Known.mu.Lock()
	for id, entry := range o.Known.entries {
		files[id] = entry.File
		used(id, entry.UsedAt)
	}
	o.Known.mu.Unlock()
	for _, recent := range o.Recents {
		if id, err := workspace.ID(recent.File); err == nil {
			if _, ok := files[id]; !ok {
				files[id] = recent.File
			}
			used(id, recent.OpenedAt)
		}
	}

	// What the disk has, by workspace. The folder of the logs of a service is
	// named after its id: the one of its workspace, a dot, and its name.
	logs := map[string][]string{}
	entries, _ := os.ReadDir(o.Home.Logs())
	for _, entry := range entries {
		id, _, ok := strings.Cut(entry.Name(), ".")
		if !ok || !entry.IsDir() {
			continue
		}
		dir := filepath.Join(o.Home.Logs(), entry.Name())
		logs[id] = append(logs[id], dir)
		used(id, newest(dir))
	}
	// A service that an earlier daemon left running is in use.
	entries, _ = os.ReadDir(o.Home.Runs())
	for _, entry := range entries {
		if id, _, ok := strings.Cut(entry.Name(), "."); ok {
			used(id, o.Now)
		}
	}
	choices := map[string]string{}
	entries, _ = os.ReadDir(o.Home.Choices())
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(o.Home.Choices(), entry.Name())
		choices[id] = path
		if info, err := entry.Info(); err == nil {
			used(id, info.ModTime())
		}
		if _, ok := files[id]; !ok {
			files[id] = fileOfChoices(path)
		}
	}

	var swept []Swept
	for id, file := range files {
		if len(logs[id]) == 0 && choices[id] == "" {
			continue
		}
		if file == "" || exists(file) || o.Now.Sub(lastUse[id]) < Age {
			continue
		}
		s := Swept{File: file, LastUsed: lastUse[id]}
		for _, dir := range logs[id] {
			if err := os.RemoveAll(dir); err != nil {
				o.Log.Error("cannot remove the logs of a workspace whose file is gone", "file", file, "error", err)
				continue
			}
			s.Logs++
		}
		if path := choices[id]; path != "" {
			if err := os.Remove(path); err != nil {
				o.Log.Error("cannot remove the choices of a workspace whose file is gone", "file", file, "error", err)
			} else {
				s.Choices = true
			}
		}
		o.Log.Info("removed the logs and the choices of a workspace whose file is gone",
			"file", file, "last_used", s.LastUsed.Format(time.DateOnly), "services", s.Logs, "choices", s.Choices,
			"volumes", "kept, see lazydev db ls")
		swept = append(swept, s)
	}
	return swept
}

// exists is false only when the system says that the file is not there. A
// disk that cannot be read now may come back.
func exists(file string) bool {
	_, err := os.Stat(file)
	return !errors.Is(err, fs.ErrNotExist)
}

// newest is the last change of a file in a folder of logs.
func newest(dir string) time.Time {
	var last time.Time
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last
}

// fileOfChoices reads the file that the choices were made for.
func fileOfChoices(path string) string {
	var content struct {
		File string `json:"file"`
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &content) != nil {
		return ""
	}
	return content.File
}
