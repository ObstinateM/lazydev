package edit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"
)

var jsonProblem = regexp.MustCompile(`^hujson: line (\d+), column (\d+): (?s)(.*)$`)

func parseJSON(text []byte) (hujson.Value, error) {
	root, err := hujson.Parse(text)
	if err == nil {
		return root, nil
	}
	if parts := jsonProblem.FindStringSubmatch(err.Error()); parts != nil {
		line, _ := strconv.Atoi(parts[1])
		column, _ := strconv.Atoi(parts[2])
		return root, &Error{line, column, "it is not valid JSON, " + parts[3]}
	}
	return root, err
}

// setJSON gives a value to a key. Comments and commas at the end of a list are
// accepted, as in tsconfig.json.
func setJSON(text []byte, change Change) ([]byte, error) {
	if len(bytes.TrimSpace(text)) == 0 {
		text = []byte("{}" + newline(text))
	}
	root, err := parseJSON(text)
	if err != nil {
		return nil, err
	}
	at := &root
	for i, step := range change.Key {
		inside, rest := change.Key[:i], change.Key[i:]
		if step.InList {
			list, ok := at.Value.(*hujson.Array)
			switch {
			case !ok:
				return nil, place(text, at.StartOffset, "%s is not a list, so %s cannot be set", named(inside), change.Key)
			case step.Index >= len(list.Elements):
				return nil, place(text, at.StartOffset, "%s cannot be set, because the list has %s", change.Key, count(len(list.Elements)))
			}
			at = &list.Elements[step.Index]
			continue
		}
		object, ok := at.Value.(*hujson.Object)
		if !ok {
			return nil, place(text, at.StartOffset, "%s is not an object, so %s cannot be set%s", named(inside), change.Key, inListHint(at.Value.Kind() == '[', inside, step))
		}
		// With the same name twice, the last one counts.
		next := (*hujson.Value)(nil)
		for m := range object.Members {
			if object.Members[m].Name.Value.(hujson.Literal).String() == step.Name {
				next = &object.Members[m].Value
			}
		}
		if next == nil {
			return insertJSON(text, &root, at, object, rest, change)
		}
		at = next
	}

	existing := map[hujson.Kind]Kind{'"': Text, '0': Number, 't': Bool, 'f': Bool, 'n': none}
	kind, single := existing[at.Value.Kind()]
	if !single {
		return nil, place(text, at.StartOffset, "%s is %s, and set only changes single values", change.Key,
			map[hujson.Kind]string{'{': "an object", '[': "a list"}[at.Value.Kind()])
	}
	value, err := jsonText(change, kind)
	if err != nil {
		return nil, err
	}
	return splice(text, at.StartOffset, at.EndOffset, value), nil
}

// insertJSON adds a key, with the objects that lead to it, after the last
// member of an object.
func insertJSON(text []byte, root, at *hujson.Value, object *hujson.Object, missing Path, change Change) ([]byte, error) {
	if step := firstIndex(missing); step >= 0 {
		return nil, place(text, at.StartOffset, "%s cannot be set, because the file has no such list", change.Key)
	}
	value, err := jsonText(change, none)
	if err != nil {
		return nil, err
	}
	// An object on one line stays on one line. An empty one opens.
	last := len(object.Members) - 1
	oneLine := last >= 0 && !bytes.Contains(text[at.StartOffset:object.Members[last].Name.StartOffset], []byte("\n"))
	unit, end := unitJSON(text, root), newline(text)
	outer := margin(text, at.StartOffset)
	inner := outer + unit
	if last >= 0 {
		inner = margin(text, object.Members[last].Name.StartOffset)
	}

	var member strings.Builder
	for i, step := range missing {
		member.WriteString(quoteJSON(step.Name) + ": ")
		switch {
		case i == len(missing)-1:
			member.WriteString(value)
		case oneLine:
			member.WriteString("{ ")
		default:
			member.WriteString("{" + end + inner + strings.Repeat(unit, i+1))
		}
	}
	for i := len(missing) - 2; i >= 0; i-- {
		if oneLine {
			member.WriteString(" }")
		} else {
			member.WriteString(end + inner + strings.Repeat(unit, i) + "}")
		}
	}

	if last < 0 {
		// What an empty object has is blanks and comments.
		closing := at.EndOffset - 1
		before := bytes.TrimRight(text[:closing], " \t\r\n")
		return splice(text, len(before), closing, end+inner+member.String()+end+outer), nil
	}
	from := object.Members[last].Value.EndOffset
	comma := from + comments(text[from:])
	if text[comma] != ',' {
		// The closing brace: the last member has no comma yet.
		text = splice(text, from, from, ",")
		comma = from
		if oneLine {
			return splice(text, comma+1, comma+1, " "+member.String()), nil
		}
		return splice(text, sameLine(text, comma+1), sameLine(text, comma+1), end+inner+member.String()), nil
	}
	if oneLine {
		return splice(text, comma+1, comma+1, " "+member.String()+","), nil
	}
	return splice(text, sameLine(text, comma+1), sameLine(text, comma+1), end+inner+member.String()+","), nil
}

// comments returns the length of the blanks and the comments that begin a
// valid JSON text.
func comments(text []byte) int {
	for at := 0; at < len(text); {
		switch rest := text[at:]; {
		case bytes.HasPrefix(rest, []byte("//")):
			at = lineEnd(text, at)
		case bytes.HasPrefix(rest, []byte("/*")):
			at += 2 + bytes.Index(rest[2:], []byte("*/")) + 2
		case bytes.IndexByte([]byte(" \t\r\n"), rest[0]) >= 0:
			at++
		default:
			return at
		}
	}
	return len(text)
}

// sameLine returns the end of the comments that follow an offset on its line.
// They are about what comes before them.
func sameLine(text []byte, at int) int {
	end := at
	for at < len(text) {
		switch rest := text[at:]; {
		case bytes.HasPrefix(rest, []byte("//")):
			return lineEnd(text, at)
		case bytes.HasPrefix(rest, []byte("/*")):
			at += 2 + bytes.Index(rest[2:], []byte("*/")) + 2
			end = at
		case rest[0] == ' ' || rest[0] == '\t':
			at++
		default:
			return end
		}
	}
	return end
}

// unitJSON returns one step of the indentation of a file.
func unitJSON(text []byte, root *hujson.Value) string {
	if object, ok := root.Value.(*hujson.Object); ok && len(object.Members) > 0 {
		outer, inner := margin(text, root.StartOffset), margin(text, object.Members[0].Name.StartOffset)
		if unit, deeper := strings.CutPrefix(inner, outer); deeper && unit != "" {
			return unit
		}
	}
	return "  "
}

func jsonText(change Change, existing Kind) (string, error) {
	kind, err := change.kind(existing)
	if kind != Text {
		return change.Value, err
	}
	return quoteJSON(change.Value), nil
}

func quoteJSON(text string) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(text) // a text always has a form
	return strings.TrimSuffix(out.String(), "\n")
}

// named is how a message calls the inside of a path.
func named(p Path) string {
	if len(p) == 0 {
		return "the file"
	}
	return p.String()
}

func count(entries int) string {
	switch entries {
	case 0:
		return "no entry"
	case 1:
		return "1 entry, whose index is 0"
	}
	return fmt.Sprintf("%d entries, whose index goes from 0 to %d", entries, entries-1)
}

// inListHint says how to go into a list.
func inListHint(list bool, inside Path, step Step) string {
	if !list {
		return ""
	}
	first := append(append(Path{}, inside...), Step{InList: true}, step)
	return fmt.Sprintf(". It is a list, whose first entry is %s", first)
}

func firstIndex(p Path) int {
	for i, step := range p {
		if step.InList {
			return i
		}
	}
	return -1
}
