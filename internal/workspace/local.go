package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/git"
)

// localMark is in the name of a local file, as in lazydev.local.yaml. This file
// completes the one beside it with what belongs to one person. Its nodes are
// laid over those of the shared file before anything reads them, so every key
// works there, also one that is added to the format later.
const localMark = ".local"

// localFile is the local file that a decoder read.
type localFile struct {
	path   string
	source []byte
	// nodes tells its own from those of the shared file.
	nodes map[*yaml.Node]bool
}

// localPaths returns where the local file of a workspace file may be.
func localPaths(file string) []string {
	paths := make([]string, len(extensions))
	for i, extension := range extensions {
		paths[i] = strings.TrimSuffix(file, filepath.Ext(file)) + localMark + extension
	}
	return paths
}

// completes returns the workspace file that a local file goes with, or "" for
// any other file.
func completes(path string) string {
	extension := filepath.Ext(path)
	base, isLocal := strings.CutSuffix(strings.TrimSuffix(path, extension), localMark)
	if !isLocal || !slices.Contains(extensions, extension) {
		return ""
	}
	for _, extension := range extensions {
		if isFile(base + extension) {
			return base + extension
		}
	}
	return base + extension
}

// LocalGitWarning says when git can put a local file in a commit, or "".
func LocalGitWarning(path string, state git.State) string {
	switch state {
	case git.Tracked:
		return fmt.Sprintf("git tracks %s, which is for your own values and can have secrets. "+
			"Take it out of git with git rm --cached, then add *%s.yaml to .gitignore", path, localMark)
	case git.Untracked:
		return fmt.Sprintf("git does not ignore %s, which is for your own values and can have secrets. "+
			"Add *%s.yaml to .gitignore, or it can end up in a commit", path, localMark)
	}
	return ""
}

// notAlone says that a local file was taken for a workspace.
func notAlone(shared string) string {
	return "is not a workspace by itself, it completes " + filepath.Base(shared)
}

// readLocal returns the top node of the local file, or nil when there is none
// or when it says nothing.
func (d *decoder) readLocal() *yaml.Node {
	for _, path := range localPaths(d.file) {
		if d.loader != nil {
			d.loader.sources = append(d.loader.sources, sourceAt(path))
		}
		data, err := os.ReadFile(path)
		start := Pos{File: path, Line: 1, Column: 1}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case d.local != nil:
			d.add(start, "%s already completes this workspace file. Keep one of the two", filepath.Base(d.local.path))
			continue
		}
		d.local = &localFile{path: path, source: data, nodes: map[*yaml.Node]bool{}}
		if err != nil {
			var detail *fs.PathError
			if errors.As(err, &detail) {
				err = detail.Err // without the path, which the position has
			}
			d.add(start, "cannot read the local file: %v", err)
			d.incomplete = true
		}
	}
	if d.local == nil || len(d.local.source) == 0 {
		return nil
	}
	reader := &decoder{file: d.local.path, source: d.local.source}
	root := reader.parse(reader.source, true)
	if len(reader.problems) > 0 {
		d.problems = append(d.problems, reader.problems...)
		d.incomplete = true
		return nil
	}
	if root == nil || isNull(root) {
		return nil
	}
	d.local.add(root)
	if root.Kind != yaml.MappingNode {
		d.fail(root, "the local file must be a map, not %s", kindOf(root))
		return nil
	}
	return root
}

func (l *localFile) add(node *yaml.Node) {
	if node == nil || l.nodes[node] {
		return
	}
	l.nodes[node] = true
	l.add(node.Alias)
	for _, child := range node.Content {
		l.add(child)
	}
}

// from returns the file that has a node, with its content.
func (d *decoder) from(node *yaml.Node) (file string, source []byte) {
	if d.local != nil && d.local.nodes[node] {
		return d.local.path, d.local.source
	}
	return d.file, d.source
}

// copied makes a changed node count as one of the same file.
func (d *decoder) copied(from, to *yaml.Node) *yaml.Node {
	if d.local != nil && d.local.nodes[from] {
		d.local.nodes[to] = true
	}
	return to
}

func isNull(node *yaml.Node) bool { return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null" }

// overlay returns a node of the shared file with what the local one changes.
// Maps are merged, and anything else is replaced. path has the keys that lead
// there.
func (d *decoder) overlay(base, over *yaml.Node, path []string) *yaml.Node {
	base, over = follow(base), follow(over)
	if base.Kind == yaml.SequenceNode && over.Kind == yaml.SequenceNode && slices.Equal(path, []string{"secrets"}) {
		// A person who adds one must not show those of the team.
		both := *base
		both.Content = slices.Concat(base.Content, over.Content)
		return d.copied(base, &both)
	}
	if base.Kind != yaml.MappingNode || over.Kind != yaml.MappingNode {
		return over
	}
	entries := d.entries(base, keyName(path))
	for _, e := range d.entries(over, keyName(path)) {
		where := append(slices.Clone(path), e.key.Value)
		i := slices.IndexFunc(entries, func(shared entry) bool { return shared.key.Value == e.key.Value })
		switch {
		case isNull(e.value) && e.value.Value == "":
			d.fail(e.value, "%s has no value. Write what it changes, or null to remove it", keyName(where))
		case isNull(e.value) && !ofConfigEnv(path):
			if i < 0 {
				d.fail(e.value, "%s is %s, which removes it, and %s has no such key", keyName(where), e.value.Value, filepath.Base(d.file))
				continue
			}
			entries = slices.Delete(entries, i, i+1)
		case i < 0:
			entries = append(entries, e)
		default:
			entries[i].value = d.overlay(entries[i].value, e.value, where)
		}
	}
	merged := *base
	merged.Content = nil
	for _, e := range entries {
		merged.Content = append(merged.Content, e.key, e.value)
	}
	return d.copied(base, &merged)
}

func keyName(path []string) string {
	if len(path) == 0 {
		return "the workspace"
	}
	return strings.Join(path, ".")
}

// ofConfigEnv tells whether a map is the env of a config. A null is a normal
// value there: it takes away a variable of the base.
func ofConfigEnv(path []string) bool {
	return len(path) == 5 && path[0] == "services" && path[2] == "configs" && path[4] == "env"
}

// added completes the message about a service that only the local file has. A
// wrong name adds one by accident.
func (d *decoder) added(key *yaml.Node) string {
	if d.local == nil || !d.local.nodes[key] {
		return ""
	}
	return fmt.Sprintf(". %s has no service of this name, so the local file adds one", filepath.Base(d.file))
}

// blame completes the problems of the shared files that are only there because
// of a local one. A person would look for them in the wrong file.
func (l *loader) blame(path string, problems Problems) Problems {
	var locals []string
	for _, d := range l.order {
		if d.local != nil {
			locals = append(locals, filepath.Base(d.local.path))
		}
	}
	if len(locals) == 0 {
		return problems
	}
	without := &loader{files: map[string]*decoder{}, sharedOnly: true, instead: l.instead}
	if _, err := without.file(path, nil, nil); err != nil {
		return problems
	}
	alone := without.problems()
	for i, problem := range problems {
		known := func(other Problem) bool { return other.Pos == problem.Pos }
		if completes(problem.Pos.File) == "" && !slices.ContainsFunc(alone, known) {
			problems[i].Message += ". Only " + strings.Join(slices.Compact(locals), " or ") + " makes this wrong"
		}
	}
	return problems
}
