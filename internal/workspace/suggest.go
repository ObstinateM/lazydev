package workspace

import (
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/expand"
	"github.com/ObstinateM/lazydev/internal/suggest"
)

// habits are the words of Docker Compose and of similar tools, with the key that
// has their meaning here.
var habits = map[string]string{
	"environment": "env", "variables": "env", "vars": "env",
	"working_dir": "path", "cwd": "path", "dir": "path", "directory": "path", "folder": "path", "root": "path", "context": "path",
	"cmd": "command", "run": "command", "exec": "command", "start": "command", "script": "command", "entrypoint": "command",
	"volumes": "data", "volume": "data",
	"healthcheck": "ready", "health": "ready", "readiness": "ready",
	"needs": "depends_on", "requires": "depends_on", "after": "depends_on",
	"url": "http", "src": "template", "source": "template", "dest": "target", "apps": "services",
}

// valueHabits are values of other tools, with the one that has their meaning
// here.
var valueHabits = map[string]string{
	"always": onFailure, "unless-stopped": onFailure, "on_failure": onFailure, "never": "no", "job": task, "oneshot": task,
}

// near completes the last problem with the known name that is closest to what
// the file has.
func (d *decoder) near(typed string, known []string) {
	d.problems[len(d.problems)-1].Suggestion = suggest.Nearest(typed, known)
}

// unknownKey refuses the key of an entry. When it was probably meant as another
// one that the map does not have, it returns the index of that one, so that its
// value is read too and a person sees every mistake at once. It returns -1
// otherwise.
func unknownKey[T any](d *decoder, e entry, all []entry, what string, keys []key[T]) int {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.name
	}
	typed := e.key.Value
	meant := suggest.Nearest(typed, names)
	if habit := habits[strings.ToLower(typed)]; slices.Contains(names, habit) {
		meant = habit
	}
	if meant == "" {
		d.fail(e.key, "unknown key %q in %s, the known keys are: %s", typed, what, strings.Join(names, ", "))
		return -1
	}
	d.fail(e.key, "unknown key %q in %s", typed, what)
	d.problems[len(d.problems)-1].Suggestion = meant
	if slices.ContainsFunc(all, func(other entry) bool { return other.key.Value == meant }) {
		return -1
	}
	return slices.Index(names, meant)
}

func (s scope) names() []string {
	names := make([]string, len(s.ws.Services))
	for i, service := range s.ws.Services {
		names[i] = service.Name
	}
	return names
}

// meant returns the name of a service or of a field that a wrong reference was
// probably about, or "".
func (s scope) meant(r expand.Reference) string {
	if s.ws.Service(r.Name) == nil {
		return suggest.Nearest(r.Name, s.names())
	}
	if !slices.Contains(AddressFields, r.Field) {
		return suggest.Nearest(r.Field, AddressFields)
	}
	return ""
}
