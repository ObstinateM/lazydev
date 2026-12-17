package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// personal tells whether a variable only makes sense for the client itself.
// Everything else goes through, because LazyDev cannot know what a service
// needs.
func personal(name string) bool {
	switch name {
	case "COLUMNS", "LINES":
		// The size of the terminal of the client. A service has no terminal, and
		// would cut its lines at a width that nothing has.
		return true
	}
	// LAZYDEV_HOME chooses the daemon that a client talks to, and LAZYDEV_RUN
	// marks the processes of a service: a client started by a service has the
	// mark of that service.
	return strings.HasPrefix(name, "LAZYDEV_")
}

// variable is one that the workspace sets for a service.
type variable struct {
	name, value string
	// source is the value as the file writes it.
	source string
	// problem says why there is no value in the current modes, or "".
	problem string

	// secret tells that something is hidden. shown and shownSource are then value
	// and source with a mask, and secrets has what the mask hides. The value must
	// not leave the daemon.
	secret             bool
	shown, shownSource string
	secrets            []string
}

// label is the name without a default value that the template or the content
// wrote in it.
func (v variable) label() string {
	if strings.HasPrefix(v.name, expand.Open) {
		return v.shownSource
	}
	return v.name
}

// variables returns those that the workspace sets for a service, by name, with
// their final value.
func variables(p plan, s *workspace.Service) []variable {
	var all []variable
	for _, name := range slices.Sorted(maps.Keys(s.Env)) {
		all = append(all, p.resolve(s, name, s.Env[name].Value))
	}
	return all
}

// resolve gives its final value to a text that a service receives.
func (p plan) resolve(s *workspace.Service, name string, text expand.Text) variable {
	v := variable{name: name, source: text.String()}
	value, err := text.Resolve(func(r expand.Reference) (string, error) { return p.lookup(s, r) })
	if err != nil {
		v.problem = err.Error()
	}
	v.value = value
	p.mask(s, &v, text)
	return v
}

// references returns those of every variable of a service, by the name of the
// variable, then those of its files. The ones that read the environment are left
// out: the others lead to a service.
func references(p plan, s *workspace.Service) []expand.Reference {
	var all []expand.Reference
	for _, name := range slices.Sorted(maps.Keys(s.Env)) {
		all = append(all, s.Env[name].Value.References()...)
	}
	for _, f := range s.Files {
		for _, text := range p.texts(s, f) {
			all = append(all, text.References()...)
		}
	}
	return slices.DeleteFunc(all, expand.Reference.IsEnvironment)
}

// withoutValue names the variables that have no value, and says why. It returns
// "" when all of them have one.
func withoutValue(all []variable) string {
	var reasons []string
	names := map[string][]string{}
	for _, v := range all {
		if v.problem == "" {
			continue
		}
		if names[v.problem] == nil {
			reasons = append(reasons, v.problem)
		}
		names[v.problem] = append(names[v.problem], v.name)
	}
	for i, reason := range reasons {
		have := "has"
		if len(names[reason]) > 1 {
			have = "have"
		}
		reasons[i] = fmt.Sprintf("%s %s no value, because %s", joinNames(names[reason]), have, reason)
	}
	return strings.Join(reasons, ". ")
}

func environment(all []variable) api.Environment {
	var env api.Environment
	for _, v := range all {
		env = append(env, v.name+"="+v.value)
	}
	return env
}
