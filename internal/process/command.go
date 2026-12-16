package process

import "strings"

// script returns what the first shell runs. The prefix receives the command as
// one argument for a second shell, so that all of it runs inside the prefix,
// whatever its syntax: `A=1 one && two` would otherwise lose A=1 and run two
// outside. The prefix itself is shell text, and may use quotes and variables.
func (s Spec) script() string {
	if s.Shell == "" {
		return s.Command
	}
	return s.Shell + " /bin/sh -c '" + strings.ReplaceAll(s.Command, "'", `'\''`) + "'"
}
