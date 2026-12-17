// Package choices keeps what a person chose for a workspace instead of the
// defaults of its file. These choices are personal, so they live with the state
// of the daemon and never in the file.
package choices

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
)

// Workspace has the choices for one workspace. Treat it as a constant: the
// functions below return a changed copy.
type Workspace struct {
	// File is for a person who looks at the folder. Nothing reads it back.
	File string `json:"file"`
	// Preset is the name of the preset that was picked last. What it gave is in
	// Services, where later choices replace it.
	Preset string `json:"preset,omitempty"`
	// Services only has those with a choice, by name.
	Services map[string]Service `json:"services"`
}

// Service has the choices for one service. An empty one means the default of the
// file: that of the service itself when a preset was picked, or else that of the
// default preset first.
type Service struct {
	Mode   string `json:"mode,omitempty"`
	Config string `json:"config,omitempty"`
}

// With returns the choices with those of one service replaced.
func (w Workspace) With(name string, service Service) Workspace {
	w.Services = maps.Clone(w.Services)
	if w.Services == nil {
		w.Services = map[string]Service{}
	}
	if service == (Service{}) {
		delete(w.Services, name)
	} else {
		w.Services[name] = service
	}
	return w
}

// Store is a folder with one file per workspace.
type Store struct{ Dir string }

func (s Store) path(id string) string { return filepath.Join(s.Dir, id+".json") }

// Load returns the choices for a workspace, which has none until the first
// Save.
func (s Store) Load(id string) (Workspace, error) {
	data, err := os.ReadFile(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return Workspace{}, nil
	}
	if err != nil {
		return Workspace{}, err
	}
	var all Workspace
	if err := json.Unmarshal(data, &all); err != nil {
		return Workspace{}, err
	}
	return all, nil
}

// Save replaces the file in one step, so that a crash never leaves half of it.
func (s Store) Save(id string, all Workspace) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	temporary := s.path(id) + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, s.path(id))
}
