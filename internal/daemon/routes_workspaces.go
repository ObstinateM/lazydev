package daemon

import (
	"context"
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (s *server) workspaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workspaces", s.answer(func(*http.Request) (any, error) {
		s.engine.Refresh()
		return s.engine.Workspaces(), nil
	}))
	mux.HandleFunc("POST /v1/workspaces/down", s.answer(func(*http.Request) (any, error) {
		results := s.engine.DownAll()
		for i := range results {
			results[i] = s.engine.Explain(results[i])
		}
		return results, nil
	}))
	mux.HandleFunc("POST /v1/workspaces/forget", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.OpenRequest](r)
		if err != nil {
			return nil, err
		}
		return s.engine.Forget(request)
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

	mux.HandleFunc("GET /v1/workspaces/{id}/ready", s.answer(func(r *http.Request) (any, error) {
		query, err := api.ParseAwaitQuery(r.URL.Query())
		if err != nil {
			return nil, err
		}
		return s.explained(s.engine.Await(r.Context(), r.PathValue("id"), query))
	}))

	mux.HandleFunc("GET /v1/workspaces/{id}/services/{service}/config", s.answer(func(r *http.Request) (any, error) {
		reveal := r.URL.Query().Get("reveal") == "true"
		return s.engine.Config(r.PathValue("id"), r.PathValue("service"), reveal)
	}))
	mux.HandleFunc("GET /v1/workspaces/{id}/services/{service}/options", s.answer(func(r *http.Request) (any, error) {
		return s.engine.Options(r.PathValue("id"), r.PathValue("service"))
	}))
	mux.HandleFunc("POST /v1/workspaces/{id}/mode", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.ModeRequest](r)
		if err != nil {
			return nil, err
		}
		return s.explained(s.engine.SetMode(r.Context(), r.PathValue("id"), request))
	}))
	mux.HandleFunc("POST /v1/workspaces/{id}/config", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.ConfigRequest](r)
		if err != nil {
			return nil, err
		}
		return s.explained(s.engine.SetConfig(r.Context(), r.PathValue("id"), request))
	}))
	mux.HandleFunc("POST /v1/workspaces/{id}/seed", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.SeedRequest](r)
		if err != nil {
			return nil, err
		}
		return s.explained(s.engine.Seed(r.Context(), r.PathValue("id"), request))
	}))
	mux.HandleFunc("POST /v1/workspaces/{id}/preset", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.PresetRequest](r)
		if err != nil {
			return nil, err
		}
		return s.explained(s.engine.SetPreset(r.Context(), r.PathValue("id"), request))
	}))
	mux.HandleFunc("POST /v1/workspaces/{id}/up", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.UpRequest](r)
		if err != nil {
			return nil, err
		}
		return s.explained(s.engine.Up(r.Context(), r.PathValue("id"), request))
	}))

	mux.HandleFunc("POST /v1/workspaces/{id}/files/restore", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.RestoreRequest](r)
		if err != nil {
			return nil, err
		}
		return s.engine.Restore(r.PathValue("id"), request)
	}))

	type action func(ctx context.Context, id string, request api.ActionRequest) (api.ActionResult, error)
	for name, act := range map[string]action{
		"down":    s.engine.Down,
		"restart": s.engine.Restart,
		"reset":   s.engine.Reset,
	} {
		mux.HandleFunc("POST /v1/workspaces/{id}/"+name, s.answer(func(r *http.Request) (any, error) {
			request, err := read[api.ActionRequest](r)
			if err != nil {
				return nil, err
			}
			return s.explained(act(r.Context(), r.PathValue("id"), request))
		}))
	}
}

// explained completes the answer of an action with why services failed.
func (s *server) explained(result api.ActionResult, err error) (any, error) {
	return s.engine.Explain(result), err
}
