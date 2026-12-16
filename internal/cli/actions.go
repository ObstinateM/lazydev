package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

func (a *app) upCommand() *cobra.Command {
	return a.action(&cobra.Command{
		Use:   "up [service...]",
		Short: "Start services, all of them by default",
		Long: `Start the named services, or the whole workspace. The services keep running
after this command and the terminal end. Those that run already are left alone.

A service gets the variables of this terminal, then those of the workspace
file, which win.`,
	}, (*client.Client).Up)
}

func (a *app) downCommand() *cobra.Command {
	return a.action(&cobra.Command{
		Use:   "down [service...]",
		Short: "Stop services, all of them by default",
		Long: `Stop the named services, or the whole workspace, with every process that they
started. A process that does not end within 10 seconds is killed.`,
	}, (*client.Client).Down)
}

func (a *app) restartCommand() *cobra.Command {
	return a.action(&cobra.Command{
		Use:   "restart [service...]",
		Short: "Stop then start services, all of them by default",
		Long: `Stop then start the named services, or the whole workspace, with the current
content of the workspace file and the current variables of this terminal.
Services that do not run are started.`,
	}, (*client.Client).Restart)
}

type action func(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error)

// action completes a command that acts on services, then shows their state.
func (a *app) action(command *cobra.Command, act action) *cobra.Command {
	command.RunE = func(cmd *cobra.Command, services []string) error {
		c, ws, err := a.open(cmd.Context())
		if err != nil {
			return err
		}
		result, err := act(c, cmd.Context(), ws.ID, services...)
		if err != nil {
			return err
		}
		if err := printWorkspace(cmd.OutOrStdout(), result.Workspace); err != nil {
			return err
		}
		for _, failure := range result.Failures {
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", failure.Service, failure.Message)
		}
		if len(result.Failures) > 0 {
			return errReported
		}
		return nil
	}
	return command
}
