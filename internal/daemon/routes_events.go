package daemon

import (
	"encoding/json"
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (s *server) eventRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/events", s.events)
}

// events streams one JSON object per line. It starts with the state of every
// open workspace, then sends a workspace again each time it changes. Changes
// that come faster than the client reads are merged.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	subscription := s.engine.Subscribe()
	defer subscription.Close()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	stream, lines := http.NewResponseController(w), json.NewEncoder(w)
	send := func() error {
		for _, ws := range subscription.Take() {
			if err := lines.Encode(api.Event{Type: api.EventWorkspace, Workspace: &ws}); err != nil {
				return err
			}
		}
		return stream.Flush()
	}
	for {
		if send() != nil {
			return
		}
		select {
		case <-subscription.Wake():
		case <-r.Context().Done():
			return
		case <-s.streams.Done():
			_ = send()
			return
		}
	}
}
