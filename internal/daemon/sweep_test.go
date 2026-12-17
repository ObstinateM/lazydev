package daemon_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// The logs and the choices of a workspace whose file is gone stay for 30 days
// after its last use. The next daemon after that removes them.
func TestWorkspacesWhoseFileIsGoneAreSweptAfter30Days(t *testing.T) {
	const day = 24 * time.Hour
	c, h := testkit.Daemon(t, "")
	gone := open(t, c, "services: { a: { command: echo gone, remotes: { int: http://example.com } } }\n")
	kept := open(t, c, "services: { b: { command: echo kept } }\n")
	launch(t, c, gone)
	launch(t, c, kept)
	expectLogs(t, c, gone, "a", "[start]\ngone\n[end ended with exit code 0]")
	expectLogs(t, c, kept, "b", "[start]\nkept\n[end ended with exit code 0]")
	if _, err := c.SetMode(t.Context(), gone.ID, api.ModeRequest{Services: []string{"a"}, Mode: "int"}); err != nil {
		t.Fatal(err)
	}
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone.File); err != nil {
		t.Fatal(err)
	}

	goneLogs := filepath.Join(h.Logs(), service(t, gone, "a").ID)
	goneChoices := filepath.Join(h.Choices(), gone.ID+".json")
	keptLogs := filepath.Join(h.Logs(), service(t, kept, "b").ID)
	later := func(days time.Duration) {
		t.Helper()
		c, _ := testkit.Daemon(t, h.Dir, func(o *daemon.Options) {
			o.Now = func() time.Time { return time.Now().Add(days * day) }
		})
		if err := c.StopDaemon(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	exists := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}

	later(29)
	if !exists(goneLogs) || !exists(goneChoices) {
		t.Fatalf("after 29 days: logs %v, choices %v, want both", exists(goneLogs), exists(goneChoices))
	}
	later(31)
	if exists(goneLogs) || exists(goneChoices) {
		t.Errorf("after 31 days: logs %v, choices %v, want neither", exists(goneLogs), exists(goneChoices))
	}
	// Its file is there, so nothing of it goes, however old.
	if !exists(keptLogs) {
		t.Error("the logs of a workspace whose file exists were removed")
	}
}

// The sweep never touches the data of a database. The list of volumes shows it,
// with its file that is gone.
func TestVolumesOfAWorkspaceWhoseFileIsGoneStay(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+image(idle, ", data: /data")+"\n")
	up(t, c, ws, "db=running")
	down(t, c, ws)
	kept := volumes(t, h)
	if len(kept) != 1 {
		t.Fatalf("volumes = %v", kept)
	}
	listed, err := c.Volumes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := api.Volume{Name: kept[0], Service: ws.Name + "/db", Path: "/data", File: ws.File}
	if len(listed) != 1 || listed[0] != want {
		t.Fatalf("volumes = %+v, want %+v", listed, want)
	}
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(ws.File); err != nil {
		t.Fatal(err)
	}

	c, _ = testkit.Daemon(t, h.Dir, func(o *daemon.Options) {
		o.Now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	})
	if now := volumes(t, h); !slices.Equal(now, kept) {
		t.Errorf("volumes after the sweep = %v, want %v", now, kept)
	}
	listed, err = c.Volumes(t.Context())
	want.Gone = true
	if err != nil || len(listed) != 1 || listed[0] != want {
		t.Errorf("volumes = %+v, %v, want %+v", listed, err, want)
	}
}
