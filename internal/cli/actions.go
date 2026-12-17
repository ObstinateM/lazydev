package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

func (a *app) upCommand() *cobra.Command {
	return a.action(&cobra.Command{
		Use:   "up [service...]",
		Short: "Start services, all of them by default",
		Long: `Start the named services with what they need, or the whole workspace. Each one
starts once everything in its depends_on is ready. The services keep running
after this command and the terminal end. Those that run already are left alone.

The command gives the services 2 seconds to be ready or to fail, then shows
where they are. The start goes on in the background: see "lazydev status".

A service gets the variables of this terminal, then those of the workspace
file, which win.`,
	}, (*client.Client).Up)
}

func (a *app) downCommand() *cobra.Command {
	command := a.action(&cobra.Command{
		Use:   "down [service...]",
		Short: "Stop services, all of them by default",
		Long: `Stop the named services, or the whole workspace, with every process that they
started. Each one stops after those that need it. A process that does not end
within 10 seconds is killed.

Only the named services stop. Those that need one of them keep running.

With --all, everything stops in every workspace, from any folder. The daemon
stays.`,
	}, (*client.Client).Down)
	all, one := false, command.RunE
	command.RunE = func(cmd *cobra.Command, services []string) error {
		if all {
			return a.downAll(cmd, services)
		}
		return one(cmd, services)
	}
	command.Flags().BoolVar(&all, "all", false, "stop every workspace")
	return command
}

func (a *app) restartCommand() *cobra.Command {
	return a.action(&cobra.Command{
		Use:   "restart [service...]",
		Short: "Stop then start services, all of them by default",
		Long: `Stop then start the named services, or the whole workspace, with the current
content of the workspace file and the current variables of this terminal.
Services that do not run are started, and so is what the named ones need.`,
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
		return printResult(cmd, result)
	}
	return command
}

// printResult shows where the services are, and what did not work.
func printResult(cmd *cobra.Command, result api.ActionResult) error {
	if err := printWorkspace(cmd.OutOrStdout(), result.Workspace); err != nil {
		return err
	}
	printNotes(cmd.OutOrStdout(), result.Workspace, false)
	printSkipped(cmd.OutOrStdout(), result.Workspace, result.Failures)
	printAdvice(cmd.OutOrStdout(), result.Workspace)
	if slices.ContainsFunc(result.Workspace.Services, func(s api.Service) bool { return s.State.Active() && !s.Ready }) {
		fmt.Fprintln(cmd.OutOrStdout(), "\nThe start goes on in the background, and \"lazydev status\" follows it.")
	}
	for _, failure := range result.Failures {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", failure.Service, failure.Message)
	}
	if len(result.Failures) > 0 {
		return errReported
	}
	return nil
}
