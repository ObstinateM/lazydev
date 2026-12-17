package daemon

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (s *server) eventRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/events", s.events)
}

// refreshInterval is how often the files of the list are looked at while
// somebody watches.
const refreshInterval = time.Second

// events streams one JSON object per line. It starts with the state of every
// workspace of the list, and the order of the list. Then it sends a workspace
// again each time it changes, and the order each time it is another one. Changes
// that come faster than the client reads are merged.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	subscription := s.engine.Subscribe()
	defer subscription.Close()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	stream, lines := http.NewResponseController(w), json.NewEncoder(w)
	send := func() error {
		changed, order, reordered := subscription.Take()
		for _, ws := range changed {
			if err := lines.Encode(api.Event{Type: api.EventWorkspace, Workspace: &ws}); err != nil {
				return err
			}
		}
		if reordered {
			if err := lines.Encode(api.Event{Type: api.EventOrder, Order: order}); err != nil {
				return err
			}
		}
		return stream.Flush()
	}
	refresh := time.NewTicker(refreshInterval)
	defer refresh.Stop()
	for {
		if send() != nil {
			return
		}
		select {
		case <-subscription.Wake():
		case <-refresh.C:
			s.engine.Refresh()
		case <-r.Context().Done():
			return
		case <-s.streams.Done():
			_ = send()
			return
		}
	}
}
