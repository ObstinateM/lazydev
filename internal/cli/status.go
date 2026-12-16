package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) statusCommand() *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "status [service...]",
		Short: "Show the state of services, all of them by default",
		Long: `Show the state of the named services, or of the whole workspace.

With --json, the answer is one object. Every field is always present, and null
or "" means that there is no value.

  id, name, file    the workspace
  error             why the edited file is invalid; the last valid one is shown
  services          a list, in the order of the file:
    name
    state           stopped, starting, running, stopping, exited (ended by
                    itself with code 0) or failed (another code, or no start)
    pid             the process that leads the service
    port, command, path
    started_at      RFC 3339 dates
    stopped_at
    exit_code       of the last run that ended, 128+n after signal n
    error           why the last start or stop failed`,
		RunE: func(cmd *cobra.Command, services []string) error {
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			if len(services) > 0 {
				if ws, err = c.Workspace(cmd.Context(), ws.ID, services...); err != nil {
					return err
				}
			}
			if asJSON {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				encoder.SetEscapeHTML(false)
				return encoder.Encode(ws)
			}
			if ws.Error != "" {
				fmt.Fprintf(cmd.ErrOrStderr(), "The file is invalid, this is its last valid version:\n%s\n\n", ws.Error)
			}
			if err := printWorkspace(cmd.OutOrStdout(), ws); err != nil {
				return err
			}
			for _, service := range ws.Services {
				if service.Error != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "\n%s: %s\n", service.Name, service.Error)
				}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "print the state as JSON, see above")
	return command
}

func printWorkspace(w io.Writer, ws api.Workspace) error {
	fmt.Fprintf(w, "%s  %s\n\n", ws.Name, ws.File)
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "SERVICE\tSTATE\tPORT\tPID\tUPTIME")
	for _, service := range ws.Services {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n",
			service.Name, describe(service), number(service.Port), number(service.PID), uptime(service))
	}
	return table.Flush()
}

// describe adds the exit code of a service that failed while it ran. The
// longer errors are printed apart, because they would break the table.
func describe(service api.Service) string {
	if service.State == api.StateFailed && service.Error == "" && service.ExitCode != nil {
		return fmt.Sprintf("failed (exit code %d)", *service.ExitCode)
	}
	return string(service.State)
}

func number(value *int) string {
	if value == nil {
		return "-"
	}
	return strconv.Itoa(*value)
}

func uptime(service api.Service) string {
	if service.PID == nil || service.StartedAt == nil {
		return "-"
	}
	return time.Since(*service.StartedAt).Round(time.Second).String()
}
