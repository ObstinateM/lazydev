package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// presetFiles has one service for each way to make a file, then one whose
// config has its own files, a task and one that no preset touches.
const presetFiles = `services:
  billing: { command: sleep 1000, port: %d, ready: { command: "true" }, remotes: { int: https://b.int } }
  content: { command: sleep 1000, files: [{ target: content.txt, content: "to ${billing.url}" }] }
  template: { command: sleep 1000, files: [{ target: template.txt, template: model.tmpl }] }
  set:
    command: sleep 1000
    files: [{ target: .env, set: { URL: "${billing.url}" } }, { target: fixed.env, set: { A: 1 } }]
  orders:
    command: sleep 1000
    files: [{ target: orders.env, set: { URL: "${billing.url}" } }, { target: base.env, set: { A: 1 } }]
    configs:
      debug:
        files: [{ target: orders.env, set: { URL: "${billing.url}" } }, { target: debug.json, set: { verbose: true } }]
  check: { type: task, command: touch checked, files: [{ target: check.env, set: { URL: "${billing.url}" } }] }
  alone: { command: sleep 1000, files: [{ target: alone.env, set: { A: 1 } }] }
presets:
  away: { billing: int }
  debug: { orders: { config: debug } }
  both: { billing: int, orders: { config: debug } }
`

func TestPresetSaysWhichFilesWouldChange(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(presetFiles, testkit.FreePort(t)))
	dir := filepath.Dir(ws.File)
	testkit.Write(t, filepath.Join(dir, "model.tmpl"), "to ${billing.url}")
	if got, want := preview(t, current(t, c, ws), "both"), "billing local>int; orders +default>debug; check skips task"; got != want {
		t.Errorf("when nothing runs, the preview is\n%s\nwant\n%s", got, want)
	}

	for _, test := range []struct{ preset, want string }{
		{"away", "billing local>int stops; content restarts:content.txt; template restarts:template.txt; set restarts:.env; " +
			"orders restarts:orders.env; check skips task"},
		{"debug", "orders +default>debug restarts:debug.json,base.env"},
		{"both", "billing local>int stops; content restarts:content.txt; template restarts:template.txt; set restarts:.env; " +
			"orders +default>debug restarts:orders.env,debug.json,base.env; check skips task"},
	} {
		mustUp(t, c, ws)
		now := waitStates(t, c, ws, "billing=running content=running template=running set=running orders=running check=done alone=running")
		if got := preview(t, now, test.preset); got != test.want {
			t.Errorf("%s: the preview is\n%s\nwant\n%s", test.preset, got, test.want)
		}
		changes := now.Presets[slices.IndexFunc(now.Presets, func(p api.Preset) bool { return p.Name == test.preset })].Changes
		after := setPreset(t, c, ws, test.preset)
		for _, s := range after.Services {
			var said []string
			for _, change := range changes {
				if change.Service == s.Name {
					said = change.Outdated
				}
			}
			if s.State.Active() && !slices.Equal(said, s.Outdated) {
				t.Errorf("%s: %s is outdated by %v, not as in the preview", test.preset, s.Name, s.Outdated)
			}
		}
		// A preset chooses files, and only a start writes them.
		if _, err := os.Stat(filepath.Join(dir, "debug.json")); !os.IsNotExist(err) {
			t.Errorf("%s: a file of the config is there before the start: %v", test.preset, err)
		}
		setPreset(t, c, ws, "")
		down(t, c, ws)
	}
}

func TestUpWithAPresetWritesItsFiles(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, fmt.Sprintf(presetFiles, testkit.FreePort(t)))
	dir := filepath.Dir(ws.File)
	testkit.Write(t, filepath.Join(dir, "model.tmpl"), "to ${billing.url}")
	expect := func(want map[string]string) {
		t.Helper()
		for name, text := range want {
			if got := testkit.Read(filepath.Join(dir, name)); got != text {
				t.Errorf("%s = %q, want %q", name, got, text)
			}
		}
	}
	for range 2 { // each one starts from what the other one left
		for _, test := range []struct {
			preset string
			want   map[string]string
		}{
			{"both", map[string]string{
				"content.txt": "to https://b.int", "template.txt": "to https://b.int", ".env": "URL=https://b.int",
				"orders.env": "URL=https://b.int", "debug.json": "{\n  \"verbose\": true\n}", "base.env": "",
			}},
			{"away", map[string]string{"orders.env": "URL=https://b.int", "debug.json": "", "base.env": "A=1"}},
		} {
			result, err := c.UpPreset(t.Context(), ws.ID, test.preset)
			if err != nil || len(result.Failures) != 0 {
				t.Fatalf("%s: %+v, %v", test.preset, result.Failures, err)
			}
			now := waitStates(t, c, ws, "billing=remote content=running template=running set=running orders=running check=skipped alone=running")
			for _, s := range now.Services {
				if len(s.Outdated) != 0 {
					t.Errorf("%s: %s is outdated by %v after its start", test.preset, s.Name, s.Outdated)
				}
			}
			expect(test.want)
			down(t, c, ws)
		}
	}
}
