package process

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// carrier begins the names of the variables that take the values of Kept
// through the prefix. A value must never be in the arguments of a process,
// which every user of the machine can read.
const carrier = "LAZYDEV_KEEP_"

// script returns what the first shell runs. The prefix receives the command as
// one argument for a second shell, so that all of it runs inside the prefix,
// whatever its syntax: `A=1 one && two` would otherwise lose A=1 and run two
// outside. The prefix itself is shell text, and may use quotes and variables.
func (s Spec) script() string {
	if s.Shell == "" {
		return s.Command
	}
	kept := s.kept()
	if len(kept) == 0 {
		return s.Shell + " /bin/sh -c " + quote(s.Command)
	}
	var restore strings.Builder
	for i, variable := range kept {
		name, _, _ := strings.Cut(variable, "=")
		// Some prefixes start from an empty environment. The variable is then
		// absent, and not empty.
		fmt.Fprintf(&restore, `[ -z "${%[1]s%[2]d+x}" ] || { export %[3]s="$%[1]s%[2]d"; unset %[1]s%[2]d; }; `, carrier, i, name)
	}
	return s.Shell + " /bin/sh -c " + quote(restore.String()+`exec /bin/sh -c "$1"`) + " sh " + quote(s.Command)
}

// environment returns all that the first shell receives.
func (s Spec) environment() []string {
	env := append(slices.Clone(s.Env), "PWD="+s.Dir, markVariable+"="+s.Mark)
	if s.Shell == "" {
		return env
	}
	for i, variable := range s.kept() {
		_, value, _ := strings.Cut(variable, "=")
		env = append(env, fmt.Sprintf("%s%d=%s", carrier, i, value))
	}
	return env
}

var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// readOnly are the variables that bash refuses to change, and ends for trying.
var readOnly = []string{"BASHOPTS", "BASH_VERSINFO", "EUID", "PPID", "SHELLOPTS", "UID"}

// kept returns the variables to give again once the prefix did its work. PATH
// is not one of them, because changing it is the very purpose of a version
// manager. Neither are those that a shell cannot set: they go through the
// prefix like the rest of the environment.
func (s Spec) kept() []string {
	return slices.DeleteFunc(slices.Clone(s.Kept), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return name == "PATH" || !shellName.MatchString(name) || slices.Contains(readOnly, name)
	})
}

// quote makes one word of a text, for a shell.
func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }
