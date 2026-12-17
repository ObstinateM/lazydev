package daemon_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// withSeed has a task and a seed that use the address of billing, then a task
// that may use a remote one.
func withSeed(t *testing.T) string {
	seed := strings.Replace(seeded("x", ""), `seed: { command: "x" }`, `seed: { command: "echo run $URL >> runs", env: { URL: "${billing.url}" } }`, 1)
	return fmt.Sprintf(`services:
  billing: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://billing.example.com } }
  load: { type: task, command: touch loaded, env: { URL: "${billing.url}" } }
  free: { type: task, command: touch freed, env: { URL: "${billing.url}" }, allow_remote: true }
  db: %s
presets: { away: { billing: int }, off: { billing: "off", load: "off", free: "off", db: "off" } }
`, testkit.FreePort(t), seed)
}

func TestPresetSaysWhatWouldBeSkipped(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, withSeed(t))
	if got, want := preview(t, ws, "away"), "billing local>int; load skips task; db skips seed"; got != want {
		t.Errorf("the preset would change %q, want %q", got, want)
	}
	// What was skipped before is no news.
	ws = setPreset(t, c, ws, "away")
	if got := preview(t, ws, "away"); got != "" {
		t.Errorf("the preset in force would change %q", got)
	}
	if got, want := preview(t, ws, ""), "billing int>local"; got != want {
		t.Errorf("going back would change %q, want %q", got, want)
	}
	// Nothing is skipped where nothing would run.
	ws = setPreset(t, c, ws, "off")
	if got, want := preview(t, ws, "away"), "billing off>int; load off>local skips task; free off>local; db off>local skips seed"; got != want {
		t.Errorf("the preset would change %q, want %q", got, want)
	}
}

func TestUpWithAPresetThatSkipsASeed(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, withSeed(t))
	result, err := c.UpPreset(t.Context(), ws.ID, "away")
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result.Failures, err)
	}
	now := waitStates(t, c, ws, "billing=remote load=skipped free=done db=running")
	const reason = "billing is remote (int), and the seed has no allow_remote: true"
	if seed := service(t, now, "db").Seed; started(ws, "runs") || started(ws, "loaded") || seed.Skipped != reason {
		t.Errorf("unexpected seed: %+v", seed)
	}

	// A database that runs is past its seed.
	down(t, c, ws)
	succeeds(t)(c.Reset(t.Context(), ws.ID, "db"))
	now = setPreset(t, c, ws, "")
	mustUp(t, c, now)
	waitStates(t, c, ws, "billing=running load=done free=done db=running")
	if seed := seedOf(t, c, ws, "db"); done(seed) != "true" {
		t.Errorf("unexpected seed: %+v", seed)
	}
	if got, want := preview(t, current(t, c, ws), "away"), "billing local>int stops; load skips task"; got != want {
		t.Errorf("the preset would change %q, want %q", got, want)
	}
}
