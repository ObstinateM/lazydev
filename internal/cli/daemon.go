package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
)

func (a *app) daemonCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "daemon",
		Short: "Manage the background process that owns the services",
		Long: `Manage the background process that owns the services. The other commands start
it when they need it.`,
	}
	command.AddCommand(a.daemonRunCommand(), a.daemonStatusCommand(), a.daemonStopCommand())
	return command
}

func (a *app) daemonRunCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Run the daemon in this terminal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := home.Resolve()
			if err != nil {
				return err
			}
			configDir, err := home.ConfigDir()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			err = daemon.Run(ctx, daemon.Options{
				Home:      h,
				Version:   a.version,
				ConfigDir: configDir,
				Log:       slog.New(slog.NewTextHandler(daemon.LimitLog(cmd.ErrOrStderr(), h.DaemonLog()), nil)),
			})
			if errors.Is(err, daemon.ErrAlreadyRunning) {
				// Two clients may start a daemon at once. The loser has nothing to
				// do, and its client finds the other one.
				fmt.Fprintln(cmd.OutOrStdout(), "The daemon is already running.")
				return nil
			}
			return err
		},
	}
}

func (a *app) daemonStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Tell whether the daemon runs, without starting it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := home.Resolve()
			if err != nil {
				return err
			}
			about, err := client.New(h).Daemon(cmd.Context())
			if client.IsNotRunning(err) {
				fmt.Fprintln(cmd.OutOrStdout(), "The daemon is not running.")
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "The daemon is running, pid %d, version %s, in %s\n", about.PID, about.Version, about.Home)
			return nil
		},
	}
}

func (a *app) daemonStopCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop every service of every workspace, then the daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := home.Resolve()
			if err != nil {
				return err
			}
			err = client.New(h).StopDaemon(cmd.Context())
			if client.IsNotRunning(err) {
				fmt.Fprintln(cmd.OutOrStdout(), "The daemon is not running.")
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "The services and the daemon are stopped.")
			return nil
		},
	}
}
