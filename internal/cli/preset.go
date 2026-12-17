package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) presetCommand() *cobra.Command {
	var byDefault, asJSON bool
	command := &cobra.Command{
		Use:   "preset [preset]",
		Short: "Choose the mode and the config of every service at once",
		Long: `Choose a preset: a name under "presets" of the workspace file, with the mode
and the config of some services. The services that it leaves out return to their
own defaults in the file.

  lazydev preset                   show the presets, and what each would change
  lazydev preset front-only        choose one
  lazydev preset --default         go back to the file for every service
  lazydev up --preset front-only   choose one, then start what is useful with it

LazyDev remembers the choice for this workspace, and does not write it in the
file. A service that leaves this machine stops. The others keep running with what
they have: the column EFFECT names what is old then, until they restart. A service
that another running workspace uses stays as it is, and EFFECT names this workspace.

A later "lazydev mode" or "lazydev config" wins over the preset, which shows as
modified. "preset: front-only" in the file applies while nobody chose anything.

With --json, the answer is one object, whose fields are also in "lazydev status
--json":

  preset           the one in force, or ""
  preset_modified  true when some mode or config is not what it says
  default_preset   the one of the file, or ""
  default_changes  what --default would change, a list as below
  presets          a list, in the order of the file:
    name
    changes        what it would change now, a list:
      service
      from_mode, mode
      from_config, config
      stops        true when the service runs, and would stop
      outdated     what would be old in the service if it keeps running, as in
                   "lazydev status --json"
      stays_for    the workspaces that keep the service local for now, by name
      runs_as      the workspace whose modes and configs its run keeps, or ""
      skips        "task", or "seed" for the one of a database, when it would not
                   run any more because it uses something remote, or ""`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case byDefault && len(args) == 1:
				return fmt.Errorf("choose the preset %s or --default, not both", args[0])
			case asJSON && (byDefault || len(args) == 1):
				return errors.New("--json shows the presets: use it without the name of a preset and without --default")
			}
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch {
			case asJSON:
				encoder := json.NewEncoder(out)
				encoder.SetIndent("", "  ")
				encoder.SetEscapeHTML(false)
				return encoder.Encode(ws.PresetState)
			case !byDefault && len(args) == 0:
				printInvalid(cmd.ErrOrStderr(), ws)
				return printPresets(out, ws)
			}
			result, err := c.SetPreset(cmd.Context(), ws.ID, strings.Join(args, ""))
			if err != nil {
				return err
			}
			return printResult(cmd, result, false)
		},
	}
	command.Flags().BoolVar(&byDefault, "default", false, "forget every choice, and go back to the workspace file")
	command.Flags().BoolVar(&asJSON, "json", false, "print the presets as JSON, see above")
	return command
}

// printPresets has one line for each service that a preset would change.
func printPresets(w io.Writer, ws api.Workspace) error {
	printTitle(w, ws)
	if len(ws.Presets) == 0 {
		fmt.Fprintf(w, "%s has no presets, add them under presets in the file\n", ws.Name)
		printWarnings(w, ws)
		return nil
	}
	table := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "  PRESET\tSERVICE\tCHANGE\tEFFECT")
	for _, preset := range ws.Presets {
		name := "  " + preset.Name
		if preset.Name == ws.Preset {
			name = "* " + preset.Name
		}
		if len(preset.Changes) == 0 {
			fmt.Fprintf(table, "%s\t-\t-\t-\n", name)
		}
		for _, change := range preset.Changes {
			effect := "-"
			switch {
			case change.Stops:
				effect = "stops"
			case len(change.StaysFor) > 0:
				effect = "stays local for " + strings.Join(change.StaysFor, ", ")
			case len(change.Outdated) > 0:
				effect = "outdated: " + strings.Join(change.Outdated, ", ")
			case change.RunsAs != "":
				effect = "runs as in " + change.RunsAs
			case change.Skips == "seed":
				effect = "seed skipped, if its data is new"
			case change.Skips != "":
				effect = change.Skips + " skipped"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", name, change.Service, dash(change.String()), effect)
			name = ""
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if ws.DefaultPreset != "" {
		fmt.Fprintf(w, "\nThe default of the file is %s.\n", ws.DefaultPreset)
	}
	printWarnings(w, ws)
	return nil
}

func dash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// presetInForce is the preset and whether it is still as in the file, or "".
func presetInForce(ws api.Workspace) string {
	if ws.PresetModified {
		return ws.Preset + ", modified"
	}
	return ws.Preset
}
