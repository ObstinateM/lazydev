package workspace

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// imageName is loose on purpose, since Docker knows its own rules. It only
// makes sure that the name cannot be taken for an option.
var imageName = regexp.MustCompile(`^[A-Za-z0-9]\S*$`)

// Container is what only applies to a service that runs an image.
type Container struct {
	Image Field[string]
	// ContainerPort is the port inside the container. It is Port by default.
	ContainerPort Field[int]
	// Data has the folders of the container whose content is kept, as absolute
	// and clean paths.
	Data []Field[string]
	// Seed is the task that fills the data when it is new, or nil. Like any task
	// it runs on this machine, and it has no port, no needs and no modes.
	Seed *Service
	// Arguments has the words of Command. They replace the default ones of the
	// image, and its entry point receives them.
	Arguments []string
}

// IsImage tells whether the service runs a Docker image and not a command of
// this machine.
func (c Container) IsImage() bool { return c.Image.IsSet() }

// DataPaths returns the folders of Data.
func (c Container) DataPaths() []string {
	paths := make([]string, len(c.Data))
	for i, folder := range c.Data {
		paths[i] = folder.Value
	}
	return paths
}

func decodeImage(d *decoder, s *Service, value *yaml.Node) {
	s.Image = d.text(value, s.what("image"))
	if s.Image.IsSet() && !imageName.MatchString(s.Image.Value) {
		d.fail(value, "%s must be the name of an image, such as postgres:18, not %q", s.what("image"), s.Image.Value)
	}
}

func decodeData(d *decoder, s *Service, value *yaml.Node) {
	what, items := s.what("data"), []*yaml.Node{value}
	switch value.Kind {
	case yaml.SequenceNode:
		items = value.Content
		if len(items) == 0 {
			d.fail(value, "%s is empty", what)
		}
	case yaml.MappingNode:
		d.fail(value, "%s must be a path or a list of paths, not a map", what)
		return
	}
	for _, item := range items {
		item = follow(item)
		folder := d.text(item, what)
		if !folder.IsSet() {
			continue
		}
		clean := path.Clean(folder.Value)
		// Docker gives a meaning to the comma and the colon.
		if !path.IsAbs(clean) || clean == "/" || strings.ContainsAny(clean, ",:") {
			d.fail(item, "%s must be an absolute path of the container, such as /var/lib/postgresql, not %q", what, folder.Value)
			continue
		}
		if slices.ContainsFunc(s.Data, func(other Field[string]) bool { return other.Value == clean }) {
			d.fail(item, "%q appears twice in %s", clean, what)
			continue
		}
		folder.Value = clean
		s.Data = append(s.Data, folder)
	}
}

// container checks the keys that depend on image, whatever their order.
func (d *decoder) container(s *Service, found map[string]bool) {
	if !found["image"] {
		if found["container_port"] {
			d.add(s.ContainerPort.Pos, "%s needs an image", s.what("container_port"))
		}
		if found["data"] && len(s.Data) > 0 {
			d.add(s.Data[0].Pos, "%s needs an image", s.what("data"))
		}
		return
	}
	for _, key := range []struct {
		name, meaning string
		pos           Pos
	}{
		{"path", "a folder of this machine", s.Path.Pos},
		{"shell", "for commands of this machine", s.Shell.Pos},
	} {
		if found[key.name] {
			d.add(key.pos, "service %q runs an image, so it cannot have %s, which is %s", s.Name, key.name, key.meaning)
		}
	}
	if len(s.Files) > 0 {
		d.add(s.Files[0].Target.Pos, "service %q runs an image, so it cannot have files: a container does not see the files of the project. "+
			"Give it the values in env", s.Name)
	}
	s.Dir = ""
	switch {
	case !found["container_port"]:
		s.ContainerPort = s.Port
	case !found["port"]:
		d.add(s.ContainerPort.Pos, "%s needs port, the one to use on this machine", s.what("container_port"))
	}
	if s.Command.IsSet() {
		words, err := split(s.Command.Value)
		if err != nil {
			d.add(s.Command.Pos, "%s %v", s.what("command"), err)
		}
		s.Arguments = words
	}
}

// split cuts a command into words, with the quotes of a shell and nothing else
// of it: no variable, no operator. Images without a shell work too, and Docker
// Compose reads its own commands this way.
func split(command string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord, quote, escaped := false, rune(0), false
	for _, r := range command {
		switch {
		case escaped:
			// Between double quotes, the backslash only protects a few characters.
			if quote == '"' && !strings.ContainsRune("\"\\$`", r) {
				word.WriteByte('\\')
			}
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			inWord, escaped = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			inWord, quote = true, r
		case strings.ContainsRune(" \t\r\n", r):
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			inWord = true
			word.WriteRune(r)
		}
	}
	switch {
	case quote != 0:
		return nil, fmt.Errorf("has a %c without its end", quote)
	case escaped:
		return nil, fmt.Errorf(`ends with a \ that protects nothing`)
	case inWord:
		words = append(words, word.String())
	}
	return words, nil
}
