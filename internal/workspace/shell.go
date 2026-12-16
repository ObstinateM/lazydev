package workspace

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// scriptShell matches a shell that ends with -c, such as `zsh -lc`. It is a
// natural thing to write and it would not work: the shell takes the next word
// as its whole script, then waits forever on its input.
var scriptShell = regexp.MustCompile(`(^|[\s/])(ba|da|k|z)?sh(\s+-\S+)*\s+-[a-zA-Z]*c$`)

// shell reads a prefix for commands. The empty text is accepted, for a service
// that does not want the prefix of its workspace.
func (d *decoder) shell(node *yaml.Node, what string) Field[string] {
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" && strings.TrimSpace(node.Value) == "" {
		return Field[string]{Pos: d.pos(node)}
	}
	field := d.text(node, what)
	field.Value = strings.TrimSpace(field.Value)
	switch {
	case strings.Contains(field.Value, "\n"):
		d.fail(node, "%s must be on one line, it is a prefix for the commands", what)
	case scriptShell.MatchString(field.Value):
		d.fail(node, `%s is a prefix for the commands, and %q takes a script instead, write: %s '"$@"' sh`,
			what, field.Value, field.Value)
	}
	return field
}
