package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Include is a file that a workspace includes, directly or through another one.
type Include struct {
	// ID is the one of the workspace that the file is by itself.
	ID   string
	Name string
	File string
}

// included is what one entry of include gives.
type included struct {
	pos Pos
	ws  *Workspace
}

// loader reads a file and all those that it includes, each one once.
type loader struct {
	// files has what was read, by canonical path, and order in which order.
	files   map[string]*decoder
	order   []*decoder
	sources Sources
	// sharedOnly leaves the local files out.
	sharedOnly bool
	// instead has the content of the first file, when it is not the one on the
	// disk.
	instead []byte
}

// file reads a file whose path is canonical. route has the includes that lead
// to it, the nearest first, and parents the files that have them, from the top.
func (l *loader) file(file string, route []Pos, parents []string) (*decoder, error) {
	data, err := l.instead, error(nil)
	if data == nil || len(l.order) > 0 {
		data, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, err
	}
	d := &decoder{
		file: file, source: data, loader: l, route: route, parents: parents,
		ws: &Workspace{ID: idOf(file), Name: defaultName(file), File: file},
	}
	l.files[file], l.order = d, append(l.order, d)
	root, over := d.parse(data, false), (*yaml.Node)(nil)
	if !l.sharedOnly {
		over = d.readLocal()
	}
	if d.local != nil {
		d.ws.Locals = []string{d.local.path}
	}
	if root != nil && over != nil {
		root = d.overlay(root, over, nil)
	}
	if root != nil {
		d.workspace(d.ws, root)
	} else {
		d.incomplete = true
	}
	for i := range d.problems {
		d.problems[i].Route = route
	}
	d.problems.sort(d.file)
	return d, nil
}

// problems returns those of every file, the one that includes the others first.
func (l *loader) problems() Problems {
	var all Problems
	for _, d := range l.order {
		all = append(all, d.problems...)
	}
	return all
}

func decodeInclude(d *decoder, _ *Workspace, value *yaml.Node) {
	if value.Kind != yaml.SequenceNode {
		example := "./databases.yaml"
		if value.Kind == yaml.ScalarNode && value.ShortTag() == "!!str" && value.Value != "" {
			example = value.Value
		}
		d.fail(value, "include must be a list of files, such as [%s], not %s", example, kindOf(value))
		return
	}
	for _, item := range value.Content {
		item = follow(item)
		path := d.text(item, "a path in include")
		switch {
		case !path.IsSet():
		case strings.Contains(path.Value, "://"):
			d.fail(item, "include only takes files of this machine, not %q", path.Value)
		default:
			d.includes = append(d.includes, path)
		}
	}
}

// include adds the services of the other files to those of this one. Two routes
// may lead to the same file, and then to the same services.
func (d *decoder) include(ws *Workspace) {
	for _, path := range d.includes {
		other := d.open(path)
		if other == nil {
			d.incomplete = true
			continue
		}
		d.incomplete = d.incomplete || other.incomplete || len(other.problems) > 0
		d.included = append(d.included, included{path.Pos, other.ws})
		itself := Include{ID: other.ws.ID, Name: other.ws.Name, File: other.ws.File}
		for _, include := range append([]Include{itself}, other.ws.Includes...) {
			if !slices.Contains(ws.Includes, include) {
				ws.Includes = append(ws.Includes, include)
			}
		}
		for _, local := range other.ws.Locals {
			if !slices.Contains(ws.Locals, local) {
				ws.Locals = append(ws.Locals, local)
			}
		}
		ws.Secrets = append(ws.Secrets, other.ws.Secrets...)
		for _, service := range other.ws.Services {
			same := ws.Service(service.Name)
			switch {
			case same == nil:
				ws.Services = append(ws.Services, service)
			case same.ID == service.ID:
			case same.File == d.file && same.Pos.File != d.file:
				d.add(same.Pos, "two different services are named %q: this one and the one at %s. To change that one, write it in %s, "+
					"the local file of the file that has it", service.Name, service.Pos, localPaths(service.File)[0])
			case same.File == d.file:
				d.add(same.Pos, "two different services are named %q: this one and the one at %s. Rename one of them",
					service.Name, service.Pos)
			default:
				d.add(path.Pos, "two different services are named %q: the one at %s and the one at %s. Rename one of them",
					service.Name, same.Pos, service.Pos)
			}
		}
	}
}

// open reads a file that this one includes, or returns nil after it recorded
// why it cannot.
func (d *decoder) open(include Field[string]) *decoder {
	source := sourceAt(resolve(filepath.Dir(d.file), include.Value))
	d.loader.sources = append(d.loader.sources, source)
	refuse := func(reason any) *decoder {
		d.add(include.Pos, "cannot include %s: %v", source.path, reason)
		return nil
	}
	switch {
	case source.info == nil:
		return refuse("there is no such file")
	case source.info.IsDir():
		return refuse("it is a folder, write the path of the file in it")
	case !source.info.Mode().IsRegular():
		return refuse("it is not a file that can be read")
	}
	file, err := canonical(source.path)
	if err != nil {
		return refuse(err)
	}
	if shared := completes(file); shared != "" {
		return refuse("it " + notAlone(shared))
	}

	chain := append(slices.Clone(d.parents), d.file)
	if file == d.file {
		d.add(include.Pos, "a file cannot include itself")
		return nil
	}
	if start := slices.Index(chain, file); start >= 0 {
		cycle := append(chain[start:], file)
		d.add(include.Pos, "include makes a cycle: %s includes %s", cycle[0], strings.Join(cycle[1:], ", which includes "))
		return nil
	}
	if known := d.loader.files[file]; known != nil {
		return known
	}
	other, err := d.loader.file(file, append([]Pos{include.Pos}, d.route...), chain)
	if err != nil {
		var detail *fs.PathError
		if errors.As(err, &detail) {
			err = detail.Err // without the path, which the message has
		}
		return refuse(err)
	}
	return other
}
