package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

// quiet is how long a seed may take before the command says what it waits for.
const quiet = 2 * time.Second

func (a *app) dbSeedCommand() *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "seed <name>",
		Short: "Run the seed of one database by hand",
		Long: `Run the seed of one database now, on the data that it has. The database must run.

A seed runs by itself at the first start of a new database. This command is for
the other cases: the data was there before the seed was in the workspace file,
or LazyDev cannot be sure that the data is new. When a seed already succeeded on
this data, the command needs --yes. To start from empty data, use
"lazydev db reset" instead.

The command waits for the end of the seed. If you leave it with ctrl+c, the seed
goes on, and "lazydev logs" shows what it prints. Until its end, the services
that need the database do not start. Those that run already keep running.

A database that is remote or off is refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			name := args[0]
			wait := time.AfterFunc(quiet, func() {
				if a.json {
					return
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "The seed of %s runs. To read what it prints: lazydev logs %[1]s --follow\n", name)
			})
			result, err := c.Seed(cmd.Context(), ws.ID, name, yes)
			wait.Stop()
			if refusal := (*api.Error)(nil); errors.As(err, &refusal) && refusal.Code == api.CodeAlreadySeeded {
				return refuse(refusal.Code, "To run it anyway: "+a.again("db", "seed", name, "--yes"), "%v. Nothing was done.", err)
			}
			if err != nil {
				return err
			}
			if a.json {
				return a.printResult(cmd, result, true)
			}
			if len(result.Failures) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "The seed of %s succeeded.\n", name)
			}
			printFailures(cmd.ErrOrStderr(), result.Failures)
			return tell(cmd, a.verdict(result, true))
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "run it also on data that was already seeded")
	return command
}
