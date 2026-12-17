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

func (a *app) configCommand() *cobra.Command {
	return a.choice(&cobra.Command{
		Use:   "config [service] [config]",
		Short: "Choose between the named configs of a service",
		Long: `Choose how a service is set up. Its config is one of:

  default    what the service has in the file, without any config
  <config>   a name under "configs" of the service: it changes command, env,
             files, depends_on or ready, and keeps the rest

  lazydev config                    show the config of each service
  lazydev config orders             show the configs of orders, and what they change
  lazydev config orders debug       choose one
  lazydev config orders --default   go back to the config of the workspace file
  lazydev config --default          go back to it for every service

LazyDev remembers the choice for this workspace, and does not write it in the
file. A service that runs restarts with its new config, once what this one needs
in addition is ready. See "lazydev mode --help" for the whole order. Where a
service runs is another choice: see "lazydev mode".
` + noRestartHelp + `

The choice is the one of this workspace. A service of an included file that
another workspace started keeps the config of that one, until you restart the
service by its name.`,
	}, "config", printConfigs, func(
		c *client.Client, ctx context.Context, id, config string, services []string, options api.SwitchOptions,
	) (api.ActionResult, error) {
		return c.SetConfig(ctx, id, api.ConfigRequest{Services: services, Config: config, SwitchOptions: options})
	})
}

// configName is the config of a service, or "-" when it has nothing to choose.
func configName(service api.Service) string {
	if !service.HasConfigs() {
		return "-"
	}
	return service.Config
}

// printConfigs shows the config of each service, or all those of the only one
// that was asked for.
func printConfigs(w io.Writer, ws api.Workspace, services []string) error {
	printTitle(w, ws)
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	if len(services) == 1 {
		fmt.Fprintln(table, "  CONFIG\tCHANGES")
		for _, config := range ws.Services[0].Configs {
			mark := " "
			if config.Name == ws.Services[0].Config {
				mark = "*"
			}
			fmt.Fprintf(table, "%s %s\t%s\n", mark, config.Name, list(config.Changes))
		}
	} else {
		fmt.Fprintln(table, "SERVICE\tCONFIG\tCHANGES\tOTHER CONFIGS")
		for _, service := range ws.Services {
			var changes, others []string
			for _, config := range service.Configs {
				if config.Name == service.Config {
					changes = config.Changes
				} else {
					others = append(others, config.Name)
				}
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", service.Name, configName(service), list(changes), list(others))
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	printWarnings(w, ws)
	return nil
}

func list(names []string) string {
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ", ")
}
