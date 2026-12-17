package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// checked is the answer of `lazydev validate --json`.
type checked struct {
	File      string   `json:"file"`
	Workspace string   `json:"workspace"`
	Services  []string `json:"services"`
	// Warnings are about this machine. They do not make the file wrong.
	Warnings []api.Problem `json:"warnings"`
	Error    *api.Error    `json:"error"`
}

func (a *app) validateCommand() *cobra.Command {
	return &cobra.Command{
		Use:        "validate [file]",
		SuggestFor: []string{"check", "lint", "test"},
		Short:      "Check a workspace file without starting anything",
		Long: `Check a workspace file, those that it includes and the templates of its files,
and report every mistake at once: where it is, what is wrong, and the name that
was probably meant. Nothing starts, and neither the daemon nor Docker is needed.

Without a file, it checks the one that the other commands use. With "-", it reads
the standard input, as if this was the lazydev.yaml of the current folder. The
local file beside it, such as lazydev.local.yaml, is read too, as a start would.

A warning is about this machine, such as a folder that does not exist, or a local
file that git does not ignore: the file may be right. Only a start can tell whether a command works, a port is free or an
image exists: see "lazydev up --wait".

With --json, the answer is one object: file, workspace, services, which has their
names, warnings, and error. Warnings and the problems of the error are lists of
file, line, column, message, suggestion and included_by.`,
		Example: `  lazydev validate
  lazydev validate other/lazydev.yaml --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			answer, err := a.check(cmd, args)
			if err != nil {
				return err
			}
			switch {
			case a.json:
				if err := writeJSON(cmd.OutOrStdout(), answer); err != nil {
					return err
				}
			case answer.Error != nil:
				printProblems(cmd.ErrOrStderr(), answer.Error.Problems)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s is valid. Workspace %s, services: %s\n",
					near(answer.File), answer.Workspace, strings.Join(answer.Services, ", "))
			}
			if !a.json {
				for _, w := range answer.Warnings {
					fmt.Fprintf(cmd.OutOrStdout(), "warning: %s:%d:%d: %s\n", near(w.File), w.Line, w.Column, said(w))
				}
			}
			if answer.Error != nil {
				return told{exitCode(answer.Error.Code)}
			}
			return nil
		},
	}
}

func (a *app) check(cmd *cobra.Command, args []string) (checked, error) {
	if a.name != "" {
		return checked{}, usage("validate reads a file, so it takes -f or a path, and not -w")
	}
	if len(args) > 0 && a.file != "" && args[0] != "-" {
		return checked{}, usage("give the file once, with -f or without")
	}
	file, content, err := a.source(cmd, args)
	if err != nil {
		return checked{}, err
	}
	answer := checked{File: resolved(file), Services: []string{}, Warnings: []api.Problem{}}
	ws, warnings, err := workspace.Check(file, content)
	if len(warnings) > 0 {
		answer.Warnings = workspace.Public(warnings).Problems
	}
	if problems := (workspace.Problems{}); errors.As(err, &problems) {
		answer.Error = workspace.Public(problems)
		answer.Error.Message = countProblems(answer.Error.Problems)
		return answer, nil
	} else if err != nil {
		return checked{}, workspace.Public(err)
	}
	answer.File, answer.Workspace = ws.File, ws.Name
	for _, s := range ws.Services {
		answer.Services = append(answer.Services, s.Name)
	}
	return answer, nil
}

// resolved writes a path as the problems do, without links, also for a file that
// does not exist.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path))
	}
	return path
}

// source returns the file to check, with its content when it comes from the
// standard input.
func (a *app) source(cmd *cobra.Command, args []string) (file string, content []byte, err error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	file = a.file
	if len(args) > 0 && args[0] == "-" {
		if file == "" {
			file = "lazydev.yaml"
		}
		if content, err = io.ReadAll(cmd.InOrStdin()); err != nil {
			return "", nil, err
		}
		content = append([]byte{}, content...) // not nil when it is empty
	} else if len(args) > 0 {
		file = args[0]
	}
	path, err := workspace.Find(workspace.Query{Dir: dir, File: file})
	if err != nil {
		return "", nil, workspace.Public(err)
	}
	return path, content, nil
}
