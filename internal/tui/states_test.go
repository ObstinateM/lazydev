package tui_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// The daemon takes 2 seconds to answer when something is slow to be ready. The
// list follows the events meanwhile, and the keys work.
func TestStartInOrder(t *testing.T) {
	port := testkit.FreePort(t)
	shop := newShop(t, fmt.Sprintf(`  web: { command: sleep 1000, depends_on: [migrate] }
  migrate: { command: test -s migrated, type: task, depends_on: [db] }
  db: { command: "until test -s open; do sleep 0.01; done; %s", port: %d }
`, testkit.Helper(t, "listen", port), port))
	screen := shop.open(120, 35)
	screen.Press("0", "]", "]", "esc", "R")

	screen.ExpectLine("◌ web", "needs db, migrate")
	screen.ExpectLine("◔ db", "starting")
	screen.ExpectLine("State", "◌ waiting for db, migrate")
	screen.ExpectLine("Depends on", "migrate")
	screen.ExpectLine("Ready", "no")
	screen.Press("[")
	screen.ExpectLine("◌ migrate", "needs db")
	screen.Press("]")
	screen.Expect("Restarting shop...")
	screen.Press(">")
	screen.ExpectLine("Name", "db")
	screen.ExpectLine("Ready", fmt.Sprintf("no, port %d does not answer", port))

	testkit.Write(t, filepath.Join(shop.dir, "migrated"), "yes")
	testkit.Write(t, filepath.Join(shop.dir, "open"), "yes")
	screen.ExpectLine("● db", fmt.Sprintf(":%d", port))
	screen.ExpectLine("● web")
	screen.ExpectLine("Ready", "yes")
	screen.ExpectLine("Depends on", "-")
	screen.ExpectNo("Restarting shop...")
	// A task that succeeded is up, as a service that runs.
	screen.ExpectLine("● shop", "3/3")
	screen.Press("[")
	screen.ExpectLine("✓ migrate", "done")
	screen.ExpectLine("Type", "task")
	screen.ExpectLine("State", "✓ done")

	// What needs a lost service keeps running, and says so.
	if _, err := shop.client.Down(t.Context(), shop.workspace().ID, "db"); err != nil {
		t.Fatal(err)
	}
	screen.Press("]", "<", "j")
	screen.ExpectLine("● web", "without db")
	screen.ExpectLine("State", "● running without db")
}

func TestStopAServiceThatWaits(t *testing.T) {
	shop := newShop(t, "  web: { command: sleep 1000, depends_on: [db] }\n  db: { command: sleep 1000, ready: { command: exit 1 } }\n")
	screen := shop.open(120, 35)
	screen.Press("space")
	screen.ExpectLine("◌ web", "needs db")
	screen.Press("space")
	screen.ExpectLine("○ web")
	screen.ExpectLine("◔ db", "starting")
}

func TestFailuresOfAStart(t *testing.T) {
	// An earlier run leaves an exit code, which has nothing to do with what
	// comes next.
	shop := newShop(t, "  web: { command: exit 7 }\n  db: { command: sleep 1000 }\n")
	shop.tryUp("web")
	screen := shop.open(120, 35)
	screen.ExpectLine("✗ web", "exit 7")
	shop.write(`  web: { command: sleep 1000, depends_on: [db] }
  db: { command: sleep 0.2; exit 4, ready: { command: exit 1 } }
`)
	screen.Press("R")
	screen.Expect("Restarting shop failed")
	screen.Press("esc")
	screen.ExpectLine("✗ web", "failed")
	screen.ExpectNo("exit 7")
	screen.ExpectLine("✗ db", "exit 4")
	screen.Press("0", "]", "]", "esc", "j")
	screen.ExpectLine("Error", "ended with exit code 4 before it was ready")
	screen.ExpectLine("Last exit code", "4")
}

func TestAutomaticRestart(t *testing.T) {
	shop := newShop(t, "  api: { command: exit 5, restart: on-failure }\n", func(options *daemon.Options) {
		options.RestartDelay = 30 * time.Second
	})
	screen := shop.open(120, 35)
	screen.Press("0", "]", "]", "esc", "space")
	// The count starts at 30s. A slow machine may show the first screen a second
	// later.
	screen.ExpectLine("△ api", "again in ")
	row, left := screen.Line("△ api"), 0
	if _, err := fmt.Sscanf(row[strings.Index(row, "again in "):], "again in %ds", &left); err != nil || left < 25 || left > 30 {
		t.Fatalf("%v: %q", err, row)
	}
	screen.ExpectLine("State", "△ restarting in ")
	screen.ExpectLine("Error", "ended with exit code 5")
	screen.ExpectLine("Restarts", "1")
	screen.ExpectLine("Last exit code", "5")
	// The time goes down by itself.
	screen.ExpectLine("△ api", fmt.Sprintf("again in %ds", left-2))
	screen.ExpectLine("◔ shop", "0/1")

	screen.Press("space")
	screen.ExpectLine("○ api")
	screen.ExpectNo("again in")
}

// The name of a service matters more than a long reason, which the Info tab has
// in full.
func TestLongReasonsLeaveTheName(t *testing.T) {
	shop := newShop(t, `  orders: { command: sleep 1000, depends_on: [orders-database, message-broker] }
  orders-database: { command: sleep 1000, ready: { command: exit 1 } }
  message-broker: { command: sleep 1000, ready: { command: exit 1 } }
`)
	screen := shop.open(80, 24)
	screen.Press("space")
	screen.ExpectLine("◌ orders", "needs orders-da…")
	screen.ExpectLine("◔ orders-databa…", "starting")
	checkFrames(t, screen)
}
