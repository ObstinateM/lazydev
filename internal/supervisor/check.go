package supervisor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ObstinateM/lazydev/internal/process"
	"github.com/ObstinateM/lazydev/internal/ready"
)

// checkGrace is how long the command of a check has to end once its result no
// longer matters. A stop must not wait for it.
const checkGrace = time.Second

// check returns the way to know that the next run of a service is ready, or
// nil when its start is enough. command is how to run ready.command once, where
// the service itself runs.
func (s *Supervisor) check(spec Spec, command process.Spec) ready.Check {
	switch r := spec.Ready; {
	case spec.Task:
		return nil
	case r.URL != "":
		return ready.HTTP(r.URL)
	case r.Log != nil:
		return ready.Log(r.Log)
	case r.Command != "":
		return ready.Func(func(ctx context.Context) error { return s.tryCommand(ctx, spec, command) })
	case r.Port != 0 && spec.Image != nil:
		return ready.Published(r.Port)
	case r.Port != 0:
		return ready.Port(r.Port)
	default:
		return nil
	}
}

// tryCommand runs the command of a check once.
func (s *Supervisor) tryCommand(ctx context.Context, spec Spec, command process.Spec) error {
	var said lastLine
	command.Output = &said
	exit, err := s.execute(ctx, spec.ID+".ready", spec.Label+" (ready)", command)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errors.New("ready.command does not end")
	}
	if exit.Code == 0 {
		return nil
	}
	if line := said.String(); line != "" {
		return fmt.Errorf("ready.command ends with code %d (%s)", exit.Code, line)
	}
	return fmt.Errorf("ready.command ends with code %d", exit.Code)
}

// execute runs a command that helps the service, and returns once it is over.
// The end of the context stops it. The suffix of the id starts with a dot,
// which no name has, so the id belongs to no service.
func (s *Supervisor) execute(ctx context.Context, id, label string, command process.Spec) (process.Exit, error) {
	command.StopGrace = min(checkGrace, s.options.StopGrace)
	started, err := s.startProcess(id, label, command)
	if err != nil {
		return process.Exit{}, err
	}
	select {
	case <-started.Ended():
	case <-ctx.Done():
	}
	if err := started.Stop(); err != nil {
		return process.Exit{}, err
	}
	if err := s.records.remove(id); err != nil {
		return process.Exit{}, err
	}
	return started.Result()
}

// lastLine keeps the end of what a command prints.
type lastLine struct{ text string }

func (l *lastLine) Write(output []byte) (int, error) {
	const limit = 1000
	l.text += string(output)
	l.text = l.text[max(0, len(l.text)-limit):]
	return len(output), nil
}

// String returns the last line that says something, without its colours.
func (l *lastLine) String() string {
	const limit = 200
	lines := strings.Split(strings.TrimSpace(ready.Plain(l.text)), "\n")
	line := []rune(strings.TrimSpace(strings.ToValidUTF8(lines[len(lines)-1], "")))
	return string(line[:min(len(line), limit)])
}
