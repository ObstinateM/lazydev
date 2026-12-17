package api

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

const (
	// DefaultLogLimit and MaxLogLimit are numbers of lines for LogQuery.Limit.
	DefaultLogLimit = 1000
	MaxLogLimit     = 10000
)

// LogLine is one line that a service printed, or the mark of the start or the
// end of one of its runs. `lazydev logs --json` prints it, with the colours
// taken out of the text.
type LogLine struct {
	// Seq grows with each line, whatever the service, so it gives the order in
	// which the lines of several services arrived. It is 0 for an unfinished
	// line.
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Service string    `json:"service"`
	// Run is the same for all the lines of one run, from start to end. It is
	// the Seq of the line that marks the start.
	Run uint64 `json:"run"`
	// Source is what printed the line: LogSourceService, LogSourceSeed, or a name
	// that later versions add.
	Source string  `json:"source"`
	Type   LogType `json:"type"`
	// Stream is "stdout" or "stderr", and empty for a mark.
	Stream string `json:"stream"`
	// Text has no line end. Its only control characters are tabs and colour
	// sequences, see LogPage for what they look like. For LogEnd it
	// says how the run ended.
	Text string `json:"text"`
	// Cut tells that a very long line goes on in the next one of the same run
	// and stream.
	Cut bool `json:"cut"`
	// Unfinished tells that the line has no end yet, as a question that waits
	// for an answer. It comes again once it has one.
	Unfinished bool `json:"unfinished"`
}

const (
	// LogSourceService is the source of what the service itself prints.
	LogSourceService = "service"
	// LogSourceSeed is the one of the command that fills a database.
	LogSourceSeed = "seed"
)

// LogType tells what a line is. Clients must accept types they do not know.
type LogType string

const (
	LogOutput LogType = "output"
	LogStart  LogType = "start"
	LogEnd    LogType = "end"
)

// LogStarted is what clients show for a LogStart, whose text may be empty. A
// search finds it too.
const LogStarted = "started"

// LogPage is a part of the logs, the oldest line first.
//
// A line can be shown alone. It ends with the colours of the terminal, and each
// colour sequence in it replaces all those before: after a cut in the middle,
// the last one is enough.
type LogPage struct {
	Lines []LogLine `json:"lines"`
	// Cursor is the place right after these lines, for LogQuery.After. No line
	// is missing and none comes twice between this page and the next.
	Cursor uint64 `json:"cursor"`
	// More tells that the limit left lines out: older ones, or newer ones with
	// LogQuery.First.
	More bool `json:"more"`
	// Lost tells that lines after LogQuery.After were removed to make room,
	// before this page could have them.
	Lost bool `json:"lost"`
	// Unfinished has the current lines without an end. It replaces the one of
	// the page before.
	Unfinished []LogLine `json:"unfinished"`
}

// LogQuery selects lines. It travels in the URL of a GET request.
type LogQuery struct {
	// Services are names. Without any, the logs are those of all the services.
	Services []string
	// After and Before are places between two lines: the Cursor of a page, or
	// the Seq of a line, which is then left out.
	After, Before uint64
	// Since leaves out the lines that arrived before a date.
	Since time.Time
	// Limit is how many lines a page has at most. A page may have less, because
	// its size is limited too.
	Limit int
	// First takes the first of these lines when there are too many for a page,
	// instead of the last. A client that follows the logs then gets every line,
	// however late it is. Otherwise it jumps to the last ones.
	First bool
	// Grep keeps the lines that have this text. As in the search of the terminal
	// UI, the case only matters when the text has a capital letter.
	Grep string
	// Stream "stderr" keeps what services print there, with the marks of their
	// runs. "" keeps everything.
	Stream string
}

// Values is the form of the query in a URL.
func (q LogQuery) Values() url.Values {
	values := url.Values{}
	for _, service := range q.Services {
		values.Add("service", service)
	}
	for name, seq := range map[string]uint64{"after": q.After, "before": q.Before} {
		if seq > 0 {
			values.Set(name, strconv.FormatUint(seq, 10))
		}
	}
	if !q.Since.IsZero() {
		values.Set("since", q.Since.Format(time.RFC3339Nano))
	}
	if q.Limit > 0 {
		values.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.First {
		values.Set("first", "true")
	}
	if q.Grep != "" {
		values.Set("grep", q.Grep)
	}
	if q.Stream != "" {
		values.Set("stream", q.Stream)
	}
	return values
}

// ParseLogQuery reads what Values wrote.
func ParseLogQuery(values url.Values) (LogQuery, error) {
	q := LogQuery{Services: values["service"], Limit: DefaultLogLimit}
	read := map[string]func(text string) error{
		"after":  func(text string) (err error) { q.After, err = strconv.ParseUint(text, 10, 64); return },
		"before": func(text string) (err error) { q.Before, err = strconv.ParseUint(text, 10, 64); return },
		"since":  func(text string) (err error) { q.Since, err = time.Parse(time.RFC3339Nano, text); return },
		"first":  func(text string) (err error) { q.First, err = strconv.ParseBool(text); return },
		"grep":   func(text string) error { q.Grep = text; return nil },
		"stream": func(text string) error {
			if q.Stream = text; text != "stderr" {
				return errors.New(`it can only be "stderr"`)
			}
			return nil
		},
		"limit": func(text string) (err error) {
			if q.Limit, err = strconv.Atoi(text); err == nil && (q.Limit < 1 || q.Limit > MaxLogLimit) {
				err = fmt.Errorf("it must be between 1 and %d", MaxLogLimit)
			}
			return
		},
	}
	for name, set := range read {
		if text := values.Get(name); text != "" {
			if err := set(text); err != nil {
				return q, &Error{Code: CodeBadRequest, Message: fmt.Sprintf("invalid %s %q: %v", name, text, err)}
			}
		}
	}
	return q, nil
}
