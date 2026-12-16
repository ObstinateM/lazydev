package daemon

import (
	"encoding/json"
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (s *server) logRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workspaces/{id}/logs", s.answer(func(r *http.Request) (any, error) {
		query, err := api.ParseLogQuery(r.URL.Query())
		if err != nil {
			return nil, err
		}
		return s.engine.Logs(r.PathValue("id"), query)
	}))
	mux.HandleFunc("GET /v1/workspaces/{id}/logs/follow", s.followLogs)
}

// followLogs streams one page per line. The first one answers the query, and
// each of the others has what came since the one before.
func (s *server) followLogs(w http.ResponseWriter, r *http.Request) {
	query, err := api.ParseLogQuery(r.URL.Query())
	if err != nil {
		s.fail(w, err)
		return
	}
	stream, pages := http.NewResponseController(w), json.NewEncoder(w)
	started, gone := false, false
	err = s.engine.FollowLogs(r.Context(), s.streams.Done(), r.PathValue("id"), query, func(page api.LogPage) error {
		if !started {
			started = true
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
		}
		err := pages.Encode(page)
		if err == nil {
			err = stream.Flush()
		}
		gone = err != nil
		return err
	})
	switch {
	case err == nil || gone || r.Context().Err() != nil:
	case started:
		// A broken stream tells the client that this is not the normal end.
		s.log.Error("cannot follow the logs", "workspace", r.PathValue("id"), "error", err)
		panic(http.ErrAbortHandler)
	default:
		s.fail(w, err)
	}
}
