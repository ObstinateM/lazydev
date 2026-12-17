package edit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// parseYAML returns the top node of the only document, or nil when there is
// nothing but comments.
func parseYAML(text []byte) (*yaml.Node, error) {
	loader, err := yaml.NewLoader(bytes.NewReader(text))
	if err != nil {
		return nil, err
	}
	var document, next yaml.Node
	switch err := loader.Load(&document); {
	case errors.Is(err, io.EOF):
		return nil, nil
	case err != nil:
		return nil, problemYAML(err)
	}
	switch err := loader.Load(&next); {
	case err == nil:
		return nil, &Error{max(next.Line, 1), 1, "the file has several YAML documents, and set cannot know which one to change. Use a template"}
	case !errors.Is(err, io.EOF):
		return nil, problemYAML(err)
	}
	if len(document.Content) == 0 {
		return nil, nil
	}
	root := document.Content[0]
	if root.Kind == yaml.ScalarNode && root.Value == "" && root.Style == 0 {
		return nil, nil
	}
	return root, nil
}

func problemYAML(err error) error {
	var detail *yaml.LoadError
	if !errors.As(err, &detail) {
		return fmt.Errorf("it is not valid YAML, %w", err)
	}
	return &Error{max(detail.Mark.Line, 1), max(detail.Mark.Column, 1), "it is not valid YAML, " + detail.Message}
}

// yamlFile is a text with the nodes that were read from it.
type yamlFile struct {
	text []byte
	root *yaml.Node
}

// setYAML gives a value to a key. The nodes say where the key is, but not where
// a value ends, so the result is read again: its content must be the one that
// was asked for, and nothing else may differ.
func setYAML(text []byte, change Change) ([]byte, error) {
	root, err := parseYAML(text)
	if err != nil {
		return nil, err
	}
	file := &yamlFile{text, root}
	result, err := file.set(change)
	if err != nil {
		return nil, err
	}
	now, err := parseYAML(result)
	if err != nil || !sameYAML(file.root, now) {
		return nil, fmt.Errorf("%s cannot be set without a risk for the rest of the file. Use a template", change.Key)
	}
	return result, nil
}

// set changes the text. It does the same to the nodes, which become what the
// text must say.
func (f *yamlFile) set(change Change) ([]byte, error) {
	if f.root == nil {
		f.root = &yaml.Node{Kind: yaml.MappingNode}
		lines, err := f.add(f.root, change.Key, change, "", "  ")
		if err != nil {
			return nil, err
		}
		return appendLines(f.text, strings.TrimPrefix(lines, newline(f.text))), nil
	}

	at, margin := f.root, ""
	for i, step := range change.Key {
		inside, rest := change.Key[:i], change.Key[i:]
		if reason := shared(at); reason != "" && i > 0 {
			return nil, f.place(at, "%s cannot be set, because %s %s", change.Key, inside, reason)
		}
		if step.InList {
			switch {
			case at.Kind != yaml.SequenceNode:
				return nil, f.place(at, "%s is not a list, so %s cannot be set", named(inside), change.Key)
			case step.Index >= len(at.Content):
				return nil, f.place(at, "%s cannot be set, because the list has %s", change.Key, count(len(at.Content)))
			}
			at = at.Content[step.Index]
			continue
		}
		if at.Kind != yaml.MappingNode {
			if i > 0 && !change.Key[i-1].InList && emptyYAML(at) {
				return f.open(at, rest, change, margin)
			}
			return nil, f.place(at, "%s is not a map, so %s cannot be set%s", named(inside), change.Key,
				inListHint(at.Kind == yaml.SequenceNode, inside, step))
		}
		key, value, err := f.member(at, step.Name, append(slices.Clone(inside), step))
		if err != nil {
			return nil, err
		}
		if value == nil {
			if merged(at, step.Name) && len(rest) > 1 {
				return nil, f.place(at, "%s cannot be set, because %s comes from a merge with <<", change.Key,
					append(slices.Clone(inside), step))
			}
			return f.insert(at, rest, change)
		}
		margin = strings.Repeat(" ", key.Column-1)
		at = value
	}
	return f.replace(at, change)
}

// member finds a key of a map.
func (f *yamlFile) member(node *yaml.Node, name string, path Path) (key, value *yaml.Node, err error) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if k := node.Content[i]; k.Kind == yaml.ScalarNode && k.Value == name && k.ShortTag() != "!!merge" {
			if key != nil {
				return nil, nil, f.place(k, "%s is there twice, which is not valid YAML", path)
			}
			key, value = k, node.Content[i+1]
		}
	}
	return key, value, nil
}

// shared says why a change inside of a node would reach other places too.
func shared(node *yaml.Node) string {
	switch {
	case node.Kind == yaml.AliasNode:
		return "is an alias, *" + node.Value
	case node.Anchor != "":
		return "has the anchor &" + node.Anchor + ", which other places may use"
	}
	return ""
}

// merged tells whether a map receives a key through <<.
func merged(node *yaml.Node, name string) bool {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].ShortTag() != "!!merge" {
			continue
		}
		sources := []*yaml.Node{node.Content[i+1]}
		if sources[0].Kind == yaml.SequenceNode {
			sources = sources[0].Content
		}
		for _, source := range sources {
			if source.Kind == yaml.AliasNode {
				source = source.Alias
			}
			for j := 0; j+1 < len(source.Content); j += 2 {
				if source.Content[j].Value == name {
					return true
				}
			}
			if merged(source, name) {
				return true
			}
		}
	}
	return false
}

// emptyYAML tells whether a key has nothing after it.
func emptyYAML(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Value == "" && node.Style == 0 && node.ShortTag() == "!!null" && node.Anchor == ""
}

// replace writes another value in the place of a single one.
func (f *yamlFile) replace(node *yaml.Node, change Change) ([]byte, error) {
	switch {
	case node.Kind == yaml.MappingNode || node.Kind == yaml.SequenceNode:
		return nil, f.place(node, "%s is %s, and set only changes single values", change.Key,
			map[yaml.Kind]string{yaml.MappingNode: "a map", yaml.SequenceNode: "a list"}[node.Kind])
	case node.Anchor != "":
		return nil, f.place(node, "%s cannot be set, because it %s", change.Key, shared(node))
	case node.Style&yaml.TaggedStyle != 0:
		return nil, f.place(node, "%s cannot be set, because it has the tag %s", change.Key, node.Tag)
	}
	from := f.offset(node)
	to, err := f.end(node, 0)
	if err != nil || node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return nil, f.place(node, "%s cannot be set, because its value has several lines. Use a template", change.Key)
	}
	empty := emptyYAML(node)
	value, err := f.value(node, change, node.Style)
	if err != nil {
		return nil, err
	}
	if empty && from == to {
		value = " " + value // right after the colon
	}
	return splice(f.text, from, to, value), nil
}

// value gives a change to a node, and returns its text.
func (f *yamlFile) value(node *yaml.Node, change Change, style yaml.Style) (string, error) {
	existing := none
	if node.Kind == yaml.ScalarNode {
		switch node.ShortTag() {
		case "!!str":
			existing = Text
		case "!!int", "!!float":
			existing = Number
		case "!!bool":
			existing = Bool
		}
	}
	kind, err := change.kind(existing)
	if err != nil {
		return "", err
	}
	*node = yaml.Node{Kind: yaml.ScalarNode, Value: change.Value}
	if kind == Text {
		node.Tag = "!!str"
		return yamlText(change.Value, style), nil
	}
	if read, err := parseYAML([]byte(change.Value)); err == nil && read != nil {
		node.Tag = read.ShortTag()
	}
	return change.Value, nil
}

// insert adds a key, with the maps that lead to it, after the last entry of a
// map.
func (f *yamlFile) insert(node *yaml.Node, missing Path, change Change) ([]byte, error) {
	if len(node.Content) == 0 {
		from := f.offset(node) + 1 // after the brace
		entry, err := f.addFlow(node, missing, change)
		if err != nil {
			return nil, err
		}
		return splice(f.text, from, from, entry), nil
	}
	first, last := node.Content[0], node.Content[len(node.Content)-1]
	to, err := f.end(last, node.Content[len(node.Content)-2].Column-1)
	if err != nil {
		return nil, f.place(last, "%s cannot be set, because LazyDev does not find the end of the entry before. Use a template", change.Key)
	}
	if node.Style&yaml.FlowStyle != 0 {
		entry, err := f.addFlow(node, missing, change)
		if err != nil {
			return nil, err
		}
		return splice(f.text, to, to, ", "+entry), nil
	}
	lines, err := f.add(node, missing, change, strings.Repeat(" ", first.Column-1), f.unit())
	if err != nil {
		return nil, err
	}
	to = lineEnd(f.text, to)
	return splice(f.text, to, to, lines), nil
}

// open adds the first entry of a key that has nothing after it.
func (f *yamlFile) open(node *yaml.Node, missing Path, change Change, margin string) ([]byte, error) {
	to, unit := lineEnd(f.text, f.offset(node)), f.unit()
	*node = yaml.Node{Kind: yaml.MappingNode}
	lines, err := f.add(node, missing, change, margin+unit, unit)
	if err != nil {
		return nil, err
	}
	return splice(f.text, to, to, lines), nil
}

// add gives a new entry to a map, and returns its lines. Each one begins with
// the line break that separates it from what is before.
func (f *yamlFile) add(node *yaml.Node, missing Path, change Change, margin, unit string) (string, error) {
	if firstIndex(missing) >= 0 {
		return "", fmt.Errorf("%s cannot be set, because the file has no such list", change.Key)
	}
	var lines strings.Builder
	for i, step := range missing {
		lines.WriteString(newline(f.text) + margin + strings.Repeat(unit, i) + yamlText(step.Name, 0) + ":")
		node = extend(node, step.Name)
		if i < len(missing)-1 {
			node.Kind = yaml.MappingNode
		}
	}
	value, err := f.value(node, change, 0)
	return lines.String() + " " + value, err
}

// addFlow is add for a map between braces, and for its inside.
func (f *yamlFile) addFlow(node *yaml.Node, missing Path, change Change) (string, error) {
	if firstIndex(missing) >= 0 {
		return "", fmt.Errorf("%s cannot be set, because the file has no such list", change.Key)
	}
	entry := ""
	for i, step := range missing {
		entry += yamlText(step.Name, 0) + ": "
		node = extend(node, step.Name)
		if i < len(missing)-1 {
			node.Kind = yaml.MappingNode
			entry += "{ "
		}
	}
	value, err := f.value(node, change, 0)
	return entry + value + strings.Repeat(" }", len(missing)-1), err
}

// extend adds a key to the nodes of a map, and returns its value.
func extend(node *yaml.Node, name string) *yaml.Node {
	value := &yaml.Node{}
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, value)
	return value
}

// unit returns one step of the indentation of the file.
func (f *yamlFile) unit() string {
	for i := 1; i < len(f.root.Content) && f.root.Kind == yaml.MappingNode; i += 2 {
		inside := f.root.Content[i]
		if inside.Kind == yaml.MappingNode && inside.Style&yaml.FlowStyle == 0 && inside.Line > f.root.Content[i-1].Line {
			return strings.Repeat(" ", max(1, inside.Column-f.root.Column))
		}
	}
	return "  "
}

func (f *yamlFile) place(node *yaml.Node, format string, args ...any) *Error {
	return &Error{max(node.Line, 1), max(node.Column, 1), fmt.Sprintf(format, args...)}
}

// offset returns where a node begins. Columns count characters, not bytes.
func (f *yamlFile) offset(node *yaml.Node) int {
	at := 0
	for range node.Line - 1 {
		at += bytes.IndexByte(f.text[at:], '\n') + 1
	}
	for range node.Column - 1 {
		_, size := utf8.DecodeRune(f.text[at:])
		at += size
	}
	return min(at, len(f.text))
}

var errNoEnd = errors.New("the end is not found")

// end returns the offset after a node. margin is the indentation of the entry
// that has the node as its value.
func (f *yamlFile) end(node *yaml.Node, margin int) (int, error) {
	at := f.offset(node)
	if node.Kind != yaml.MappingNode && node.Kind != yaml.SequenceNode {
		at = f.skipProperties(node, at)
	}
	rest := f.text[at:]
	switch node.Kind {
	case yaml.AliasNode:
		return at + len("*") + len(node.Value), nil
	case yaml.MappingNode, yaml.SequenceNode:
		if len(node.Content) > 0 {
			last, inner := node.Content[len(node.Content)-1], node.Column-1
			if node.Kind == yaml.MappingNode {
				inner = node.Content[len(node.Content)-2].Column - 1
			}
			var err error
			if at, err = f.end(last, inner); err != nil {
				return 0, err
			}
		} else {
			at++ // the opening bracket
		}
		if node.Style&yaml.FlowStyle == 0 {
			return at, nil
		}
		return f.closing(at, map[yaml.Kind]byte{yaml.MappingNode: '}', yaml.SequenceNode: ']'}[node.Kind])
	}

	switch {
	case node.Style&yaml.DoubleQuotedStyle != 0:
		for i := 1; i < len(rest); i++ {
			if rest[i] == '\\' {
				i++
			} else if rest[i] == '"' {
				return at + i + 1, nil
			}
		}
	case node.Style&yaml.SingleQuotedStyle != 0:
		for i := 1; i < len(rest); i++ {
			if rest[i] == '\'' {
				if i++; i == len(rest) || rest[i] != '\'' {
					return at + i, nil
				}
			}
		}
	case node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return f.blockEnd(at, margin), nil
	case bytes.HasPrefix(rest, []byte(node.Value)):
		return at + len(node.Value), nil
	}
	return 0, errNoEnd // a text without quotes on several lines
}

// skipProperties goes over the anchor and the tag before a value.
func (f *yamlFile) skipProperties(node *yaml.Node, at int) int {
	for node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 {
		rest := f.text[at:]
		if len(rest) == 0 || (rest[0] != '&' && rest[0] != '!') {
			break
		}
		if blank := bytes.IndexAny(rest, " \t\r\n"); blank >= 0 {
			at += blank
		} else {
			at = len(f.text)
		}
		at += len(f.text[at:]) - len(bytes.TrimLeft(f.text[at:], " \t"))
	}
	return at
}

// closing returns the offset after the bracket that ends a collection.
func (f *yamlFile) closing(at int, bracket byte) (int, error) {
	for ; at < len(f.text); at++ {
		switch char := f.text[at]; char {
		case bracket:
			return at + 1, nil
		case '#':
			at = lineEnd(f.text, at) - 1
		case ' ', '\t', '\r', '\n', ',', ':':
		default:
			return 0, errNoEnd
		}
	}
	return 0, errNoEnd
}

// blockEnd returns the end of a text after | or >, whose lines are further
// right than the margin.
func (f *yamlFile) blockEnd(at, margin int) int {
	header := f.text[at:lineEnd(f.text, at)]
	keep := bytes.Contains(bytes.SplitN(header, []byte("#"), 2)[0], []byte("+"))
	end := at + len(header)
	for next := end; ; {
		i := bytes.IndexByte(f.text[next:], '\n')
		if i < 0 {
			return end
		}
		start := next + i + 1
		next = lineEnd(f.text, start)
		line := f.text[start:next]
		switch indent := len(line) - len(bytes.TrimLeft(line, " ")); {
		case indent == len(line):
			if keep && start < len(f.text) {
				end = next
			}
		case indent > margin:
			end = next
		default:
			return end
		}
	}
}

// simple matches the texts that no version of YAML takes for something else,
// also between braces.
var simple = regexp.MustCompile(`^[A-Za-z_/][A-Za-z0-9_./:@%+=~&?;$()#-]*$`)

var yamlWords = []string{"true", "false", "yes", "no", "on", "off", "y", "n", "null"}

// yamlText writes a text, with the quotes of the one before it when there were
// some.
func yamlText(text string, style yaml.Style) string {
	plain := simple.MatchString(text) && !strings.HasSuffix(text, ":") && !slices.Contains(yamlWords, strings.ToLower(text))
	switch {
	case style&yaml.SingleQuotedStyle != 0 && !strings.ContainsFunc(text, unicode.IsControl):
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	case style&yaml.DoubleQuotedStyle == 0 && plain:
		return text
	}
	return quoteJSON(text) // which is valid between the double quotes of YAML
}

// sameYAML compares what two files say, without their comments and quotes.
func sameYAML(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && a.Value == b.Value && a.Anchor == b.Anchor && a.ShortTag() == b.ShortTag() &&
		slices.EqualFunc(a.Content, b.Content, sameYAML)
}
