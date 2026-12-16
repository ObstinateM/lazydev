package engine

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/supervisor"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// defaultReadyTimeout leaves time for a first build. Until then, the state says
// what does not answer.
const defaultReadyTimeout = 2 * time.Minute

// readiness turns what the file says into one check. Without any, the port is
// what counts.
func readiness(s *workspace.Service) supervisor.Ready {
	result := supervisor.Ready{
		URL:     s.Ready.HTTP.Value,
		Log:     s.Ready.Log.Value,
		Command: s.Ready.Command.Value,
		Timeout: cmp.Or(s.Ready.Timeout.Value, defaultReadyTimeout),
	}
	switch {
	case strings.HasPrefix(result.URL, "/"):
		result.URL = fmt.Sprintf("http://localhost:%d%s", s.Port.Value, result.URL)
	case result.URL == "" && result.Log == nil && result.Command == "":
		result.Port = s.Port.Value
	}
	return result
}
