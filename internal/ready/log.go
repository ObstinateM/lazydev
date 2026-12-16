package ready

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
)

// maxLine is how much of one line is kept for the pattern.
const maxLine = 64 << 10

// escapes matches the colours and other control sequences of a terminal. They
// may sit in the middle of the words that a pattern looks for.
var escapes = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

// Plain returns a text without the control sequences of a terminal.
func Plain(text string) string { return escapes.ReplaceAllString(text, "") }

type logCheck struct {
	pattern *regexp.Regexp

	mu      sync.Mutex
	outputs []*logOutput
	found   bool
}

// logOutput is one output of the program, with its current line.
type logOutput struct {
	check *logCheck
	line  []byte
}

// Log succeeds once a line of the output matches the pattern. The result is a
// Listener.
func Log(pattern *regexp.Regexp) Check { return &logCheck{pattern: pattern} }

// Listener is a Check that needs the output of the program. Listen returns
// where one of the outputs must be written.
type Listener interface{ Listen() io.Writer }

func (l *logCheck) Listen() io.Writer {
	l.mu.Lock()
	defer l.mu.Unlock()
	output := &logOutput{check: l}
	l.outputs = append(l.outputs, output)
	return output
}

func (o *logOutput) Write(output []byte) (int, error) {
	o.check.mu.Lock()
	defer o.check.mu.Unlock()
	for rest := output; len(rest) > 0 && !o.check.found; {
		part, after, ended := bytes.Cut(rest, []byte("\n"))
		o.line = append(o.line, part[:min(len(part), maxLine-len(o.line))]...)
		if rest = after; ended {
			o.look()
			o.line = o.line[:0]
		}
	}
	return len(output), nil
}

// Try also looks at the line that is not finished, since some programs wait
// for a long time before they end it.
func (l *logCheck) Try(context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, output := range l.outputs {
		output.look()
	}
	if !l.found {
		return fmt.Errorf(`no line of the output matches "%s"`, l.pattern)
	}
	return nil
}

func (o *logOutput) look() {
	text := Plain(strings.TrimSuffix(string(o.line), "\r"))
	o.check.found = o.check.found || o.check.pattern.MatchString(text)
}
