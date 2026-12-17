package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) dbCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "db",
		Short: "Act on the data of databases",
		Long: `Act on the data of databases: the services that have an image and data in the
workspace file.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	command.AddCommand(a.dbResetCommand(), a.dbSeedCommand(), a.dbListCommand())
	return command
}

func (a *app) dbResetCommand() *cobra.Command {
	var yes bool
	w := &waiting{}
	command := &cobra.Command{
		Use:   "reset <name>",
		Short: "Destroy the data of one database",
		Long: `Destroy the data of one database for good. Nothing else in LazyDev does that:
the data survives "lazydev down", a crash, a reboot and a change of image.

A database that runs is stopped first and started again after, with the tasks
that need it, such as migrations. One that does not run stays stopped, and these
tasks run again at its next start. The other services keep running.

A database with a seed in the workspace file gets it again at its next start.

A database that is remote or off is refused, because LazyDev only reaches the
data of this machine. One that another running workspace uses is refused too,
because it would lose its data: stop it there first.

` + waitHelp + `

With --json, the answer is the object of "lazydev up --help".`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			name := args[0]
			if !yes {
				// The daemon knows whether the name makes sense.
				ws, err := c.Workspace(cmd.Context(), ws.ID, name)
				if err != nil {
					return err
				}
				service := ws.Services[0]
				switch service.Mode {
				case api.ModeLocal:
				case api.ModeOff:
					return usage("%s is off, and LazyDev only empties a database that runs on this machine", name)
				default:
					return usage("%s is remote (%s), and LazyDev only empties a database that runs on this machine", name, service.Mode)
				}
				if len(service.Data) == 0 {
					return usage("%s has no data in the workspace file, so LazyDev keeps nothing that it could empty", name)
				}
				what := " (" + strings.Join(service.Data, ", ") + ")"
				shared := ""
				if len(service.SharedWith) > 0 {
					shared = " It is the same data in " + workspaceNames(service.SharedWith) + "."
				}
				return refuse(api.CodeConfirmation, "To do it: "+a.again("db", "reset", name, "--yes"),
					"This destroys all the data of %s in %s%s, for good.%s Nothing was done.", name, ws.Name, what, shared)
			}
			result, err := c.ResetWith(cmd.Context(), ws.ID, api.ActionRequest{Services: []string{name}, WaitMS: w.begin(cmd, false)})
			if err == nil {
				result, err = w.rest(cmd.Context(), c, result)
			}
			if err != nil {
				return err
			}
			if len(result.Failures) == 0 && !a.json {
				fmt.Fprintf(cmd.OutOrStdout(), "The data of %s is gone.\n\n", name)
			}
			return a.printResult(cmd, result, true)
		},
	}
	w.addTo(command)
	command.Flags().BoolVar(&yes, "yes", false, "destroy the data, without this flag nothing happens")
	return command
}
