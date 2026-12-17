package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

func (a *app) renderCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "render <service>",
		Short: "Print what a service would receive, without starting it",
		Long: `Print what a start of the service would give it now, with the modes and the
configs of this moment: its command, its variables as NAME=value, and the files
that LazyDev writes for it. Nothing starts and nothing is written.

For a file made from a template or a content, the whole content follows its
name. For set, only the keys that change: the target keeps the rest.

What comes from ${env.NAME} and what "secrets" names has ` + api.Mask + ` in its
place, in the values and in the contents, as in "lazydev config". Only --reveal
shows it, and only this time.

The command ends with code 4 when the service could not start, because a value
or a file is missing. "lazydev config <service>" shows where each value comes
from, and what the running process has.

With --json, the answer is the one of "lazydev config <service> --json", with the
content of each file.`,
		Example: `  lazydev render orders
  lazydev render orders --reveal
  lazydev -w shop render web --json`,
		Args: cobra.ExactArgs(1),
	}
	reveal := command.Flags().Bool("reveal", false, "show the secrets too")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		c, ws, err := a.open(cmd.Context())
		if err != nil {
			return err
		}
		ask := c.Config
		if *reveal {
			ask = c.Reveal
		}
		config, err := ask(cmd.Context(), ws.ID, args[0])
		if err != nil {
			return err
		}
		if a.json {
			return writeJSON(cmd.OutOrStdout(), config)
		}
		problems, hidden := printRender(cmd.OutOrStdout(), config)
		if hidden && !*reveal {
			fmt.Fprintf(cmd.ErrOrStderr(), "%s hides a secret. To see it: lazydev render %s --reveal\n", api.Mask, config.Service)
		}
		if len(problems) == 0 {
			return nil
		}
		fmt.Fprintln(cmd.ErrOrStderr(), strings.Join(problems, "\n"))
		return told{exitService}
	}
	return command
}

// printRender shows the values of a service, and returns why it could not
// start, and whether a mask hides something.
func printRender(w io.Writer, config api.Config) (problems []string, hidden bool) {
	for _, s := range config.Settings {
		if s.Name == "command" {
			fmt.Fprintf(w, "command: %s\n", s.Value)
		}
	}
	for _, v := range config.Variables {
		if v.Error != "" {
			problems = append(problems, fmt.Sprintf("%s: %s", v.Name, v.Error))
			continue
		}
		fmt.Fprintf(w, "%s=%s\n", v.Name, v.Value)
		hidden = hidden || v.Secret
	}
	for _, f := range config.Files {
		if f.Source == api.SourceOriginal {
			continue
		}
		about := string(f.Source)
		if f.Template != "" {
			about += " " + near(f.Template)
		}
		fmt.Fprintf(w, "--- %s (%s)\n", filepath.Clean(f.Target), about)
		switch {
		case f.Error != "":
			problems = append(problems, fmt.Sprintf("%s: %s", f.Target, f.Error))
		case f.Content != nil:
			fmt.Fprint(w, *f.Content)
			if !strings.HasSuffix(*f.Content, "\n") && *f.Content != "" {
				fmt.Fprintln(w)
			}
		}
		for _, v := range f.Values {
			hidden = hidden || v.Secret
			if v.Error != "" {
				problems = append(problems, fmt.Sprintf("%s in %s: %s", v.Name, f.Target, v.Error))
			} else if f.Content == nil {
				fmt.Fprintf(w, "%s=%s\n", v.Name, v.Value)
			}
		}
	}
	return problems, hidden
}
