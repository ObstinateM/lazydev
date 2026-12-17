package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ObstinateM/lazydev/internal/api"
)

// maxBody is far above any request of a client. The largest part is an
// environment, which systems limit to a few megabytes.
const maxBody = 32 << 20

// routes joins the groups of endpoints. Each group lives in its own file.
func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	s.daemonRoutes(mux)
	s.workspaceRoutes(mux)
	s.eventRoutes(mux)
	s.logRoutes(mux)
	s.volumeRoutes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, &api.Error{Code: api.CodeBadRequest, Message: "no endpoint " + r.Method + " " + r.URL.Path})
	})
	return mux
}

// endpoint is a handler that returns its answer.
type endpoint func(r *http.Request) (any, error)

// answer writes what an endpoint returns as JSON.
func (s *server) answer(handle endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := handle(r)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, body)
	}
}

func (s *server) fail(w http.ResponseWriter, err error) {
	var public *api.Error
	if !errors.As(err, &public) {
		s.log.Error("request failed", "error", err)
		public = &api.Error{Code: api.CodeInternal, Message: err.Error()}
	}
	writeJSON(w, statusOf(public.Code), api.ErrorResponse{Error: public})
}

func statusOf(code api.ErrorCode) int {
	switch code {
	case api.CodeBadRequest, api.CodeAmbiguousName:
		return http.StatusBadRequest
	case api.CodeWorkspaceNotFound, api.CodeServiceNotFound, api.CodeModeNotFound, api.CodeConfigNotFound, api.CodePresetNotFound:
		return http.StatusNotFound
	case api.CodeAlreadySeeded, api.CodeInUse:
		return http.StatusConflict
	case api.CodeInvalidWorkspace:
		return http.StatusUnprocessableEntity
	case api.CodeStopping:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// read decodes the body of a request, which may be empty. An unknown field is
// an error: it comes from a newer client whose wish would be ignored.
func read[T any](r *http.Request) (T, error) {
	var body T
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return body, &api.Error{Code: api.CodeBadRequest, Message: "invalid request: " + err.Error()}
	}
	return body, nil
}
