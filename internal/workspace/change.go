package workspace

import "go.yaml.in/yaml/v4"

// The values of on_change.
const (
	restartOnChange = "restart"
	noneOnChange    = "none"
)

func decodeOnChange(d *decoder, s *Service, value *yaml.Node) {
	s.OnChange = d.choice(value, s.what("on_change"), restartOnChange, noneOnChange)
}

// RestartsOnChange tells whether a switch restarts the service when it would
// receive something else.
func (s *Service) RestartsOnChange() bool {
	return s.OnChange.Value == restartOnChange || !s.OnChange.IsSet() && !s.Volatile()
}

// Volatile tells whether the service may hold something that its stop would lose.
// This is the case of an image without data, unless the file allows restarts.
// LazyDev cannot know what is inside: it may be a database or a mere web server.
func (s *Service) Volatile() bool {
	return s.IsImage() && len(s.Data) == 0 && s.OnChange.Value != restartOnChange
}

// change checks on_change with the other keys of a service.
func (d *decoder) change(s *Service, found map[string]bool) {
	if found["on_change"] && s.IsTask() {
		d.add(s.OnChange.Pos, "service %q is a task, which ends, so it cannot have on_change", s.Name)
	}
}
