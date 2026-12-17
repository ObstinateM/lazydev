package workspace

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/expand"
)

// decoder walks the nodes of one file and collects the problems it meets, so
// that a person sees all of them at once.
type decoder struct {
	file string
	// source is the content of the file.
	source []byte
	// local is the local file that completes it, or nil. Its nodes are among
	// those of the file once they are merged.
	local    *localFile
	problems Problems
	// uses has the references of every text.
	uses []use
	// pending is the value of configs in the service that is being read.
	pending *yaml.Node

	// loader reads the files that this one includes, whose paths are in includes.
	loader   *loader
	ws       *Workspace
	includes []Field[string]
	// included has the files that could be read among them.
	included []included
	// route and parents say how this file was reached, see loader.file.
	route   []Pos
	parents []string
	// incomplete tells that services may be missing, because a file could not be
	// read or has mistakes. What seems wrong with their names may then be right.
	incomplete bool
}

// key describes one key of a map: its name and how to read its value into T.
// The format of the file is the sum of these tables.
type key[T any] struct {
	name   string
	decode func(d *decoder, target *T, value *yaml.Node)
}

type entry struct{ key, value *yaml.Node }

func (d *decoder) pos(n *yaml.Node) Pos {
	file, _ := d.from(n)
	return Pos{File: file, Line: max(n.Line, 1), Column: max(n.Column, 1)}
}

func (d *decoder) add(pos Pos, format string, args ...any) {
	d.problems = append(d.problems, Problem{Pos: pos, Message: fmt.Sprintf(format, args...)})
}

func (d *decoder) fail(n *yaml.Node, format string, args ...any) { d.add(d.pos(n), format, args...) }

// decodeKeys reads a map whose keys are known, and refuses the others. `what`
// names the map in messages. It returns the known keys that the map has, or
// nil when the node is not a map.
func decodeKeys[T any](d *decoder, target *T, node *yaml.Node, what string, keys []key[T]) map[string]bool {
	if node.Kind != yaml.MappingNode {
		d.fail(node, "%s must be a map, not %s", what, kindOf(node))
		return nil
	}
	found := map[string]bool{}
	for _, e := range d.entries(node, what) {
		i := slices.IndexFunc(keys, func(k key[T]) bool { return k.name == e.key.Value })
		if i < 0 {
			names := make([]string, len(keys))
			for i, k := range keys {
				names[i] = k.name
			}
			d.fail(e.key, "unknown key %q in %s, the known keys are: %s", e.key.Value, what, strings.Join(names, ", "))
			continue
		}
		found[e.key.Value] = true
		keys[i].decode(d, target, e.value)
	}
	return found
}

// entries returns the entries of a map in the order of the file, with aliases
// followed and merge keys applied.
func (d *decoder) entries(node *yaml.Node, what string) []entry {
	return d.merge(node, what, nil)
}

func (d *decoder) merge(node *yaml.Node, what string, parents []*yaml.Node) []entry {
	node = follow(node)
	if node.Kind != yaml.MappingNode {
		d.fail(node, "%s must be a map, not %s", what, kindOf(node))
		return nil
	}
	if slices.Contains(parents, node) {
		d.fail(node, "%s includes itself through <<", what)
		return nil
	}
	parents = append(parents, node)

	var own, merged []entry
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		name, value := follow(node.Content[i]), follow(node.Content[i+1])
		if name.ShortTag() == "!!merge" {
			sources := []*yaml.Node{value}
			if value.Kind == yaml.SequenceNode {
				sources = value.Content
			}
			for _, source := range sources {
				merged = append(merged, d.merge(source, what, parents)...)
			}
			continue
		}
		if name.Kind != yaml.ScalarNode {
			d.fail(name, "a key of %s must be text, not %s", what, kindOf(name))
			continue
		}
		if seen[name.Value] {
			d.fail(name, "%q appears twice in %s", name.Value, what)
			continue
		}
		seen[name.Value] = true
		own = append(own, entry{name, value})
	}
	for _, e := range merged {
		if !seen[e.key.Value] {
			seen[e.key.Value] = true
			own = append(own, e)
		}
	}
	return own
}

func (d *decoder) text(node *yaml.Node, what string) Field[string] {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
		hint := ""
		if node.Kind == yaml.ScalarNode && node.ShortTag() != "!!null" {
			hint = ", put it in quotes"
		}
		d.fail(node, "%s must be text, not %s%s", what, kindOf(node), hint)
		return Field[string]{}
	}
	if strings.TrimSpace(node.Value) == "" {
		d.fail(node, "%s is empty", what)
		return Field[string]{}
	}
	if d.personal(node, what) {
		return Field[string]{}
	}
	return Field[string]{Value: node.Value, Pos: d.pos(node)}
}

// personal refuses ${env.NAME} in a value that says where or what a service is.
// Every terminal and every workspace must agree about that, and it is known
// before any of them asks for a start.
func (d *decoder) personal(node *yaml.Node, what string) bool {
	if node.Kind != yaml.ScalarNode || !strings.Contains(node.Value, expand.Open+expand.Environment+".") {
		return false
	}
	d.fail(node, "%s cannot read the environment, only env and files can. A person who needs another value writes it in %s",
		what, filepath.Base(localPaths(d.file)[0]))
	return true
}

// literal reads a single value of any type as it is written in the file.
func (d *decoder) literal(node *yaml.Node, what string) Field[string] {
	switch {
	case node.Kind != yaml.ScalarNode:
		d.fail(node, "%s must be a single value, not %s", what, kindOf(node))
	case node.ShortTag() == "!!null":
		d.fail(node, `%s has no value, write "" for an empty one`, what)
	default:
		return Field[string]{Value: node.Value, Pos: d.pos(node)}
	}
	return Field[string]{}
}

func (d *decoder) boolean(node *yaml.Node, what string) Field[bool] {
	var value bool
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!bool" || node.Decode(&value) != nil {
		d.fail(node, "%s must be true or false, not %s", what, kindOf(node))
		return Field[bool]{}
	}
	return Field[bool]{Value: value, Pos: d.pos(node)}
}

func (d *decoder) integer(node *yaml.Node, what string, lowest, highest int) Field[int] {
	if d.personal(node, what) {
		return Field[int]{}
	}
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!int" {
		d.fail(node, "%s must be a whole number, not %s", what, kindOf(node))
		return Field[int]{}
	}
	value, err := strconv.ParseInt(node.Value, 0, 64)
	if err != nil || value < int64(lowest) || value > int64(highest) {
		d.fail(node, "%s must be between %d and %d, not %s", what, lowest, highest, node.Value)
		return Field[int]{}
	}
	return Field[int]{Value: int(value), Pos: d.pos(node)}
}

func follow(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	return node
}

func kindOf(node *yaml.Node) string {
	switch {
	case node.Kind == yaml.MappingNode:
		return "a map"
	case node.Kind == yaml.SequenceNode:
		return "a list"
	case node.ShortTag() == "!!null":
		return "empty"
	default:
		return fmt.Sprintf("%q", node.Value)
	}
}
