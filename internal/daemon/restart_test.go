package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func slowRestarts(options *daemon.Options) { options.RestartDelay = time.Hour }

// runs counts the runs of a service that writes a line at the start of each.
func runs(ws api.Workspace) int { return len(strings.Fields(testkit.Read(beside(ws, "runs")))) }

func TestCrashedServiceStaysDownByDefault(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: echo run >> runs; exit 5 }, b: { command: echo, restart: no } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "a=failed b=exited")
	a := service(t, now, "a")
	if *a.ExitCode != 5 || a.Restarts != 0 || a.RestartAt != nil || a.Error != "" {
		t.Errorf("%+v", a)
	}
}

func TestRestartOnFailure(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	t.Setenv("COLOR", "red")
	ws := open(t, c, `services:
  a:
    command: echo $COLOR >> runs; [ $(wc -l < runs) -ge 4 ] || exit 1; touch up; sleep 1000
    restart: on-failure
    ready: { command: test -e up }
  b: { command: sleep 1000, depends_on: [a] }
  good: { command: echo good >> good, restart: on-failure }
`)
	if _, err := c.Up(t.Context(), ws.ID, "b"); err != nil {
		t.Fatal(err)
	}
	// The service that waits for it is patient.
	now := waitStates(t, c, ws, "a=running b=running good=stopped")
	if a := service(t, now, "a"); a.Restarts != 3 || a.Error != "" || a.RestartAt != nil || !a.Ready {
		t.Errorf("%+v", a)
	}
	// The runs that nobody asked for get the variables of the one that was.
	waitFile(t, ws, "runs", "red\nred\nred\nred")

	if _, err := c.Up(t.Context(), ws.ID, "good"); err != nil {
		t.Fatal(err)
	}
	waitStates(t, c, ws, "a=running b=running good=exited")
	waitFile(t, ws, "good", "good")
}

func TestRestartsStopAfterTooManyFailures(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  a: { command: "echo run >> runs; mkdir run.$(wc -l < runs | tr -d ' '); exit 7", restart: on-failure, ready: { log: never } }
  b: { command: touch b, depends_on: [a] }
`)
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "a=failed b=failed")
	a, b := service(t, now, "a"), service(t, now, "b")
	if runs(ws) != 6 || a.Restarts != 5 || a.Error != "ended with exit code 7 before it was ready, gave up after 5 restarts" {
		t.Errorf("%d runs, %+v", runs(ws), a)
	}
	if b.Error != "not started, because a failed" {
		t.Errorf("%+v", b)
	}
	// Each delay is at least twice the one before.
	began := func(n string) time.Time {
		folder, err := os.Stat(beside(ws, "run."+n))
		if err != nil {
			t.Fatal(err)
		}
		return folder.ModTime()
	}
	for i, least := 1, testkit.RestartDelay; i <= 5; i, least = i+1, 2*least {
		if gap := began(string(rune('1' + i))).Sub(began(string(rune('0' + i)))); gap < least {
			t.Errorf("restart %d came after %s, want at least %s", i, gap, least)
		}
	}
}

func TestLongRunStartsTheCountAgain(t *testing.T) {
	c, _ := testkit.Daemon(t, "", func(options *daemon.Options) { options.RestartDelay = 5 * time.Millisecond })
	ws := open(t, c, `services:
  a: { command: 'echo run >> runs; [ $(wc -l < runs) -ne 5 ] || sleep 0.5; exit 1', restart: on-failure }
`)
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, c, ws.ID, "a", api.StateFailed)
	// Four failures in a row, then a run that lasts and the five restarts.
	if got := runs(ws); got != 10 {
		t.Errorf("%d runs, want 10", got)
	}
}

func TestDownCancelsARestart(t *testing.T) {
	c, h := testkit.Daemon(t, "", slowRestarts)
	ws := open(t, c, "services: { a: { command: echo run >> runs; exit 1, restart: on-failure } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	a := waitState(t, c, ws.ID, "a", api.StateRestarting)
	if a.RestartAt == nil || time.Until(*a.RestartAt) < 50*time.Minute || a.Restarts != 1 || a.Error != "ended with exit code 1" {
		t.Errorf("%+v", a)
	}
	result, err := c.Down(t.Context(), ws.ID)
	if err != nil || states(result.Workspace) != "a=stopped" {
		t.Fatalf("%+v, %v", result, err)
	}
	if a := result.Workspace.Services[0]; a.RestartAt != nil || a.Restarts != 0 || a.Error != "" {
		t.Errorf("%+v", a)
	}
	if left, _ := filepath.Glob(filepath.Join(h.Runs(), "*")); len(left) != 0 || runs(ws) != 1 {
		t.Errorf("%d runs, records %v", runs(ws), left)
	}
}

func TestUpDoesNotWaitForARestart(t *testing.T) {
	c, _ := testkit.Daemon(t, "", slowRestarts)
	ws := open(t, c, "services: { a: { command: 'echo run >> runs; [ -e fixed ] || exit 1; sleep 1000', restart: on-failure } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, c, ws.ID, "a", api.StateRestarting)
	touch(t, ws, "fixed")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, c, ws.ID, "a", api.StateRunning)
	waitFile(t, ws, "runs", "run\nrun")
}
