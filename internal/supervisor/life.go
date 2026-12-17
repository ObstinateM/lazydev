package supervisor

import (
	"context"
	"fmt"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
)

const (
	// maxRestarts is how many times in a row a service is started again. The
	// delay before each one doubles.
	maxRestarts = 5
	// steadyAfter is how long a run must last for the count to begin again, as a
	// multiple of the first delay.
	steadyAfter = 60
)

// life is one start that was asked for, until the service is over. It covers
// the wait for what the service needs, its runs, and the delays between them.
type life struct {
	// spec belongs to mu once the life has begun: see Amend.
	spec   Spec
	ctx    context.Context
	cancel context.CancelFunc
	// seeds gets the seeds by hand. It is only read while the service is ready.
	seeds chan seedRequest
	// over is closed at the end. err is written before.
	over chan struct{}
	err  error
}

func newLife(spec Spec) *life {
	ctx, cancel := context.WithCancel(context.Background())
	return &life{spec: spec, ctx: ctx, cancel: cancel, seeds: make(chan seedRequest), over: make(chan struct{})}
}

// end interrupts a life wherever it is, and waits until nothing is left of it.
// The status is then up to the caller, who knows what comes next.
func (l *life) end() error {
	l.cancel()
	<-l.over
	return l.err
}

// live is the only place that starts services.
func (s *Supervisor) live(l *life) {
	defer close(l.over)
	defer l.cancel()
	// row counts the failures that follow each other.
	for row, restarts := 0, 0; ; {
		spec := s.specOf(l)
		result := s.await(l, restarts)
		began := time.Now()
		if result == nil {
			result = s.run(l, restarts)
		}
		if l.ctx.Err() != nil {
			if result != nil {
				l.err = result.stuck
			}
			return
		}
		if !spec.RestartOnFailure || !result.again {
			s.conclude(spec, result)
			return
		}

		if time.Since(began) > steadyAfter*s.options.RestartDelay {
			row = 0
		}
		if row == maxRestarts {
			result.reason = fmt.Sprintf("%s, gave up after %d restarts", result.explain(), maxRestarts)
			s.conclude(spec, result)
			return
		}
		delay := s.options.RestartDelay << row
		row++
		restarts++
		s.options.Log.Info("a service starts again soon", "service", spec.Label, "reason", spec.Secrets.Hide(result.logged()), "delay", delay)
		s.update(spec.ID, func(status *Status) {
			status.State, status.Error = api.StateRestarting, result.explain()
			status.Restarts, status.RestartAt = restarts, time.Now().Add(delay)
		})
		select {
		case <-time.After(delay):
		case <-l.ctx.Done():
			return
		}
	}
}

// conclude shows how a life ended by itself.
func (s *Supervisor) conclude(spec Spec, result *result) {
	if result.state == api.StateFailed {
		s.options.Log.Warn("a service failed", "service", spec.Label, "reason", spec.Secrets.Hide(result.logged()))
	}
	s.update(spec.ID, func(status *Status) {
		status.State, status.Ready, status.Error = result.state, result.ready, result.reason
		status.NotReady, status.RestartAt = "", time.Time{}
	})
}

// await waits until everything that the service needs is ready. It returns a
// failure when that cannot come any more. An amendment of the needs counts at
// once.
func (s *Supervisor) await(l *life, restarts int) *result {
	spec := s.specOf(l)
	if spec.Problem != "" {
		return &result{state: api.StateFailed, reason: spec.Problem}
	}
	var lost *result
	check := func() (met bool) {
		met = true
		for _, need := range l.spec.Needs {
			status := s.status(need.ID)
			if status.Ready {
				continue
			}
			met = false
			if !status.State.Active() {
				lost = &result{state: api.StateFailed, reason: fmt.Sprintf("not started, because %s %s", need.Name, past(status.State))}
				return true
			}
		}
		return met
	}
	s.mu.Lock()
	met := check()
	s.mu.Unlock()
	if !met {
		s.update(spec.ID, func(status *Status) {
			*status = Status{State: api.StateWaiting, Spec: l.spec, ExitCode: status.ExitCode, Restarts: restarts}
		})
		_ = s.until(l.ctx, check)
	}
	return lost
}

func past(state api.State) string {
	switch state {
	case api.StateFailed:
		return "failed"
	case api.StateStopped:
		return "was stopped"
	default:
		return "ended"
	}
}
