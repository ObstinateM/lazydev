package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) dbListCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the Docker volumes that keep the data of databases",
		Long: `List the Docker volumes that keep the data of databases, in every workspace,
with the file that defines each database.

LazyDev never removes data by itself. When the file of a workspace is gone,
LazyDev removes its logs and its choices 30 days after its last use, and its
volumes stay: this command shows them, with the docker command that removes them.

With --json, the answer is a list of objects: name, service as workspace/service,
path, the folder that it keeps, file, and gone, true when that file is gone.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			volumes, err := c.Volumes(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if a.json {
				return writeJSON(out, volumes)
			}
			if len(volumes) == 0 {
				fmt.Fprintln(out, "No database keeps data in Docker.")
				return nil
			}
			table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			fmt.Fprintln(table, "DATABASE\tFOLDER\tVOLUME\tFILE")
			var gone []string
			for _, volume := range volumes {
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", volume.Service, volume.Path, volume.Name, fileState(volume))
				if volume.Gone {
					gone = append(gone, volume.Name)
				}
			}
			table.Flush()
			if len(gone) > 0 {
				fmt.Fprintln(out, "\nThe file of some databases is gone. Their data stays until you remove it, for good, with:")
				fmt.Fprintln(out, "  docker volume rm "+strings.Join(gone, " "))
			}
			return nil
		},
	}
}

// fileState shows the file that defines a database, and whether it is gone.
func fileState(volume api.Volume) string {
	switch {
	case volume.File == "":
		return "unknown"
	case volume.Gone:
		return "gone: " + volume.File
	}
	return volume.File
}
