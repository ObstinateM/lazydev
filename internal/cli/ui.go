package cli

import (
	"os"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// openUI is what lazydev does without a command. A script, which has no
// terminal, gets the help instead.
func (a *app) openUI(cmd *cobra.Command, _ []string) error {
	if a.json {
		return usage("--json needs a command")
	}
	if !isTerminal(cmd.InOrStdin()) || !isTerminal(cmd.OutOrStdout()) {
		return cmd.Help()
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	h, err := home.Resolve()
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return tui.Run(cmd.Context(), tui.Options{
		Home: h, Program: program, Version: a.build.Version,
		Workspace: api.OpenRequest{Dir: dir, File: a.file, Name: a.name},
	})
}

// isTerminal takes a reader or a writer.
func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	return ok && term.IsTerminal(file.Fd())
}
