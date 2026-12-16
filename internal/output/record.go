package output

import (
	"bytes"
	"strconv"
	"strings"
	"time"
)

// Kind tells what a line is.
type Kind string

const (
	// Output and Errors come from the two outputs of a program.
	Output Kind = "o"
	Errors Kind = "e"
	// Start and End are written by LazyDev around each run.
	Start Kind = "start"
	End   Kind = "end"
)

// Line is one line of the output of a service.
type Line struct {
	// Service is the id that the run was opened with. It is the name of the
	// folder, and not repeated in the files.
	Service string
	// Seq grows by at least one with each line, whatever the service. It gives
	// the order in which the lines of all the services arrived, also after the
	// daemon restarted. It is 0 for a line that is not finished.
	Seq  uint64
	Time time.Time
	// Run is the Seq of the line that started the run.
	Run uint64
	// Source says what printed the line when it is not the service itself.
	Source string
	Kind   Kind
	// Cut tells that the line was too long, and goes on in the next one of the
	// same run and kind.
	Cut  bool
	Text string
}

// A record is a line of a file:
//
//	<seq> <microseconds since 1970> <run>[/<source>] <kind>[+] <text>
//
// The plus sign stands for Cut. The text has no control characters but tabs
// and the sequences of colours, so a person can read these files.

func (l Line) appendTo(buffer []byte) []byte {
	buffer = append(strconv.AppendUint(buffer, l.Seq, 10), ' ')
	buffer = append(strconv.AppendInt(buffer, l.Time.UnixMicro(), 10), ' ')
	buffer = strconv.AppendUint(buffer, l.Run, 10)
	if l.Source != "" {
		buffer = append(append(buffer, '/'), l.Source...)
	}
	buffer = append(append(buffer, ' '), l.Kind...)
	if l.Cut {
		buffer = append(buffer, '+')
	}
	buffer = append(buffer, ' ')
	return append(append(buffer, l.Text...), '\n')
}

// parse reads a record without its line end. It returns false for one that a
// power cut or a person damaged.
func parse(record []byte) (Line, bool) {
	seq, date, rest, ok := parseHead(record)
	if !ok {
		return Line{}, false
	}
	origin, rest, _ := bytes.Cut(rest, []byte(" "))
	kind, text, ok := bytes.Cut(rest, []byte(" "))
	if !ok {
		return Line{}, false
	}
	first, source, _ := strings.Cut(string(origin), "/")
	run, err := strconv.ParseUint(first, 10, 64)
	name, cut := strings.CutSuffix(string(kind), "+")
	line := Line{
		Seq: seq, Time: time.UnixMicro(date), Run: run, Source: source, Kind: Kind(name), Cut: cut, Text: string(text),
	}
	switch line.Kind {
	case Output, Errors, Start, End:
		return line, err == nil
	}
	return Line{}, false
}

// parseHead reads what a search needs.
func parseHead(record []byte) (seq uint64, date int64, rest []byte, ok bool) {
	first, rest, _ := bytes.Cut(record, []byte(" "))
	second, rest, ok := bytes.Cut(rest, []byte(" "))
	seq, err := strconv.ParseUint(string(first), 10, 64)
	if err != nil || !ok {
		return 0, 0, nil, false
	}
	date, err = strconv.ParseInt(string(second), 10, 64)
	return seq, date, rest, err == nil
}
