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

	// order is the last one that Take gave, nil before the first.
	order []string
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
	e.Refresh()
	s := &Subscription{engine: e, wake: make(chan struct{}, 1), pending: map[string]bool{}}
	e.changes.mu.Lock()
	e.changes.subscribers[s] = true
	e.changes.mu.Unlock()
	for _, id := range e.order() {
		s.add(id)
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

// Take returns the current state of the workspaces of the list that changed
// since the last call, and the ids of the whole list if that is another one.
// Only one goroutine may call it.
func (s *Subscription) Take() (changed []api.Workspace, order []string, reordered bool) {
	s.mu.Lock()
	pending := maps.Clone(s.pending)
	clear(s.pending)
	s.mu.Unlock()
	order = s.engine.order()
	for _, id := range order {
		if !pending[id] && slices.Contains(s.order, id) {
			continue
		}
		if ws, err := s.engine.Workspace(id, nil); err == nil {
			changed = append(changed, ws)
		}
	}
	reordered = s.order == nil || !slices.Equal(s.order, order)
	s.order = order
	return changed, order, reordered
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

// serviceChanged marks the workspaces that show a service, or another one that
// writes the same files: each of them tells what the other one does.
func (e *Engine) serviceChanged(service string) {
	services := append(e.files.Sharing(service), service)
	e.mu.Lock()
	var ids []string
	for id, o := range e.opened {
		if slices.ContainsFunc(services, o.shows) {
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
