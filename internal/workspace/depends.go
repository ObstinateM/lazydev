package workspace

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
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
	s.DependsOn = nil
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

// dependencies checks the depends_on of this file once every service is known.
// An included file was checked by itself, and cannot need one of this file.
func (d *decoder) dependencies(ws *Workspace) {
	needs := map[string][]need{}
	var names []string
	for _, service := range ws.Services {
		if service.Pos.File != d.file {
			continue
		}
		names = append(names, service.Name)
		for _, config := range service.Configs {
			if config.Name != Default && !slices.Contains(config.Keys, "depends_on") {
				continue // it has those of the base
			}
			for _, name := range config.Service.DependsOn {
				target := ws.Service(name.Value)
				if target == nil {
					if !d.incomplete {
						d.add(name.Pos, "%s depends on %q, which does not exist. %s", config.Service.label(), name.Value, d.known(ws))
					}
					continue
				}
				needs[service.Name] = append(needs[service.Name], need{name, config.Name})
				for _, definition := range target.Configs {
					definition.Service.Serves = true
				}
			}
		}
	}
	d.cycles(names, needs)
}

// known ends the message about a name that does not exist.
func (d *decoder) known(ws *Workspace) string {
	names := make([]string, len(ws.Services))
	for i, service := range ws.Services {
		names[i] = service.Name
	}
	text := "The services are: " + strings.Join(names, ", ")
	if len(d.parents) > 0 {
		text += ". A file only sees its own services and those of the files that it includes"
	}
	return text
}
