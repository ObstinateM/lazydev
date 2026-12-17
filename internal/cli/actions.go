package cli

import (
	"context"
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
		Use:        "up [service...]",
		SuggestFor: []string{"start", "run"},
		Short:      "Start services, all of them by default",
		Long: `Start the named services with what they need, or the whole workspace. Each one
starts once everything in its depends_on is ready. The services keep running
after this command and the terminal end. Those that run already are left alone.

The command gives the services 2 seconds to be ready or to fail, then shows
where they are. The start goes on in the background: see "lazydev status".

` + waitHelp + `

A service gets the variables of this terminal, then those of the workspace
file, which win.

A service of an included file that already runs for another workspace is taken as
it is.

With --preset, the preset applies first, as with "lazydev preset". Without named
services, what is useful with it starts.

` + outcomeHelp,
		Example: `  lazydev up --wait                 start everything, and wait for it
  lazydev up orders --timeout 2m    start orders and what it needs`,
	}, &waiting{}, func(ctx context.Context, c *client.Client, id string, services []string, w *waiting, cmd *cobra.Command) (api.ActionResult, error) {
		return c.UpWith(ctx, id, api.UpRequest{
			ActionRequest: api.ActionRequest{Services: services, WaitMS: w.begin(cmd, preset != "")}, Preset: preset,
		})
	})
	command.Flags().StringVar(&preset, "preset", "", "choose this `preset` first, see lazydev preset")
	command.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("preset") && preset == "" {
			return usage("--preset needs a name, see lazydev preset")
		}
		return nil
	}
	return command
}

func (a *app) downCommand() *cobra.Command {
	command := a.action(&cobra.Command{
		Use:        "down [service...]",
		SuggestFor: []string{"stop", "kill"},
		Short:      "Stop services, all of them by default",
		Long: `Stop the named services, or the whole workspace, with every process that they
started. Each one stops after those that need it. A process that does not end
within 10 seconds is killed.

Only the named services stop. Those that need one of them keep running.

A service that another running workspace uses keeps running too, and stops with
the last workspace that uses it. The command says which one that is, and ends
with code 6 when it names such a service.

With --all, everything stops in every workspace, from any folder. The daemon
stays.

With --json, the answer is the object of "lazydev up --help".`,
	}, nil, func(ctx context.Context, c *client.Client, id string, services []string, _ *waiting, _ *cobra.Command) (api.ActionResult, error) {
		return c.Down(ctx, id, services...)
	})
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
With its name, it restarts for all of them.

` + waitHelp + `

With --json, the answer is the object of "lazydev up --help".`,
	}, &waiting{}, func(ctx context.Context, c *client.Client, id string, services []string, w *waiting, cmd *cobra.Command) (api.ActionResult, error) {
		return c.RestartWith(ctx, id, api.ActionRequest{Services: services, WaitMS: w.begin(cmd, false)})
	})
}

// action asks the daemon for something about services. w says how long it waits.
type action func(
	ctx context.Context, c *client.Client, id string, services []string, w *waiting, cmd *cobra.Command,
) (api.ActionResult, error)

// action completes a command that acts on services, then shows their state. w is
// nil when there is nothing to wait for.
func (a *app) action(command *cobra.Command, w *waiting, act action) *cobra.Command {
	if w != nil {
		w.addTo(command)
	}
	command.RunE = func(cmd *cobra.Command, services []string) error {
		c, ws, err := a.open(cmd.Context())
		if err != nil {
			return err
		}
		result, err := act(cmd.Context(), c, ws.ID, services, w, cmd)
		if err == nil {
			result, err = w.rest(cmd.Context(), c, result)
		}
		if err != nil {
			return err
		}
		return a.printResult(cmd, result, len(services) > 0)
	}
	return command
}

// printResult shows where the services are, and what did not work. named tells
// that the request was about some services, and not about the workspace.
func (a *app) printResult(cmd *cobra.Command, result api.ActionResult, named bool) error {
	for _, service := range result.Replaced {
		result.Failures = append(result.Failures, api.Failure{Service: service, Code: api.FailureFailed, Message: "stopped by another request", Logs: []string{}})
	}
	failure := a.verdict(result, named)
	if a.json {
		if err := writeJSON(cmd.OutOrStdout(), newOutcome(result, failure)); err != nil || failure == nil {
			return err
		}
		return told{exitCode(failure.Code)}
	}
	if err := printWorkspace(cmd.OutOrStdout(), result.Workspace); err != nil {
		return err
	}
	// The failures come with their own lines.
	others := result.Workspace
	others.Services = slices.DeleteFunc(slices.Clone(others.Services), func(s api.Service) bool {
		return slices.ContainsFunc(result.Failures, func(f api.Failure) bool { return f.Service == s.Name })
	})
	printNotes(cmd.OutOrStdout(), others, false)
	printSteps(cmd.OutOrStdout(), result)
	printSkipped(cmd.OutOrStdout(), result.Workspace, result.Failures)
	printShared(cmd.OutOrStdout(), result.Workspace, result.Kept)
	printAdvice(cmd.OutOrStdout(), result.Workspace, true)
	switch some := result.Workspace.Services; {
	case failure != nil && failure.Code == api.CodeTimeout: // its hint says it
	case result.Overtaken:
		fmt.Fprintln(cmd.OutOrStdout(), "\nAnother request came since, and took over what was left.")
	case slices.ContainsFunc(some, func(s api.Service) bool { return s.Next != "" }):
		fmt.Fprintln(cmd.OutOrStdout(), "\nThe switch goes on in the background, and \"lazydev status\" follows it.")
	case slices.ContainsFunc(some, func(s api.Service) bool { return s.State.Active() && !s.Ready && result.Workspace.Uses(s) }):
		fmt.Fprintln(cmd.OutOrStdout(), "\nThe start goes on in the background, and \"lazydev status\" follows it.")
	}
	printFailures(cmd.ErrOrStderr(), result.Failures)
	printKept(cmd, result.Kept, named)
	return tell(cmd, failure)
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
