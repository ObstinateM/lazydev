// Package cli is the command line. It only turns arguments into requests for
// the daemon, and answers into text.
package cli

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
)

// app is what the commands share.
type app struct {
	version string
	// file and name come from -f and -w.
	file, name string
	// json is true when the answer must be JSON.
	json bool
	// began is true once the command line was understood.
	began bool
}

// Run executes a command line and returns the exit code, see outcome.go.
func Run(args []string, stdout, stderr io.Writer, version string) int {
	a := &app{version: version}
	root := a.root()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	cmd, err := root.ExecuteContextC(context.Background())
	return a.finish(cmd, err, args)
}

func (a *app) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "lazydev",
		Short: "Run your microservices on your dev machine",
		Long: `Run your microservices on your dev machine.

New to LazyDev, or an agent? Run "lazydev guide": the file, the usual commands, and
how to find out why a service fails.

Without a command, lazydev opens its terminal UI. Press "?" there to see the keys.
Every command takes --json, and then prints one JSON object, also for an error.

Exit codes:
` + exitCodesHelp,
		Version: a.version,
		RunE:    a.openUI,
		// Errors are printed by Run, without the usage text that would hide them.
		SilenceErrors: true,
		SilenceUsage:  true,
		// The hint of the error has them.
		DisableSuggestions: true,
	}
	root.PersistentFlags().StringVarP(&a.file, "file", "f", "", "use this workspace `file`")
	root.PersistentFlags().StringVarP(&a.name, "workspace", "w", "", "use the workspace with this `name`, see lazydev ls")
	root.PersistentFlags().BoolVar(&a.json, "json", false, "print one JSON object, also for an error")
	root.MarkFlagsMutuallyExclusive("file", "workspace")
	root.AddCommand(
		a.upCommand(), a.downCommand(), a.restartCommand(), a.modeCommand(), a.configCommand(), a.presetCommand(),
		a.statusCommand(), a.logsCommand(), a.initCommand(), a.validateCommand(), a.schemaCommand(), a.renderCommand(), a.guideCommand(),
		a.listCommand(), a.forgetCommand(), a.filesCommand(), a.dbCommand(), a.daemonCommand(),
	)
	a.watch(root)
	return root
}

// watch notes when a command begins. What fails before that is a mistake in the
// command line.
func (a *app) watch(command *cobra.Command) {
	if run := command.RunE; run != nil {
		command.RunE = func(cmd *cobra.Command, args []string) error {
			a.began = true
			return run(cmd, args)
		}
	}
	for _, child := range command.Commands() {
		a.watch(child)
	}
}

// connect returns a client for the daemon, which it starts when needed.
func (a *app) connect(ctx context.Context) (*client.Client, error) {
	h, err := home.Resolve()
	if err != nil {
		return nil, err
	}
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c, err := client.Connect(ctx, h, program)
	if public := (*api.Error)(nil); err != nil && !errors.As(err, &public) {
		err = &api.Error{Code: api.CodeDaemonUnavailable, Message: err.Error()}
	}
	return c, err
}

// open connects and opens the workspace that the flags or the folder give.
func (a *app) open(ctx context.Context) (*client.Client, api.Workspace, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, api.Workspace{}, err
	}
	c, err := a.connect(ctx)
	if err != nil {
		return nil, api.Workspace{}, err
	}
	ws, err := c.Open(ctx, api.OpenRequest{Dir: dir, File: a.file, Name: a.name})
	return c, ws, err
}
