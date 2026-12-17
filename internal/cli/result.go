package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

// outcome is the answer of a command that acts on services, with --json. It is
// short on purpose: `lazydev status --json` has everything.
type outcome struct {
	Workspace string  `json:"workspace"`
	Services  []brief `json:"services"`
	// Steps has what a switch did, in order.
	Steps    []api.Step    `json:"steps"`
	Failures []api.Failure `json:"failures"`
	Kept     []api.Kept    `json:"kept"`
	Warnings []string      `json:"warnings"`
	// Error is null when everything that was asked is done.
	Error *api.Error `json:"error"`
}

// brief is what matters of a service after an action.
type brief struct {
	Name     string    `json:"name"`
	State    api.State `json:"state"`
	Ready    bool      `json:"ready"`
	Mode     string    `json:"mode"`
	Config   string    `json:"config"`
	URL      string    `json:"url"`
	Outdated []string  `json:"outdated"`
	Next     api.Next  `json:"next"`
}

const outcomeHelp = `With --json, the answer is one object:

  workspace   its name
  services    those that the command is about, a list of name, state, ready, mode,
              config, url, outdated and next, as in "lazydev status --json"
  steps       what a switch did, in order: service, action, reason
  failures    a list of service, code, message and logs, its last lines. The code
              is failed, or not_ready when the time was over
  kept        what was left to other workspaces: service, used_by, message
  warnings    a list of texts
  error       null, or code, message and hint when the exit code is not 0`

func newOutcome(result api.ActionResult, failure *api.Error) outcome {
	o := outcome{
		Workspace: result.Workspace.Name, Services: []brief{}, Steps: append([]api.Step{}, result.Steps...), Failures: append([]api.Failure{}, result.Failures...),
		Kept: append([]api.Kept{}, result.Kept...), Warnings: slices.Concat([]string{}, result.Workspace.Warnings, result.Workspace.GitWarnings), Error: failure,
	}
	for _, s := range result.Workspace.Services {
		o.Services = append(o.Services, brief{s.Name, s.State, s.Ready, s.Mode, s.Config, s.URL, s.Outdated, s.Next})
	}
	return o
}

// verdict is the error of an action that was not done in full, or nil. named
// tells that the request was about some services, and not about the workspace.
func (a *app) verdict(result api.ActionResult, named bool) *api.Error {
	var failed, late []string
	for _, failure := range result.Failures {
		if failure.Code == api.FailureNotReady {
			late = append(late, failure.Service)
		} else {
			failed = append(failed, failure.Service)
		}
	}
	switch {
	case len(failed) > 0:
		failure := &api.Error{Code: api.CodeServiceFailed, Message: "did not work: " + strings.Join(failed, ", ")}
		for _, f := range result.Failures {
			if len(f.Logs) > 0 {
				failure.Hint = "To read more: " + a.again("logs", f.Service)
				break
			}
		}
		return failure
	case len(late) > 0:
		return &api.Error{
			Code: api.CodeTimeout, Message: "not ready in time: " + strings.Join(late, ", "),
			Hint: "They go on starting. To wait again: " + a.again("up", "--wait"),
		}
	case len(result.Kept) > 0 && named:
		names := make([]string, len(result.Kept))
		for i, kept := range result.Kept {
			names[i] = kept.Service
		}
		return &api.Error{Code: api.CodeInUse, Message: "left to other workspaces: " + strings.Join(names, ", ")}
	}
	return nil
}

// tell ends a command with an error that its output already describes.
func tell(cmd *cobra.Command, failure *api.Error) error {
	if failure == nil {
		return nil
	}
	if failure.Hint != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), failure.Hint)
	}
	return told{exitCode(failure.Code)}
}

// printFailures says why each service failed, with the last lines that it
// printed. What failed only because of another service comes last.
func printFailures(w io.Writer, failures []api.Failure) {
	failures = slices.Clone(failures)
	slices.SortStableFunc(failures, func(a, b api.Failure) int {
		switch {
		case len(a.Logs) > 0 && len(b.Logs) == 0:
			return -1
		case len(a.Logs) == 0 && len(b.Logs) > 0:
			return 1
		}
		return 0
	})
	for _, failure := range failures {
		fmt.Fprintf(w, "%s: %s\n", failure.Service, failure.Message)
		for _, line := range failure.Logs {
			fmt.Fprintf(w, "  | %s\n", line)
		}
	}
}
