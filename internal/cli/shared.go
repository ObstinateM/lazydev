package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

// origins returns the name of the workspace that each service comes from. A name
// that two files share says nothing, so the file takes its place. included is
// false when all of them are in the file of this workspace.
func origins(ws api.Workspace) (names []string, included bool) {
	files, ambiguous := map[string]string{ws.Name: ws.File}, map[string]bool{}
	names = make([]string, len(ws.Services))
	for _, service := range ws.Services {
		file, known := files[service.Origin]
		ambiguous[service.Origin] = ambiguous[service.Origin] || known && file != service.File
		files[service.Origin] = service.File
	}
	for i, service := range ws.Services {
		switch {
		case service.File == ws.File:
			names[i] = "-"
			continue
		case ambiguous[service.Origin]:
			names[i] = service.File
		default:
			names[i] = service.Origin
		}
		included = true
	}
	return names, included
}

func workspaceNames(all []api.WorkspaceRef) string {
	names := make([]string, len(all))
	for i, ws := range all {
		names[i] = ws.Name
	}
	return strings.Join(names, ", ")
}

// printShared says under the table which services other workspaces use too. The
// kept ones have a message of their own.
func printShared(w io.Writer, ws api.Workspace, kept []api.Kept) {
	shared := map[string][]string{}
	var users []string
	for _, service := range ws.Services {
		others := workspaceNames(ws.Others(service))
		told := slices.ContainsFunc(kept, func(k api.Kept) bool { return k.Service == service.Name })
		if others == "" || !ws.Uses(service) || told {
			continue
		}
		if shared[others] == nil {
			users = append(users, others)
		}
		shared[others] = append(shared[others], service.Name)
	}
	before := "\n"
	for _, others := range users {
		fmt.Fprintf(w, "%salso used by %s: %s\n", before, others, strings.Join(shared[others], ", "))
		before = ""
	}
}

// printKept says what was left to other workspaces. It is an error when the
// request names these services, because it did not do what it says.
func printKept(cmd *cobra.Command, kept []api.Kept, named bool) error {
	if len(kept) == 0 {
		return nil
	}
	w := cmd.OutOrStdout()
	if named {
		w = cmd.ErrOrStderr()
	} else {
		fmt.Fprintln(w)
	}
	for _, service := range kept {
		fmt.Fprintf(w, "%s: %s\n", service.Service, service.Message)
	}
	if named {
		return errReported
	}
	return nil
}
