package supervisor

import (
	"context"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

// Status is the state of one service at one moment.
type Status struct {
	State api.State
	// Spec is the one of the current run, or of the last one.
	Spec Spec
	// Ready tells whether the services that need this one may start.
	Ready bool
	// NotReady says why a service that is starting is not ready yet.
	NotReady string
	// Missing has the names of what the service needs and is not ready now.
	Missing []string
	// PID is 0 when no process runs, and for a container.
	PID int
	// Container is the name of the one that runs, or "".
	Container string
	StartedAt time.Time
	StoppedAt time.Time
	// ExitCode belongs to the last run that ended, nil when there is none.
	ExitCode *int
	// Seed says what is known of the data of a container.
	Seed SeedStatus
	// Error says why the last start, run or stop failed.
	Error string
	// Restarts counts the automatic restarts since the last start that was
	// asked for. RestartAt is when the next one comes.
	Restarts  int
	RestartAt time.Time
}

// settled tells whether nothing more is expected from a start.
func (s Status) settled() bool { return s.Ready || !s.State.Active() }

// Status returns the state of a service, which is stopped when it is unknown.
func (s *Supervisor) Status(id string) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status(id)
	if status.State.Active() && status.State != api.StateStopping {
		for _, need := range status.Spec.Needs {
			other := s.status(need.ID)
			// A task has done its part once the service runs. A database that gets
			// its seed again still answers.
			lost := !other.Spec.Task && other.State != api.StateSeeding
			if !other.Ready && (status.State == api.StateWaiting || lost) {
				status.Missing = append(status.Missing, need.Name)
			}
		}
	}
	return status
}

// Settle waits until each service is ready or over, or until the context ends.
func (s *Supervisor) Settle(ctx context.Context, ids []string) {
	_ = s.until(ctx, func() bool {
		for _, id := range ids {
			if !s.status(id).settled() {
				return false
			}
		}
		return true
	})
}

// Changed returns a channel that is closed at the next change of any service. Ask
// for it before looking at the states, so that no change is missed.
func (s *Supervisor) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// status is for callers that hold mu.
func (s *Supervisor) status(id string) Status {
	if service := s.services[id]; service != nil {
		return service.status
	}
	return Status{State: api.StateStopped}
}

// until waits for a condition on the states. It is called with mu held, again
// after each change.
func (s *Supervisor) until(ctx context.Context, condition func() bool) error {
	for {
		s.mu.Lock()
		met, changed := condition(), s.changed
		s.mu.Unlock()
		if met {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// update changes the state of a service and tells everybody who waits for it.
func (s *Supervisor) update(id string, change func(*Status)) {
	s.mu.Lock()
	status := &s.services[id].status
	change(status)
	// These may repeat what a program said.
	for _, text := range []*string{&status.Error, &status.NotReady, &status.Seed.Error} {
		*text = status.Spec.Secrets.Hide(*text)
	}
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	s.options.Changed(id)
}
