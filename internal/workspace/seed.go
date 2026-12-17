package workspace

import (
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

// seed is the type of the command that fills a database.
const seed = "seed"

// seedKeys are those that mean the same as in a service.
var seedKeys = []key[Service]{
	{"command", func(d *decoder, s *Service, v *yaml.Node) { s.Command = d.text(v, s.what("command")) }},
	{"path", func(d *decoder, s *Service, v *yaml.Node) { s.Path = d.text(v, s.what("path")) }},
	{"shell", func(d *decoder, s *Service, v *yaml.Node) { s.Shell = d.shell(v, s.what("shell")) }},
	{"env", decodeEnv},
	{"allow_remote", func(d *decoder, s *Service, v *yaml.Node) { s.AllowRemote = d.boolean(v, s.what("allow_remote")) }},
}

// decodeSeed reads a seed as a task that no list of services has. No service
// can have its name, because of the dot.
func decodeSeed(d *decoder, s *Service, value *yaml.Node) {
	dir := filepath.Dir(d.file)
	s.Seed = &Service{
		ID: s.ID + "." + seed, Name: s.Name + "." + seed, Pos: d.pos(value), Dir: dir,
		Type: Field[string]{Value: seed, Pos: d.pos(value)},
	}
	s.Seed.Using = &Config{Name: Default, Pos: s.Seed.Pos, Service: s.Seed}
	s.Seed.Configs = []*Config{s.Seed.Using}
	found := decodeKeys(d, s.Seed, value, s.what("seed"), seedKeys)
	if found != nil && !found["command"] {
		d.fail(value, "%s has no command", s.what("seed"))
	}
	if s.Seed.Path.IsSet() {
		s.Seed.Dir = resolve(dir, s.Seed.Path.Value)
	}
}

// seed checks what a seed needs from its service, whatever the order of the
// keys.
func (d *decoder) seed(s *Service, found map[string]bool) {
	switch {
	case !found["seed"]:
	case !found["image"]:
		d.add(s.Seed.Pos, "%s needs an image: LazyDev only knows when the data of an image is new", s.what("seed"))
	case s.IsTask():
		d.add(s.Seed.Pos, "service %q is a task, which ends, so it cannot have a seed", s.Name)
	case !found["data"]:
		d.add(s.Seed.Pos, "%s needs data, the folder of the container that it fills. Without it, nothing is kept", s.what("seed"))
	}
}
