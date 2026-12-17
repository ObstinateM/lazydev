package cli

import (
	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

func (a *app) schemaCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "schema",
		Short: "Print the JSON Schema of the workspace file",
		Long: `Print the JSON Schema of the workspace file, with a description of every key.
It comes from the parser itself, so it matches this version of LazyDev.

Editors with the YAML language server use it through the first line of the file
that "lazydev init" writes:

  # yaml-language-server: $schema=./lazydev.schema.json

To update that file after an upgrade of LazyDev:

  lazydev schema > lazydev.schema.json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			schema, err := workspace.Schema()
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(append(schema, '\n'))
			return err
		},
	}
}
