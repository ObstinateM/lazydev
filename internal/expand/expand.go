// Package expand reads texts with references, such as ${billing.url}, and
// gives them their final value. It does not know what can be referred to: the
// caller checks the references once, and looks their values up later.
package expand

import (
	"fmt"
	"regexp"
	"strings"
)

// Open begins a reference. A "$" before it makes it a normal text.
const Open = "${"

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
	// Offset is the place of its "${" in the text, in bytes.
	Offset int
}

func (r Reference) String() string { return Open + r.Name + "." + r.Field + "}" }

// Error is a mistake in a text.
type Error struct {
	// Offset is the place of the "${" in the text, in bytes.
	Offset  int
	Message string
}

func (e *Error) Error() string { return e.Message }

var content = regexp.MustCompile(`^([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$`)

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
			names := content.FindStringSubmatch(written[len(Open):end])
			if names == nil {
				return Text{}, &Error{at, fmt.Sprintf("%s is not a reference such as ${billing.url}. For this exact text, write $%[1]s", written)}
			}
			flush()
			text.parts = append(text.parts, part{reference: &Reference{Name: names[1], Field: names[2], Offset: at}})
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
