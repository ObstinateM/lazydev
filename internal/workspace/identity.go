package workspace

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

var notInNames = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// canonical returns the one path that identifies a file, whatever the route
// used to reach it. It also works for a file, or a folder, that is gone.
func canonical(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return spelled(resolved(path)), nil
}

// resolved follows the symbolic links of the part of the path that exists.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	dir := filepath.Dir(path)
	if dir == path {
		return path
	}
	return filepath.Join(resolved(dir), filepath.Base(path))
}

// spelled writes each name as the disk does. The disk of a Mac ignores case, so
// a shell can be in ~/dev when the folder is ~/Dev.
func spelled(path string) string {
	dir, name := filepath.Split(path)
	dir = filepath.Clean(dir)
	if name == "" || dir == path {
		return path
	}
	info, err := os.Lstat(path)
	dir = spelled(dir)
	if err != nil {
		return filepath.Join(dir, name)
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.Name() == name {
			return filepath.Join(dir, name)
		}
	}
	for _, entry := range entries {
		if !strings.EqualFold(entry.Name(), name) {
			continue
		}
		if other, err := entry.Info(); err == nil && os.SameFile(info, other) {
			return filepath.Join(dir, entry.Name())
		}
	}
	return filepath.Join(dir, name)
}

// Identify describes a file without its services, when Load refuses it or when
// it is gone. The name is the one that the file gives, if that much can be
// read, then the last one that it had, then the default one.
func Identify(path, last string) (*Workspace, error) {
	file, err := canonical(path)
	if err != nil {
		return nil, err
	}
	ws := &Workspace{ID: idOf(file), File: file}
	if data, err := os.ReadFile(file); err == nil {
		d := &decoder{file: file}
		for _, root := range []*yaml.Node{d.parse(data, false), d.readLocal()} {
			if root == nil || root.Kind != yaml.MappingNode {
				continue
			}
			for _, e := range d.entries(root, "the workspace") {
				if e.key.Value == "name" {
					decodeName(d, ws, e.value)
				}
			}
		}
	}
	ws.Name = cmp.Or(ws.Name, last, defaultName(file))
	return ws, nil
}

// ID returns the identifier of the workspace in a file, which may be invalid
// or gone.
func ID(path string) (string, error) {
	file, err := canonical(path)
	return idOf(file), err
}

// idOf takes a canonical path. The readable part helps a person who looks at
// the state folder, the hash makes it unique.
func idOf(file string) string {
	sum := sha256.Sum256([]byte(file))
	return defaultName(file) + "-" + hex.EncodeToString(sum[:5])
}

func serviceID(file, name string) string { return idOf(file) + "." + name }

// defaultName names a workspace after its file, or after its folder when the
// file has the standard name.
func defaultName(file string) string {
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if name == standardName {
		name = filepath.Base(filepath.Dir(file))
	}
	if name = strings.Trim(notInNames.ReplaceAllString(name, "-"), "-"); name == "" {
		return "workspace"
	}
	return name
}
