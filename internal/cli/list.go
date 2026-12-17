package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) listCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the workspaces and their state",
		Long: `List the workspaces: those that run, then those opened last, then the other
ones of ~/.config/lazydev. It starts nothing.

The state of a workspace is running as soon as one of its services is. The file
of one that was opened may be missing since: see "lazydev forget".

With --json, the answer is a list of objects like the one of "lazydev status
--json".`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			all, err := c.Workspaces(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch {
			case a.json:
				return writeJSON(out, all)
			case len(all) == 0:
				daemon, err := c.Daemon(cmd.Context())
				fmt.Fprintln(out, "No workspace yet. A workspace is a lazydev.yaml at the root of a project, or any")
				fmt.Fprintf(out, "YAML file in %s, which lists services.\n", daemon.ConfigDir)
				fmt.Fprintln(out, "To write a first one: lazydev init")
				return err
			default:
				return printList(out, all)
			}
		},
	}
}

func printList(w io.Writer, all []api.Workspace) error {
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "WORKSPACE\tSTATE\tSERVICES\tFILE")
	for _, ws := range all {
		count := "-"
		if len(ws.Services) > 0 {
			up, total := ws.Count()
			count = fmt.Sprintf("%d/%d", up, total)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", ws.Name, workspaceState(ws), count, ws.File)
	}
	return table.Flush()
}

func workspaceState(ws api.Workspace) string {
	problem := ""
	switch {
	case ws.Missing:
		problem = "missing file"
	case ws.Error != "":
		problem = "invalid file"
	}
	switch {
	case ws.Active() && problem != "":
		return "running, " + problem
	case ws.Active():
		return "running"
	case problem != "":
		return problem
	}
	return "stopped"
}

func (a *app) forgetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "forget",
		Short: "Take a workspace out of the list, without touching its file",
		Long: `Take a workspace out of the list of "lazydev ls", for example once its file is
gone. A file that is still there is not touched, and opening it brings the
workspace back.

Choose the workspace with -w or -f. A workspace that runs, or that is in
~/.config/lazydev, stays in the list.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			dir, err := os.Getwd()
			if err != nil {
				return err
			}
			ws, err := c.Forget(cmd.Context(), api.OpenRequest{Dir: dir, File: a.file, Name: a.name})
			if err != nil {
				return err
			}
			if a.json {
				return writeJSON(cmd.OutOrStdout(), map[string]string{"workspace": ws.Name, "file": ws.File})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s is no longer in the list. Its file was %s\n", ws.Name, ws.File)
			return nil
		},
	}
}

// downAll stops what runs in every workspace.
func (a *app) downAll(cmd *cobra.Command, services []string) error {
	if len(services) > 0 || a.file != "" || a.name != "" {
		return usage("--all stops every workspace: use it without a service, -f or -w")
	}
	c, err := a.connect(cmd.Context())
	if err != nil {
		return err
	}
	results, err := c.DownAll(cmd.Context())
	if err != nil {
		return err
	}
	if a.json {
		return tellAll(cmd, results)
	}
	if len(results) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "Nothing runs.")
		return nil
	}
	table := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "WORKSPACE\tSTOPPED\tFILE")
	failed := false
	for _, result := range results {
		refused := map[string]bool{}
		for _, failure := range result.Failures {
			refused[failure.Service], failed = true, true
			fmt.Fprintf(cmd.ErrOrStderr(), "%s of %s: %s\n", failure.Service, result.Workspace.Name, failure.Message)
		}
		var stopped []string
		for _, service := range result.Workspace.Services {
			if !refused[service.Name] {
				stopped = append(stopped, service.Name)
			}
		}
		if len(stopped) > 0 {
			fmt.Fprintf(table, "%s\t%s\t%s\n", result.Workspace.Name, strings.Join(stopped, ", "), result.Workspace.File)
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if failed {
		return told{exitService}
	}
	return nil
}

// tellAll is the answer of down --all as JSON.
func tellAll(cmd *cobra.Command, results []api.ActionResult) error {
	type one struct {
		Workspace string        `json:"workspace"`
		File      string        `json:"file"`
		Services  []brief       `json:"services"`
		Failures  []api.Failure `json:"failures"`
	}
	answer := struct {
		Workspaces []one      `json:"workspaces"`
		Error      *api.Error `json:"error"`
	}{Workspaces: []one{}}
	for _, result := range results {
		o := newOutcome(result, nil)
		answer.Workspaces = append(answer.Workspaces, one{o.Workspace, result.Workspace.File, o.Services, o.Failures})
		if len(result.Failures) > 0 {
			answer.Error = &api.Error{Code: api.CodeServiceFailed, Message: "some services could not be stopped"}
		}
	}
	if err := writeJSON(cmd.OutOrStdout(), answer); err != nil || answer.Error == nil {
		return err
	}
	return told{exitService}
}
