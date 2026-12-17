package workspace

import (
	"bytes"
	"errors"
	"io"
	"io/fs"

	"go.yaml.in/yaml/v4"
)

// Load reads a workspace file and those that it includes. Mistakes in any of
// them give a Problems error.
func Load(path string) (*Workspace, error) {
	ws, _, err := Read(path)
	return ws, err
}

// Read is Load for a caller that keeps the workspace up to date. It also returns
// the files that it looked at, after an error too.
func Read(path string) (*Workspace, Sources, error) {
	l := &loader{files: map[string]*decoder{}, sources: Sources{sourceAt(path)}}
	file, err := canonical(path)
	if err != nil {
		return nil, l.sources, err
	}
	d, err := l.file(file, nil, nil)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, l.sources, notFoundError("no workspace file at " + file)
	}
	if err != nil {
		return nil, l.sources, err
	}
	if problems := l.problems(); len(problems) > 0 {
		return nil, l.sources, problems
	}
	return d.ws, l.sources, nil
}

// parse returns the top node of the only document, or nil after it recorded a
// problem.
func (d *decoder) parse(data []byte) *yaml.Node {
	start := Pos{File: d.file, Line: 1, Column: 1}
	loader, err := yaml.NewLoader(bytes.NewReader(data))
	if err != nil {
		d.add(start, "%v", err)
		return nil
	}
	var document, next yaml.Node
	err = loader.Load(&document)
	if errors.Is(err, io.EOF) || (err == nil && len(document.Content) == 0) {
		d.add(start, "the file is empty")
		return nil
	}
	if err == nil {
		if err = loader.Load(&next); errors.Is(err, io.EOF) {
			return document.Content[0]
		}
	}
	if err != nil {
		d.syntaxError(err, data)
		return nil
	}
	d.add(d.pos(next.Content[0]), "the file must hold one YAML document, this is a second one")
	return nil
}

func (d *decoder) syntaxError(err error, data []byte) {
	pos, message := Pos{File: d.file, Line: 1, Column: 1}, err.Error()
	var detail *yaml.LoadError
	if errors.As(err, &detail) {
		message = detail.Message
		if detail.ContextMsg != "" {
			message += " " + detail.ContextMsg
		}
		if detail.Mark.Line > 0 {
			pos.Line, pos.Column = detail.Mark.Line, max(detail.Mark.Column, 1)
		}
	}
	lines := bytes.Split(data, []byte("\n"))
	if pos.Line <= len(lines) {
		line := lines[pos.Line-1]
		indent := line[:len(line)-len(bytes.TrimLeft(line, " \t"))]
		if bytes.ContainsRune(indent, '\t') {
			message = "a tab cannot indent YAML, use spaces"
		}
	}
	d.add(pos, "%s", message)
}
