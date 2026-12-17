package workspace

import (
	"maps"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/expand"
)

var serviceKeys = []key[Service]{
	{"path", func(d *decoder, s *Service, v *yaml.Node) { s.Path = d.text(v, s.what("path")) }},
	{"command", func(d *decoder, s *Service, v *yaml.Node) { s.Command = d.text(v, s.what("command")) }},
	{"image", decodeImage},
	{"shell", func(d *decoder, s *Service, v *yaml.Node) { s.Shell = d.shell(v, s.what("shell")) }},
	{"port", func(d *decoder, s *Service, v *yaml.Node) { s.Port = d.integer(v, s.what("port"), 1, 65535) }},
	{"container_port", func(d *decoder, s *Service, v *yaml.Node) {
		s.ContainerPort = d.integer(v, s.what("container_port"), 1, 65535)
	}},
	{"data", decodeData},
	{"seed", decodeSeed},
	{"env", decodeEnv},
	{"files", decodeFiles},
	{"config", func(d *decoder, s *Service, v *yaml.Node) { s.Config = d.text(v, s.what("config")) }},
	{"configs", func(d *decoder, _ *Service, v *yaml.Node) { d.pending = v }},
	{"mode", func(d *decoder, s *Service, v *yaml.Node) { s.Mode = d.text(v, s.what("mode")) }},
	{"remotes", decodeRemotes},
	{"type", func(d *decoder, s *Service, v *yaml.Node) { s.Type = d.choice(v, s.what("type"), "service", task) }},
	{"depends_on", decodeDependsOn},
	{"allow_remote", func(d *decoder, s *Service, v *yaml.Node) { s.AllowRemote = d.boolean(v, s.what("allow_remote")) }},
	{"infra", func(d *decoder, s *Service, v *yaml.Node) { s.Infra = d.boolean(v, s.what("infra")) }},
	{"ready", decodeReady},
	{"restart", func(d *decoder, s *Service, v *yaml.Node) {
		s.Restart = d.choice(v, s.what("restart"), "no", onFailure)
	}},
	{"on_change", decodeOnChange},
}

const (
	task      = "task"
	onFailure = "on-failure"
)

// what names a key of the service in messages.
func (s *Service) what(key string) string { return key + " of " + s.label() }

func (d *decoder) service(file string, e entry) *Service {
	s := &Service{
		ID:   serviceID(file, e.key.Value),
		Name: e.key.Value,
		Pos:  d.pos(e.key),
		File: file,
		Dir:  filepath.Dir(file),
	}
	s.Using = &Config{Name: Default, Pos: s.Pos, Service: s}
	d.pending = nil
	found := decodeKeys(d, s, e.value, s.label(), serviceKeys)
	if found != nil && !found["command"] && !found["image"] {
		d.fail(e.key, "%s has no command and no image%s", s.label(), d.added(e.key))
	}
	d.mode(s)
	if s.Path.IsSet() {
		s.Dir = resolve(filepath.Dir(file), s.Path.Value)
	}
	d.check(s, found)
	d.seed(s, found)
	d.change(s, found)
	d.configs(s, d.pending, found)
	return s
}

// check looks at what depends on several keys of a definition.
func (d *decoder) check(s *Service, found map[string]bool) {
	for _, f := range s.Files {
		if f.Template.IsSet() {
			f.Template.Value = resolve(s.Dir, f.Template.Value)
		}
	}
	d.start(s, found)
	d.container(s, found)
	d.infra(s)
}

// decodeEnv adds variables to those that the definition has from its base.
func decodeEnv(d *decoder, s *Service, value *yaml.Node) {
	if value.Kind == yaml.ScalarNode && !isNull(value) {
		// The message does not repeat the text, which may have a password.
		d.fail(value, "%s must be a map of variables, such as LOG_LEVEL: debug, not a text", s.what("env"))
		return
	}
	base := s.Env
	s.Env = map[string]Field[expand.Text]{}
	maps.Copy(s.Env, base)
	for _, e := range d.entries(value, s.what("env")) {
		name := e.key.Value
		if name == "" || strings.ContainsAny(name, "=\x00") {
			if before, _, found := strings.Cut(name, "="); found {
				d.fail(e.key, `%s has one key "%s=...". Write it as %[2]s: value`, s.what("env"), before)
				continue
			}
			d.fail(e.key, "%q is not a valid variable name in %s", name, s.what("env"))
			continue
		}
		what := s.what("variable " + name)
		if s.Using.Name == Default {
			s.Env[name] = d.expandable(e.value, what)
			continue
		}
		s.Using.Variables = append(s.Using.Variables, name)
		if e.value.ShortTag() != "!!null" {
			s.Env[name] = d.expandable(e.value, what)
			continue
		}
		delete(s.Env, name)
		if _, found := base[name]; e.value.Value == "" {
			d.fail(e.value, `%s has no value, write "" for an empty one, or null to remove it`, what)
		} else if !found {
			d.fail(e.value, "%s is %s, which removes a variable, but the service has no %s", what, e.value.Value, name)
		}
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
