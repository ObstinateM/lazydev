package workspace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/ObstinateM/lazydev/internal/git"
	"github.com/ObstinateM/lazydev/internal/suggest"
)

// Check reads a workspace file like Load and looks further, without starting
// anything. Mistakes in the templates are in its error too. The warnings are
// about this machine, such as a folder that is missing: the file may be right.
// With content, it reads this in the place of the file, which may not exist.
func Check(path string, content []byte) (ws *Workspace, warnings Problems, err error) {
	l := &loader{instead: content}
	ws, _, err = l.read(path)
	var problems Problems
	if err != nil && !errors.As(err, &problems) || len(l.order) == 0 {
		return nil, nil, err
	}
	c := checker{read: map[string]bool{}}
	for _, d := range l.order {
		for _, s := range d.ws.Services {
			if s.scope.ws == d.ws && !d.incomplete {
				c.service(s)
			}
		}
	}
	if ws != nil {
		c.ports(ws)
	}
	c.locals(l.order)
	rank := func(p Problem) int {
		return slices.IndexFunc(l.order, func(d *decoder) bool {
			return d.file == p.Pos.File || d.local != nil && d.local.path == p.Pos.File
		})
	}
	slices.SortStableFunc(c.warnings, func(a, b Problem) int { return cmp.Or(rank(a)-rank(b), a.Pos.compare(b.Pos)) })
	if problems = append(problems, c.problems...); len(problems) > 0 {
		return nil, c.warnings, problems
	}
	return ws, c.warnings, nil
}

type checker struct {
	problems, warnings Problems
	// read has the templates that were read.
	read map[string]bool
}

func (c *checker) warn(pos Pos, suggestion, format string, args ...any) {
	c.warnings = append(c.warnings, Problem{Pos: pos, Message: fmt.Sprintf(format, args...), Suggestion: suggestion})
}

func (c *checker) service(s *Service) {
	if s.Seed != nil {
		c.folder(s.Seed, "seed of service "+fmt.Sprintf("%q", s.Name))
	}
	if s.IsImage() || !c.folder(s, s.label()) {
		return
	}
	for _, f := range s.allFiles() {
		path := f.Template.Value
		if path == "" || c.read[path] {
			continue
		}
		c.read[path] = true
		_, err := s.ReadTemplate(path)
		var problems Problems
		if errors.As(err, &problems) {
			c.problems = append(c.problems, problems...)
		} else if err != nil {
			c.warn(f.Template.Pos, nearby(path, path), "%v", err)
		}
	}
}

// locals warns about the local files that git can put in a commit.
func (c *checker) locals(order []*decoder) {
	var paths []string
	for _, d := range order {
		if d.local != nil {
			paths = append(paths, d.local.path)
		}
	}
	if len(paths) == 0 {
		return
	}
	states := git.States(context.Background(), paths)
	for _, path := range paths {
		if warning := LocalGitWarning(path, states[path]); warning != "" {
			c.warn(Pos{File: path, Line: 1, Column: 1}, "", "%s", warning)
		}
	}
}

// folder tells whether the folder of a definition is there.
func (c *checker) folder(s *Service, label string) bool {
	if !s.Path.IsSet() {
		return true
	}
	info, err := os.Stat(s.Dir)
	if err == nil && info.IsDir() {
		return true
	}
	if err == nil {
		c.warn(s.Path.Pos, "", "the path %s of %s is not a folder", s.Path.Value, label)
	} else {
		c.warn(s.Path.Pos, nearby(s.Path.Value, s.Dir), "the folder %s of %s does not exist", s.Path.Value, label)
	}
	return false
}

// nearby returns the path that a missing one was probably meant to be, written
// as the file writes it, or "". Only its last name is looked at.
func nearby(written, path string) string {
	entries, _ := os.ReadDir(filepath.Dir(path))
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	name := suggest.Nearest(filepath.Base(path), names)
	if name == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(written), name)
}

// ports finds the services that take the same one. They can be right, when their
// modes never make them run together.
func (c *checker) ports(ws *Workspace) {
	for i, s := range ws.Services {
		same := slices.IndexFunc(ws.Services[:i], func(other *Service) bool {
			return s.Port.IsSet() && other.Port.Value == s.Port.Value && s.DefaultMode() == Local && other.DefaultMode() == Local
		})
		if same >= 0 {
			c.warn(s.Port.Pos, "", "services %q and %q have the same port %d, so they cannot both run on this machine",
				ws.Services[same].Name, s.Name, s.Port.Value)
		}
	}
}
