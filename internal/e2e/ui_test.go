package e2e

import (
	"context"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

// ui opens the UI in this process, with a daemon that is the real program.
func (term *terminal) ui() *testkit.Screen {
	term.t.Helper()
	return term.uiWith(binary)
}

// uiWith chooses the program that the UI starts as its daemon.
func (term *terminal) uiWith(program string) *testkit.Screen {
	term.t.Helper()
	return testkit.NewScreen(term.t, tui.New(term.t.Context(), tui.Options{
		Home: home.Home{Dir: term.home}, Program: program, Workspace: api.OpenRequest{Dir: term.dir},
	}), 120, 35)
}

func TestUIStartsTheDaemon(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	screen := term.ui()
	screen.ExpectLine("○ web")
	screen.Press("R")
	screen.ExpectLine("shop", "2/2")
	if state := term.status()["web"].State; state != api.StateRunning {
		t.Errorf("web is %s", state)
	}
}

func TestUISurvivesACrashOfTheDaemon(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	term.must("up")
	screen := term.ui()
	screen.ExpectLine("shop", "2/2")

	kill(t, term.daemonPID())
	// Another daemon starts, and stops what the first one left.
	screen.Expect("Daemon lost", "ended unexpectedly")
	screen.Press("esc")
	screen.ExpectLine("○ orders")
	screen.Press("space")
	screen.ExpectLine("● orders")
	screen.ExpectLine("shop", "1/2")
	// The logs go on after those that the first daemon wrote.
	testkit.WaitFor(t, "both runs of orders", func() bool { return strings.Count(screen.Text(), "── started, ") == 2 })
}

// The daemon dies between the question and the answer, and cannot come back.
func TestUIAnswersAQuestionWithoutADaemon(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "services: { db: { image: postgres:18, data: /data } }\n")
	term.must("status")
	screen := term.uiWith("/nowhere/lazydev")
	screen.ExpectLine("○ db")
	screen.Press("3", "D")
	screen.Expect("This destroys all the data of db")
	kill(t, term.daemonPID())
	screen.Expect("Daemon lost")
	screen.Press("enter")
	screen.ExpectLine("Disabled: the daemon does not answer yet")
}

func TestUIStartsAStoppedDaemonWhenAsked(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	screen := term.ui()
	screen.ExpectLine("○ orders")
	term.must("daemon", "stop")
	screen.Expect("Start it again?")
	if out := term.must("daemon", "status"); !strings.Contains(out, "not running") {
		t.Errorf("the UI started the daemon without asking: %s", out)
	}
	screen.Press("enter")
	screen.ExpectNo("Daemon stopped", "Connecting")
	screen.Press("space")
	screen.ExpectLine("● orders")
}

// A script that runs lazydev without a command must not hang.
func TestNoUIWithoutATerminal(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	out := term.must()
	if !strings.Contains(out, "Usage:") || strings.Contains(out, "\x1b") {
		t.Errorf("lazydev without a terminal prints:\n%s", out)
	}
	if status := term.must("daemon", "status"); !strings.Contains(status, "not running") {
		t.Errorf("the help started a daemon: %s", status)
	}
}

// The UI knows its home from its options. The daemon that it starts must get
// the same one, not the home of the user.
func TestDaemonGetsTheHomeOfItsClient(t *testing.T) {
	term := newTerminal(t, "")
	t.Setenv("HOME", term.user)
	t.Setenv(home.Variable, "")
	ctx, cancel := context.WithTimeout(t.Context(), testkit.Patience)
	defer cancel()
	c, err := client.Connect(ctx, home.Home{Dir: term.home}, binary)
	if err != nil {
		t.Fatal(err)
	}
	if daemon, err := c.Daemon(ctx); err != nil || daemon.Home != term.home {
		t.Errorf("the daemon runs in %q, want %q (%v)", daemon.Home, term.home, err)
	}
}
