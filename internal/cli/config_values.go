package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
)

// withValues makes the config command show what a service receives. The secrets
// are only there when this very command asks for them.
func withValues(command *cobra.Command, a *app) *cobra.Command {
	reveal := command.Flags().Bool("reveal", false, "show the secrets of the service too")
	asJSON := command.Flags().Bool("json", false, "print what the service receives as JSON, see above")
	choose := command.RunE
	command.RunE = func(cmd *cobra.Command, args []string) error {
		flag := ""
		if *asJSON {
			flag = "--json"
		}
		if *reveal {
			flag = "--reveal"
		}
		byDefault, _ := cmd.Flags().GetBool("default")
		switch {
		case flag != "" && byDefault:
			return errors.New("choose --default or " + flag + ", not both")
		case flag != "" && len(args) == 2:
			return fmt.Errorf("choose the config %s or %s, not both", args[1], flag)
		case flag != "" && len(args) == 0:
			return fmt.Errorf("%s shows the values of one service: lazydev config <service> %[1]s", flag)
		case byDefault || len(args) != 1:
			return choose(cmd, args)
		}
		c, ws, err := a.open(cmd.Context())
		if err != nil {
			return err
		}
		if ws, err = c.Workspace(cmd.Context(), ws.ID, args...); err != nil {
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
		if *asJSON {
			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")
			encoder.SetEscapeHTML(false)
			return encoder.Encode(config)
		}
		printInvalid(cmd.ErrOrStderr(), ws)
		printTitle(cmd.OutOrStdout(), ws)
		if err := printChoices(cmd.OutOrStdout(), ws.Services[0]); err != nil {
			return err
		}
		if err := printValues(cmd.OutOrStdout(), config, *reveal); err != nil {
			return err
		}
		printWarnings(cmd.OutOrStdout(), ws)
		return nil
	}
	return command
}

// printValues shows the variables and the files of a service, as a start would
// give them now.
func printValues(w io.Writer, config api.Config, revealed bool) error {
	if len(config.Variables)+len(config.Removed)+len(config.Files) == 0 {
		return nil
	}
	hidden, notes := false, []string(nil)
	table := func(first string, all []api.Variable) error {
		if len(all) == 0 {
			return nil
		}
		t := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		fmt.Fprintln(t, first+"\tVALUE\tCONFIG\tIN THE FILE")
		for _, v := range all {
			value, source := printable(v.Value), v.Source
			if v.Error != "" {
				value = "no value: " + v.Error
			}
			if source == v.Value {
				source = ""
			}
			fmt.Fprintln(t, strings.TrimRight(strings.Join([]string{printable(v.Name), value, v.From, printable(source)}, "\t"), "\t"))
			hidden = hidden || v.Secret
			switch {
			case !v.Changed:
			case revealed && v.Running != nil:
				notes = append(notes, fmt.Sprintf("%s: the service runs with %s until a restart", v.Name, printable(*v.Running)))
			default:
				notes = append(notes, v.Name+": the service runs with another value until a restart")
			}
		}
		return t.Flush()
	}
	fmt.Fprintln(w)
	if err := table("VARIABLE", config.Variables); err != nil {
		return err
	}
	for _, file := range config.Files {
		fmt.Fprintf(w, "\n%s  (%s)\n", file.Target, file.Source)
		if file.Error != "" {
			fmt.Fprintln(w, file.Error)
		}
		if err := table("KEY", file.Values); err != nil {
			return err
		}
	}
	for i, note := range notes {
		if i == 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, note)
	}
	if hidden && !revealed {
		fmt.Fprintf(w, "\n%s hides a secret. To see it: lazydev config %s --reveal\n", api.Mask, config.Service)
	}
	return nil
}

// printable quotes a value that would break the table, such as one with several
// lines.
func printable(value string) string {
	if strings.ContainsFunc(value, unicode.IsControl) {
		return strconv.Quote(value)
	}
	return value
}
