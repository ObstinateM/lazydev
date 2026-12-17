package cli

import (
	_ "embed"
	"strings"

	"github.com/spf13/cobra"
)

//go:embed guide.md
var guide string

func (a *app) guideCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "guide",
		Short: "Print a short guide for agents: the file, the commands, examples",
		Long: `Print a short guide, meant for an AI agent that drives LazyDev from the command
line and for anyone new to it: the format of the file with an example of each
feature, the usual commands, how to find out why something fails, and a paragraph
to paste in the AGENTS.md or CLAUDE.md of a project.

With --json, the answer is one object whose field guide has the same text.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			text := strings.Replace(guide, "EXIT_CODES", exitCodesHelp, 1)
			if a.json {
				return writeJSON(cmd.OutOrStdout(), map[string]string{"guide": text})
			}
			_, err := cmd.OutOrStdout().Write([]byte(text))
			return err
		},
	}
}
