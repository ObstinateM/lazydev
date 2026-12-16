package supervisor

import (
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

// Status is the state of one service at one moment.
type Status struct {
	State api.State
	// Spec is the one of the current run, or of the last one.
	Spec Spec
	// PID is 0 when no process runs.
	PID       int
	StartedAt time.Time
	StoppedAt time.Time
	// ExitCode belongs to the last run that ended, nil when there is none.
	ExitCode *int
	// Error says why the last start or stop failed.
	Error string
}
