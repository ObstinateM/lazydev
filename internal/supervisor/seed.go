package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/process"
	"github.com/ObstinateM/lazydev/internal/ready"
)

// Seed is the command that fills the data of an image when it is new. It runs
// on this machine, so it works for any database.
type Seed struct {
	// Spec has what a command needs: ID, Label, Shell, Command, Dir, Inherited,
	// Env and Problem. The rest does not apply.
	Spec
	// Database is the name that the user gave to the service.
	Database string
	// Skipped says why the seed must not run in the current modes, or "".
	Skipped string
}

// SeedStatus is what is known of the data of one run.
type SeedStatus struct {
	// Known is false until the run has looked at its data.
	Known bool
	// Done tells whether a seed succeeded on the data.
	Done bool
	// Skipped says why the seed did not run by itself, or "".
	Skipped string
	// Untold is true when the user did not hear it at an earlier start.
	Untold bool
	// Error says why the last seed failed, or "".
	Error string
}

// The refusals of a seed by hand.
var (
	ErrNotReady      = errors.New("the database is not ready")
	ErrSeeding       = errors.New("a seed is running")
	ErrAlreadySeeded = errors.New("the data was already seeded")
)

// seedError is a seed that failed.
type seedError struct {
	// what is safe for the logs, unlike details, which has what the seed said.
	what, details string
}

func (e *seedError) Error() string {
	if e.details == "" {
		return e.what
	}
	return e.what + ":\n    " + strings.ReplaceAll(e.details, "\n", "\n    ")
}

// advice is the error with what a person can do after the seed of a start.
// LazyDev does not empty the data by itself, even if only a seed should have
// written there: the port was open, and others may have used it.
func (e *seedError) advice(seed *Seed) string {
	return fmt.Sprintf("%s\nThe next start runs the seed again, on the data that this one left.\nTo empty it first: lazydev db reset %s --yes",
		e, seed.Database)
}

// seedRequest is a seed that a person asked for.
type seedRequest struct {
	seed *Seed
	// result gets how it ended. It has room for it, so nobody has to listen.
	result chan error
}

// Seed runs a seed by hand on a service that is ready. The result comes once it
// is over. again allows it on data that was already seeded. refuse is asked once
// no start is under way, and its error leaves everything as it is.
func (s *Supervisor) Seed(id string, seed *Seed, again bool, refuse func() error) (result <-chan error, err error) {
	held, release := s.hold([]string{id})
	defer release()
	if s.Stopping() {
		return nil, ErrStopping
	}
	if err := refuse(); err != nil {
		return nil, err
	}
	request := seedRequest{seed, make(chan error, 1)}
	for {
		s.mu.Lock()
		status, changed := s.status(id), s.changed
		s.mu.Unlock()
		switch {
		case status.State == api.StateSeeding:
			return nil, ErrSeeding
		case !status.Ready || status.State != api.StateRunning:
			return nil, ErrNotReady
		case status.Seed.Done && !again:
			return nil, ErrAlreadySeeded
		}
		select {
		case held[id].life.seeds <- request:
			return request.result, nil
		case <-changed: // the run may be over
		}
	}
}

// fillAgain runs the seed that a person asked for. Others use the database, so
// it goes on after a failure. Only a seed that cannot be ended is an error.
func (s *Supervisor) fillAgain(ctx context.Context, request seedRequest, started *launched, open func(*Status)) error {
	done, err := s.fill(ctx, request.seed, started)
	stuck := (*stuckError)(nil)
	switch {
	case errors.As(err, &stuck):
		request.result <- errors.New(request.seed.Secrets.Hide(err.Error()))
		return err
	case done || err != nil:
		s.update(started.id, open)
	default:
		err = errors.New("the seed was stopped before its end")
	}
	if err != nil {
		err = errors.New(request.seed.Secrets.Hide(err.Error()))
	}
	request.result <- err
	return nil
}

// fill runs a seed while the state keeps everybody else away from the data. It
// returns false without an error when the database is over first, or
// interrupted: the seed then counts as not done.
func (s *Supervisor) fill(ctx context.Context, seed *Seed, started *launched) (done bool, err error) {
	s.update(started.id, func(status *Status) {
		status.State, status.Ready, status.NotReady, status.Seed.Error = api.StateSeeding, false, "", ""
	})
	filling, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-started.Ended():
			cancel()
		case <-filling.Done():
		}
	}()
	began := time.Now()
	done, err = s.runSeed(filling, started.id, seed)
	if done {
		s.options.Log.Info("data seeded", "service", seed.Label, "after", time.Since(began).Round(time.Millisecond))
		for _, volume := range started.data.volumes {
			// Without this, the next start would run the seed again on data that
			// others have changed. So nobody gets the data now.
			if failed := s.volumes.save(volume, volumeSeeded); failed != nil {
				done, err = false, &seedError{"the seed succeeded, but LazyDev cannot remember it", failed.Error()}
				break
			}
		}
	}
	s.update(started.id, func(status *Status) {
		switch {
		case err != nil:
			status.Seed.Error = err.Error()
		case done:
			status.Seed = SeedStatus{Known: true, Done: true}
		}
	})
	return done, err
}

// runSeed runs the command of a seed until its end, or until the end of the
// context. Nothing is left of it after.
func (s *Supervisor) runSeed(ctx context.Context, service string, seed *Seed) (done bool, err error) {
	printed := s.options.Output.Open(service, api.LogSourceSeed, seed.Secrets)
	if err := checkFolder(seed.Dir); err != nil {
		printed.End(notStarted(err))
		return false, &seedError{"the seed did not start", err.Error()}
	}
	var said, complained lastLines
	started, err := s.startProcess(seed.ID, seed.Label, process.Spec{
		Shell: seed.Shell, Command: seed.Command, Dir: seed.Dir, Env: seed.environment(), Kept: seed.Env,
		Output: io.MultiWriter(printed.Output(), &said), Errors: io.MultiWriter(printed.Errors(), &complained),
		StopGrace: s.options.StopGrace,
	})
	if err != nil {
		printed.End(notStarted(err))
		return false, &seedError{"the seed did not start", err.Error()}
	}
	ended := false
	select {
	case <-started.Ended():
		ended = true
	case <-ctx.Done():
		_ = started.Stop()
	}
	// Once it was told to end, its exit code says nothing.
	exit, err := started.Result()
	exit.Requested = !ended
	printed.End(ending(exit, "", nil))
	if err == nil {
		err = s.records.remove(seed.ID)
	}
	failed := fmt.Sprintf("the seed failed with exit code %d", exit.Code)
	switch {
	case err != nil:
		// The record stays, so that the next daemon tries again.
		return false, &stuckError{fmt.Errorf("the seed cannot be stopped: %w", err)}
	case !ended:
		return false, nil
	case exit.Code == 0:
		return true, nil
	}
	details := lastOf(&said, &complained)
	if exit.Code == notFoundCode {
		details = strings.TrimSpace(details + "\n" + notFound(seed.Spec))
	}
	return false, &seedError{failed, details}
}

// lastLines keeps the end of one output of a command.
type lastLines struct{ text []byte }

func (l *lastLines) Write(output []byte) (int, error) {
	const limit = 8000
	l.text = append(l.text, output...)
	l.text = l.text[max(0, len(l.text)-limit):]
	return len(output), nil
}

// lines returns those that say something, without their colours.
func (l *lastLines) lines() []string {
	const width = 200
	var lines []string
	for line := range strings.Lines(ready.Plain(strings.ToValidUTF8(string(l.text), ""))) {
		// What a progress bar wrote first is gone from the screen.
		line = strings.TrimRight(line, "\r\n\t ")
		line = line[strings.LastIndex(line, "\r")+1:]
		if line == "" {
			continue
		}
		if letters := []rune(line); len(letters) > width {
			line = string(letters[:width]) + "..."
		}
		lines = append(lines, line)
	}
	return lines
}

// lastOf returns the end of the two outputs of a command. The errors come last,
// because nobody knows in which order the two were written. Each output has
// half of the room, and more when the other one needs less.
func lastOf(printed, errors *lastLines) string {
	const room = 10
	out, errs := printed.lines(), errors.lines()
	errs = errs[max(0, len(errs)-max(room/2, room-len(out))):]
	out = out[max(0, len(out)-(room-len(errs))):]
	return strings.Join(append(out, errs...), "\n")
}
