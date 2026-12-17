package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

const completed = `name: shop
services:
  orders:
    command: sleep 1000
    configs: { debug: { command: sleep 999 } }
    files: [{ target: .env, set: { A: b } }]
  billing:
    command: sleep 1000
    remotes: { integration: https://billing.int.example.com }
  orders-db: { image: busybox:1.37, data: /data }
presets:
  front-only: { billing: integration }
`

// complete asks for the words that a shell would offer after these arguments.
func (term *terminal) complete(args ...string) string {
	term.t.Helper()
	var words []string
	for line := range strings.Lines(term.must(append([]string{"__complete"}, args...)...)) {
		if strings.HasPrefix(line, ":") {
			break
		}
		words = append(words, strings.TrimSuffix(line, "\n"))
	}
	return strings.Join(words, " ")
}

func TestCompletion(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, completed)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"up", ""}, "orders billing orders-db"},
		{[]string{"logs", "orders", ""}, "billing orders-db"},
		{[]string{"mode", ""}, "orders billing orders-db"},
		{[]string{"mode", "billing", ""}, "local\ton this machine off\tnowhere integration\thttps://billing.int.example.com"},
		{[]string{"config", ""}, "orders"},
		{[]string{"config", "orders", ""}, "default debug"},
		{[]string{"preset", ""}, "front-only"},
		{[]string{"up", "--preset", ""}, "front-only"},
		{[]string{"db", "reset", ""}, "orders-db"},
		{[]string{"files", "restore", "orders", ""}, ".env"},
		{[]string{"render", ""}, "orders billing orders-db"},
		{[]string{"render", "orders", ""}, ""},
		{[]string{"validate", ""}, "yaml yml"},
		{[]string{"logs", "--tail", ""}, "all"},
		{[]string{"logs", "--grep", ""}, ""},
		{[]string{"guide", ""}, ""},
		{[]string{"ls", ""}, ""},
	} {
		if got := term.complete(test.args...); got != test.want {
			t.Errorf("lazydev %s<tab> offers %q, want %q", strings.Join(test.args, " "), got, test.want)
		}
	}
	// -w takes the name of a personal workspace, whose services come next.
	testkit.Write(t, filepath.Join(term.user, ".config", "lazydev", "blog.yaml"), "services: { front: { command: sleep 1000 } }\n")
	if got := term.complete("-w", ""); got != "blog" {
		t.Errorf("-w offers %q", got)
	}
	if got := term.complete("-w", "blog", "up", ""); got != "front" {
		t.Errorf("-w blog up offers %q", got)
	}
	// Completing a word never starts the daemon.
	if out := term.must("daemon", "status"); out != "The daemon is not running.\n" {
		t.Errorf("daemon status after the completions: %s", out)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		if out, err := exec.Command(binary, "completion", shell).Output(); err != nil || !strings.Contains(string(out), "__complete") {
			t.Errorf("completion %s: %v", shell, err)
		}
	}
}
