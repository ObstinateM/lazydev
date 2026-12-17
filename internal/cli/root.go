// Package cli is the command line. It only turns arguments into requests for
// the daemon, and answers into text.
package cli

import (
	"context"
	"errors"
	"fmt"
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
}

// errReported makes the exit code 1 without another message.
var errReported = errors.New("already reported")

// Run executes a command line and returns the exit code: 0 when everything
// that was asked is done, 1 otherwise.
func Run(args []string, stdout, stderr io.Writer, version string) int {
	root := newRoot(version)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(context.Background())
	if err == nil {
		return 0
	}
	if !errors.Is(err, errReported) {
		fmt.Fprintln(stderr, err)
	}
	return 1
}

func newRoot(version string) *cobra.Command {
	a := &app{version: version}
	root := &cobra.Command{
		Use:   "lazydev",
		Short: "Run your microservices on your dev machine",
		Long: `Run your microservices on your dev machine.

Without a command, lazydev opens its terminal UI. Press "?" there to see the keys.`,
		Version: version,
		RunE:    a.openUI,
		// Errors are printed by Run, without the usage text that would hide them.
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.PersistentFlags().StringVarP(&a.file, "file", "f", "", "use this workspace `file`")
	root.PersistentFlags().StringVarP(&a.name, "workspace", "w", "", "use the workspace with this `name`, see lazydev ls")
	root.MarkFlagsMutuallyExclusive("file", "workspace")
	root.AddCommand(
		a.upCommand(), a.downCommand(), a.restartCommand(), a.modeCommand(), a.configCommand(), a.presetCommand(),
		a.statusCommand(), a.logsCommand(),
		a.listCommand(), a.forgetCommand(), a.filesCommand(), a.dbCommand(), a.daemonCommand(),
	)
	return root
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
	return client.Connect(ctx, h, program)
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
