package testkit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
)

// StopGrace is how long the daemon of a test waits before it uses force.
const StopGrace = 300 * time.Millisecond

// RestartDelay is the first delay of the automatic restarts in a test.
const RestartDelay = 10 * time.Millisecond

// logBuffer keeps what a daemon says, for a test that fails.
type logBuffer struct {
	mu      sync.Mutex
	content bytes.Buffer
}

func (b *logBuffer) Write(line []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.Write(line)
}

func (b *logBuffer) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.String()
}

// Daemon runs a daemon inside the test and stops it at the end. With an empty
// folder, the daemon gets a new home. change may adapt its options.
func Daemon(t testing.TB, dir string, change ...func(*daemon.Options)) (*client.Client, home.Home) {
	t.Helper()
	if dir == "" {
		dir = Home(t)
	}
	h := home.Home{Dir: dir}
	var log logBuffer
	options := daemon.Options{
		Home: h, Version: "v1.2.3", StopGrace: StopGrace, RestartDelay: RestartDelay,
		Log: slog.New(slog.NewTextHandler(&log, nil)),
	}
	for _, change := range change {
		change(&options)
	}
	// Cleanups run from the last to the first. This registers the one of the
	// temporary folders now, so that they go away once no service writes there.
	t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		// The daemon that the test just stopped in this folder closes its socket
		// before it releases its lock. A client waits for the end of the process,
		// which here is the one of the test.
		err := daemon.Run(ctx, options)
		for deadline := time.Now().Add(Patience); errors.Is(err, daemon.ErrAlreadyRunning) && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
			err = daemon.Run(ctx, options)
		}
		ended <- err
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("the daemon ended with: %v", err)
		}
		if t.Failed() {
			t.Logf("log of the daemon:\n%s", log.text())
		}
	})

	c := client.New(h)
	WaitFor(t, "the daemon to answer", func() bool {
		select {
		case err := <-ended:
			ended <- nil
			t.Fatalf("the daemon did not start: %v", err)
		default:
		}
		_, err := c.Daemon(t.Context())
		return err == nil
	})
	return c, h
}
