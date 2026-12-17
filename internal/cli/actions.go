package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

func (a *app) upCommand() *cobra.Command {
	preset := ""
	command := a.action(&cobra.Command{
		Use:   "up [service...]",
		Short: "Start services, all of them by default",
		Long: `Start the named services with what they need, or the whole workspace. Each one
starts once everything in its depends_on is ready. The services keep running
after this command and the terminal end. Those that run already are left alone.

The command gives the services 2 seconds to be ready or to fail, then shows
where they are. The start goes on in the background: see "lazydev status".

A service gets the variables of this terminal, then those of the workspace
file, which win.

A service of an included file that already runs for another workspace is taken as
it is.

With --preset, the preset applies first, as with "lazydev preset". Without named
services, what is useful with it starts.`,
	}, func(c *client.Client, ctx context.Context, id string, services ...string) (api.ActionResult, error) {
		return c.UpPreset(ctx, id, preset, services...)
	})
	command.Flags().StringVar(&preset, "preset", "", "choose this `preset` first, see lazydev preset")
	command.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("preset") && preset == "" {
			return errors.New("--preset needs a name, see lazydev preset")
		}
		return nil
	}
	return command
}

func (a *app) downCommand() *cobra.Command {
	command := a.action(&cobra.Command{
		Use:   "down [service...]",
		Short: "Stop services, all of them by default",
		Long: `Stop the named services, or the whole workspace, with every process that they
started. Each one stops after those that need it. A process that does not end
within 10 seconds is killed.

Only the named services stop. Those that need one of them keep running.

A service that another running workspace uses keeps running too, and stops with
the last workspace that uses it. The command says which one that is, and ends
with code 1 when it names such a service.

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
Services that do not run are started, and so is what the named ones need.

Without a name, a service that another running workspace uses is left alone.
With its name, it restarts for all of them.`,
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
		return printResult(cmd, result, len(services) > 0)
	}
	return command
}

// printResult shows where the services are, and what did not work. named tells
// that the request was about some services, and not about the workspace.
func printResult(cmd *cobra.Command, result api.ActionResult, named bool) error {
	if err := printWorkspace(cmd.OutOrStdout(), result.Workspace); err != nil {
		return err
	}
	printNotes(cmd.OutOrStdout(), result.Workspace, false)
	printSteps(cmd.OutOrStdout(), result)
	printSkipped(cmd.OutOrStdout(), result.Workspace, result.Failures)
	printShared(cmd.OutOrStdout(), result.Workspace, result.Kept)
	printAdvice(cmd.OutOrStdout(), result.Workspace)
	switch some := result.Workspace.Services; {
	case result.Overtaken:
		fmt.Fprintln(cmd.OutOrStdout(), "\nAnother request came since, and took over what was left.")
	case slices.ContainsFunc(some, func(s api.Service) bool { return s.Next != "" }):
		fmt.Fprintln(cmd.OutOrStdout(), "\nThe switch goes on in the background, and \"lazydev status\" follows it.")
	case slices.ContainsFunc(some, func(s api.Service) bool { return s.State.Active() && !s.Ready && result.Workspace.Uses(s) }):
		fmt.Fprintln(cmd.OutOrStdout(), "\nThe start goes on in the background, and \"lazydev status\" follows it.")
	}
	failures := result.Failures
	for _, service := range result.Replaced {
		failures = append(failures, api.Failure{Service: service, Message: "stopped by another request"})
	}
	return cmp.Or(printFailures(cmd, failures), printKept(cmd, result.Kept, named))
}

// printSteps says under the table what a switch did, in order. What is left to the
// user is told elsewhere when the service shows as outdated.
func printSteps(w io.Writer, result api.ActionResult) {
	before := "\n"
	for _, step := range result.Steps {
		action := string(step.Action)
		if step.Action == api.StepLeft {
			if slices.ContainsFunc(result.Workspace.Services, func(s api.Service) bool { return s.Name == step.Service && len(s.Outdated) > 0 }) {
				continue
			}
			action = "left running"
		}
		fmt.Fprintf(w, "%s%s: %s, %s\n", before, step.Service, action, step.Reason)
		before = ""
	}
}

func printFailures(cmd *cobra.Command, failures []api.Failure) error {
	for _, failure := range failures {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", failure.Service, failure.Message)
	}
	if len(failures) > 0 {
		return errReported
	}
	return nil
}
