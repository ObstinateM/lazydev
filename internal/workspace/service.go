package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

var serviceKeys = []key[Service]{
	{"path", func(d *decoder, s *Service, v *yaml.Node) { s.Path = d.text(v, s.what("path")) }},
	{"command", func(d *decoder, s *Service, v *yaml.Node) { s.Command = d.text(v, s.what("command")) }},
	{"shell", func(d *decoder, s *Service, v *yaml.Node) { s.Shell = d.shell(v, s.what("shell")) }},
	{"port", func(d *decoder, s *Service, v *yaml.Node) { s.Port = d.integer(v, s.what("port"), 1, 65535) }},
	{"env", decodeEnv},
	{"type", func(d *decoder, s *Service, v *yaml.Node) { s.Type = d.choice(v, s.what("type"), "service", task) }},
	{"depends_on", decodeDependsOn},
	{"ready", decodeReady},
	{"restart", func(d *decoder, s *Service, v *yaml.Node) {
		s.Restart = d.choice(v, s.what("restart"), "no", onFailure)
	}},
}

const (
	task      = "task"
	onFailure = "on-failure"
)

// what names a key of the service in messages.
func (s *Service) what(key string) string { return fmt.Sprintf("%s of service %q", key, s.Name) }

func (d *decoder) service(file string, e entry) *Service {
	s := &Service{
		ID:   serviceID(file, e.key.Value),
		Name: e.key.Value,
		Pos:  d.pos(e.key),
		Dir:  filepath.Dir(file),
	}
	found := decodeKeys(d, s, e.value, fmt.Sprintf("service %q", s.Name), serviceKeys)
	if found != nil && !found["command"] {
		d.fail(e.key, "service %q has no command", s.Name)
	}
	d.start(s, found)
	if s.Path.IsSet() {
		s.Dir = resolve(filepath.Dir(file), s.Path.Value)
	}
	return s
}

func decodeEnv(d *decoder, s *Service, value *yaml.Node) {
	s.Env = map[string]Field[string]{}
	for _, e := range d.entries(value, s.what("env")) {
		name := e.key.Value
		if name == "" || strings.ContainsAny(name, "=\x00") {
			d.fail(e.key, "%q is not a valid variable name in %s", name, s.what("env"))
			continue
		}
		s.Env[name] = d.literal(e.value, fmt.Sprintf("variable %s of service %q", name, s.Name))
	}
}

// resolve returns the absolute form of a path written in a workspace file.
func resolve(dir, path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[1:])
		}
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}
