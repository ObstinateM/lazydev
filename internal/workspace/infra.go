package workspace

// IsInfra tells whether the service is part of what the apps need, such as a
// database or an identity provider, rather than one of the apps. A service that
// runs an image is, unless infra says otherwise. A task is neither.
func (s *Service) IsInfra() bool {
	switch {
	case s.IsTask():
		return false
	case s.Infra.IsSet():
		return s.Infra.Value
	}
	return s.IsImage()
}

// infra checks the key against the type, since a task has a place of its own.
func (d *decoder) infra(s *Service) {
	if s.Infra.IsSet() && s.IsTask() {
		d.add(s.Infra.Pos, "%s does not go with type: %s, which is always in the Tasks tab", s.what("infra"), s.Type.Value)
	}
}
