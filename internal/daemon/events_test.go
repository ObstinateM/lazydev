package daemon_test

import (
	"errors"
	"io"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestEventsFollowTheState(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 } }\n")

	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	// Fast changes may be merged, but the last state always arrives.
	expect := func(id string, want api.State) api.Service {
		t.Helper()
		for {
			event, err := events.Next()
			if err != nil {
				t.Fatalf("waiting for %s: %v", want, err)
			}
			if event.Type != api.EventWorkspace || event.Workspace == nil {
				t.Fatalf("unexpected event: %+v", event)
			}
			if event.Workspace.ID == id && event.Workspace.Services[0].State == want {
				return event.Workspace.Services[0]
			}
		}
	}

	expect(ws.ID, api.StateStopped)
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	if running := expect(ws.ID, api.StateRunning); running.PID == nil {
		t.Error("a running service came without its process id")
	}
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	expect(ws.ID, api.StateStopped)

	other := open(t, c, "services: { b: { command: exit 4 } }\n")
	expect(other.ID, api.StateStopped)
	if _, err := c.Up(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if failed := expect(other.ID, api.StateFailed); *failed.ExitCode != 4 {
		t.Errorf("exit code = %d, want 4", *failed.ExitCode)
	}
}

func TestEventsEndWithTheDaemon(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: sleep 1000 } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	var last api.State
	for {
		event, err := events.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("the stream broke: %v", err)
		}
		last = event.Workspace.Services[0].State
	}
	if last != api.StateStopped {
		t.Errorf("the last event says %s, want stopped", last)
	}
}
