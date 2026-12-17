package cli

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) statusCommand() *cobra.Command {
	return &cobra.Command{
		Use:        "status [service...]",
		SuggestFor: []string{"ps", "show", "wait"},
		Short:      "Show the state of services, all of them by default",
		Long: `Show the state of the named services, or of the whole workspace.

With --json, the answer is one object. Every field is always present, and null
or "" means that there is no value.

  id, name, file    the workspace
  includes          the files that it includes, a list of id, name and file
  local_files       the local files that complete it, such as lazydev.local.yaml
  error             why the file cannot be used; the last valid one is shown
  problems          its mistakes, a list of file, line, column, message and
                    included_by, the places that lead to an included file
  missing           true when the file is gone
  personal          true when the file is in ~/.config/lazydev
  opened_at         when it was last opened, or null when that is not known
  warnings          texts about what may surprise
  git_warnings      which files that LazyDev writes git may put in a commit, one
                    text per service at most; "lazydev files" shows them too
  preset, preset_modified, default_preset, default_changes, presets
                    see "lazydev preset --help"
  services          a list, in the order of the file, then of the included ones:
    id              the same in every workspace that shares the service
    name
    file, origin    the file that defines it, and the name of its workspace
    used_by         the workspaces that it runs for, a list of id, name and file
    shared_with     the other workspaces with this service, as a same list
    started_by      the one whose modes and configs the current run has, or null
    differs         like outdated, but because another workspace started it
    type            service, or task for a command that ends
    mode            local, off, or the name of a remote
    wanted_mode     the one chosen here; mode is still local while another
                    workspace runs the service on this machine
    default_mode    the one of the file
    modes           those it can have, a list of name and url
    url             where the others reach it in this mode
    config          default, or the name of one of its configs
    default_config  the one of the file
    configs         those it can have, a list of name and changes, which are
                    the names of what the config sets
    outdated        what changed since its start: variables by name, files by
                    target, or command, path, port, shell, image,
                    container_port, data, depends_on, ready and mode
    next            what the switch under way will do with the service: restart,
                    update for its files alone, stop, or ""
    on_change       restart when a switch restarts it for what is outdated, or
                    none when that is left to you
    skipped         why a task does not run in the current modes
    state           stopped
                    waiting     for what it needs, see missing
                    starting    started and not ready yet, see not_ready
                    seeding     the database runs, and its seed fills it
                    running     and ready, except for a task
                    restarting  failed, and starts again at restart_at
                    stopping
                    done        the task succeeded
                    exited      ended by itself with code 0
                    failed      see error and exit_code
                    remote      not on this machine, see url
                    off         nothing runs
                    skipped     the task would use something remote, see skipped
    ready           true when the services that need it may start
    not_ready       why it is not ready yet
    depends_on      names, as in the file
    missing         those it needs and that are not ready now
    pid             the process that leads the service, null for an image
    port, command, path
    image           the Docker image, or "" for a command of this machine
    container       the name of the container while it runs
    data            the folders of the container that are kept
    seed            the command that fills a new database, or null:
      command, path
      done          whether the data was seeded, null for a database that does
                    not run
      skipped       why the seed did not run by itself
      error         why the last seed failed
    files           those that LazyDev writes before the start, a list of:
      target, path  as in the file, and absolute
      source        template, content or set
      state         untouched, generated, edited or deleted, see "lazydev files"
      git           tracked, untracked, ignored, hidden, or ""
    started_at      RFC 3339 dates
    stopped_at
    exit_code       of the last run that ended, 128+n after signal n
    error           why it failed, or could not be stopped
    restarts        automatic ones since the last start that was asked for
    restart_at      when the next one comes`,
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
				return writeJSON(cmd.OutOrStdout(), ws)
			}
			printInvalid(cmd.ErrOrStderr(), ws)
			if err := printWorkspace(cmd.OutOrStdout(), ws); err != nil {
				return err
			}
			printNotes(cmd.OutOrStdout(), ws, true)
			printShared(cmd.OutOrStdout(), ws, nil)
			printSkipped(cmd.OutOrStdout(), ws, nil)
			printAdvice(cmd.OutOrStdout(), ws, false)
			return nil
		},
	}
}

func printInvalid(w io.Writer, ws api.Workspace) {
	switch {
	case ws.Missing:
		fmt.Fprint(w, "The file is gone, so only what still runs is left.\n\n")
	case ws.Error != "":
		fmt.Fprintf(w, "The file is invalid, this is its last valid version:\n%s\n\n", ws.Error)
	}
}

func printTitle(w io.Writer, ws api.Workspace) {
	fmt.Fprintf(w, "%s  %s\n", ws.Name, ws.File)
	for _, file := range ws.LocalFiles {
		fmt.Fprintf(w, "Local file: %s\n", file)
	}
	if preset := presetInForce(ws); preset != "" {
		fmt.Fprintf(w, "Preset: %s\n", preset)
	}
	fmt.Fprintln(w)
}

func printWorkspace(w io.Writer, ws api.Workspace) error {
	printTitle(w, ws)
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	// Most files have no configs and include nothing, and their table stays as short
	// as it was.
	configs := func(string) string { return "" }
	if slices.ContainsFunc(ws.Services, api.Service.HasConfigs) {
		configs = func(cell string) string { return cell + "\t" }
	}
	origin := func(string) string { return "" }
	from, included := origins(ws)
	if included {
		origin = func(cell string) string { return "\t" + cell }
	}
	fmt.Fprintf(table, "SERVICE\tMODE\t%sSTATE\tPORT\tPID\tUPTIME%s\n", configs("CONFIG"), origin("FROM"))
	for i, service := range ws.Services {
		fmt.Fprintf(table, "%s\t%s\t%s%s\t%s\t%s\t%s%s\n", service.Name, service.Mode, configs(configName(service)),
			describe(ws, service), number(service.Port), number(service.PID), uptime(service), origin(from[i]))
	}
	return table.Flush()
}

// describe adds to the state what fits in the table. The longer reasons are
// notes.
func describe(ws api.Workspace, service api.Service) string {
	if !ws.Uses(service) {
		return fmt.Sprintf("%s for %s", service.State, workspaceNames(service.UsedBy))
	}
	state := situation(service)
	switch {
	case service.Next != "":
		state += ", " + upcoming[service.Next]
	case len(service.Outdated) > 0:
		state += ", outdated"
	}
	return state
}

// upcoming says what the switch under way will do.
var upcoming = map[api.Next]string{
	api.NextRestart: "restarts soon", api.NextUpdate: "new files soon", api.NextStop: "stops soon",
}

func situation(service api.Service) string {
	missing := strings.Join(service.Missing, ", ")
	switch {
	case service.State == api.StateWaiting && missing != "":
		return "waiting for " + missing
	case service.State == api.StateRunning && missing != "":
		return "running without " + missing
	case service.State == api.StateFailed && service.Error == "" && service.ExitCode != nil:
		return fmt.Sprintf("failed (exit code %d)", *service.ExitCode)
	}
	return string(service.State)
}

// printNotes says under the table what is going on with some services. The
// failures are left out for a command that reports them as its own errors.
func printNotes(w io.Writer, ws api.Workspace, failures bool) {
	before := "\n"
	for _, service := range ws.Services {
		note := service.Error
		switch {
		case service.State == api.StateStarting && service.NotReady != "":
			note = "not ready yet, " + service.NotReady
		case service.State == api.StateRestarting && service.RestartAt != nil:
			left := max(0, time.Until(*service.RestartAt)).Round(time.Second)
			note += fmt.Sprintf(", restart %d comes in %s", service.Restarts, left)
		case !failures:
			note = ""
		}
		if note != "" {
			fmt.Fprintf(w, "%s%s: %s\n", before, service.Name, note)
			before = ""
		}
	}
}

// printAdvice says under the table what the user may want to change.
func printAdvice(w io.Writer, ws api.Workspace, git bool) {
	printOutdated(w, ws)
	printWarnings(w, ws, git)
}

// printSkipped says why tasks do not run, except for those whose refusal is
// told as a failure.
func printSkipped(w io.Writer, ws api.Workspace, failures []api.Failure) {
	before := "\n"
	for _, service := range ws.Services {
		told := slices.ContainsFunc(failures, func(f api.Failure) bool { return f.Service == service.Name })
		if service.Skipped != "" && !told {
			fmt.Fprintf(w, "%s%s: skipped, because %s\n", before, service.Name, service.Skipped)
			before = ""
		}
	}
}

// printOutdated names what each service must restart for.
func printOutdated(w io.Writer, ws api.Workspace) {
	before := "\n"
	for _, service := range ws.Services {
		if len(service.Outdated) > 0 && service.Next == "" {
			fmt.Fprintf(w, "%s%s: started before a change of %s. To apply it: lazydev restart %[2]s\n",
				before, service.Name, strings.Join(service.Outdated, ", "))
			before = ""
		}
	}
}

// printWarnings shows what may surprise. Those about git only come with the
// commands that write files, and with "lazydev files".
func printWarnings(w io.Writer, ws api.Workspace, git ...bool) {
	before := "\n"
	warnings := ws.Warnings
	if slices.Contains(git, true) {
		warnings = slices.Concat(warnings, ws.GitWarnings)
	}
	for _, warning := range warnings {
		fmt.Fprintf(w, "%swarning: %s\n", before, warning)
		before = ""
	}
}

func number(value *int) string {
	if value == nil {
		return "-"
	}
	return strconv.Itoa(*value)
}

func uptime(service api.Service) string {
	if (service.PID == nil && service.Container == "") || service.StartedAt == nil {
		return "-"
	}
	return time.Since(*service.StartedAt).Round(time.Second).String()
}
