package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/suggest"
)

// The exit codes. A script acts on them without reading a message, so none
// changes its meaning. exitCodesHelp, the guide and the README have this list.
const (
	exitDone = iota
	// exitBroken: LazyDev itself did not work.
	exitBroken
	// exitRequest: the command cannot be done as it is written. Nothing was done.
	exitRequest
	// exitWorkspace: the workspace file is missing or has mistakes, or a variable
	// that it reads is not set. Nothing was started.
	exitWorkspace
	// exitService: the rest was done, and a service failed.
	exitService
	// exitTime: the time of --timeout is over, and the services go on.
	exitTime
	// exitRefused: something would be lost, so it was not done.
	exitRefused
)

const exitCodesHelp = `  0  done
  1  LazyDev itself failed, such as a daemon that cannot start
  2  wrong command, flag or name; nothing was done
  3  the workspace file is missing or has mistakes, or a ${env.NAME} that it
     reads is not set; nothing was started
  4  a service failed, or could not start or stop
  5  the time of --timeout is over; the services go on starting
  6  refused, because something would be lost; the hint says how to insist`

// exitCode is the one that goes with an error code.
func exitCode(code api.ErrorCode) int {
	switch code {
	case api.CodeWrongUsage, api.CodeBadRequest, api.CodeAmbiguousName, api.CodeServiceNotFound,
		api.CodeModeNotFound, api.CodeConfigNotFound, api.CodePresetNotFound:
		return exitRequest
	case api.CodeWorkspaceNotFound, api.CodeInvalidWorkspace, api.CodeMissingVariable:
		return exitWorkspace
	case api.CodeServiceFailed:
		return exitService
	case api.CodeTimeout:
		return exitTime
	case api.CodeConfirmation, api.CodeAlreadySeeded, api.CodeInUse, api.CodeFileExists, api.CodeFileNotRestored:
		return exitRefused
	}
	return exitBroken
}

// told ends a command that has already said what went wrong.
type told struct{ code int }

func (told) Error() string { return "already told" }

// usage is the error of a command that makes no sense as it is written.
func usage(format string, args ...any) error {
	return &api.Error{Code: api.CodeWrongUsage, Message: fmt.Sprintf(format, args...)}
}

// refuse is the error of something that cannot be undone. hint says how to
// insist.
func refuse(code api.ErrorCode, hint, format string, args ...any) error {
	return &api.Error{Code: code, Message: fmt.Sprintf(format, args...), Hint: hint}
}

// finish tells how a command ended, and returns its exit code. With --json, the
// error goes where the answer would be, so that a script reads one place.
func (a *app) finish(cmd *cobra.Command, err error, args []string) int {
	if err == nil {
		return exitDone
	}
	if done := (told{}); errors.As(err, &done) {
		return done.code
	}
	failure := a.explain(cmd, err)
	if a.json || asksJSON(args) {
		_ = writeJSON(cmd.Root().OutOrStdout(), api.ErrorResponse{Error: failure})
	} else {
		printError(cmd.Root().ErrOrStderr(), failure)
	}
	return exitCode(failure.Code)
}

// asksJSON finds --json by itself, because the flags are not read after the first
// wrong one.
func asksJSON(args []string) bool {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	return slices.Contains(args, "--json")
}

// explain gives any error the shape that clients know, with what to do next.
func (a *app) explain(cmd *cobra.Command, err error) *api.Error {
	failure, public := &api.Error{Code: api.CodeInternal}, (*api.Error)(nil)
	request := (*url.Error)(nil)
	switch {
	case errors.As(err, &public):
		*failure = *public
	case !a.began:
		failure.Code = api.CodeWrongUsage
	case errors.As(err, &request):
		failure.Code = api.CodeDaemonUnavailable
	}
	failure.Message = err.Error()
	if failure.Hint == "" {
		failure.Hint = a.hint(cmd, failure, err)
	}
	if len(failure.Problems) > 0 {
		// The list has the details.
		failure.Message = countProblems(failure.Problems)
	}
	return failure
}

var unknownCommand = regexp.MustCompile(`^unknown command "(.*?)" for`)

// hint says what to do after an error, or "".
func (a *app) hint(cmd *cobra.Command, failure *api.Error, err error) string {
	switch failure.Code {
	case api.CodeWrongUsage:
		if flag := (*pflag.NotExistError)(nil); errors.As(err, &flag) {
			if near := suggest.Nearest(flag.GetSpecifiedName(), flagNames(cmd)); near != "" {
				return fmt.Sprintf("Did you mean --%s? See: %s --help", near, cmd.CommandPath())
			}
		}
		if match := unknownCommand.FindStringSubmatch(failure.Message); match != nil {
			if near := nearCommand(cmd, match[1]); near != "" {
				return fmt.Sprintf("Did you mean: %s %s", cmd.CommandPath(), near)
			}
		}
		return fmt.Sprintf("See: %s --help", cmd.CommandPath())
	case api.CodeWorkspaceNotFound:
		if a.name != "" {
			return "To see them all: lazydev ls"
		}
		return "To write a first one: lazydev init"
	case api.CodeInvalidWorkspace:
		return "To check it again without starting anything: lazydev validate"
	case api.CodeDaemonUnavailable:
		return "It writes its log in daemon.log, in LAZYDEV_HOME or ~/.local/state/lazydev"
	}
	return ""
}

// nearCommand finds the command that a word of another tool means, or the one
// with the nearest name.
func nearCommand(parent *cobra.Command, typed string) string {
	var names []string
	for _, command := range parent.Commands() {
		if slices.Contains(command.SuggestFor, typed) {
			return command.Name()
		}
		if !command.Hidden {
			names = append(names, command.Name())
		}
	}
	return suggest.Nearest(typed, names)
}

func flagNames(cmd *cobra.Command) (names []string) {
	add := func(flag *pflag.Flag) { names = append(names, flag.Name) }
	cmd.LocalFlags().VisitAll(add)
	cmd.InheritedFlags().VisitAll(add)
	return names
}

// again is the command line of a hint, for the same workspace.
func (a *app) again(words ...string) string {
	line := []string{"lazydev"}
	if a.file != "" {
		line = append(line, "-f", a.file)
	}
	if a.name != "" {
		line = append(line, "-w", a.name)
	}
	return strings.Join(append(line, words...), " ")
}

func printError(w io.Writer, failure *api.Error) {
	if len(failure.Problems) > 0 {
		printProblems(w, failure.Problems)
	} else {
		fmt.Fprintln(w, failure.Message)
	}
	if failure.Hint != "" {
		fmt.Fprintln(w, failure.Hint)
	}
}

func countProblems(problems []api.Problem) string {
	files := map[string]bool{}
	for _, problem := range problems {
		files[problem.File] = true
	}
	what := fmt.Sprintf("%d problems", len(problems))
	if len(problems) == 1 {
		what = "1 problem"
	}
	if len(files) > 1 {
		return fmt.Sprintf("%s in %d workspace files", what, len(files))
	}
	return fmt.Sprintf("%s in %s", what, problems[0].File)
}

// printProblems has one line for each mistake. The includes that lead to a file
// come once, after the last mistake in it.
func printProblems(w io.Writer, problems []api.Problem) {
	for i, problem := range problems {
		fmt.Fprintf(w, "%s:%d:%d: %s\n", near(problem.File), problem.Line, problem.Column, said(problem))
		if i+1 < len(problems) && problems[i+1].File == problem.File {
			continue
		}
		for _, include := range problem.IncludedBy {
			fmt.Fprintf(w, "  included by %s:%d:%d\n", near(include.File), include.Line, include.Column)
		}
	}
}

func said(problem api.Problem) string {
	if problem.Suggestion == "" {
		return problem.Message
	}
	return fmt.Sprintf("%s. Did you mean %q?", problem.Message, problem.Suggestion)
}

// near shortens the path of a file that is below the current folder.
func near(path string) string {
	dir, err := os.Getwd()
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if short, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(short) {
		return short
	}
	return path
}

// writeJSON prints one answer. Only a person needs the indentation.
func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if isTerminal(w) {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(value)
}
