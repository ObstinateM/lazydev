package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) modeCommand() *cobra.Command {
	var byDefault bool
	command := &cobra.Command{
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

A task that would use something remote is skipped, so that a migration never
changes a shared database by accident. "allow_remote: true" in the file lets it
run.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if byDefault && len(args) == 2 {
				return fmt.Errorf("choose the mode %s or --default, not both", args[1])
			}
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			services := args[:min(1, len(args))]
			if len(args) < 2 && !byDefault {
				if ws, err = c.Workspace(cmd.Context(), ws.ID, services...); err != nil {
					return err
				}
				printInvalid(cmd.ErrOrStderr(), ws)
				return printModes(cmd.OutOrStdout(), ws)
			}
			mode := ""
			if !byDefault {
				mode = args[1]
			}
			result, err := c.SetMode(cmd.Context(), ws.ID, mode, services...)
			if err != nil {
				return err
			}
			return printResult(cmd, result)
		},
	}
	command.Flags().BoolVar(&byDefault, "default", false, "go back to the mode of the workspace file")
	return command
}

func printModes(w io.Writer, ws api.Workspace) error {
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
