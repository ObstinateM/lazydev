// Package ready finds out when something that was started can be used.
package ready

import (
	"context"
	"time"
)

const (
	// firstPause is the delay between two tries. It grows up to maxPause.
	firstPause = 50 * time.Millisecond
	maxPause   = 500 * time.Millisecond
	// tryLimit is how long one try may take.
	tryLimit = 10 * time.Second
)

// Check is one way to know that one run of a service is ready. A Check that is
// also an io.Writer receives the output of the run.
type Check interface {
	// Try looks once. It returns nil when the service is ready, and otherwise
	// why it is not, such as "port 3001 does not answer".
	Try(ctx context.Context) error
}

// Func is a Check made of one function.
type Func func(ctx context.Context) error

func (f Func) Try(ctx context.Context) error { return f(ctx) }

// Wait tries until the check succeeds. It gives each reason to report, and
// returns the last one when the context ends first.
func Wait(ctx context.Context, check Check, report func(why error)) error {
	var why error
	for pause := firstPause; ; pause = min(pause*3/2, maxPause) {
		attempt, cancel := context.WithTimeout(ctx, tryLimit)
		err := check.Try(attempt)
		cancel()
		if err == nil {
			return nil
		}
		// A try that was cut short says less than the one before it.
		if why == nil || ctx.Err() == nil {
			why = err
			report(why)
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return why
		}
	}
}
