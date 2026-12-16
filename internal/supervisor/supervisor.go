// Package supervisor runs the commands of the services and knows the state of
// each one. It ignores workspaces: it receives complete specs, by service id.
package supervisor

import (
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/output"
)

// ErrStopping is returned for a start that comes after StopAll.
var ErrStopping = errors.New("the daemon is stopping")

// Spec is everything needed to run one service.
type Spec struct {
	// ID is stable between two daemons, and safe as a file name.
	ID string
	// Label is the name shown to a person, such as shop/orders.
	Label string
	// Shell is the prefix that the command runs through, or "".
	Shell   string
	Command string
	Dir     string
	// Inherited comes from the client that asked for the start.
	Inherited api.Environment
	// Env comes from the workspace, and wins over Inherited.
	Env api.Environment
	// Port is the port that must be free before the start, or 0.
	Port int
}

// environment is all that the command receives. The last value of a variable
// is the one that counts.
func (s Spec) environment() api.Environment { return slices.Concat(s.Inherited, s.Env) }

// Options configure a Supervisor.
type Options struct {
	// Records is the folder of the records of running services.
	Records string
	Output  output.Store
	// StopGrace is how long a service has to end before force is used.
	StopGrace time.Duration
	Log       *slog.Logger
	// Changed is called after each change of state, with the id of the service.
	// It must not block.
	Changed func(id string)
}

// Supervisor owns the processes of all the services.
type Supervisor struct {
	options Options
	records records

	mu       sync.Mutex
	services map[string]*service
	stopping bool
}

// New returns a Supervisor. Call Recover before anything else.
func New(options Options) *Supervisor {
	return &Supervisor{
		options:  options,
		records:  records{options.Records},
		services: map[string]*service{},
	}
}

// Start runs a service, unless it runs already.
func (s *Supervisor) Start(spec Spec) error {
	service := s.service(spec.ID)
	service.action.Lock()
	defer service.action.Unlock()
	return s.start(service, spec)
}

// Stop ends a service and everything it started. It is not an error when the
// service does not run.
func (s *Supervisor) Stop(id string) error {
	service := s.service(id)
	service.action.Lock()
	defer service.action.Unlock()
	return s.stop(service)
}

// Restart stops a service if needed, then starts it with this spec.
func (s *Supervisor) Restart(spec Spec) error {
	service := s.service(spec.ID)
	service.action.Lock()
	defer service.action.Unlock()
	if err := s.stop(service); err != nil {
		return err
	}
	return s.start(service, spec)
}

// Status returns the state of a service, which is stopped when it is unknown.
func (s *Supervisor) Status(id string) Status {
	return s.service(id).current()
}

// StopAll ends every service and refuses to start any after that.
func (s *Supervisor) StopAll() {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()

	var all sync.WaitGroup
	for id := range s.snapshot() {
		all.Go(func() {
			if err := s.Stop(id); err != nil {
				s.options.Log.Error("cannot stop a service", "service", id, "error", err)
			}
		})
	}
	all.Wait()
}

func (s *Supervisor) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

func (s *Supervisor) service(id string) *service {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.services[id] == nil {
		s.services[id] = &service{status: Status{State: api.StateStopped}}
	}
	return s.services[id]
}

func (s *Supervisor) snapshot() map[string]*service {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make(map[string]*service, len(s.services))
	for id, service := range s.services {
		copied[id] = service
	}
	return copied
}
