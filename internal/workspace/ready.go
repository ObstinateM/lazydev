package workspace

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// Ready is how to know that a service can be used. At most one of HTTP, Log
// and Command is set. Without any, a service is ready when its port answers, or
// once it is started when it has no port.
type Ready struct {
	Pos Pos
	// HTTP is a path on the port of the service, or a full URL.
	HTTP Field[string]
	// Log matches a line of the output.
	Log Field[*regexp.Regexp]
	// Command ends with code 0 when the service is ready.
	Command Field[string]
	Timeout Field[time.Duration]
}

var readyKeys = []key[Service]{
	{"http", func(d *decoder, s *Service, v *yaml.Node) { s.Ready.HTTP = d.address(v, s.what("ready.http")) }},
	{"log", func(d *decoder, s *Service, v *yaml.Node) { s.Ready.Log = d.pattern(v, s.what("ready.log")) }},
	{"command", func(d *decoder, s *Service, v *yaml.Node) { s.Ready.Command = d.text(v, s.what("ready.command")) }},
	{"timeout", func(d *decoder, s *Service, v *yaml.Node) { s.Ready.Timeout = d.duration(v, s.what("ready.timeout")) }},
}

func decodeReady(d *decoder, s *Service, value *yaml.Node) {
	s.Ready = Ready{Pos: d.pos(value)}
	decodeKeys(d, s, value, s.what("ready"), readyKeys)
	checks := s.Ready.checks()
	for _, check := range checks[min(1, len(checks)):] {
		d.add(check.Pos, "%s has both %s and %s, keep one", s.what("ready"), checks[0].Value, check.Value)
	}
}

// checks returns the names of the checks that the file gives, in its order.
func (r Ready) checks() []Field[string] {
	all := []Field[string]{{"http", r.HTTP.Pos}, {"log", r.Log.Pos}, {"command", r.Command.Pos}}
	all = slices.DeleteFunc(all, func(check Field[string]) bool { return !check.IsSet() })
	slices.SortFunc(all, func(a, b Field[string]) int { return a.Pos.compare(b.Pos) })
	return all
}

// String returns the checks as a person writes them.
func (r Ready) String() string {
	var parts []string
	if r.HTTP.IsSet() {
		parts = append(parts, "http: "+r.HTTP.Value)
	}
	if r.Log.IsSet() {
		parts = append(parts, "log: "+r.Log.Value.String())
	}
	if r.Command.IsSet() {
		parts = append(parts, "command: "+r.Command.Value)
	}
	if r.Timeout.IsSet() {
		parts = append(parts, "timeout: "+r.Timeout.Value.String())
	}
	return strings.Join(parts, ", ")
}

// start checks ready with the other keys of a service.
func (d *decoder) start(s *Service, found map[string]bool) {
	ready := &s.Ready
	switch {
	case s.IsTask():
		if found["port"] {
			d.add(s.Port.Pos, "service %q is a task, which ends, so it cannot have a port", s.Name)
		}
		if found["ready"] {
			d.add(ready.Pos, "service %q is a task, which is ready when it succeeds, so it cannot have ready", s.Name)
		}
	case found["port"]:
	case strings.HasPrefix(ready.HTTP.Value, "/"):
		d.add(ready.HTTP.Pos, "a path needs a port, add one to service %q or write a full URL", s.Name)
	case ready.Timeout.IsSet() && len(ready.checks()) == 0:
		d.add(ready.Pos, "%s has nothing to check, add http, log or command, or a port to the service", s.what("ready"))
	}
}

func (d *decoder) address(node *yaml.Node, what string) Field[string] {
	field := d.text(node, what)
	if !field.IsSet() || strings.HasPrefix(field.Value, "/") {
		return field
	}
	if u, err := url.Parse(field.Value); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		d.fail(node, "%s must be a path such as /health or a full URL, not %q", what, field.Value)
	}
	return field
}

func (d *decoder) pattern(node *yaml.Node, what string) Field[*regexp.Regexp] {
	field := d.text(node, what)
	if !field.IsSet() {
		return Field[*regexp.Regexp]{}
	}
	pattern, err := regexp.Compile(field.Value)
	if err != nil {
		d.fail(node, "%s is not a valid pattern: %s", what, strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return Field[*regexp.Regexp]{Value: pattern, Pos: field.Pos}
}

func (d *decoder) duration(node *yaml.Node, what string) Field[time.Duration] {
	value, err := time.ParseDuration(node.Value)
	if node.Kind != yaml.ScalarNode || err != nil || value <= 0 {
		d.fail(node, "%s must be a duration such as 60s or 2m, not %s", what, kindOf(node))
		return Field[time.Duration]{}
	}
	return Field[time.Duration]{Value: value, Pos: d.pos(node)}
}

// choice reads one word among a few.
func (d *decoder) choice(node *yaml.Node, what, one, other string) Field[string] {
	if node.Kind != yaml.ScalarNode || (node.Value != one && node.Value != other) {
		d.fail(node, "%s must be %s or %s, not %s", what, one, other, kindOf(node))
		d.near(node.Value, []string{one, other})
		if meant := valueHabits[node.Value]; meant == one || meant == other {
			d.problems[len(d.problems)-1].Suggestion = meant
		}
		return Field[string]{}
	}
	return Field[string]{Value: node.Value, Pos: d.pos(node)}
}
