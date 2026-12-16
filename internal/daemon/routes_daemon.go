package daemon

import "net/http"

func (s *server) daemonRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/daemon", s.answer(func(*http.Request) (any, error) {
		return s.about, nil
	}))

	// The answer comes once every service is stopped. The daemon ends right
	// after it.
	mux.HandleFunc("POST /v1/daemon/stop", s.answer(func(*http.Request) (any, error) {
		s.engine.Shutdown()
		s.stop()
		return s.about, nil
	}))
}
