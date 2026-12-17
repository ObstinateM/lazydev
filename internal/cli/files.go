package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) filesCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "files [service...]",
		Short: "Show the files that LazyDev writes in your projects",
		Long: `Show the files that LazyDev writes before services start, from "files" in the
workspace file. The state of a file is one of:

  untouched   it has nothing from LazyDev
  generated   it is as LazyDev wrote it
  edited      somebody changed it since LazyDev first wrote it
  deleted     somebody removed it after LazyDev wrote it

The last column says what git does with it: tracked, ignored, untracked when git
would show it as a new file, or hidden when git was told not to look at its
changes. It is empty outside a repository.

"lazydev files restore" gives the files back as they were before.`,
		RunE: func(cmd *cobra.Command, services []string) error {
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			if len(services) > 0 {
				if ws, err = c.Workspace(cmd.Context(), ws.ID, services...); err != nil {
					return err
				}
			}
			if a.json {
				return writeJSON(cmd.OutOrStdout(), filesOf(ws))
			}
			printInvalid(cmd.ErrOrStderr(), ws)
			return printFiles(cmd.OutOrStdout(), ws)
		},
	}
	command.AddCommand(a.filesRestoreCommand())
	return command
}

func printFiles(w io.Writer, ws api.Workspace) error {
	printTitle(w, ws)
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	found := false
	for _, service := range ws.Services {
		for _, file := range service.Files {
			if !found {
				fmt.Fprintln(table, "SERVICE\tFILE\tFROM\tSTATE\tGIT")
			}
			found = true
			git := string(file.Git)
			if git == "" {
				git = "-"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", service.Name, file.Target, file.Source, file.State, git)
		}
	}
	if !found {
		fmt.Fprintln(w, "LazyDev writes no file here. Add some under files in the workspace file.")
	}
	if err := table.Flush(); err != nil {
		return err
	}
	printWarnings(w, ws, true)
	return nil
}

func (a *app) filesRestoreCommand() *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "restore [service] [file]",
		Short: "Give files the content that they had before LazyDev",
		Long: `Give files the content that they had before LazyDev changed them. A file that did
not exist is removed.

  lazydev files restore              every file of the workspace
  lazydev files restore orders       those of one service
  lazydev files restore orders .env  one of them

A file that somebody changed since LazyDev first wrote it is left alone, because
the original does not have these changes. With --yes it is restored too, and
LazyDev keeps a copy of what it replaces.

The service writes its files again at its next start.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			request := api.RestoreRequest{Services: args[:min(1, len(args))], Force: yes}
			if len(args) == 2 {
				request.Target = args[1]
			}
			result, err := c.Restore(cmd.Context(), ws.ID, request)
			if err != nil {
				return err
			}
			return a.printRestored(cmd, result)
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "also restore the files that somebody changed, and keep a copy of them")
	return command
}

// filesOf is what --json prints: the files with their service.
func filesOf(ws api.Workspace) any {
	type file struct {
		Service string `json:"service"`
		api.File
	}
	answer := struct {
		Workspace string `json:"workspace"`
		Files     []file `json:"files"`
	}{ws.Name, []file{}}
	for _, service := range ws.Services {
		for _, f := range service.Files {
			answer.Files = append(answer.Files, file{service.Name, f})
		}
	}
	return answer
}

// notRestored is the error of a restore that left files alone, or nil.
func (a *app) notRestored(result api.RestoreResult) *api.Error {
	failure := (*api.Error)(nil)
	for _, file := range result.Files {
		switch {
		case file.Outcome == api.OutcomeEdited && failure == nil:
			again := []string{"files", "restore", "--yes"}
			if file.Service != "" {
				again = []string{"files", "restore", file.Service, file.Target, "--yes"}
			}
			failure = &api.Error{
				Code: api.CodeFileNotRestored, Message: "some files were changed since LazyDev first wrote them, and were left alone",
				Hint: "To restore one anyway, and keep a copy of it as it is now: " + a.again(again...),
			}
		case file.Outcome == api.OutcomeFailed:
			return &api.Error{Code: api.CodeInternal, Message: "some files could not be restored"}
		}
	}
	return failure
}

func (a *app) printRestored(cmd *cobra.Command, result api.RestoreResult) error {
	failure := a.notRestored(result)
	if a.json {
		err := writeJSON(cmd.OutOrStdout(), struct {
			api.RestoreResult
			Error *api.Error `json:"error"`
		}{result, failure})
		if err != nil || failure == nil {
			return err
		}
		return told{exitCode(failure.Code)}
	}
	if len(result.Files) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "Nothing to restore: these files have nothing from LazyDev.")
	}
	var running []string
	for _, file := range result.Files {
		name := file.Target
		if file.Service != "" {
			name = file.Service + ": " + name
		}
		switch file.Outcome {
		case api.OutcomeRestored:
			fmt.Fprintf(cmd.OutOrStdout(), "%s has its original content again\n", name)
		case api.OutcomeRemoved:
			fmt.Fprintf(cmd.OutOrStdout(), "%s is removed, because it did not exist before\n", name)
		case api.OutcomeEdited:
			fmt.Fprintf(cmd.ErrOrStderr(), "%s was left alone: %s\n", name, file.Message)
		default:
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", name, file.Message)
		}
		if file.Copy != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "  what it had is in %s\n", file.Copy)
		}
		done := file.Outcome == api.OutcomeRestored || file.Outcome == api.OutcomeRemoved
		if done && file.Running && (len(running) == 0 || running[len(running)-1] != file.Service) {
			running = append(running, file.Service)
		}
	}
	if len(running) > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "\nStill running: %s. The next start writes the files again.\n", strings.Join(running, ", "))
	}
	return tell(cmd, failure)
}
