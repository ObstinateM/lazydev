// Package supervisor runs the commands of the services and knows the state of
// each one. It ignores workspaces: it receives complete specs, by service id.
package supervisor

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/docker"
	"github.com/ObstinateM/lazydev/internal/files"
	"github.com/ObstinateM/lazydev/internal/graph"
	"github.com/ObstinateM/lazydev/internal/output"
)

// ErrStopping is returned for a start that comes after StopAll.
var ErrStopping = errors.New("the daemon is stopping")

// Options configure a Supervisor.
type Options struct {
	// Records is the folder of the records of running services, and Seeds the
	// one of what is known of their data.
	Records, Seeds string
	Output         *output.Store
	Files          *files.Store
	// StopGrace is how long a service has to end before force is used.
	StopGrace time.Duration
	// RestartDelay is the first delay before an automatic restart. The other
	// durations of the restarts follow from it.
	RestartDelay time.Duration
	// Home is the folder of the daemon. It separates the containers and the
	// data of this daemon from those of another one.
	Home string
	// DockerLimit is how long Docker has for a short request.
	DockerLimit time.Duration
	Log         *slog.Logger
	// Changed is called after each change of state, with the id of the service.
	// It must not block.
	Changed func(id string)
}

// Supervisor owns the processes of all the services.
type Supervisor struct {
	options Options
	records records
	volumes volumeRecords

	// mu protects the fields below, and the status of each service.
	mu       sync.Mutex
	services map[string]*service
	stopping bool
	// changed is closed at the next change of a status, then replaced.
	changed chan struct{}
}

// service is one service inside the daemon.
type service struct {
	// action is held by the request that acts on the service. It is taken
	// before mu.
	action sync.Mutex
	// life is the current start, or the last one. It belongs to action.
	life *life
	// status belongs to mu, and so does removedAt: when the last container of the
	// service was removed.
	status    Status
	removedAt time.Time
}

// New returns a Supervisor. Call Recover before anything else.
func New(options Options) *Supervisor {
	return &Supervisor{
		options:  options,
		records:  records{options.Records},
		volumes:  volumeRecords{options.Seeds},
		services: map[string]*service{},
		changed:  make(chan struct{}),
	}
}

// Start starts the asked services, and the needed ones which the asked ones
// depend on. It leaves those that run alone, and does not wait for the others.
// A needed task that already succeeded does not run again, unless it has
// another command, other variables or other files now: the migration of another
// database is another task.
func (s *Supervisor) Start(asked, needed []Spec) error {
	held, release := s.hold(idsOf(asked, needed))
	defer release()
	return s.start(held, asked, needed)
}

// Restart stops the asked services, then starts them like Start. What waits
// for one of them keeps waiting.
func (s *Supervisor) Restart(asked, needed []Spec) error {
	held, release := s.hold(idsOf(asked, needed))
	defer release()
	ids := idsOf(asked)
	failed := s.stop(held, ids, func(string) {})
	err := s.start(held, slices.DeleteFunc(slices.Clone(asked), func(spec Spec) bool { return failed[spec.ID] != nil }), needed)
	if err != nil {
		for _, id := range ids {
			s.stopped(id)
		}
	}
	return err
}

// Halt stops services that start again soon. What waits for one of them keeps
// waiting, so the caller must either start them or Stop them after. It returns
// those that could not be stopped.
func (s *Supervisor) Halt(ids []string) map[string]error {
	held, release := s.hold(ids)
	defer release()
	return s.stop(held, ids, func(id string) {
		// Also one that waited, or that crashed on its own in the meantime.
		s.update(id, func(status *Status) {
			status.State, status.Ready, status.NotReady = api.StateStopping, false, ""
		})
	})
}

// Stop ends the services with everything they started, each one after those
// that need it. It is not an error when a service does not run. The result has
// the services that could not be stopped.
func (s *Supervisor) Stop(ids []string) map[string]error {
	return s.StopUnless(ids, func(string) bool { return false })
}

// StopUnless is Stop, except for the services that somebody still needs. The
// question comes once no start is under way: a later one waits for the stop.
func (s *Supervisor) StopUnless(ids []string, needed func(id string) bool) map[string]error {
	held, release := s.hold(ids)
	defer release()
	return s.stop(held, slices.DeleteFunc(slices.Clone(ids), needed), s.stopped)
}

// StopAll ends every service and refuses to start any after that.
func (s *Supervisor) StopAll() {
	s.mu.Lock()
	s.stopping = true
	ids := slices.Collect(maps.Keys(s.services))
	s.mu.Unlock()
	for id, err := range s.Stop(ids) {
		s.options.Log.Error("cannot stop a service", "service", id, "error", err)
	}
}

// Stopping tells whether StopAll was called.
func (s *Supervisor) Stopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

// hold keeps the other requests away from some services. Every request takes
// them in the same order, so that two of them never wait for each other.
func (s *Supervisor) hold(ids []string) (held map[string]*service, release func()) {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	held = map[string]*service{}
	s.mu.Lock()
	for _, id := range ids {
		if s.services[id] == nil {
			s.services[id] = &service{status: Status{State: api.StateStopped}}
		}
		held[id] = s.services[id]
	}
	s.mu.Unlock()
	for _, id := range ids {
		held[id].action.Lock()
	}
	return held, func() {
		for _, service := range held {
			service.action.Unlock()
		}
	}
}

func (s *Supervisor) start(held map[string]*service, asked, needed []Spec) error {
	if s.Stopping() {
		return ErrStopping
	}
	var lives []*life
	for i, spec := range slices.Concat(asked, needed) {
		if s.runs(held[spec.ID]) {
			continue
		}
		last := s.Status(spec.ID)
		done := last.State == api.StateDone && last.Spec.Command == spec.Command && slices.Equal(last.Spec.Env, spec.Env) &&
			files.Same(last.Spec.Files, spec.Files)
		if i < len(asked) || !spec.Task || !done {
			lives = append(lives, newLife(spec))
		}
	}
	// Every state changes before the first start, so that no service takes the
	// past state of another one for the answer.
	for _, life := range lives {
		held[life.spec.ID].life = life
		s.update(life.spec.ID, func(status *Status) {
			*status = Status{State: api.StateStarting, Spec: life.spec, ExitCode: status.ExitCode}
			if len(life.spec.Needs) > 0 {
				status.State = api.StateWaiting
			}
		})
	}
	for _, life := range lives {
		go s.live(life)
	}
	return nil
}

// runs tells whether a start has nothing to do. A service without a process,
// because it waits for another one or for its automatic restart, is not left
// alone: it gets the new spec, and starts now if it can.
func (s *Supervisor) runs(service *service) bool {
	if service.life == nil {
		return false
	}
	kept := false
	_ = s.until(context.Background(), func() bool {
		switch service.status.State {
		case api.StateStopping: // it ended by itself, and its children follow
			return false
		case api.StateStarting, api.StateSeeding, api.StateRunning:
			kept = true
		default:
			// With mu held, so that it cannot start a process in between.
			service.life.cancel()
		}
		return true
	})
	if kept {
		return true
	}
	_ = service.life.end()
	service.life = nil
	return false
}

// stop ends the lives of some services among the held ones. done is called for
// each one that is over.
func (s *Supervisor) stop(held map[string]*service, ids []string, done func(id string)) map[string]error {
	needs := map[string][]string{}
	for _, id := range ids {
		// The needs that count are those of the start, not of the current file.
		for _, need := range s.Status(id).Spec.Needs {
			if slices.Contains(ids, need.ID) {
				needs[id] = append(needs[id], need.ID)
			}
		}
	}
	// Two services may have started with different versions of the file, which
	// together make a cycle. The order has none, so the waits below end.
	order, _ := graph.Sort(ids, func(id string) []string { return needs[id] })
	over := map[string]chan struct{}{}
	for _, id := range order {
		over[id] = make(chan struct{})
	}

	var all sync.WaitGroup
	var mu sync.Mutex
	failed := map[string]error{}
	for i, id := range order {
		all.Go(func() {
			defer close(over[id])
			for _, later := range order[i+1:] {
				if slices.Contains(needs[later], id) {
					<-over[later]
				}
			}
			service := held[id]
			var err error
			if service.life != nil {
				err = service.life.end()
				service.life = nil
			}
			if err == nil {
				// Without Docker, the container does not run either.
				if _, err = s.removeLeft(id); errors.Is(err, docker.ErrNotRunning) {
					err = nil
				}
			}
			if err != nil {
				s.update(id, func(status *Status) { status.State, status.Error = api.StateFailed, err.Error() })
				mu.Lock()
				defer mu.Unlock()
				failed[id] = err
				return
			}
			done(id)
		})
	}
	all.Wait()
	return failed
}

// stopped shows a service as stopped. It also forgets a past failure, or the
// success of a task: once a person asked for a stop, the service is simply
// stopped. The exit code stays.
func (s *Supervisor) stopped(id string) {
	status := s.Status(id)
	if status.State == api.StateStopped && status.Error == "" {
		return
	}
	s.update(id, func(status *Status) {
		status.State, status.Ready, status.NotReady, status.Error = api.StateStopped, false, "", ""
		status.Seed = SeedStatus{}
		status.Restarts, status.RestartAt = 0, time.Time{}
	})
}

func idsOf(lists ...[]Spec) []string {
	var ids []string
	for _, spec := range slices.Concat(lists...) {
		ids = append(ids, spec.ID)
	}
	return ids
}
