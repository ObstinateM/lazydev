package workspace

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Sources are the files that a workspace was read from, as they were just
// before the reading. One that does not exist yet counts too.
type Sources []source

type source struct {
	path string
	// target is the path without symbolic links, and info is nil when nothing is
	// there.
	target string
	info   fs.FileInfo
}

func sourceAt(path string) source {
	target, _ := filepath.EvalSymlinks(path)
	info, _ := os.Stat(path)
	return source{path: path, target: target, info: info}
}

// Changed tells whether the workspace has to be read again. It reads no file, so
// it is cheap to call often.
func (s Sources) Changed() bool {
	return slices.ContainsFunc(s, func(before source) bool { return !before.same(sourceAt(before.path)) })
}

func (s source) same(other source) bool {
	if s.info == nil || other.info == nil {
		return s.info == nil && other.info == nil
	}
	return s.target == other.target && os.SameFile(s.info, other.info) &&
		s.info.Size() == other.info.Size() && s.info.ModTime().Equal(other.info.ModTime())
}
