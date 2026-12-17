// Package tui is the terminal UI. It looks and works like LazyGit, and it is
// only a client of the daemon: it shows the state that the daemon sends, and
// turns keys into requests.
//
// To extend it, write a panel, a tab or a menu in its own file. A key is one
// entry of a table, see binding. Slow work goes through background, and hands
// its result back as an update.
package tui

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
)

// Options say what the UI opens.
type Options struct {
	Home home.Home
	// Program is the path of lazydev, to start a daemon when none runs.
	Program string
	// Version is the one of this lazydev. The UI offers to replace a daemon with
	// another version, unless it is "".
	Version string
	// Workspace is the one to open first.
	Workspace api.OpenRequest
}

// Run shows the UI in the current terminal until the user quits.
func Run(ctx context.Context, options Options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, err := tea.NewProgram(New(ctx, options)).Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

// New returns the UI for a Bubble Tea program. The context ends its requests.
func New(ctx context.Context, options Options) tea.Model { return newModel(ctx, options) }
