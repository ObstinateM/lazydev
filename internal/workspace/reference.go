package workspace

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/expand"
)

// use is a reference that was read. It is checked once every service is known.
type use struct {
	expand.Reference
	pos Pos
	// what names the text that has the reference.
	what string
}

// expandable reads a text that may have references such as ${billing.url}.
func (d *decoder) expandable(node *yaml.Node, what string) Field[expand.Text] {
	field := d.literal(node, what)
	if !field.IsSet() {
		return Field[expand.Text]{}
	}
	text, err := expand.Parse(field.Value)
	var mistake *expand.Error
	if errors.As(err, &mistake) {
		d.add(d.within(node, mistake.Offset), "%s: %s", what, mistake.Message)
	}
	for _, reference := range text.References() {
		d.uses = append(d.uses, use{reference, d.within(node, reference.Offset), what})
	}
	return Field[expand.Text]{Value: text, Pos: field.Pos}
}

// within returns the place in the file of the "${" at this offset of a value.
// Quotes, escapes and folded lines make the value differ from what the file
// has, so the place is found by counting the "${" before it.
func (d *decoder) within(node *yaml.Node, offset int) Pos {
	start := d.pos(node)
	lines := bytes.SplitAfter(d.source, []byte("\n"))
	if start.Line > len(lines) {
		return start
	}
	column := 0
	for range start.Column - 1 {
		_, size := utf8.DecodeRune(lines[start.Line-1][column:])
		column += size
	}
	text := slices.Concat(lines[start.Line-1:]...)[column:]
	at := 0
	for range strings.Count(node.Value[:offset], expand.Open) + 1 {
		next := bytes.Index(text[at:], []byte(expand.Open))
		if next < 0 {
			return start
		}
		at += next + len(expand.Open)
	}
	before := text[:at-len(expand.Open)]
	line := bytes.Count(before, []byte("\n"))
	if line == 0 {
		start.Column += utf8.RuneCount(before)
		return start
	}
	start.Line += line
	start.Column = 1 + utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:])
	return start
}

// references checks what every text refers to. A reference is refused when no
// mode can ever give it a value. When only the current mode cannot, that is an
// error of the start.
func (d *decoder) references(ws *Workspace) {
	names := make([]string, len(ws.Services))
	for i, service := range ws.Services {
		names[i] = service.Name
	}
	for _, u := range d.uses {
		target := ws.Service(u.Name)
		gives := func(field string) bool {
			return slices.ContainsFunc(target.Modes(), func(mode string) bool { return target.Address(mode).Field(field) != "" })
		}
		switch {
		case target == nil:
			d.add(u.pos, "%s uses %s, but no service is named %q. The services are: %s",
				u.what, u.Reference, u.Name, strings.Join(names, ", "))
		case !slices.Contains(AddressFields, u.Field):
			d.add(u.pos, "%s uses %s, but the fields of a service are: %s", u.what, u.Reference, strings.Join(AddressFields, ", "))
		case !gives("url"):
			d.add(u.pos, "%s uses %s, but %q has neither a port nor a remote, so it has no address", u.what, u.Reference, u.Name)
		case !gives(u.Field):
			d.add(u.pos, "%s uses %s, but %q has no port in any mode. Write it in the address of its remote %q",
				u.what, u.Reference, u.Name, target.Remotes[0].Name)
		}
	}
}
