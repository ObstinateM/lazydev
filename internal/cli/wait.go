package cli

import (
	"context"
	"time"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

// defaultTimeout is a little less than what most agents give to a command, so
// that they read why it is not over.
const defaultTimeout = 90 * time.Second

const waitHelp = `With --wait, the command ends once every service is ready, a task has succeeded
and a seed is done. It ends with an error as soon as one of them cannot be ready
any more, and shows its last lines. --timeout says how long to wait, 90s by
default. Nothing stops when the time is over.`

// waiting has the flags of a command that can wait for its services.
type waiting struct {
	wait    bool
	timeout time.Duration
	began   time.Time
}

func (w *waiting) addTo(command *cobra.Command) {
	command.Flags().BoolVar(&w.wait, "wait", false, "wait until the services are ready, or one of them fails")
	command.Flags().DurationVar(&w.timeout, "timeout", defaultTimeout, "wait at most this `time`, such as 30s or 2m. It implies --wait")
}

// begin returns the moment that the daemon gives to the request itself, or nil
// for the usual one. A switch is worth the whole time, because it has several
// steps. After a start, rest does the waiting.
func (w *waiting) begin(cmd *cobra.Command, switches bool) *int {
	w.wait, w.began = w.wait || cmd.Flags().Changed("timeout"), time.Now()
	if !w.wait {
		return nil
	}
	moment := 0
	if switches {
		moment = int(w.timeout.Milliseconds())
	}
	return &moment
}

// rest waits for what an action left under way, and completes its answer.
//
// It does nothing for a command without --wait.
func (w *waiting) rest(ctx context.Context, c *client.Client, result api.ActionResult) (api.ActionResult, error) {
	if w == nil || !w.wait || len(result.Failures) > 0 || result.Overtaken {
		return result, nil
	}
	var names []string
	for _, s := range result.Workspace.Services {
		if s.State.Active() && result.Workspace.Uses(s) {
			names = append(names, s.Name)
		}
	}
	if len(names) == 0 {
		return result, nil
	}
	now, err := c.Await(ctx, result.Workspace.ID, max(0, w.timeout-time.Since(w.began)), names...)
	if err != nil {
		return result, err
	}
	latest := map[string]api.Service{}
	for _, s := range now.Workspace.Services {
		latest[s.Name] = s
	}
	services := result.Workspace.Services
	for i, s := range services {
		if after, found := latest[s.Name]; found {
			services[i] = after
		}
	}
	result.Workspace, result.Failures = now.Workspace, now.Failures
	result.Workspace.Services = services
	return result, nil
}
