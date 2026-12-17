package client

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
)

// Running is what runs for one workspace, so that a restart of the daemon can
// start it again.
type Running struct {
	Workspace api.WorkspaceRef
	Services  []string
}

// RunningIn returns what runs in a list of workspaces, workspace by workspace. A
// service that runs for several of them is in each.
func RunningIn(all []api.Workspace) []Running {
	var running []Running
	for _, ws := range all {
		var names []string
		for _, service := range ws.Services {
			if service.State.Active() && ws.Uses(service) {
				names = append(names, service.Name)
			}
		}
		if len(names) > 0 {
			running = append(running, Running{api.WorkspaceRef{ID: ws.ID, Name: ws.Name, File: ws.File}, names})
		}
	}
	return running
}

// Restarted tells how the services of one workspace started again.
type Restarted struct {
	Running
	Result api.ActionResult
	// Err is why they could not start again. Result is empty then.
	Err error
}

// Replace stops the daemon of a home with every service, starts the daemon of
// program, then starts again what ran, with the environment of this process.
// A workspace whose file is gone or became invalid is left stopped, and its
// entry says why. The client is the one of the new daemon.
func Replace(ctx context.Context, h home.Home, program string, running []Running) (*Client, []Restarted, error) {
	if err := New(h).StopDaemon(ctx); err != nil && !IsNotRunning(err) {
		return nil, nil, fmt.Errorf("cannot stop the daemon: %w", err)
	}
	c, err := Connect(ctx, h, program)
	if err != nil {
		return nil, nil, err
	}
	var all []Restarted
	for _, r := range running {
		done := Restarted{Running: r}
		done.Result, done.Err = c.startAgain(ctx, r)
		all = append(all, done)
	}
	return c, all, nil
}

func (c *Client) startAgain(ctx context.Context, r Running) (api.ActionResult, error) {
	ws, err := c.Open(ctx, api.OpenRequest{Dir: filepath.Dir(r.Workspace.File), File: r.Workspace.File})
	if err != nil {
		return api.ActionResult{}, err
	}
	// A service that left the file while it ran does not exist for the new
	// daemon, and its name would make it refuse the others.
	names := slices.DeleteFunc(slices.Clone(r.Services), func(name string) bool {
		return !slices.ContainsFunc(ws.Services, func(s api.Service) bool { return s.Name == name })
	})
	if len(names) == 0 {
		return api.ActionResult{Workspace: ws}, nil
	}
	return c.Up(ctx, ws.ID, names...)
}
