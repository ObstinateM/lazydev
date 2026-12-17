package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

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
	// The first page answers the query, and each of the others has what came
	// since the one before.
	mux.HandleFunc("GET /v1/workspaces/{id}/logs/follow", streamLogs(s, api.ParseLogQuery, s.engine.FollowLogs))
	// The first answer says where the text is now, and each of the others
	// replaces the one before.
	mux.HandleFunc("GET /v1/workspaces/{id}/logs/search", streamLogs(s, api.ParseLogSearch, s.engine.SearchLogs))
}

// streamLogs sends one JSON object per line, for as long as follow gives some.
func streamLogs[Q, A any](
	s *server, parse func(url.Values) (Q, error),
	follow func(ctx context.Context, end <-chan struct{}, id string, query Q, send func(A) error) error,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query, err := parse(r.URL.Query())
		if err != nil {
			s.fail(w, err)
			return
		}
		stream, answers := http.NewResponseController(w), json.NewEncoder(w)
		started, gone := false, false
		err = follow(r.Context(), s.streams.Done(), r.PathValue("id"), query, func(answer A) error {
			if !started {
				started = true
				w.Header().Set("Content-Type", "application/x-ndjson")
				w.WriteHeader(http.StatusOK)
			}
			err := answers.Encode(answer)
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
}
