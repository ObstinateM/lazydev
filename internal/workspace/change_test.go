package workspace_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// A restart loses what an image without data holds, so it takes a word of the
// file to allow it.
func TestOnChange(t *testing.T) {
	ws, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), `services:
  orders: { command: run }
  web: { command: run, on_change: none }
  api: { command: run, on_change: restart }
  db: { image: postgres, data: /data }
  cache: { image: redis }
  mock: { image: wiremock, on_change: restart }
`))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]bool{
		"orders": {true, false}, "web": {false, false}, "api": {true, false},
		"db": {true, false}, "cache": {false, true}, "mock": {true, false},
	} {
		s := ws.Service(name)
		if got := [2]bool{s.RestartsOnChange(), s.Volatile()}; got != want {
			t.Errorf("%s: restarts and volatile are %v, want %v", name, got, want)
		}
	}
}

func TestOnChangeMistakes(t *testing.T) {
	for content, want := range map[string]string{
		"on_change: reload":                   `:4:16: on_change of service "web" must be restart or none, not "reload"`,
		"type: task\n    on_change: none":     `:5:16: service "web" is a task, which ends, so it cannot have on_change`,
		"configs: { a: { on_change: none } }": `unknown key "on_change" in config "a" of service "web"`,
	} {
		_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), "services:\n  web:\n    command: run\n    "+content+"\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v\nwant %s", content, err, want)
		}
	}
}
