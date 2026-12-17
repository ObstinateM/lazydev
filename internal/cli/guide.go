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
to paste in the AGENTS.md or CLAUDE.md of a project.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.json {
				return usage("the guide is text, and has no --json")
			}
			_, err := cmd.OutOrStdout().Write([]byte(strings.Replace(guide, "EXIT_CODES", exitCodesHelp, 1)))
			return err
		},
	}
}
