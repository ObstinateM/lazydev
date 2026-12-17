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
	"github.com/ObstinateM/lazydev/internal/output"
	"github.com/ObstinateM/lazydev/internal/process"
	"github.com/ObstinateM/lazydev/internal/ready"
)

// result says how a run ended, or why there was none.
type result struct {
	state api.State
	// ready is true when the services that need this one may still start.
	ready  bool
	reason string
	// public replaces a reason that must not be written to a log.
	public string
	code   int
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
	if r.public != "" {
		return r.public
	}
	return r.explain()
}

// run starts the process of a service and returns once it is over, by itself
// or because its life ended. Without any process, for the same reason, it
// returns nil.
func (s *Supervisor) run(l *life, restarts int) *result {
	ctx, spec := l.ctx, s.specOf(l)
	interrupted := false
	s.update(spec.ID, func(status *Status) {
		if interrupted = ctx.Err() != nil; !interrupted {
			spec = l.spec // from here on, an amendment waits for the process
			*status = Status{State: api.StateStarting, Spec: spec, ExitCode: status.ExitCode, Restarts: restarts}
		}
	})
	if interrupted {
		return nil
	}
	launch := s.launch
	if spec.Image != nil {
		launch = s.launchContainer
	}
	started, err := launch(ctx, spec)
	if err != nil {
		failed := &result{state: api.StateFailed, reason: err.Error()}
		if stuck := (*stuckError)(nil); errors.As(err, &stuck) {
			failed.stuck = err
		}
		return failed
	}
	check, wasReady := started.check, false
	open := func(status *Status) {
		wasReady = !spec.Task
		status.State, status.Ready, status.NotReady = api.StateRunning, wasReady, ""
	}
	answers := check == nil
	opened := answers && !started.data.due
	s.update(spec.ID, func(status *Status) {
		started.show(status)
		status.StartedAt, status.Seed = time.Now(), started.data.seed
		if opened {
			open(status)
		}
	})

	// late is why a run that goes on must end.
	var late error
	if check != nil {
		answers, late = s.untilReady(ctx, spec, check, started)
	}
	if answers && started.data.due {
		answers, late = s.fill(ctx, spec.Seed, started)
	}
	if answers && !opened {
		s.update(spec.ID, open)
	}
	for over := late != nil; !over; {
		select {
		case <-started.Ended():
			over = true
		case <-started.Done(): // a process that even force could not end
			over = true
		case <-ctx.Done():
			over = true
		case request := <-l.seeds:
			late = s.fillAgain(ctx, request, started, open)
			over = late != nil
		}
	}
	s.update(spec.ID, func(status *Status) {
		status.State, status.Ready, status.NotReady = api.StateStopping, false, ""
	})
	if late != nil || ctx.Err() != nil {
		_ = started.Stop()
	}
	exit, reason, err := started.Result()
	started.printed.End(ending(exit, reason, late))
	if err == nil {
		// With an error, something may still run: the record stays, so that the
		// next daemon tries again.
		err = s.records.remove(spec.ID)
	}
	s.options.Log.Info("service ended", "service", spec.Label, "code", exit.Code, "requested", exit.Requested)
	s.update(spec.ID, func(status *Status) {
		status.PID, status.Container = 0, ""
		status.StoppedAt, status.ExitCode = time.Now(), &exit.Code
	})

	failed := &result{state: api.StateFailed, code: exit.Code, again: true}
	switch {
	case err != nil:
		failed.reason, failed.stuck, failed.again = err.Error(), err, false
	case late != nil:
		failed.reason = late.Error()
		if seed := (*seedError)(nil); errors.As(late, &seed) {
			// Nothing but a person can solve it.
			failed.reason, failed.public, failed.again = seed.advice(spec.Seed), seed.what, false
		}
		if stuck := (*stuckError)(nil); errors.As(late, &stuck) {
			failed.stuck, failed.again = late, false
		}
	case reason != "":
		failed.reason = reason
	case exit.Code == notFoundCode && spec.Image == nil:
		failed.reason, failed.public = notFound(spec), failed.explain()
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

// ending is what the logs say at the end of a run. reason comes from
// runner.Result.
func ending(exit process.Exit, reason string, late error) string {
	seed := (*seedError)(nil)
	switch {
	case errors.As(late, &seed):
		return "stopped, " + seed.what
	case late != nil:
		return "stopped, " + late.Error()
	case exit.Requested:
		return "stopped"
	case reason != "":
		return "ended, " + reason
	default:
		return fmt.Sprintf("ended with exit code %d", exit.Code)
	}
}

var errLate = errors.New("too late")

// untilReady watches a run until it is ready, over or interrupted. It returns
// an error when the time is up.
func (s *Supervisor) untilReady(ctx context.Context, spec Spec, check ready.Check, started runner) (isReady bool, err error) {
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
			return false, fmt.Errorf("not ready after %s: %w", short(spec.Ready.Timeout), why)
		}
		return false, nil
	}
	select {
	case <-started.Ended():
		// Something else answered: the process is gone.
		return false, nil
	default:
	}
	s.options.Log.Info("service ready", "service", spec.Label, "after", time.Since(began).Round(time.Millisecond))
	return true, nil
}

// short writes 2m instead of 2m0s.
func short(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		return strings.TrimSuffix(text, "0s")
	}
	return text
}

// runner is one run under way.
type runner interface {
	// Ended is closed when the service itself has ended, and Done when nothing
	// is left of it.
	Ended() <-chan struct{}
	Done() <-chan struct{}
	// Stop ends the run and waits until nothing is left of it.
	Stop() error
	// Result waits for Done. reason is "" when the exit code says it all. With
	// an error, something may still run.
	Result() (exit process.Exit, reason string, err error)
	// show writes in the status where a person finds the run.
	show(*Status)
}

// launched is a run that just started. The caller ends what it printed.
type launched struct {
	runner
	id      string
	check   ready.Check
	printed *output.Run
	// data is empty for a command.
	data data
}

// stuckError is the failure of a start that also left something behind.
type stuckError struct{ error }

// command is the run of a command of this machine.
type command struct{ *process.Process }

func (c command) show(status *Status) { status.PID = c.Identity().PID }

func (c command) Result() (process.Exit, string, error) {
	exit, err := c.Process.Result()
	return exit, "", err
}

// launch checks what can be checked before a process exists, then starts it.
func (s *Supervisor) launch(_ context.Context, spec Spec) (*launched, error) {
	if err := checkFolder(spec.Dir); err != nil {
		return nil, err
	}
	if spec.Port != 0 && process.PortTaken(spec.Port) {
		return nil, s.portError(spec.Port)
	}
	if err := s.options.Files.Write(spec.Files); err != nil {
		return nil, err
	}
	printed := s.options.Output.Open(spec.ID, "", spec.Secrets)
	// ready.command runs like the service: same folder, variables and shell.
	run := process.Spec{Shell: spec.Shell, Dir: spec.Dir, Env: spec.environment(), Kept: spec.Env, StopGrace: s.options.StopGrace}
	probe := run
	run.Command, probe.Command = spec.Command, spec.Ready.Command
	check := s.check(spec, probe)
	run.Output, run.Errors = outputs(printed, check)
	started, err := s.startProcess(spec.ID, spec.Label, run)
	if err != nil {
		printed.End(notStarted(err))
		return nil, err
	}
	s.options.Log.Info("service started", "service", spec.Label, "pid", started.Identity().PID)
	return &launched{runner: command{started}, id: spec.ID, check: check, printed: printed}, nil
}

func checkFolder(dir string) error {
	if folder, err := os.Stat(dir); err != nil || !folder.IsDir() {
		return fmt.Errorf("the folder %s does not exist", dir)
	}
	return nil
}

// outputs returns where the two outputs of a run go: to the logs, and to the
// check if it reads them.
func outputs(printed *output.Run, check ready.Check) (out, errs io.Writer) {
	out, errs = printed.Output(), printed.Errors()
	if listener, ok := check.(ready.Listener); ok {
		out, errs = io.MultiWriter(out, listener.Listen()), io.MultiWriter(errs, listener.Listen())
	}
	return out, errs
}

// notStarted says in the logs why a run has nothing else to show.
func notStarted(err error) string {
	if errors.Is(err, context.Canceled) {
		return "stopped before it started"
	}
	return "not started: " + err.Error()
}

// startProcess runs a command with a record, which allows the next daemon to
// clean up after a crash.
func (s *Supervisor) startProcess(id, label string, spec process.Spec) (*process.Process, error) {
	spec.Mark = rand.Text()
	started, err := process.Start(spec, func(leader process.Identity) error {
		return s.records.save(record{Service: id, Label: label, Command: spec.Command, Leader: leader, Run: spec.Mark})
	})
	if err != nil {
		_ = s.records.remove(id)
	}
	return started, err
}
