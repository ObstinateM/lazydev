package edit

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// assignment is one NAME=value of a .env file.
type assignment struct {
	name     string
	exported bool
	// from and to surround the value as it is written, with its quotes.
	from, to int
	// quote is the one around the value, or 0.
	quote byte
}

var envName = regexp.MustCompile(`^[ \t]*(export[ \t]+)?([A-Za-z_][A-Za-z0-9_.-]*)[ \t]*=[ \t]*`)

var variable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// IsVariable tells whether a name can be the one of a variable in a .env file.
func IsVariable(name string) bool { return variable.MatchString(name) }

// assignments reads a .env file. A value between quotes may have several lines,
// and what looks like another assignment inside of it is part of it.
func assignments(text []byte) []assignment {
	var all []assignment
	for at := 0; at < len(text); {
		end := lineEnd(text, at)
		if found := envName.FindSubmatchIndex(text[at:end]); found != nil {
			a := assignment{name: string(text[at+found[4] : at+found[5]]), exported: found[2] >= 0, from: at + found[1]}
			a.to, a.quote = envValue(text, a.from, end)
			all = append(all, a)
			end = lineEnd(text, a.to)
		}
		next := bytes.IndexByte(text[end:], '\n')
		if next < 0 {
			break
		}
		at = end + next + 1
	}
	return all
}

// envValue returns the end of the value that begins at from, on a line that
// ends at end, and its quote.
func envValue(text []byte, from, end int) (to int, quote byte) {
	if from < end && bytes.IndexByte([]byte("\"'`"), text[from]) >= 0 {
		if to := closing(text, from); to > 0 && onlyComment(text[to:lineEnd(text, to)]) {
			return to, text[from]
		}
		// Without its end, the quote is a normal character.
	}
	value := text[from:end]
	for i, char := range value {
		if char == '#' && (i == 0 || value[i-1] == ' ' || value[i-1] == '\t') {
			value = value[:i]
			break
		}
	}
	return from + len(bytes.TrimRight(value, " \t")), 0
}

// closing returns what comes after the end of a text between quotes, or 0.
func closing(text []byte, from int) int {
	for at := from + 1; at < len(text); at++ {
		if text[at] == '\\' && text[from] == '"' {
			at++
		} else if text[at] == text[from] {
			return at + 1
		}
	}
	return 0
}

// onlyComment tells whether the rest of a line says nothing more about a value.
func onlyComment(rest []byte) bool {
	rest = bytes.TrimLeft(rest, " \t")
	return len(rest) == 0 || rest[0] == '#'
}

// setEnv gives a value to a variable. When the file has it several times, the
// last one counts for every reader, so that one changes.
func setEnv(text []byte, change Change) ([]byte, error) {
	name := change.Key[0].Name
	all := assignments(text)
	exported := len(all) > 0
	for i := len(all) - 1; i >= 0; i-- {
		if a := all[i]; a.name == name {
			value, err := envText(change.Value, a.quote)
			if err != nil {
				return nil, fmt.Errorf("%s %w", name, err)
			}
			if a.to < len(text) && text[a.to] == '#' {
				value += " " // the value was empty, and the comment must stay one
			}
			return splice(text, a.from, a.to, value), nil
		}
		exported = exported && all[i].exported
	}

	value, err := envText(change.Value, 0)
	if err != nil {
		return nil, fmt.Errorf("%s %w", name, err)
	}
	line := name + "=" + value
	if exported {
		line = "export " + line
	}
	return appendLines(text, line), nil
}

// appendLines adds lines at the end of a text, which keeps its last line break
// or the absence of one.
func appendLines(text []byte, lines string) []byte {
	if len(text) > 0 && text[len(text)-1] != '\n' {
		return splice(text, len(text), len(text), newline(text)+lines)
	}
	return splice(text, len(text), len(text), lines+newline(text))
}

// bare matches the values that every reader of .env files, and every shell,
// takes as they are without quotes.
var bare = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]*$`)

// envText writes a value. It keeps the quotes of the one before it when they
// suit the new one. The readers of .env files do not agree on what a backslash
// or a dollar means between quotes, so the result never needs one of them to
// agree with another.
func envText(value string, quote byte) (string, error) {
	simple := !strings.ContainsAny(value, "\"'`\\$\r\n")
	switch {
	case quote == 0 && bare.MatchString(value):
		return value, nil
	case quote != 0 && simple:
		return string(quote) + value + string(quote), nil
	case !strings.Contains(value, "'"):
		return "'" + value + "'", nil
	case !strings.ContainsAny(value, "\"\\$`\r\n"):
		return `"` + value + `"`, nil
	}
	return "", fmt.Errorf("has a value that no quotes of a .env file can hold: it mixes ' with \", \\, $, ` or a new line. Use a template for this file")
}
