package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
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
    type            service, or task for a command that ends
    state           stopped
                    waiting     for what it needs, see missing
                    starting    started and not ready yet, see not_ready
                    running     and ready, except for a task
                    restarting  failed, and starts again at restart_at
                    stopping
                    done        the task succeeded
                    exited      ended by itself with code 0
                    failed      see error and exit_code
    ready           true when the services that need it may start
    not_ready       why it is not ready yet
    depends_on      names, as in the file
    missing         those it needs and that are not ready now
    pid             the process that leads the service, null for an image
    port, command, path
    image           the Docker image, or "" for a command of this machine
    container       the name of the container while it runs
    data            the folders of the container that are kept
    started_at      RFC 3339 dates
    stopped_at
    exit_code       of the last run that ended, 128+n after signal n
    error           why it failed, or could not be stopped
    restarts        automatic ones since the last start that was asked for
    restart_at      when the next one comes`,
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
			printNotes(cmd.OutOrStdout(), ws, true)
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

// describe adds to the state what fits in the table. The longer reasons are
// notes.
func describe(service api.Service) string {
	missing := strings.Join(service.Missing, ", ")
	switch {
	case service.State == api.StateWaiting && missing != "":
		return "waiting for " + missing
	case service.State == api.StateRunning && missing != "":
		return "running without " + missing
	case service.State == api.StateFailed && service.Error == "" && service.ExitCode != nil:
		return fmt.Sprintf("failed (exit code %d)", *service.ExitCode)
	}
	return string(service.State)
}

// printNotes says under the table what is going on with some services. The
// failures are left out for a command that reports them as its own errors.
func printNotes(w io.Writer, ws api.Workspace, failures bool) {
	before := "\n"
	for _, service := range ws.Services {
		note := service.Error
		switch {
		case service.State == api.StateStarting && service.NotReady != "":
			note = "not ready yet, " + service.NotReady
		case service.State == api.StateRestarting && service.RestartAt != nil:
			left := max(0, time.Until(*service.RestartAt)).Round(time.Second)
			note += fmt.Sprintf(", restart %d comes in %s", service.Restarts, left)
		case !failures:
			note = ""
		}
		if note != "" {
			fmt.Fprintf(w, "%s%s: %s\n", before, service.Name, note)
			before = ""
		}
	}
}

func number(value *int) string {
	if value == nil {
		return "-"
	}
	return strconv.Itoa(*value)
}

func uptime(service api.Service) string {
	if (service.PID == nil && service.Container == "") || service.StartedAt == nil {
		return "-"
	}
	return time.Since(*service.StartedAt).Round(time.Second).String()
}
