package e2e

import (
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestLogsForAnAgent(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  orders: { command: "echo GET /orders; sleep 0.1; printf '\\033[31mError: no database\\033[0m\\n' >&2; sleep 0.1; echo GET /health; exit 3" }
`)
	term.run("up")
	testkit.WaitFor(t, "the end of orders", func() bool { return term.status()["orders"].State == api.StateFailed })
	for want, args := range map[string][]string{
		"--- started, DATE ---\nError: no database\n--- ended with exit code 3, DATE ---\n": {"--stderr"},
		"Error: no database\n--- ended with exit code 3, DATE ---\n":                        {"orders", "--stderr", "-n", "2"},
		"GET /orders\nGET /health\n":                                                        {"--grep", "get"},
		"GET /health\n":                                                                     {"--grep", "GET", "--tail", "1"},
		"":                                                                                  {"--grep", "Get"},
	} {
		if got := term.logs(args...); got != want {
			t.Errorf("logs %v:\n%s\nwant\n%s", args, got, want)
		}
	}
}
