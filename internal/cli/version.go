package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/version"
)

func (a *app) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version of lazydev, and of the daemon that runs",
		Long: `Print the version and the commit of this lazydev, and the version of the daemon
when one runs. It does not start the daemon.

The daemon keeps its version until it stops. After an update of lazydev, the
commands offer to replace it, and "lazydev daemon restart" does it.

With --json, the answer is one object: version, commit, modified, go, platform,
and daemon, which is null or has version, commit, pid and order. order says how
the daemon stands to this lazydev: same, older, newer, or other when one of the
two is not a version number.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := home.Resolve()
			if err != nil {
				return err
			}
			about, err := client.New(h).Daemon(cmd.Context())
			stopped := client.IsNotRunning(err)
			if err != nil && !stopped {
				return err
			}
			order := version.Compare(about.Version, a.build.Version)
			out := cmd.OutOrStdout()
			if a.json {
				type daemonVersion struct {
					Version string `json:"version"`
					Commit  string `json:"commit"`
					PID     int    `json:"pid"`
					Order   string `json:"order"`
				}
				answer := struct {
					Version  string         `json:"version"`
					Commit   string         `json:"commit"`
					Modified bool           `json:"modified"`
					Go       string         `json:"go"`
					Platform string         `json:"platform"`
					Daemon   *daemonVersion `json:"daemon"`
				}{a.build.Version, a.build.Commit, a.build.Modified, a.build.Go, a.build.Platform, nil}
				if !stopped {
					answer.Daemon = &daemonVersion{about.Version, about.Commit, about.PID, order.String()}
				}
				return writeJSON(out, answer)
			}
			fmt.Fprintf(out, "lazydev %s\ncommit  %s\nbuilt   with %s for %s\n",
				a.build.Version, a.build.ShortCommit(), a.build.Go, a.build.Platform)
			if stopped {
				fmt.Fprintln(out, "daemon  not running")
				return nil
			}
			fmt.Fprintf(out, "daemon  %s, pid %d", about.Version, about.PID)
			switch order {
			case version.Same:
				fmt.Fprintln(out)
			case version.Newer:
				fmt.Fprintln(out, ", newer than this lazydev")
			default:
				fmt.Fprintln(out, ", \"lazydev daemon restart\" replaces it with this version")
			}
			return nil
		},
	}
}

// difference says how the version of the daemon differs from this one, or ""
// when it is the same.
func (a *app) difference(about api.Daemon) (version.Order, string) {
	order := version.Compare(about.Version, a.build.Version)
	switch order {
	case version.Older:
		return order, fmt.Sprintf("The daemon runs %s, older than this lazydev %s.", about.Version, a.build.Version)
	case version.Newer:
		return order, fmt.Sprintf("The daemon runs %s, newer than this lazydev %s.", about.Version, a.build.Version)
	case version.Other:
		return order, fmt.Sprintf("The daemon runs %s, and this lazydev is %s.", about.Version, a.build.Version)
	}
	return order, ""
}

// upToDate checks the version of the daemon that a client reached. A daemon
// that is not older is kept, and so is one that runs services, unless the person
// agrees to restart them. A script is never asked: it reads how to do it. With
// --json, nothing is said, since the standard error stays empty: version --json
// tells. The answer is the client of the daemon to use.
func (a *app) upToDate(ctx context.Context, c *client.Client, h home.Home, program string) *client.Client {
	about := c.Reached()
	order, said := a.difference(about)
	switch {
	case order == version.Same, a.json:
		return c
	case order == version.Newer:
		fmt.Fprintln(a.stderr, said+` This command goes on with it. "lazydev daemon restart" would replace it with this older version.`)
		return c
	}
	all, err := c.Workspaces(ctx)
	if err != nil {
		return c
	}
	running := client.RunningIn(all)
	switch {
	case !a.interactive():
		advice := ""
		if len(running) > 0 {
			advice = " It stops " + stopping(running) + ", then starts them again."
		}
		fmt.Fprintln(a.stderr, said+" This command goes on with it.\nTo replace it, run \"lazydev daemon restart --yes\"."+advice)
		return c
	case len(running) > 0 && a.declined(h, about):
		fmt.Fprintln(a.stderr, said+` To replace it: lazydev daemon restart`)
		return c
	case len(running) > 0:
		fmt.Fprintln(a.stderr, said)
		if !a.confirm(running) {
			a.decline(h, about)
			fmt.Fprint(a.stderr, "It keeps running. \"lazydev daemon restart\" replaces it later.\n\n")
			return c
		}
	default:
		fmt.Fprintln(a.stderr, said+" Nothing runs, so it is replaced now.")
	}
	fresh, restarted, err := a.replace(ctx, h, program, running)
	if err != nil {
		fmt.Fprintln(a.stderr, err)
		return c
	}
	a.printRestarted(a.stderr, fresh, restarted)
	fmt.Fprintln(a.stderr)
	return fresh
}

func (a *app) daemonRestartCommand() *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "restart",
		Short: "Replace the daemon with the one of this lazydev",
		Long: `Stop the daemon with every service, start the daemon of this lazydev, then
start again the services that ran. They get the variables of this terminal.

The daemon keeps its version until it stops, so this is the way to use a new
version of lazydev. When services run, it asks first, and a script without a
terminal needs --yes.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := home.Resolve()
			if err != nil {
				return err
			}
			program, err := os.Executable()
			if err != nil {
				return err
			}
			c := client.New(h)
			about, err := c.Daemon(cmd.Context())
			var running []client.Running
			switch {
			case client.IsNotRunning(err):
			case err != nil:
				return err
			default:
				all, err := c.Workspaces(cmd.Context())
				if err != nil {
					return err
				}
				running = client.RunningIn(all)
			}
			if len(running) > 0 && !yes {
				if !a.interactive() {
					return refuse(api.CodeConfirmation, "Nothing was done: add --yes to do it.",
						"Restarting the daemon stops %s, then starts them again.", stopping(running))
				}
				if _, said := a.difference(about); said != "" {
					fmt.Fprintln(a.stderr, said)
				}
				if !a.confirm(running) {
					return refuse(api.CodeConfirmation, "", "Nothing was done.")
				}
			}
			fresh, restarted, err := a.replace(cmd.Context(), h, program, running)
			if err != nil {
				return err
			}
			failure := restartFailure(restarted)
			if a.json {
				if err := writeJSON(cmd.OutOrStdout(), restartAnswer(fresh, restarted, failure)); err != nil || failure == nil {
					return err
				}
				return told{exitCode(failure.Code)}
			}
			a.printRestarted(cmd.OutOrStdout(), fresh, restarted)
			if failure != nil {
				return told{exitCode(failure.Code)}
			}
			return nil
		},
	}
	command.Flags().BoolVarP(&yes, "yes", "y", false, "restart the services without a question")
	return command
}

// replace restarts the daemon with the version of this lazydev, and starts
// again what ran.
func (a *app) replace(ctx context.Context, h home.Home, program string, running []client.Running) (*client.Client, []client.Restarted, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c, restarted, err := client.Replace(ctx, h, program, running)
	if err != nil {
		return nil, nil, &api.Error{Code: api.CodeDaemonUnavailable, Message: err.Error()}
	}
	return c, restarted, nil
}

// printRestarted tells where the daemon is, and how the services started again.
// The failures already went to the standard error.
func (a *app) printRestarted(w io.Writer, c *client.Client, restarted []client.Restarted) {
	fmt.Fprintf(w, "The daemon runs %s now.\n", c.Reached().Version)
	for _, r := range restarted {
		switch {
		case r.Err != nil:
			fmt.Fprintf(a.stderr, "%s did not start again: %v\n", r.Workspace.Name, r.Err)
		case len(r.Result.Failures) > 0:
			for _, failure := range r.Result.Failures {
				fmt.Fprintf(a.stderr, "%s did not start again in %s: %s\n", failure.Service, r.Workspace.Name, failure.Message)
			}
		default:
			fmt.Fprintf(w, "%s in %s started again.\n", strings.Join(r.Services, ", "), r.Workspace.Name)
		}
	}
}

// restartFailure is the error of a restart after which some services did not
// start again, or nil.
func restartFailure(restarted []client.Restarted) *api.Error {
	var failed []string
	for _, r := range restarted {
		if r.Err != nil {
			failed = append(failed, r.Workspace.Name)
		}
		for _, failure := range r.Result.Failures {
			failed = append(failed, r.Workspace.Name+"/"+failure.Service)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return &api.Error{
		Code: api.CodeServiceFailed, Message: "did not start again: " + strings.Join(failed, ", "),
		Hint: "To see why: lazydev status",
	}
}

// restartAnswer is the answer of daemon restart with --json.
func restartAnswer(c *client.Client, restarted []client.Restarted, failure *api.Error) any {
	type workspaceAgain struct {
		Workspace string        `json:"workspace"`
		Services  []string      `json:"services"`
		Failures  []api.Failure `json:"failures"`
		Error     *api.Error    `json:"error"`
	}
	all := []workspaceAgain{}
	for _, r := range restarted {
		again := workspaceAgain{Workspace: r.Workspace.Name, Services: r.Services, Failures: append([]api.Failure{}, r.Result.Failures...)}
		if r.Err != nil {
			again.Error = &api.Error{Code: api.CodeServiceFailed, Message: r.Err.Error()}
			if public := (*api.Error)(nil); errors.As(r.Err, &public) {
				again.Error = public
			}
		}
		all = append(all, again)
	}
	return struct {
		Daemon    api.Daemon       `json:"daemon"`
		Restarted []workspaceAgain `json:"restarted"`
		Error     *api.Error       `json:"error"`
	}{c.Reached(), all, failure}
}

// stopping names what a restart would stop: orders, web in shop; front in blog.
func stopping(running []client.Running) string {
	var parts []string
	for _, r := range running {
		parts = append(parts, strings.Join(r.Services, ", ")+" in "+r.Workspace.Name)
	}
	return strings.Join(parts, "; ")
}

// confirm asks whether the services may stop with the daemon.
func (a *app) confirm(running []client.Running) bool {
	fmt.Fprintln(a.stderr, "Restarting it stops these services, then starts them again with the variables of this terminal:")
	table := tabwriter.NewWriter(a.stderr, 0, 0, 3, ' ', 0)
	for _, r := range running {
		fmt.Fprintf(table, "  %s\t%s\n", r.Workspace.Name, strings.Join(r.Services, ", "))
	}
	table.Flush()
	fmt.Fprint(a.stderr, "Restart the daemon now? [y/N] ")
	answer, _ := bufio.NewReader(a.stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true
	}
	return false
}

// interactive tells whether a person can answer a question.
func (a *app) interactive() bool { return isTerminal(a.stdin) && isTerminal(a.stderr) }

// The answer no is remembered for the daemon that runs, so that the next
// commands only remind it in one line.

func (a *app) declined(h home.Home, about api.Daemon) bool {
	content, err := os.ReadFile(h.Declined())
	return err == nil && strings.TrimSpace(string(content)) == daemonMark(about)
}

func (a *app) decline(h home.Home, about api.Daemon) {
	_ = os.WriteFile(h.Declined(), []byte(daemonMark(about)+"\n"), 0o600)
}

func daemonMark(about api.Daemon) string {
	return fmt.Sprintf("%d %s", about.PID, about.StartedAt.UTC().Format(time.RFC3339Nano))
}
