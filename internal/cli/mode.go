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
file. When services run, it brings the choice to them, in this order:

  1. What becomes necessary starts. Nothing else moves until it is ready.
  2. The services that would receive something else restart, in the order of
     their needs. No other service does. When something of step 1 fails, those
     that need it keep running with their old configuration.
  3. What left this machine stops, and so does what only ran because something
     needed it, when nothing does any more.

A service with "on_change: none" in the file does not restart: its files are
written while it runs, and the command says what still needs a restart. So does an
image without "data", because a restart would lose what it holds.

The command gives all this 2 seconds, then shows where the services are. The rest
goes on in the background. When another choice comes meanwhile, the last one wins.
` + noRestartHelp + `

The choice is the one of this workspace. A service of an included file that
another running workspace uses stays local for both. The choice then applies
once the service has stopped, and the command ends with code 6.

A task that would use something remote is skipped, so that a migration never
changes a shared database by accident. "allow_remote: true" in the file lets it
run.`,
	}, "mode", printModes, func(
		c *client.Client, ctx context.Context, id, mode string, services []string, options api.SwitchOptions,
	) (api.ActionResult, error) {
		return c.SetMode(ctx, id, api.ModeRequest{Services: services, Mode: mode, SwitchOptions: options})
	})
}

const noRestartHelp = `
With --no-restart, only the choice changes: what leaves this machine stops, and
the rest keeps running as it is. The same command without it applies the choice
later, and so does "lazydev restart" with the name of a service.

With --wait, the command ends once the switch is over and the services are ready,
or one of them fails. --timeout says how long to wait, 90s by default.

With --json and a choice, the answer is the object of "lazydev up --help".`

func addNoRestart(command *cobra.Command, options *api.SwitchOptions) {
	command.Flags().BoolVar(&options.NoRestart, "no-restart", false, "remember the choice, and restart nothing")
}

// choice completes a command that chooses something for a service, such as its
// mode. Without a value, the command shows what can be chosen.
func (a *app) choice(
	command *cobra.Command, what string, show func(w io.Writer, ws api.Workspace, services []string) error,
	set func(c *client.Client, ctx context.Context, id, value string, services []string, options api.SwitchOptions) (api.ActionResult, error),
) *cobra.Command {
	var options api.SwitchOptions
	addNoRestart(command, &options)
	w := &waiting{}
	w.addTo(command)
	byDefault := command.Flags().Bool("default", false, "go back to the "+what+" of the workspace file")
	command.Args = cobra.MaximumNArgs(2)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		if *byDefault && len(args) == 2 {
			return usage("choose the %s %s or --default, not both", what, args[1])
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
			if a.json {
				return writeJSON(cmd.OutOrStdout(), choicesOf(ws))
			}
			printInvalid(cmd.ErrOrStderr(), ws)
			return show(cmd.OutOrStdout(), ws, services)
		}
		value := ""
		if !*byDefault {
			value = args[1]
		}
		options.WaitMS = w.begin(cmd, true)
		result, err := set(c, cmd.Context(), ws.ID, value, services, options)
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

// choicesOf is what --json prints when nothing is chosen, for modes and configs.
func choicesOf(ws api.Workspace) any {
	type choice struct {
		Name          string            `json:"name"`
		Mode          string            `json:"mode"`
		DefaultMode   string            `json:"default_mode"`
		Modes         []api.Mode        `json:"modes"`
		Config        string            `json:"config"`
		DefaultConfig string            `json:"default_config"`
		Configs       []api.NamedConfig `json:"configs"`
	}
	answer := struct {
		Workspace string   `json:"workspace"`
		Services  []choice `json:"services"`
	}{ws.Name, []choice{}}
	for _, s := range ws.Services {
		answer.Services = append(answer.Services, choice{s.Name, s.Mode, s.DefaultMode, s.Modes, s.Config, s.DefaultConfig, s.Configs})
	}
	return answer
}
