// Package expand reads texts with references, such as ${billing.url} or
// ${env.NAME:-default}, and gives them their final value. It does not know what
// can be referred to: the caller checks the references once, and looks their
// values up later.
package expand

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Open begins a reference. A "$" before it makes it a normal text.
const Open = "${"

// Environment is the name in the references that read a variable of the user,
// such as ${env.NAME}.
const Environment = "env"

// Text is a text that was read once.
type Text struct {
	source string
	parts  []part
}

// part is a reference, or the literal text between two of them.
type part struct {
	literal   string
	reference *Reference
}

// Reference is one ${name.field} of a text.
type Reference struct {
	Name, Field string
	// Default is what a variable of the environment gives when it is not set, or
	// empty, as :- does in a shell. It is nil without one.
	Default *string
	// Offset is the place of its "${" in the text, in bytes.
	Offset int
}

// String returns the reference as it was written.
func (r Reference) String() string {
	if r.Default != nil {
		return r.with(*r.Default)
	}
	return Open + r.Name + "." + r.Field + "}"
}

func (r Reference) with(value string) string {
	return Open + r.Name + "." + r.Field + ":-" + value + "}"
}

// Hidden is String with a mask for the default value, which is often a secret
// like the variable that it replaces.
func (r Reference) Hidden(mask string) string {
	if r.Default == nil {
		return r.String()
	}
	return r.with(mask)
}

// IsEnvironment tells whether the reference reads a variable of the user, and
// not a service.
func (r Reference) IsEnvironment() bool { return r.Name == Environment }

// Error is a mistake in a text.
type Error struct {
	// Offset is the place of the "${" in the text, in bytes.
	Offset  int
	Message string
}

func (e *Error) Error() string { return e.Message }

var (
	content  = regexp.MustCompile(`(?s)^([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)(:-(.*))?$`)
	variable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// reference reads what is between "${" and "}". written is the whole of it, for
// the message.
func reference(inside, written string) (*Reference, string) {
	found := content.FindStringSubmatch(inside)
	if found == nil {
		return nil, fmt.Sprintf("%s is not a reference such as ${billing.url}. For this exact text, write $%[1]s", written)
	}
	r := &Reference{Name: found[1], Field: found[2]}
	if found[3] != "" {
		r.Default = &found[4]
	}
	switch {
	case !r.IsEnvironment() && r.Default != nil:
		return nil, fmt.Sprintf("only a variable of the environment can have a default value, as in ${%s.NAME:-value}", Environment)
	case r.IsEnvironment() && !variable.MatchString(r.Field):
		return nil, fmt.Sprintf("%q is not the name of a variable of the environment", r.Field)
	case r.Default != nil && strings.Contains(*r.Default, Open):
		return nil, "a default value cannot have a reference in it"
	}
	return r, ""
}

// Parse reads a text. The error is an *Error.
func Parse(source string) (Text, error) {
	text := Text{source: source}
	var literal strings.Builder
	flush := func() {
		if literal.Len() > 0 {
			text.parts = append(text.parts, part{literal: literal.String()})
			literal.Reset()
		}
	}
	for at := 0; at < len(source); {
		rest := source[at:]
		switch {
		case strings.HasPrefix(rest, "$"+Open):
			literal.WriteString(Open)
			at += len("$" + Open)
		case strings.HasPrefix(rest, Open):
			end := strings.Index(rest, "}")
			if end < 0 {
				return Text{}, &Error{at, fmt.Sprintf(`%q has no closing "}". For a text with %[1]q, write "$%[1]s"`, Open)}
			}
			written := rest[:end+1]
			found, mistake := reference(written[len(Open):end], written)
			if found == nil {
				return Text{}, &Error{at, mistake}
			}
			flush()
			found.Offset = at
			text.parts = append(text.parts, part{reference: found})
			at += len(written)
		default:
			literal.WriteByte(source[at])
			at++
		}
	}
	flush()
	return text, nil
}

// String returns the text as it was written.
func (t Text) String() string { return t.source }

// References returns the references, in the order of the text.
func (t Text) References() []Reference {
	var all []Reference
	for _, p := range t.parts {
		if p.reference != nil {
			all = append(all, *p.reference)
		}
	}
	return all
}

// Hidden returns the text as it was written, with a mask for the default values.
func (t Text) Hidden(mask string) string {
	hidden, end := "", 0
	for _, r := range t.References() {
		hidden += t.source[end:r.Offset] + r.Hidden(mask)
		end = r.Offset + len(r.String())
	}
	return hidden + t.source[end:]
}

// OnlyReferences tells whether the text has nothing of its own.
func (t Text) OnlyReferences() bool {
	return !slices.ContainsFunc(t.parts, func(p part) bool { return p.reference == nil })
}

// Resolve returns the text with the value of each reference. It stops at the
// first one that has none.
func (t Text) Resolve(value func(Reference) (string, error)) (string, error) {
	var result strings.Builder
	for _, p := range t.parts {
		if p.reference == nil {
			result.WriteString(p.literal)
			continue
		}
		found, err := value(*p.reference)
		if err != nil {
			return "", err
		}
		result.WriteString(found)
	}
	return result.String(), nil
}
