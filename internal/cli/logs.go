package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/nametag"
)

// defaultTail is how many lines logs prints when nobody says how many.
const defaultTail = 200

func (a *app) logsCommand() *cobra.Command {
	var follow, errorsOnly bool
	var tail, since, grep string
	command := &cobra.Command{
		Use:        "logs [service...]",
		SuggestFor: []string{"tail"},
		Short:      "Show what services print, also after they ended",
		Long: `Show what the named services printed, or all of them, in the order in which the
lines arrived. A service does not have to run: the logs of its earlier runs stay
until the files reach their limit of 20 MB per service. Each run begins and ends
with a line between dashes, which --tail counts too.

Without --tail or --since, the last 200 lines are shown. Colours are only
printed on a terminal.

--grep keeps the lines that have a text. As in the search of the terminal UI, it
is not a pattern, and the case only matters when the text has a capital letter.
--stderr keeps what the services printed on their standard error, with the lines
of the start and the end of each run. --tail counts the lines that are kept.

With --json, each line is one object. Every field is always present:

  seq          grows with each line, whatever the service
  time         when the line arrived, an RFC 3339 date
  service
  run          the same number for all the lines of one run
  source       what printed the line, service for the service itself, and seed
               for the command that fills a database
  type         output, or start and end around each run
  stream       stdout or stderr, "" for start and end
  text         without colours; for end, how the run ended
  cut          true when a line of more than 64 KB goes on in the next object
  unfinished   true for a last line that has no end yet, such as a question;
               its seq is 0, and --follow waits for the end instead`,
		Example: `  lazydev logs orders --tail 50
  lazydev logs orders --stderr --since 5m
  lazydev logs --grep timeout -n 20
  lazydev logs orders billing --since 10m --follow
  lazydev logs orders --tail all --json | jq -r 'select(.stream == "stderr").text'`,
		RunE: func(cmd *cobra.Command, services []string) error {
			query, all, err := logQuery(tail, since)
			if err != nil {
				return err
			}
			c, ws, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			shown := ws.Services
			if len(services) > 0 {
				// The state is not used, but an unknown name is an error.
				some, err := c.Workspace(cmd.Context(), ws.ID, services...)
				if err != nil {
					return err
				}
				shown = some.Services
			}
			query.Services, query.Grep = services, grep
			if errorsOnly {
				query.Stream = "stderr"
			}
			p := &logPrinter{out: cmd.OutOrStdout(), json: a.json}
			if !a.json {
				// It takes the colours out when the output is not a terminal.
				out := colorprofile.NewWriter(cmd.OutOrStdout(), os.Environ())
				if os.Getenv("NO_COLOR") != "" {
					// It wins over the variables that force colours.
					out.Profile = colorprofile.NoTTY
				}
				p.out = out
				if len(shown) > 1 {
					p.names = nameTags(ws.Services, shown, cmd.OutOrStdout())
					p.profile = out.Profile
				}
			}
			past, err := p.past(cmd.Context(), c, ws.ID, query, all, func() {
				if tail == "" && !a.json {
					fmt.Fprintf(cmd.ErrOrStderr(), "Only the last %d lines are shown, see --tail and --since.\n", defaultTail)
				}
			})
			if err != nil {
				return err
			}
			if !follow {
				return p.print(past.Unfinished)
			}
			err = p.follow(cmd.Context(), c, ws.ID, api.LogQuery{
				Services: services, After: past.Cursor, First: true, Limit: api.MaxLogLimit, Grep: query.Grep, Stream: query.Stream,
			})
			if errors.Is(err, io.EOF) {
				if !a.json {
					fmt.Fprintln(cmd.ErrOrStderr(), "The daemon stopped.")
				}
				return nil
			}
			return err
		},
	}
	command.Flags().BoolVar(&follow, "follow", false, "keep printing the new lines")
	command.Flags().StringVarP(&tail, "tail", "n", "", "print the last `n` lines, or all")
	command.Flags().StringVar(&grep, "grep", "", "print only the lines that have this `text`")
	command.Flags().BoolVar(&errorsOnly, "stderr", false, "print only what the services wrote on their standard error")
	command.Flags().StringVar(&since, "since", "", "print the lines since a `time`, such as 10m, 2h or 2026-12-31T08:00:00Z")
	return command
}

// logQuery turns the flags into a query. all asks for every line that matches.
// Otherwise the limit is the number of lines to print, which may be more than
// one page.
func logQuery(tail, since string) (query api.LogQuery, all bool, err error) {
	query.Limit = defaultTail
	if since != "" {
		if query.Since, err = parseSince(since); err != nil {
			return query, false, err
		}
		all = true
	}
	switch tail {
	case "":
	case "all":
		all = true
	default:
		count, err := strconv.Atoi(tail)
		if err != nil || count < 0 {
			return query, false, usage("--tail needs a number of lines or all, not %q", tail)
		}
		query.Limit, all = count, false
	}
	return query, all, nil
}

// parseSince accepts a duration before now, or a date.
func parseSince(text string) (time.Time, error) {
	if ago, err := time.ParseDuration(text); err == nil && ago >= 0 {
		return time.Now().Add(-ago), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if date, err := time.ParseInLocation(layout, text, time.Local); err == nil {
			return date, nil
		}
	}
	return time.Time{}, usage("--since needs a duration such as 10m or a date such as 2026-12-31T08:00:00Z, not %q", text)
}

type logPrinter struct {
	out  io.Writer
	json bool
	// names are shown before each line, unless there are none.
	names   nametag.Tags
	profile colorprofile.Profile
}

// nameTags returns the names to show. On a terminal a long one is cut, as in the
// terminal UI. A file or another program gets it whole.
func nameTags(all, shown []api.Service, out any) nametag.Tags {
	limit := 0
	if file, ok := out.(*os.File); ok {
		if width, _, err := term.GetSize(file.Fd()); err == nil && width > 0 {
			limit = nametag.Limit(width)
		}
	}
	return nametag.New(all, shown, limit)
}

// past prints the lines that are there, and returns the page to go on from.
// older is called before that when the limit leaves some out.
func (p *logPrinter) past(
	ctx context.Context, c *client.Client, id string, query api.LogQuery, all bool, older func(),
) (api.LogPage, error) {
	if all {
		query.First, query.Limit = true, api.MaxLogLimit
		for {
			page, err := c.Logs(ctx, id, query)
			if err == nil {
				err = p.print(page.Lines)
			}
			if err != nil || !page.More {
				return page, err
			}
			query.After = page.Cursor
		}
	}

	// Pages come from the last one backwards.
	var last api.LogPage
	var pages [][]api.LogLine
	for missing, more := query.Limit, true; more; {
		query.Limit = min(max(1, missing), api.MaxLogLimit)
		page, err := c.Logs(ctx, id, query)
		if err != nil {
			return page, err
		}
		if last.Cursor == 0 {
			last = page
		}
		if missing == 0 {
			break
		}
		pages = append(pages, page.Lines)
		missing -= len(page.Lines)
		if more = page.More && missing > 0; more {
			query.Before = page.Lines[0].Seq
		} else if page.More {
			older()
		}
	}
	for _, lines := range slices.Backward(pages) {
		if err := p.print(lines); err != nil {
			return last, err
		}
	}
	return last, nil
}

func (p *logPrinter) follow(ctx context.Context, c *client.Client, id string, query api.LogQuery) error {
	stream, err := c.FollowLogs(ctx, id, query)
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		page, err := stream.Next()
		if errors.Is(err, io.EOF) {
			return err
		}
		if err != nil {
			return fmt.Errorf("the daemon ended unexpectedly: %w", err)
		}
		if page.Lost && !p.json {
			fmt.Fprintln(p.out, "--- some lines are missing here, they were removed before they could be printed ---")
		}
		if err := p.print(page.Lines); err != nil {
			return err
		}
	}
}

// print writes all the lines at once, because the writer that handles the
// colours would not recognise a sequence that comes in two parts.
func (p *logPrinter) print(lines []api.LogLine) error {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	for _, line := range lines {
		if p.json {
			line.Text = ansi.Strip(line.Text)
			if err := encoder.Encode(line); err != nil {
				return err
			}
			continue
		}
		if p.names.Width > 0 {
			tag := p.names.Of(line.Service)
			out.WriteString(tag.Style(p.profile).Render(tag.Label) + " | ")
		}
		out.WriteString(describeLine(line))
		out.WriteByte('\n')
	}
	_, err := p.out.Write(out.Bytes())
	return err
}

// describeLine is the text of a line. The marks are faint on a terminal.
func describeLine(line api.LogLine) string {
	source := ""
	if line.Source != api.LogSourceService {
		source = line.Source
	}
	if line.Type == api.LogOutput {
		if source != "" {
			return source + " | " + line.Text
		}
		return line.Text
	}
	what := line.Text
	if line.Type == api.LogStart {
		what = api.LogStarted + " " + line.Text
	}
	what = strings.TrimSpace(source + " " + what)
	return fmt.Sprintf("\x1b[2m--- %s, %s ---\x1b[m", what, line.Time.Local().Format("2006-01-02 15:04:05"))
}
