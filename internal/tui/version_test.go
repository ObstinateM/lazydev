package tui_test

import (
	"testing"

	"github.com/ObstinateM/lazydev/internal/daemon"
)

func olderDaemon(o *daemon.Options) { o.Version = "v1.0.0" }

// No is an answer: the old daemon goes on, and the question does not come back.
func TestOlderDaemonCanStay(t *testing.T) {
	shop := newShop(t, twoServices, olderDaemon)
	shop.up("orders")
	screen := shop.start(120, 35)
	screen.Expect("Daemon out of date", "The daemon runs v1.0.0, older than this lazydev v1.2.3",
		"These services stop, then start again", "orders in shop")
	screen.Press("esc")
	screen.ExpectNo("Daemon out of date")
	screen.Press("j", "j", "space")
	screen.ExpectLine("● web")
	screen.ExpectNo("Daemon out of date")
}

func TestOlderDaemonWithNothingRunning(t *testing.T) {
	shop := newShop(t, twoServices, olderDaemon)
	screen := shop.start(120, 35)
	screen.Expect("Daemon out of date", "Nothing runs, so nothing stops.")
}

func TestNewerDaemon(t *testing.T) {
	shop := newShop(t, twoServices, func(o *daemon.Options) { o.Version = "v1.10.0" })
	screen := shop.start(120, 35)
	screen.Expect("Newer daemon", "The daemon runs v1.10.0, newer than this lazydev v1.2.3")
	screen.Press("esc")
	screen.ExpectLine("○ orders")
}
