package workspace

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/edit"
	"github.com/ObstinateM/lazydev/internal/expand"
)

// File is one entry of `files`: a file that LazyDev writes before the service
// starts. Exactly one of Template, Content and Set says what is in it.
type File struct {
	// Target is relative to the folder of the service, and clean.
	Target Field[string]
	// Template is the absolute path of the model.
	Template Field[string]
	Content  Field[expand.Text]
	// Set is in the order of the file.
	Set []Setting
	// Format is the one of the target. Only Set needs it.
	Format edit.Format
}

// Setting is one key that `set` changes.
type Setting struct {
	// Name is the key as the file writes it.
	Name string
	Key  edit.Path
	// Kind and Strict are those of edit.Change.
	Kind   edit.Kind
	Strict bool
	Value  Field[expand.Text]
}

// Source is the key that says what is in the file.
func (f *File) Source() string {
	switch {
	case f.Template.IsSet():
		return "template"
	case f.Content.IsSet():
		return "content"
	}
	return "set"
}

// Texts returns what the workspace file says about the content, with its
// references.
func (f *File) Texts() []expand.Text {
	if f.Content.IsSet() {
		return []expand.Text{f.Content.Value}
	}
	texts := make([]expand.Text, len(f.Set))
	for i, setting := range f.Set {
		texts[i] = setting.Value.Value
	}
	return texts
}

// fileEntry keeps the nodes whose meaning depends on the other keys.
type fileEntry struct {
	File
	content, set, format *yaml.Node
}

var fileKeys = []key[fileEntry]{
	{"target", func(d *decoder, f *fileEntry, v *yaml.Node) { f.Target = d.text(v, "the target of a file") }},
	{"template", func(d *decoder, f *fileEntry, v *yaml.Node) { f.Template = d.text(v, "the template of a file") }},
	{"content", func(_ *decoder, f *fileEntry, v *yaml.Node) { f.content = v }},
	{"set", func(_ *decoder, f *fileEntry, v *yaml.Node) { f.set = v }},
	{"format", func(d *decoder, f *fileEntry, v *yaml.Node) {
		f.format, f.Format = v, edit.Format(v.Value)
		if v.Kind != yaml.ScalarNode || !slices.Contains([]edit.Format{edit.Env, edit.JSON, edit.YAML}, f.Format) {
			d.fail(v, "the format of a file must be env, json or yaml, not %s", kindOf(v))
		}
	}},
}

// decodeFiles reads the whole list. The one of a config takes the place of the
// one of its base.
func decodeFiles(d *decoder, s *Service, value *yaml.Node) {
	what := s.what("files")
	s.Files = nil
	if value.Kind != yaml.SequenceNode {
		d.fail(value, "%s must be a list, not %s", what, kindOf(value))
		return
	}
	for _, item := range value.Content {
		f := d.generated(s, follow(item))
		if f == nil {
			continue
		}
		if slices.ContainsFunc(s.Files, func(other *File) bool { return samePath(other.Target.Value, f.Target.Value) }) {
			d.add(f.Target.Pos, "the target %s appears twice in %s", f.Target.Value, what)
			continue
		}
		s.Files = append(s.Files, f)
	}
}

// generated reads one entry. It returns nil after it recorded a problem.
func (d *decoder) generated(s *Service, node *yaml.Node) *File {
	f, before := &fileEntry{}, len(d.problems)
	found := decodeKeys(d, f, node, "a file of "+s.label(), fileKeys)
	if len(d.problems) > before {
		return nil
	}
	if !found["target"] {
		d.fail(node, "a file of %s has no target, the file to write", s.label())
		return nil
	}
	target := filepath.Clean(f.Target.Value)
	// Nobody means a folder whose name is "~".
	home := strings.HasPrefix(target, "~/")
	if home || !filepath.IsLocal(f.Target.Value) || target == "." || strings.HasSuffix(f.Target.Value, "/") {
		d.add(f.Target.Pos, "the target %q must be a file inside the folder of service %q, written relative to it", f.Target.Value, s.Name)
		return nil
	}
	f.Target.Value = target

	var sources []string
	for _, key := range []string{"template", "content", "set"} {
		if found[key] {
			sources = append(sources, key)
		}
	}
	if len(sources) != 1 {
		given := "has none"
		if len(sources) > 0 {
			given = "has " + strings.Join(sources, " and ")
		}
		d.fail(node, "the file %s of %s needs one of template, content and set, and %s", target, s.label(), given)
		return nil
	}
	if f.format != nil && f.set == nil {
		d.fail(f.format, "the format of the file %s of %s only goes with set", target, s.label())
		return nil
	}
	if f.content != nil {
		f.Content = d.expandable(f.content, "the content of "+target+" of "+s.label())
	}
	if f.set != nil {
		d.settings(s, f)
	}
	if len(d.problems) > before {
		return nil
	}
	return &f.File
}

// settings reads the keys of set, whose syntax depends on the target.
func (d *decoder) settings(s *Service, f *fileEntry) {
	target := f.Target.Value
	if f.Format == "" {
		f.Format = edit.FormatOf(filepath.ToSlash(target))
	}
	if f.Format == "" {
		d.add(f.Target.Pos, "the name of %s does not tell its format, which set needs: add format: env, json or yaml. For any other format, use a template", target)
		return
	}
	what := "set of " + target + " of " + s.label()
	if f.set.Kind == yaml.ScalarNode && !isNull(f.set) {
		d.fail(f.set, "%s must be a map of keys with their values, not a text", what)
		return
	}
	entries := d.entries(f.set, what)
	if f.set.Kind == yaml.MappingNode && len(entries) == 0 {
		d.fail(f.set, "%s is empty", what)
	}
	for _, e := range entries {
		setting := Setting{Name: e.key.Value}
		if f.Format == edit.Env {
			if setting.Key = edit.Name(setting.Name); !edit.IsVariable(setting.Name) {
				d.fail(e.key, "%q is not a valid variable name in %s", setting.Name, what)
				continue
			}
		} else {
			path, err := edit.ParsePath(setting.Name)
			if err != nil {
				d.fail(e.key, "the key %q in %s %v", setting.Name, what, err)
				continue
			}
			setting.Key = path
		}
		if e.value.Kind == yaml.MappingNode && f.Format != edit.Env {
			d.fail(e.value, "%s in %s must be a single value, not a map. Write the whole path as the key: %s.name", setting.Name, what, setting.Name)
			continue
		}
		if f.Format != edit.Env {
			e.value = d.copied(e.value, decimal(e.value))
		}
		setting.Value = d.expandable(e.value, setting.Name+" in "+what)
		setting.Kind, setting.Strict = kindOfValue(e.value, setting.Value.Value)
		for _, other := range f.Set {
			if setting.Key.Within(other.Key) || other.Key.Within(setting.Key) {
				d.fail(e.key, "%s and %s in %s exclude each other", other.Name, setting.Name, what)
			}
		}
		f.Set = append(f.Set, setting)
	}
}

// kindOfValue tells the type that the workspace file gives to a value. A port
// is a number, although quotes are often needed around ${orders.port}. A tag
// such as !!str is strict: it is there for nothing else.
func kindOfValue(node *yaml.Node, text expand.Text) (kind edit.Kind, strict bool) {
	switch node.ShortTag() {
	case "!!int", "!!float":
		kind = edit.Number
	case "!!bool":
		kind = edit.Bool
	}
	strict = node.Style&yaml.TaggedStyle != 0
	if only := text.References(); !strict && len(only) == 1 && only[0].Field == "port" && !only[0].IsEnvironment() && text.String() == only[0].String() {
		kind = edit.Number
	}
	return kind, strict
}

// decimal writes a number as every format does. YAML also has 0x10 and 1_000.
func decimal(node *yaml.Node) *yaml.Node {
	var value int64
	if node.ShortTag() != "!!int" || edit.Fits(node.Value, edit.Number) || node.Decode(&value) != nil {
		return node
	}
	changed := *node
	changed.Value = strconv.FormatInt(value, 10)
	return &changed
}

// targets refuses the targets that cannot be written, or not by two services.
// They may share a file when they agree on it: the last one that starts would
// otherwise change it under the other one. This is true with any of their
// configs.
//
// An included file has checked what it sees. What only goes wrong together with
// this file is told here, where a person can repair it.
func (d *decoder) targets(ws *Workspace) {
	type owned struct {
		service *Service
		file    *File
		path    string
	}
	// known tells whether one of the included files sees all of this.
	known := func(sees func(*Workspace) bool) bool {
		return slices.ContainsFunc(d.included, func(i included) bool { return sees(i.ws) })
	}
	at := func(one owned) Pos {
		for _, i := range d.included {
			if one.service.File != d.file && i.ws.Service(one.service.Name) != nil {
				return i.pos
			}
		}
		return one.file.Target.Pos
	}
	var all []owned
	for _, s := range ws.Services {
		for _, f := range s.allFiles() {
			one := owned{s, f, filepath.Join(s.Dir, f.Target.Value)}
			if ws.isFile(one.path) && !known(func(ws *Workspace) bool { return ws.Service(s.Name) != nil && ws.isFile(one.path) }) {
				d.add(at(one), "the target %s of service %q is a workspace file, and LazyDev never changes it", f.Target.Value, s.Name)
			}
			if one.path == f.Template.Value && s.File == d.file {
				d.add(f.Target.Pos, "the file %s of service %q is its own template", f.Target.Value, s.Name)
			}
			for _, other := range all {
				if other.service == s || !samePath(other.path, one.path) ||
					known(func(ws *Workspace) bool { return ws.Service(s.Name) != nil && ws.Service(other.service.Name) != nil }) {
					continue
				}
				if reason := f.conflicts(other.file); reason != "" {
					place := one
					if s.File != d.file && other.service.File == d.file {
						place = other
					}
					d.add(at(place), "services %q and %q both write %s, and %s", other.service.Name, s.Name, one.path, reason)
					break
				}
			}
			all = append(all, one)
		}
	}
}

// isFile tells whether a path is the file of the workspace, one that it
// includes, or the local file of one of them, which may not exist yet.
func (ws *Workspace) isFile(path string) bool {
	is := func(file string) bool {
		return samePath(file, path) || slices.ContainsFunc(localPaths(file), func(local string) bool { return samePath(local, path) })
	}
	return is(ws.File) || slices.ContainsFunc(ws.Includes, func(i Include) bool { return is(i.File) })
}

// samePath also takes two names that differ only by case for the same file, as
// the disk of a Mac does.
func samePath(a, b string) bool { return strings.EqualFold(a, b) }

// allFiles returns those of every config of the service, each entry once.
func (s *Service) allFiles() []*File {
	var all []*File
	for _, config := range s.Configs {
		for _, f := range config.Service.Files {
			if !slices.Contains(all, f) {
				all = append(all, f)
			}
		}
	}
	return all
}

// OtherFiles returns the files that this definition of the service does not
// write, and that another config does. Each target is there once.
func (s *Service) OtherFiles() []*File {
	others := []*File{}
	for _, f := range s.allFiles() {
		same := func(other *File) bool { return samePath(other.Target.Value, f.Target.Value) }
		if !slices.ContainsFunc(s.Files, same) && !slices.ContainsFunc(others, same) {
			others = append(others, f)
		}
	}
	return others
}

// conflicts says why two services cannot both write a file, or "".
func (f *File) conflicts(other *File) string {
	switch {
	case f.Source() != other.Source():
		return "one uses " + other.Source() + " and the other one " + f.Source()
	case f.Template.Value != other.Template.Value:
		return "their templates differ"
	case f.Content.Value.String() != other.Content.Value.String():
		return "their contents differ"
	}
	for _, a := range f.Set {
		for _, b := range other.Set {
			related := a.Key.Within(b.Key) || b.Key.Within(a.Key)
			if same := len(a.Key) == len(b.Key) && a.Value.Value.String() == b.Value.Value.String(); related && !same {
				return "they do not give the same value to " + a.Name
			}
		}
	}
	return ""
}
