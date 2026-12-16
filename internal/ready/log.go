package ready

import (
	"bytes"
	"context"
	"fmt"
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

	mu    sync.Mutex
	line  []byte
	found bool
}

// Log succeeds once a line of the output matches the pattern. The result is an
// io.Writer that must receive this output.
func Log(pattern *regexp.Regexp) Check { return &logCheck{pattern: pattern} }

func (l *logCheck) Write(output []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for rest := output; len(rest) > 0 && !l.found; {
		part, after, ended := bytes.Cut(rest, []byte("\n"))
		l.line = append(l.line, part[:min(len(part), maxLine-len(l.line))]...)
		if rest = after; ended {
			l.look()
			l.line = l.line[:0]
		}
	}
	return len(output), nil
}

// Try also looks at the line that is not finished, since some programs wait
// for a long time before they end it.
func (l *logCheck) Try(context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.look(); !l.found {
		return fmt.Errorf(`no line of the output matches "%s"`, l.pattern)
	}
	return nil
}

func (l *logCheck) look() {
	l.found = l.found || l.pattern.MatchString(Plain(strings.TrimSuffix(string(l.line), "\r")))
}
