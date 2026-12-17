package workspace

import (
	"errors"

	"github.com/ObstinateM/lazydev/internal/api"
)

// Public gives the errors of this package the form that clients know.
func Public(err error) *api.Error {
	var problems Problems
	switch {
	case errors.As(err, &problems):
		public := &api.Error{Code: api.CodeInvalidWorkspace, Message: err.Error()}
		for _, p := range problems {
			route := make([]api.Place, len(p.Route))
			for i, pos := range p.Route {
				route[i] = api.Place(pos)
			}
			public.Problems = append(public.Problems, api.Problem{
				File: p.Pos.File, Line: p.Pos.Line, Column: p.Pos.Column, Message: p.Message, Suggestion: p.Suggestion, IncludedBy: route,
			})
		}
		return public
	case errors.Is(err, ErrNotFound):
		return &api.Error{Code: api.CodeWorkspaceNotFound, Message: err.Error()}
	default:
		return &api.Error{Code: api.CodeBadRequest, Message: err.Error()}
	}
}
