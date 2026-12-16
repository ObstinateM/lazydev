package client

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/process"
)

const (
	// startLimit covers the cleanup of services that resist after a crash.
	startLimit = 30 * time.Second
	// firstPause is the delay between two attempts to connect. It grows up to
	// maxPause.
	firstPause = 10 * time.Millisecond
	maxPause   = 500 * time.Millisecond
)

// IsNotRunning tells whether a request failed because no daemon runs.
func IsNotRunning(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

// Connect returns a client for the daemon of this home, and starts the daemon
// when none runs. program is the path of lazydev.
func Connect(ctx context.Context, h home.Home, program string) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, startLimit)
	defer cancel()

	c := New(h)
	var started *launch
	for pause := firstPause; ; pause = min(2*pause, maxPause) {
		_, err := c.Daemon(ctx)
		if err == nil {
			return c, nil
		}
		if ctx.Err() == nil && !IsNotRunning(err) {
			return nil, err
		}
		// A daemon that ends without an error lost the race against another
		// one. That one may be about to leave, so the next turn tries again.
		if started == nil || started.ended() {
			if started != nil && started.err != nil {
				return nil, started.err
			}
			if started, err = start(h, program); err != nil {
				return nil, fmt.Errorf("cannot start the daemon: %w", err)
			}
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, fmt.Errorf("the daemon did not answer within %s, see %s", startLimit, h.DaemonLog())
		}
	}
}

// launch is a daemon started by this client.
type launch struct {
	done chan struct{}
	// err is written before done is closed.
	err error
}

func (l *launch) ended() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// start runs the daemon in a session of its own, with nothing that ties it to
// the terminal, the folder or the open files of this client.
func start(h home.Home, program string) (*launch, error) {
	if err := h.Prepare(); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(h.DaemonLog(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	before, err := log.Stat()
	if err != nil {
		return nil, err
	}
	// Files that this client inherited would stay open as long as the daemon
	// lives, and a script that waits for their end would hang.
	for descriptor := 3; descriptor < 256; descriptor++ {
		syscall.CloseOnExec(descriptor)
	}

	cmd := exec.Command(program, "daemon", "run")
	cmd.Dir = h.Dir
	cmd.Env = os.Environ()
	if os.Getenv(home.Variable) != "" {
		cmd.Env = append(cmd.Env, home.Variable+"="+h.Dir)
	}
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	l := &launch{done: make(chan struct{})}
	go func() {
		defer close(l.done)
		if err := cmd.Wait(); err != nil {
			l.err = fmt.Errorf("the daemon did not start (%w): %s", err, tail(h.DaemonLog(), before.Size()))
		}
	}()
	return l, nil
}

// tail returns the last lines written to a file after an offset.
func tail(path string, offset int64) string {
	const count = 5
	content, _ := os.ReadFile(path)
	if offset > int64(len(content)) {
		offset = 0
	}
	lines := strings.Split(strings.TrimSpace(string(content[offset:])), "\n")
	return strings.Join(slices.Clip(lines[max(0, len(lines)-count):]), "\n")
}

// StopDaemon stops every service and the daemon, and returns once its process
// is gone.
func (c *Client) StopDaemon(ctx context.Context) error {
	daemon, err := c.Daemon(ctx)
	if err != nil {
		return err
	}
	identity, err := process.Identify(daemon.PID)
	// Some tests run the daemon inside their own process.
	separate := err == nil && daemon.PID != os.Getpid()
	if _, err := call[api.Daemon](ctx, c, http.MethodPost, "/v1/daemon/stop", nil); err != nil {
		return err
	}
	for {
		_, err := c.Daemon(ctx)
		if IsNotRunning(err) && !(separate && identity.Alive()) {
			return nil
		}
		select {
		case <-time.After(firstPause):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
