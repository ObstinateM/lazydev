package testkit

import (
	"context"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
)

// StopGrace is how long the daemon of a test waits before it uses force.
const StopGrace = 300 * time.Millisecond

// Daemon runs a daemon inside the test and stops it at the end. With an empty
// folder, the daemon gets a new home.
func Daemon(t testing.TB, dir string) (*client.Client, home.Home) {
	t.Helper()
	if dir == "" {
		dir = Home(t)
	}
	h := home.Home{Dir: dir}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		ended <- daemon.Run(ctx, daemon.Options{Home: h, Version: "test", StopGrace: StopGrace})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("the daemon ended with: %v", err)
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
