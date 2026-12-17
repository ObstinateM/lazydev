package daemon_test

import (
	"fmt"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// A switch loses no data: a container that keeps some restarts without its seed,
// and one whose content would be lost is left to the user.
func TestSwitchOfImages(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	address := `, env: { PAY: "${pay.host}" }, ready: { command: "true" }`
	ws := open(t, c, fmt.Sprintf(`services:
  api: { command: sleep 1000, depends_on: [kept, cache] }
  kept: %s
  cache: %s
  proxy: %s
  other: %s
  pay: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://pay.int } }
`, image(idle, address+`, data: /a, seed: { command: echo seeded >> seeds }`), image(idle, address),
		image(idle, address+", on_change: restart"), image(idle, `, data: /a, ready: { command: "true" }`), testkit.FreePort(t)))
	const running = "api=running kept=running cache=running proxy=running other=running pay="
	before := up(t, c, ws, running+"running")

	result, err := c.SetMode(t.Context(), ws.ID, api.ModeRequest{Services: []string{"pay"}, Mode: "int", SwitchOptions: patient()})
	if err != nil || len(result.Failures) > 0 {
		t.Fatalf("%+v, %v", result.Failures, err)
	}
	if got, want := did(result), "kept restarted, proxy restarted, cache left, pay stopped"; got != want {
		t.Errorf("the switch did: %s\nwant %s", got, want)
	}
	after := waitStates(t, c, ws, running+"remote")
	for name, restarts := range map[string]bool{"api": false, "kept": true, "cache": false, "proxy": true, "other": false} {
		was, is := service(t, before, name), service(t, after, name)
		if is.StartedAt.Equal(*was.StartedAt) == restarts {
			t.Errorf("%s started at %s, then at %s", name, was.StartedAt, is.StartedAt)
		}
		if outdated := len(is.Outdated) > 0; outdated != (name == "cache") {
			t.Errorf("%s is outdated for %q", name, is.Outdated)
		}
	}
	if got := testkit.Read(beside(ws, "seeds")); got != "seeded" {
		t.Errorf("the seeds: %q", got)
	}
	expectSpared(t, c, ws)
}

// expectSpared checks that the container without data is still the user's to
// restart.
func expectSpared(t *testing.T, c *client.Client, ws api.Workspace) {
	t.Helper()
	restart(t, c, ws, "cache")
	if cache := service(t, current(t, c, ws), "cache"); len(cache.Outdated) > 0 {
		t.Errorf("cache is still outdated for %q", cache.Outdated)
	}
}
