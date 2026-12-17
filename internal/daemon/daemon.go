// Package daemon is the process that owns the services. It serves the API on a
// Unix socket, and never opens a TCP port: any web page could reach one, and
// the API starts commands.
package daemon

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/docker"
	"github.com/ObstinateM/lazydev/internal/engine"
	"github.com/ObstinateM/lazydev/internal/home"
)

// DefaultStopGrace is how long a service has to end before force is used.
const DefaultStopGrace = 10 * time.Second

// DefaultRestartDelay is the first delay before an automatic restart.
const DefaultRestartDelay = time.Second

// Options configure a daemon.
type Options struct {
	Home home.Home
	// Version and Commit describe the lazydev program, for the clients.
	Version, Commit string
	// ConfigDir is the folder of the personal workspaces. Without it there are
	// none.
	ConfigDir string
	// StopGrace replaces DefaultStopGrace when it is set.
	StopGrace time.Duration
	// RestartDelay replaces DefaultRestartDelay when it is set.
	RestartDelay time.Duration
	// DockerLimit replaces docker.DefaultLimit when it is set.
	DockerLimit time.Duration
	// Log receives the events of the daemon. Without it they are dropped.
	Log *slog.Logger
	// Now replaces time.Now for the sweep of the workspaces whose file is gone.
	Now func() time.Time
}

type server struct {
	engine *engine.Engine
	log    *slog.Logger
	about  api.Daemon
	// stop asks Run to end. It is safe to call it several times.
	stop func()
	// streams ends when the event streams must.
	streams context.Context
}

// Run is the whole life of a daemon. It returns once the context is cancelled,
// or a client asked for the end, and every service is stopped. It returns
// ErrAlreadyRunning when another daemon has the same home.
func Run(ctx context.Context, options Options) error {
	if options.StopGrace == 0 {
		options.StopGrace = DefaultStopGrace
	}
	if options.RestartDelay == 0 {
		options.RestartDelay = DefaultRestartDelay
	}
	if options.DockerLimit == 0 {
		options.DockerLimit = docker.DefaultLimit
	}
	if options.Log == nil {
		options.Log = slog.New(slog.DiscardHandler)
	}
	if err := options.Home.Prepare(); err != nil {
		return err
	}
	unlock, err := lock(options.Home.Lock())
	if err != nil {
		return err
	}
	defer unlock()

	log := options.Log
	log.Info("daemon started", "pid", os.Getpid(), "version", options.Version, "commit", options.Commit, "home", options.Home.Dir)
	e, err := engine.New(engine.Options{
		Home: options.Home, ConfigDir: options.ConfigDir,
		StopGrace: options.StopGrace, RestartDelay: options.RestartDelay,
		DockerLimit: options.DockerLimit, Log: log, Now: options.Now,
	})
	if err != nil {
		return err
	}
	listener, err := listen(options.Home.Socket())
	if err != nil {
		return err
	}

	stopped := make(chan struct{})
	streams, endStreams := context.WithCancel(context.Background())
	defer endStreams()
	s := &server{
		engine:  e,
		log:     log,
		stop:    sync.OnceFunc(func() { close(stopped) }),
		streams: streams,
		about: api.Daemon{
			PID: os.Getpid(), Version: options.Version, Commit: options.Commit, StartedAt: time.Now(),
			Home: options.Home.Dir, ConfigDir: options.ConfigDir,
		},
	}
	web := &http.Server{Handler: s.routes(), ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelError)}
	serving := make(chan error, 1)
	go func() { serving <- web.Serve(listener) }()

	select {
	case <-ctx.Done():
	case <-stopped:
	case err = <-serving:
	}
	log.Info("daemon stopping")
	e.Shutdown()
	endStreams()
	// The answers on their way, such as the one to the stop request, get a
	// moment to leave.
	closing, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if web.Shutdown(closing) != nil {
		web.Close()
	}
	log.Info("daemon stopped")
	return err
}

// listen replaces the socket that a crashed daemon may have left. The caller
// has the lock, so no live daemon uses it.
func listen(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// The folder is private already, this is a second barrier.
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}
