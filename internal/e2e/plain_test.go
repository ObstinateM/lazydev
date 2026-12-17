package e2e

import (
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// A program reads plain text: no colour, no animation, no question.
func TestPlainOutputWithoutATerminal(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  a: { command: "printf '\\033[31mred\\033[0m\\n'; sleep 1000" }
  b: { command: "printf '\\033[32mgreen\\033[0m\\n'; exit 3", depends_on: [a] }
`)
	term.run("up", "--wait")
	testkit.WaitFor(t, "the end of b", func() bool { return term.status()["b"].State == api.StateFailed })
	for _, args := range [][]string{
		{"up", "--wait"}, {"status"}, {"logs"}, {"validate"}, {"db", "reset", "a"}, {"down"}, {"nope"}, {},
	} {
		stdout, stderr, _ := term.run(args...)
		if strings.Contains(stdout+stderr, "\x1b") || strings.Contains(stdout+stderr, "\r") {
			t.Errorf("lazydev %v prints control characters: %q", args, stdout+stderr)
		}
	}
	// NO_COLOR wins over the variables that force colours.
	term.env = []string{"NO_COLOR=1", "CLICOLOR_FORCE=1", "TERM=xterm-256color"}
	if out := term.logs(); strings.Contains(out, "\x1b") || !strings.Contains(out, "red") {
		t.Errorf("with NO_COLOR: %q", out)
	}
}
