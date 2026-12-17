package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const standardName = "lazydev"

// extensions in order of preference.
var extensions = []string{".yaml", ".yml"}

// Query says which workspace file a client wants. Without File, it is looked up
// from Dir.
type Query struct {
	// Dir is the absolute folder of the client.
	Dir string
	// File is a path, absolute or relative to Dir.
	File string
}

// Find returns the path of the workspace file that a query asks for. It does
// not check that File exists: Load does.
func Find(q Query) (string, error) {
	switch {
	case q.File == "":
		return findFromDir(q.Dir)
	case filepath.IsAbs(q.File):
		return filepath.Clean(q.File), nil
	default:
		return filepath.Join(q.Dir, q.File), nil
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

// Files returns the workspace files of a folder, which may not exist. A local
// file is none by itself.
func Files(dir string) []string {
	var files []string
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if slices.Contains(extensions, filepath.Ext(path)) && completes(path) == "" && isFile(path) {
			files = append(files, path)
		}
	}
	return files
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
