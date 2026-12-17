package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/client"
)

// errand is something that a tab asked to the daemon: a page or a stream.
// There is one at a time, and the answer of an older one is ignored.
type errand struct {
	// turn changes when the answers on their way are no longer wanted.
	turn int
	// busy is true while a stream is open or an answer is on its way, and
	// cancel ends it.
	busy   bool
	cancel context.CancelFunc
	// err is why the last request failed. Another one goes out after retry.
	err   error
	retry time.Time
}

// stop forgets what is on its way.
func (e *errand) stop() {
	if e.busy {
		e.cancel()
		e.busy = false
		e.turn++
	}
}

// start returns the context of a new request, and a function that tells
// whether its answer is still wanted.
func (e *errand) start(parent context.Context) (ctx context.Context, wanted func() bool) {
	e.stop()
	e.turn++
	e.busy = true
	ctx, e.cancel = context.WithCancel(parent)
	turn := e.turn
	return ctx, func() bool { return turn == e.turn }
}

func (e *errand) failed(err error) {
	e.stop()
	e.err, e.retry = err, time.Now().Add(time.Second)
}

// free tells whether a request may go out now.
func (e *errand) free() bool { return !e.busy && !time.Now().Before(e.retry) }

// fetch runs something once, and gives its answer to use.
func fetch[T any](e *errand, parent context.Context, get func(ctx context.Context) (T, error), use func(m *model, answer T)) tea.Cmd {
	ctx, wanted := e.start(parent)
	return func() tea.Msg {
		answer, err := get(ctx)
		return update(func(m *model) tea.Cmd {
			switch {
			case !wanted():
			case err != nil:
				e.failed(err)
			default:
				e.stop()
				e.err = nil
				use(m, answer)
			}
			return nil
		})
	}
}

// listenTo opens a stream, and gives each of its answers to use until the
// request is stopped.
func listenTo[T any](e *errand, parent context.Context, open func(ctx context.Context) (*client.Stream[T], error), use func(m *model, answer T)) tea.Cmd {
	ctx, wanted := e.start(parent)
	var next func(stream *client.Stream[T]) tea.Cmd
	next = func(stream *client.Stream[T]) tea.Cmd {
		return func() tea.Msg {
			answer, err := stream.Next()
			return update(func(m *model) tea.Cmd {
				switch {
				case !wanted():
					stream.Close()
					return nil
				case err != nil:
					stream.Close()
					e.failed(err)
					return nil
				}
				e.err = nil
				use(m, answer)
				return next(stream)
			})
		}
	}
	return func() tea.Msg {
		stream, err := open(ctx)
		return update(func(*model) tea.Cmd {
			switch {
			case err == nil && wanted():
				return next(stream)
			case err == nil:
				stream.Close()
			case wanted():
				e.failed(err)
			}
			return nil
		})
	}
}
