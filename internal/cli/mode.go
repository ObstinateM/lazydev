package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
)

func (a *app) modeCommand() *cobra.Command {
	return a.choice(&cobra.Command{
		Use:   "mode [service] [mode]",
		Short: "Choose whether a service runs locally or at a remote address",
		Long: `Choose where a service runs. Its mode is one of:

  local      it runs on this machine
  <remote>   a name under "remotes" of the service: nothing runs here, and the
             other services use that address
  off        nothing runs, and the service has no address

The services that use ${service.url}, ${service.host} or ${service.port} receive
the address that matches the mode.

  lazydev mode                       show the mode of each service
  lazydev mode billing               show the modes that billing can have
  lazydev mode billing integration   choose one
  lazydev mode billing --default     go back to the mode of the workspace file
  lazydev mode --default             go back to it for every service

LazyDev remembers the choice for this workspace, and does not write it in the
file. A service that leaves this machine stops. Those that run and use its
address keep the old one until they restart, and this command names them.

The choice is the one of this workspace. A service of an included file that
another running workspace uses stays local for both. The choice then applies
once the service has stopped, and the command ends with code 1.

A task that would use something remote is skipped, so that a migration never
changes a shared database by accident. "allow_remote: true" in the file lets it
run.`,
	}, "mode", printModes, (*client.Client).SetMode)
}

// choice completes a command that chooses something for a service, such as its
// mode. Without a value, the command shows what can be chosen.
func (a *app) choice(
	command *cobra.Command, what string, show func(w io.Writer, ws api.Workspace, services []string) error,
	set func(c *client.Client, ctx context.Context, id, value string, services ...string) (api.ActionResult, error),
) *cobra.Command {
	byDefault := command.Flags().Bool("default", false, "go back to the "+what+" of the workspace file")
	command.Args = cobra.MaximumNArgs(2)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		if *byDefault && len(args) == 2 {
			return fmt.Errorf("choose the %s %s or --default, not both", what, args[1])
		}
		c, ws, err := a.open(cmd.Context())
		if err != nil {
			return err
		}
		services := args[:min(1, len(args))]
		if len(args) < 2 && !*byDefault {
			if ws, err = c.Workspace(cmd.Context(), ws.ID, services...); err != nil {
				return err
			}
			printInvalid(cmd.ErrOrStderr(), ws)
			return show(cmd.OutOrStdout(), ws, services)
		}
		value := ""
		if !*byDefault {
			value = args[1]
		}
		result, err := set(c, cmd.Context(), ws.ID, value, services...)
		if err != nil {
			return err
		}
		return printResult(cmd, result, len(services) > 0)
	}
	return command
}

func printModes(w io.Writer, ws api.Workspace, _ []string) error {
	printTitle(w, ws)
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "SERVICE\tMODE\tADDRESS\tOTHER MODES")
	for _, service := range ws.Services {
		address := service.URL
		if address == "" {
			address = "-"
		}
		var others []string
		for _, mode := range service.Modes {
			if mode.Name != service.Mode {
				others = append(others, mode.Name)
			}
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", service.Name, service.Mode, address, strings.Join(others, ", "))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	printWarnings(w, ws)
	return nil
}
