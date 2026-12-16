package supervisor

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/process"
	"github.com/ObstinateM/lazydev/internal/ready"
)

// result says how a run ended, or why there was none.
type result struct {
	state api.State
	// ready is true when the services that need this one may still start.
	ready  bool
	reason string
	// private is true for a reason that must not be written to a log.
	private bool
	code    int
	// again is true after a failure that an automatic restart may solve.
	again bool
	// stuck is set when some processes could not be ended.
	stuck error
}

// explain never returns "", which the status uses when the exit code is the
// whole story.
func (r *result) explain() string {
	if r.reason != "" {
		return r.reason
	}
	return fmt.Sprintf("ended with exit code %d", r.code)
}

// logged is the reason for the log of the daemon.
func (r *result) logged() string {
	if r.private {
		return fmt.Sprintf("ended with exit code %d", r.code)
	}
	return r.explain()
}

// run starts the process of a service and returns once it is over, by itself
// or because the context ended. Without any process, for the same reason, it
// returns nil.
func (s *Supervisor) run(ctx context.Context, spec Spec, restarts int) *result {
	interrupted := false
	s.update(spec.ID, func(status *Status) {
		if interrupted = ctx.Err() != nil; !interrupted {
			*status = Status{State: api.StateStarting, Spec: spec, ExitCode: status.ExitCode, Restarts: restarts}
		}
	})
	if interrupted {
		return nil
	}
	check := s.check(spec)
	started, output, err := s.launch(spec, check)
	if err != nil {
		return &result{state: api.StateFailed, reason: err.Error()}
	}
	defer output.Close()
	pid := started.Identity().PID
	s.options.Log.Info("service started", "service", spec.Label, "pid", pid)
	s.update(spec.ID, func(status *Status) {
		status.PID, status.StartedAt = pid, time.Now()
		if check == nil {
			status.State, status.Ready = api.StateRunning, !spec.Task
		}
	})

	var late error
	if check != nil {
		late = s.untilReady(ctx, spec, check, started)
	}
	if late == nil {
		select {
		case <-started.Ended():
		case <-started.Done(): // a process that even force could not end
		case <-ctx.Done():
		}
	}
	wasReady := s.Status(spec.ID).Ready
	s.update(spec.ID, func(status *Status) {
		status.State, status.Ready, status.NotReady = api.StateStopping, false, ""
	})
	if late != nil || ctx.Err() != nil {
		_ = started.Stop()
	}
	exit, err := started.Result()
	if err == nil {
		// With an error, something may still run: the record stays, so that the
		// next daemon tries again.
		err = s.records.remove(spec.ID)
	}
	s.options.Log.Info("service ended", "service", spec.Label, "code", exit.Code, "requested", exit.Requested)
	s.update(spec.ID, func(status *Status) {
		status.PID, status.StoppedAt, status.ExitCode = 0, time.Now(), &exit.Code
	})

	failed := &result{state: api.StateFailed, code: exit.Code, again: true}
	switch {
	case err != nil:
		failed.reason, failed.stuck, failed.again = err.Error(), err, false
	case late != nil:
		failed.reason = late.Error()
	case exit.Code == notFoundCode:
		failed.reason, failed.private = notFound(spec), true
	case exit.Code == 0 && spec.Task:
		return &result{state: api.StateDone, ready: true}
	case !wasReady && !spec.Task:
		failed.reason = failed.explain() + " before it was ready"
	case exit.Code == 0:
		// Without a check, the start was all that was expected of it.
		return &result{state: api.StateExited, ready: check == nil}
	}
	return failed
}

var errLate = errors.New("too late")

// untilReady watches a run until it is ready, over or interrupted. It returns
// an error when the time is up.
func (s *Supervisor) untilReady(ctx context.Context, spec Spec, check ready.Check, started *process.Process) error {
	checking, cancel := context.WithTimeoutCause(ctx, spec.Ready.Timeout, errLate)
	defer cancel()
	go func() {
		select {
		case <-started.Ended():
			cancel()
		case <-checking.Done():
		}
	}()
	began := time.Now()
	why := ready.Wait(checking, check, func(why error) {
		if s.Status(spec.ID).NotReady != why.Error() {
			s.update(spec.ID, func(status *Status) { status.NotReady = why.Error() })
		}
	})
	if why != nil {
		if context.Cause(checking) == errLate {
			return fmt.Errorf("not ready after %s: %w", short(spec.Ready.Timeout), why)
		}
		return nil
	}
	select {
	case <-started.Ended():
		// Something else answered: the process is gone.
		return nil
	default:
	}
	s.options.Log.Info("service ready", "service", spec.Label, "after", time.Since(began).Round(time.Millisecond))
	s.update(spec.ID, func(status *Status) {
		status.State, status.Ready, status.NotReady = api.StateRunning, true, ""
	})
	return nil
}

// short writes 2m instead of 2m0s.
func short(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		return strings.TrimSuffix(text, "0s")
	}
	return text
}

// launch checks what can be checked before a process exists, then starts it.
// The caller closes the output.
func (s *Supervisor) launch(spec Spec, check ready.Check) (*process.Process, io.Closer, error) {
	if folder, err := os.Stat(spec.Dir); err != nil || !folder.IsDir() {
		return nil, nil, fmt.Errorf("the folder %s does not exist", spec.Dir)
	}
	if spec.Port != 0 && process.PortTaken(spec.Port) {
		return nil, nil, s.portError(spec.Port)
	}
	file, err := s.options.Output.Open(spec.ID)
	if err != nil {
		return nil, nil, err
	}
	var output io.Writer = file
	if reader, ok := check.(io.Writer); ok {
		output = io.MultiWriter(file, reader)
	}
	started, err := s.startProcess(spec.ID, spec.Label, spec, spec.Command, output, s.options.StopGrace)
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return started, file, nil
}

// startProcess runs a command the way the service runs: same folder, variables
// and shell. The record allows the next daemon to clean up after a crash.
func (s *Supervisor) startProcess(
	id, label string, spec Spec, command string, output io.Writer, grace time.Duration,
) (*process.Process, error) {
	mark := rand.Text()
	started, err := process.Start(process.Spec{
		Shell:     spec.Shell,
		Command:   command,
		Dir:       spec.Dir,
		Env:       spec.environment(),
		Output:    output,
		Mark:      mark,
		StopGrace: grace,
	}, func(leader process.Identity) error {
		return s.records.save(record{Service: id, Label: label, Command: command, Leader: leader, Run: mark})
	})
	if err != nil {
		_ = s.records.remove(id)
	}
	return started, err
}
