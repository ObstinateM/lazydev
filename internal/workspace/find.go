package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const standardName = "lazydev"

// extensions in order of preference.
var extensions = []string{".yaml", ".yml"}

// Query says which workspace file a client wants. File wins over Name, and
// without either the file is looked up from Dir.
type Query struct {
	// Dir is the absolute folder of the client.
	Dir string
	// File is a path, absolute or relative to Dir.
	File string
	// Name is the name of a workspace kept in ConfigDir.
	Name      string
	ConfigDir string
}

// Find returns the path of the workspace file that a query asks for. It does
// not check that File exists: Load does.
func Find(q Query) (string, error) {
	switch {
	case q.File != "":
		if filepath.IsAbs(q.File) {
			return filepath.Clean(q.File), nil
		}
		return filepath.Join(q.Dir, q.File), nil
	case q.Name != "":
		return findByName(q.ConfigDir, q.Name)
	default:
		return findFromDir(q.Dir)
	}
}

func findFromDir(dir string) (string, error) {
	for current := filepath.Clean(dir); ; current = filepath.Dir(current) {
		for _, extension := range extensions {
			if path := filepath.Join(current, standardName+extension); isFile(path) {
				return path, nil
			}
		}
		if current == filepath.Dir(current) {
			return "", notFoundError(fmt.Sprintf("no lazydev.yaml in %s or in a parent folder", dir))
		}
	}
}

// findByName looks for a file with this name first, then for a file that
// gives itself this name.
func findByName(configDir, name string) (string, error) {
	if strings.ContainsAny(name, `/\`) {
		return "", notFoundError(fmt.Sprintf("%q is not a workspace name, use -f for a path", name))
	}
	for _, extension := range extensions {
		if path := filepath.Join(configDir, name+extension); isFile(path) {
			return path, nil
		}
	}

	var matches, known []string
	entries, _ := os.ReadDir(configDir)
	for _, entry := range entries {
		path := filepath.Join(configDir, entry.Name())
		if !slices.Contains(extensions, filepath.Ext(path)) || !isFile(path) {
			continue
		}
		// A broken file still has the name of its file, which was tried above.
		ws, err := Load(path)
		if err != nil {
			continue
		}
		known = append(known, ws.Name)
		if ws.Name == name {
			matches = append(matches, path)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		return "", fmt.Errorf("several files describe a workspace named %q: %s", name, strings.Join(matches, ", "))
	case len(known) > 0:
		return "", notFoundError(fmt.Sprintf("no workspace named %q in %s, which has: %s", name, configDir, strings.Join(known, ", ")))
	default:
		return "", notFoundError(fmt.Sprintf("no workspace named %q in %s", name, configDir))
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
