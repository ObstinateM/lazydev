// Package home knows where LazyDev keeps its own files.
package home

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Variable moves the whole folder, so that tests and parallel runs never meet
// the daemon of the user.
const Variable = "LAZYDEV_HOME"

// ConfigVariable moves the folder of the personal workspaces, for the same
// reason. The daemon reads it when it starts.
const ConfigVariable = "LAZYDEV_CONFIG_DIR"

// maxSocketPath is the limit of macOS, the smallest of the supported systems:
// 104 bytes with the final zero.
const maxSocketPath = 103

// Home is the folder of the socket, the state and the logs.
type Home struct{ Dir string }

// Resolve returns LAZYDEV_HOME, or the default folder. It does not follow
// XDG_STATE_HOME: a terminal that sets it and an editor that does not would
// each get their own daemon.
func Resolve() (Home, error) {
	if dir := os.Getenv(Variable); dir != "" {
		dir, err := filepath.Abs(dir)
		if err != nil {
			return Home{}, err
		}
		return Home{dir}, Home{dir}.check()
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return Home{}, err
	}
	h := Home{filepath.Join(user, ".local", "state", "lazydev")}
	return h, h.check()
}

// check refuses a folder that cannot hold the socket. The error of the system
// would only say "invalid argument".
func (h Home) check() error {
	if length := len(h.Socket()); length > maxSocketPath {
		return fmt.Errorf("%s is too long for a socket (%d bytes, the limit is %d): set %s to a shorter folder",
			h.Socket(), length, maxSocketPath, Variable)
	}
	return nil
}

// ConfigDir is the folder of the personal workspaces: LAZYDEV_CONFIG_DIR, or
// ~/.config/lazydev. LAZYDEV_HOME does not move it.
func ConfigDir() (string, error) {
	if dir := os.Getenv(ConfigVariable); dir != "" {
		return filepath.Abs(dir)
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(user, ".config", "lazydev"), nil
}

func (h Home) Socket() string    { return filepath.Join(h.Dir, "daemon.sock") }
func (h Home) Lock() string      { return filepath.Join(h.Dir, "daemon.lock") }
func (h Home) DaemonLog() string { return filepath.Join(h.Dir, "daemon.log") }

// Declined has the daemon whose restart for a new version the person refused.
func (h Home) Declined() string { return filepath.Join(h.Dir, "restart-declined") }

// Recents is the list of the workspaces that were opened last.
func (h Home) Recents() string { return filepath.Join(h.Dir, "recents.json") }

// Known has the file of each workspace that was opened, by its id.
func (h Home) Known() string { return filepath.Join(h.Dir, "known.json") }

// Runs holds one record per running service.
func (h Home) Runs() string { return filepath.Join(h.Dir, "run") }

// Logs holds what the services print.
func (h Home) Logs() string { return filepath.Join(h.Dir, "logs") }

// Choices holds what the user chose for each workspace, such as the modes.
func (h Home) Choices() string { return filepath.Join(h.Dir, "choices") }

// Seeds holds what LazyDev knows of the data of the databases with a seed.
func (h Home) Seeds() string { return filepath.Join(h.Dir, "seeds") }

// Files holds the originals of the files that LazyDev changed in the projects.
func (h Home) Files() string { return filepath.Join(h.Dir, "files") }

// Prepare creates the folder, or takes away the rights that others have on it
// and on what an older version left there. Whoever can write to the socket can
// run commands as this user, and the logs, the choices and the copies of files
// can have secrets.
func (h Home) Prepare() error {
	if err := h.check(); err != nil {
		return err
	}
	for _, dir := range []string{h.Dir, h.Runs(), h.Logs(), h.Choices(), h.Seeds(), h.Files()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if owner, ok := info.Sys().(*syscall.Stat_t); ok && int(owner.Uid) != os.Geteuid() {
			return fmt.Errorf("%s belongs to another user", dir)
		}
		if info.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return err
			}
		}
		if dir == h.Dir {
			continue // somebody may have chosen a folder with other things in it
		}
		if err := filepath.WalkDir(dir, closed); err != nil {
			return err
		}
	}
	for _, file := range []string{h.DaemonLog(), h.Lock(), h.Recents(), h.Known()} {
		if info, err := os.Lstat(file); err == nil {
			if err := closed(file, fs.FileInfoToDirEntry(info), nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// closed leaves a file or a folder to its owner. One that just went away is fine.
func closed(path string, entry fs.DirEntry, err error) error {
	if err == nil && (entry.IsDir() || entry.Type().IsRegular()) {
		var info fs.FileInfo
		if info, err = entry.Info(); err == nil && info.Mode().Perm()&0o077 != 0 {
			err = os.Chmod(path, info.Mode().Perm()&0o700)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
