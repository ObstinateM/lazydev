package api

import "slices"

// WorkspaceRef names a workspace in an answer about another one. Two of them may
// have the same name, not the same file.
type WorkspaceRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	File string `json:"file"`
}

// Uses tells whether a service of this workspace is there for it. A shared
// service may run for other workspaces only, and then it is neither up nor down
// here.
func (w Workspace) Uses(s Service) bool {
	return len(s.UsedBy) == 0 || slices.ContainsFunc(s.UsedBy, func(user WorkspaceRef) bool { return user.ID == w.ID })
}

// Others returns the other workspaces that a service of this one runs for.
func (w Workspace) Others(s Service) []WorkspaceRef {
	return slices.DeleteFunc(slices.Clone(s.UsedBy), func(user WorkspaceRef) bool { return user.ID == w.ID })
}

// Kept is a service that an action left as it was, because other workspaces use
// it. This is no failure, but a request that names the service did not get what
// it asked for.
type Kept struct {
	Service string `json:"service"`
	// UsedBy has these other workspaces.
	UsedBy []WorkspaceRef `json:"used_by"`
	// Message says what did not happen, and why.
	Message string `json:"message"`
}
