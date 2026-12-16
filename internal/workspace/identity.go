package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
)

var notInNames = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// canonical returns the one path that identifies a file, whatever the route
// used to reach it. It also works for a file that is gone.
func canonical(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path)), nil
	}
	return path, nil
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
