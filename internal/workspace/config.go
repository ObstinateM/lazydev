package workspace

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Default is the config of a service that has only its base definition.
const Default = "default"

// Config is a named way to set a service up: the base definition of the
// service, with what the config changes.
type Config struct {
	Name string
	// Pos is the place of the name.
	Pos Pos
	// Keys are those that the config sets, without env. Variables are the names
	// in its env, also those that it removes. Default sets nothing itself.
	Keys, Variables []string
	// Service is the complete definition.
	Service *Service
}

// configKeys are those of a service that a config can change too. The others
// would make it another service: another address, other data.
var configKeys = slices.DeleteFunc(slices.Clone(serviceKeys), func(k key[Service]) bool {
	return !slices.Contains([]string{"command", "env", "files", "depends_on", "ready"}, k.name)
})

// ConfigNames returns every config of the service, Default first.
func (s *Service) ConfigNames() []string {
	names := make([]string, len(s.Configs))
	for i, config := range s.Configs {
		names[i] = config.Name
	}
	return names
}

// DefaultConfig is the config of a service when nobody chose another one.
func (s *Service) DefaultConfig() string {
	if s.Config.IsSet() {
		return s.Config.Value
	}
	return Default
}

// With returns the complete definition of the service with one of its configs,
// or nil when it has no such config.
func (s *Service) With(config string) *Service {
	for _, c := range s.Configs {
		if c.Name == config {
			return c.Service
		}
	}
	return nil
}

// configs reads the configs of a service. Each one begins as a copy of the
// base, so the base must be complete. found has the keys of the base.
func (d *decoder) configs(base *Service, node *yaml.Node, found map[string]bool) {
	all := []*Config{base.Using}
	if node != nil {
		for _, e := range d.entries(node, base.what("configs")) {
			switch name := e.key.Value; {
			case name == Default:
				d.fail(e.key, "%q is the name of service %q without a config, so a config needs another name", name, base.Name)
			case !serviceName.MatchString(name):
				d.fail(e.key, "the config name %q may only use letters, digits, dashes and underscores", name)
			default:
				all = append(all, d.config(base, e, found))
			}
		}
	}
	for _, config := range all {
		config.Service.Configs = all
	}
	if base.Config.IsSet() && base.With(base.Config.Value) == nil {
		d.add(base.Config.Pos, "%s must be one of: %s, not %q",
			base.what("config"), strings.Join(base.ConfigNames(), ", "), base.Config.Value)
		d.near(base.Config.Value, base.ConfigNames())
	}
}

func (d *decoder) config(base *Service, e entry, found map[string]bool) *Config {
	service := *base
	config := &Config{Name: e.key.Value, Pos: d.pos(e.key), Service: &service}
	service.Using = config

	before := len(d.problems)
	keys := decodeKeys(d, &service, e.value, service.label(), configKeys)
	for _, k := range configKeys {
		if keys[k.name] && k.name != "env" {
			config.Keys = append(config.Keys, k.name)
		}
	}
	together := maps.Clone(found)
	maps.Copy(together, keys)
	d.check(&service, together)
	// The copy repeats the mistakes of the base, which were said already.
	d.problems = slices.Concat(d.problems[:before], slices.DeleteFunc(slices.Clone(d.problems[before:]), func(p Problem) bool {
		return slices.ContainsFunc(d.problems[:before], func(said Problem) bool { return said.Pos == p.Pos })
	}))
	return config
}

// label names the definition in messages.
func (s *Service) label() string {
	if s.Using.Name == Default {
		return fmt.Sprintf("service %q", s.Name)
	}
	return fmt.Sprintf("config %q of service %q", s.Using.Name, s.Name)
}
