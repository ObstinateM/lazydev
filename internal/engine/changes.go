package engine

import (
	"maps"
	"slices"
	"sync"

	"github.com/ObstinateM/lazydev/internal/api"
)

// changes tells each subscriber which workspaces changed since it last looked.
// Only ids are kept, so a slow client costs nothing and skips straight to the
// current state.
type changes struct {
	mu          sync.Mutex
	subscribers map[*Subscription]bool
}

// Subscription follows the changes of all the workspaces.
type Subscription struct {
	engine *Engine
	wake   chan struct{}

	mu      sync.Mutex
	pending map[string]bool
}

func newChanges() *changes { return &changes{subscribers: map[*Subscription]bool{}} }

func (c *changes) add(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for subscription := range c.subscribers {
		subscription.add(id)
	}
}

// Subscribe starts with every workspace marked as changed, so that a client
// gets the whole state first and misses nothing between the two.
func (e *Engine) Subscribe() *Subscription {
	s := &Subscription{engine: e, wake: make(chan struct{}, 1), pending: map[string]bool{}}
	e.changes.mu.Lock()
	e.changes.subscribers[s] = true
	e.changes.mu.Unlock()
	for _, ws := range e.Workspaces() {
		s.add(ws.ID)
	}
	return s
}

// Close ends the subscription.
func (s *Subscription) Close() {
	s.engine.changes.mu.Lock()
	defer s.engine.changes.mu.Unlock()
	delete(s.engine.changes.subscribers, s)
}

// Wake receives a value when Take has something to return.
func (s *Subscription) Wake() <-chan struct{} { return s.wake }

// Take returns the current state of the workspaces that changed since the
// last call.
func (s *Subscription) Take() []api.Workspace {
	s.mu.Lock()
	ids := slices.Collect(maps.Keys(s.pending))
	clear(s.pending)
	s.mu.Unlock()
	var all []api.Workspace
	for _, id := range ids {
		if ws, err := s.engine.Workspace(id, nil); err == nil {
			all = append(all, ws)
		}
	}
	sortWorkspaces(all)
	return all
}

func (s *Subscription) add(id string) {
	s.mu.Lock()
	s.pending[id] = true
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// serviceChanged marks the workspaces that show a service.
func (e *Engine) serviceChanged(service string) {
	e.mu.Lock()
	var ids []string
	for id, o := range e.opened {
		if o.shows(service) {
			ids = append(ids, id)
		}
	}
	e.mu.Unlock()
	for _, id := range ids {
		e.changes.add(id)
	}
}

func (o *opened) shows(id string) bool {
	for _, service := range slices.Concat(o.definition.Services, o.removed) {
		if service.ID == id {
			return true
		}
	}
	return false
}
