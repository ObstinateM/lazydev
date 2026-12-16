package supervisor

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/process"
)

// service is the state of one service inside the daemon.
type service struct {
	// action is held during a start, a stop or a restart, so that two clients
	// cannot act on the same service at once. It is taken before mu.
	action sync.Mutex
	// run is the current run, or the last one. It belongs to action.
	run *run

	mu     sync.Mutex
	status Status
}

// run is one process of a service, from its start to its end.
type run struct {
	process *process.Process
	output  io.Closer
	// settled is closed once the final state of the run is visible.
	settled chan struct{}
}

// over tells whether the run ended, and then waits for its last state.
func (r *run) over() bool {
	select {
	case <-r.process.Ended():
		<-r.settled
		return true
	case <-r.settled:
		return true
	default:
		return false
	}
}

func (s *service) current() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Supervisor) update(service *service, id string, change func(*Status)) {
	service.mu.Lock()
	change(&service.status)
	service.mu.Unlock()
	s.options.Changed(id)
}

func (s *Supervisor) start(service *service, spec Spec) error {
	if s.isStopping() {
		return ErrStopping
	}
	if service.run != nil && !service.run.over() {
		return nil
	}
	s.update(service, spec.ID, func(status *Status) {
		*status = Status{State: api.StateStarting, Spec: spec, ExitCode: status.ExitCode}
	})
	started, err := s.launch(spec)
	if err != nil {
		s.options.Log.Warn("a service did not start", "service", spec.Label, "error", err)
		s.update(service, spec.ID, func(status *Status) {
			status.State, status.Error = api.StateFailed, err.Error()
		})
		return err
	}
	pid := started.process.Identity().PID
	s.options.Log.Info("service started", "service", spec.Label, "pid", pid)
	service.run = started
	s.update(service, spec.ID, func(status *Status) {
		status.State, status.PID, status.StartedAt = api.StateRunning, pid, time.Now()
	})
	go s.follow(service, started, spec)
	return nil
}

// launch checks what can be checked before a process exists, then starts it.
func (s *Supervisor) launch(spec Spec) (*run, error) {
	if folder, err := os.Stat(spec.Dir); err != nil || !folder.IsDir() {
		return nil, fmt.Errorf("the folder %s does not exist", spec.Dir)
	}
	if spec.Port != 0 && process.PortTaken(spec.Port) {
		return nil, s.portError(spec.Port)
	}
	out, err := s.options.Output.Open(spec.ID)
	if err != nil {
		return nil, err
	}
	mark := rand.Text()
	started, err := process.Start(process.Spec{
		Shell:     spec.Shell,
		Command:   spec.Command,
		Dir:       spec.Dir,
		Env:       spec.environment(),
		Output:    out,
		Mark:      mark,
		StopGrace: s.options.StopGrace,
	}, func(leader process.Identity) error {
		return s.records.save(record{
			Service: spec.ID, Label: spec.Label, Command: spec.Command, Leader: leader, Run: mark,
		})
	})
	if err != nil {
		out.Close()
		_ = s.records.remove(spec.ID)
		return nil, err
	}
	return &run{process: started, output: out, settled: make(chan struct{})}, nil
}

// follow reports the end of a run, whether it was asked or not.
func (s *Supervisor) follow(service *service, run *run, spec Spec) {
	defer close(run.settled)
	select {
	case <-run.process.Ended():
	case <-run.process.Done(): // a process that even force could not end
	}
	s.update(service, spec.ID, func(status *Status) { status.State = api.StateStopping })

	exit, err := run.process.Result()
	run.output.Close()
	if err == nil {
		// With an error, something may still run: the record stays, so that the
		// next daemon tries again.
		err = s.records.remove(spec.ID)
	}
	s.options.Log.Info("service ended", "service", spec.Label, "code", exit.Code, "requested", exit.Requested)
	s.update(service, spec.ID, func(status *Status) {
		status.PID, status.StoppedAt, status.ExitCode = 0, time.Now(), &exit.Code
		switch {
		case err != nil:
			status.State, status.Error = api.StateFailed, err.Error()
		case exit.Requested:
			status.State = api.StateStopped
		case exit.Code == 0:
			status.State = api.StateExited
		case exit.Code == notFoundCode:
			status.State, status.Error = api.StateFailed, notFound(spec)
		default:
			status.State = api.StateFailed
		}
	})
}

func (s *Supervisor) stop(service *service) error {
	if service.run == nil {
		return s.clear(service)
	}
	select {
	case <-service.run.settled:
		return s.clear(service)
	default:
	}
	id := service.current().Spec.ID
	s.update(service, id, func(status *Status) { status.State = api.StateStopping })
	err := service.run.process.Stop()
	<-service.run.settled
	if err != nil {
		return err
	}
	return s.clear(service)
}

// clear forgets a past failure: once a person asked for a stop, the service is
// simply stopped. The exit code stays.
func (s *Supervisor) clear(service *service) error {
	status := service.current()
	if status.State != api.StateStopped || status.Error != "" {
		s.update(service, status.Spec.ID, func(status *Status) { status.State, status.Error = api.StateStopped, "" })
	}
	return nil
}
