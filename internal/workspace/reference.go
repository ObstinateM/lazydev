package workspace

import (
	"bytes"
	"errors"
	"fmt"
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
	_, source := d.from(node)
	lines := bytes.SplitAfter(source, []byte("\n"))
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

// references checks what every text refers to.
func (d *decoder) references(ws *Workspace) {
	for _, u := range d.uses {
		target := ws.Service(u.Name)
		if d.incomplete && (target == nil || target.File != d.file) {
			continue
		}
		if problem := d.scope().check(u.Reference); problem != "" {
			d.add(u.pos, "%s uses %s", u.what, problem)
		}
	}
}

// scope is what a file can refer to: its own services and those of the files
// that it includes. This is the same when another file includes it.
type scope struct {
	ws *Workspace
	// included tells that the file was reached through another one, so that the
	// person may expect the services of that one.
	included bool
}

func (d *decoder) scope() scope { return scope{d.ws, len(d.parents) > 0} }

// known ends the message about a name that does not exist.
func (s scope) known() string {
	names := make([]string, len(s.ws.Services))
	for i, service := range s.ws.Services {
		names[i] = service.Name
	}
	text := "The services are: " + strings.Join(names, ", ")
	if s.included {
		text += ". A file only sees its own services and those of the files that it includes"
	}
	return text
}

// Check says what is wrong with a reference in a text of this service, or "".
// It is refused when no mode can ever give it a value. When only the current
// mode cannot, that is an error of the start.
func (s *Service) Check(r expand.Reference) string { return s.scope.check(r) }

func (s scope) check(r expand.Reference) string {
	target := s.ws.Service(r.Name)
	gives := func(field string) bool {
		return slices.ContainsFunc(target.Modes(), func(mode string) bool { return target.Address(mode).Field(field) != "" })
	}
	switch {
	case r.IsEnvironment():
	case target == nil:
		return fmt.Sprintf("%s, but no service is named %q. %s", r, r.Name, s.known())
	case !slices.Contains(AddressFields, r.Field):
		return fmt.Sprintf("%s, but the fields of a service are: %s", r, strings.Join(AddressFields, ", "))
	case !gives("url"):
		return fmt.Sprintf("%s, but %q has neither a port nor a remote, so it has no address", r, r.Name)
	case !gives(r.Field):
		return fmt.Sprintf("%s, but %q has no port in any mode. Write it in the address of its remote %q", r, r.Name, target.Remotes[0].Name)
	}
	return ""
}
