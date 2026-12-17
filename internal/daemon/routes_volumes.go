package daemon

import (
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (s *server) volumeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/volumes", s.answer(func(r *http.Request) (any, error) {
		request, err := read[api.VolumesRequest](r)
		if err != nil {
			return nil, err
		}
		return s.engine.Volumes(r.Context(), request.Env)
	}))
}
