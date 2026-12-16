package supervisor

import (
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
)

// loud makes programs print in colour, and at once, although they write to a
// pipe. FORCE_COLOR is read by the tools of Node.js and Python, and
// CLICOLOR_FORCE by those of Go, Rust and C. The value 1 asks for the 16 colours
// of the terminal at least, so they follow its palette. Python keeps its lines
// for itself until it has several kilobytes, unless PYTHONUNBUFFERED is set.
var loud = api.Environment{"FORCE_COLOR=1", "CLICOLOR_FORCE=1", "PYTHONUNBUFFERED=1"}

// colourChoices are the variables with which a user decides about colours. One
// of them is enough for LazyDev to leave them all alone: the programs that see
// two that disagree complain, or follow the wrong one.
var colourChoices = []string{"NO_COLOR", "FORCE_COLOR", "CLICOLOR_FORCE"}

// defaults are the variables that a command gets unless the user says
// something else, in the terminal or in the workspace.
func defaults(given api.Environment) api.Environment {
	has := func(name string) bool {
		return slices.ContainsFunc(given, func(variable string) bool { return strings.HasPrefix(variable, name+"=") })
	}
	decided := slices.ContainsFunc(colourChoices, has) || slices.Contains(given, "CLICOLOR=0")
	var all api.Environment
	for _, variable := range loud {
		name, _, _ := strings.Cut(variable, "=")
		if !has(name) && (!decided || name == "PYTHONUNBUFFERED") {
			all = append(all, variable)
		}
	}
	return all
}
