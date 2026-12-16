package daemon

import (
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (s *server) workspaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workspaces", s.answer(func(*http.Request) (any, error) {
		return s.engine.Workspaces(), nil
	}))
	mux.HandleFunc("POST /v1/workspaces", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.OpenRequest](r)
		if err != nil {
			return nil, err
		}
		return s.engine.Open(request)
	}))
	mux.HandleFunc("GET /v1/workspaces/{id}", s.answer(func(r *http.Request) (any, error) {
		return s.engine.Workspace(r.PathValue("id"), r.URL.Query()["service"])
	}))

	for name, action := range map[string]func(id string, request api.ActionRequest) (api.ActionResult, error){
		"up":      s.engine.Up,
		"down":    s.engine.Down,
		"restart": s.engine.Restart,
	} {
		mux.HandleFunc("POST /v1/workspaces/{id}/"+name, s.answer(func(r *http.Request) (any, error) {
			request, err := read[api.ActionRequest](r)
			if err != nil {
				return nil, err
			}
			return action(r.PathValue("id"), request)
		}))
	}
}
