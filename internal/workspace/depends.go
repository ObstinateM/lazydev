package workspace

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/graph"
)

func decodeDependsOn(d *decoder, s *Service, value *yaml.Node) {
	what := s.what("depends_on")
	if value.Kind != yaml.SequenceNode {
		example := "orders"
		if value.Kind == yaml.ScalarNode && serviceName.MatchString(value.Value) {
			example = value.Value
		}
		d.fail(value, "%s must be a list of services, such as [%s], not %s", what, example, kindOf(value))
		return
	}
	for _, item := range value.Content {
		item = follow(item)
		name := d.text(item, "a name in "+what)
		if !name.IsSet() {
			continue
		}
		if slices.ContainsFunc(s.DependsOn, func(other Field[string]) bool { return other.Value == name.Value }) {
			d.fail(item, "%q appears twice in %s", name.Value, what)
			continue
		}
		s.DependsOn = append(s.DependsOn, name)
	}
}

// dependencies checks depends_on once every service is known.
func (d *decoder) dependencies(ws *Workspace) {
	names := make([]string, len(ws.Services))
	for i, service := range ws.Services {
		names[i] = service.Name
	}
	for _, service := range ws.Services {
		for _, need := range service.DependsOn {
			if !slices.Contains(names, need.Value) {
				d.add(need.Pos, "service %q depends on %q, which does not exist. The services are: %s",
					service.Name, need.Value, strings.Join(names, ", "))
			}
		}
	}

	_, cycles := graph.Sort(names, func(name string) []string {
		var known []string
		for _, need := range ws.Service(name).DependsOn {
			if slices.Contains(names, need.Value) {
				known = append(known, need.Value)
			}
		}
		return known
	})
	for _, cycle := range cycles {
		steps := make([]string, len(cycle)-1)
		for i := range steps {
			steps[i] = cycle[i] + " needs " + cycle[i+1]
		}
		// The problem is shown on the entry that closes the cycle.
		last := ws.Service(cycle[len(cycle)-2])
		closing := slices.IndexFunc(last.DependsOn, func(f Field[string]) bool { return f.Value == cycle[0] })
		reason := "depends_on makes a cycle"
		if len(steps) == 1 {
			reason = "a service cannot depend on itself"
		}
		d.add(last.DependsOn[closing].Pos, "%s: %s", reason, strings.Join(steps, ", "))
	}
}
