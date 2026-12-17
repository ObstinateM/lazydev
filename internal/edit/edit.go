// Package edit changes single values in the text of a configuration file. What
// it was not asked to change stays byte for byte as it was. When it cannot
// promise that, it returns an error.
package edit

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Format is the syntax of a file.
type Format string

// The formats that Apply knows.
const (
	Env  Format = "env"
	JSON Format = "json"
	YAML Format = "yaml"
)

// FormatOf tells the format of a file from its name, or "".
func FormatOf(name string) Format {
	name = path.Base(name)
	switch path.Ext(name) {
	case ".json", ".jsonc":
		return JSON
	case ".yaml", ".yml":
		return YAML
	case ".env":
		return Env
	}
	if strings.HasPrefix(name, ".env.") {
		return Env
	}
	return ""
}

// Kind is the type of a value.
type Kind int

// The kinds of a single value. A null has none, because it says nothing about
// what the program expects.
const (
	Text Kind = iota
	Number
	Bool
	none
)

// Change gives a new value to one key.
type Change struct {
	Key   Path
	Value string
	// Kind is the type to write when the file does not have the key yet. With
	// Strict it also replaces the type of the existing value.
	Kind   Kind
	Strict bool
}

// Error is a reason that has a place in the text.
type Error struct {
	// Line and Column start at 1.
	Line, Column int
	Message      string
}

func (e *Error) Error() string { return e.Message }

// Apply returns the text with every change made.
func Apply(format Format, text []byte, changes []Change) ([]byte, error) {
	if !utf8.Valid(text) {
		return nil, fmt.Errorf("it is not a text in UTF-8")
	}
	mark := []byte("\ufeff")
	body, marked := bytes.CutPrefix(text, mark)
	apply := map[Format]func([]byte, Change) ([]byte, error){Env: setEnv, JSON: setJSON, YAML: setYAML}[format]
	for _, change := range changes {
		var err error
		if body, err = apply(body, change); err != nil {
			return nil, err
		}
	}
	if marked {
		body = append(mark, body...)
	}
	return body, nil
}

// number is the syntax that JSON and YAML share.
var number = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// Fits tells whether a value can be written with a type.
func Fits(value string, kind Kind) bool {
	switch kind {
	case Number:
		return number.MatchString(value)
	case Bool:
		return value == "true" || value == "false"
	}
	return kind == Text
}

// kind chooses the type to write. The existing value shows what the program
// expects, unless the new one cannot have that type.
func (c Change) kind(existing Kind) (Kind, error) {
	switch {
	case c.Strict && !Fits(c.Value, c.Kind):
		// The value can be a secret, so the message does not repeat it.
		return none, fmt.Errorf("%s must be %s, and the value that it would get is something else", c.Key, map[Kind]string{Number: "a number", Bool: "true or false"}[c.Kind])
	case c.Strict:
		return c.Kind, nil
	case Fits(c.Value, existing):
		return existing, nil
	case Fits(c.Value, c.Kind):
		return c.Kind, nil
	}
	return Text, nil
}

// splice replaces text[from:to].
func splice(text []byte, from, to int, with string) []byte {
	return append(append(append(make([]byte, 0, len(text)+len(with)), text[:from]...), with...), text[to:]...)
}

// newline returns what ends the lines of a text.
func newline(text []byte) string {
	if i := bytes.IndexByte(text, '\n'); i > 0 && text[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// lineEnd returns the offset of the end of the line that has this offset,
// before its line break.
func lineEnd(text []byte, at int) int {
	end := len(text)
	if i := bytes.IndexByte(text[at:], '\n'); i >= 0 {
		end = at + i
		if end > at && text[end-1] == '\r' {
			end--
		}
	}
	return end
}

// margin returns the blanks at the beginning of the line that has this offset.
func margin(text []byte, at int) string {
	line := text[bytes.LastIndexByte(text[:at], '\n')+1:]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// place returns an Error about this offset.
func place(text []byte, at int, format string, args ...any) *Error {
	before := text[:at]
	start := bytes.LastIndexByte(before, '\n') + 1
	return &Error{
		Line:    bytes.Count(before, []byte("\n")) + 1,
		Column:  utf8.RuneCount(before[start:]) + 1,
		Message: fmt.Sprintf(format, args...),
	}
}
