package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

func TestSeedOfADatabase(t *testing.T) {
	shop := newShopIn(t, testkit.Docker(t), "  web: { command: sleep 1000, depends_on: [orders-db] }\n  orders-db: "+
		strings.Replace(keeper(), "data: /data,", `data: /data, seed: { command: "echo filling; until [ -e go ]; do sleep 0.02; done; cat reason; [ ! -e reason ]" },`, 1)+"\n")
	path := func(name string) string { return filepath.Join(shop.dir, name) }
	screen := shop.open(120, 35)
	screen.Press("]")
	screen.ExpectLine("○ orders-db")
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("Seed", "runs at the first start")

	// What needs the database waits until the end of the seed.
	screen.Press("R")
	screen.ExpectLine("◎ orders-db", "seeding")
	screen.ExpectLine("State", "◎ seeding")
	screen.ExpectLine("Seed", "runs now")
	screen.Press("[")
	screen.ExpectLine("◌ web", "needs orders-db")
	screen.Press("]", "0", "[", "[", "esc")
	screen.ExpectLine("── seed started, ")
	screen.ExpectLine("seed | filling")
	// The answer to the start has come, so the failure opens no popup.
	screen.ExpectNo("Restarting shop...")

	testkit.Write(t, path("reason"), "no table orders\n")
	testkit.Write(t, path("go"), "")
	screen.ExpectLine("✗ orders-db", "seed failed")
	screen.ExpectLine("[2]─Apps ✗1 - Infra - Tasks")
	screen.ExpectLine("── seed ended with exit code 1, ")
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("Error", "the seed failed with exit code 1:")
	screen.ExpectLine("no table orders")
	screen.ExpectLine("lazydev db reset orders-db --yes")
	screen.ExpectLine("Seed", "failed, it runs again at the next start")

	if err := os.Remove(path("reason")); err != nil {
		t.Fatal(err)
	}
	screen.Press("space")
	screen.ExpectLine("● orders-db")
	screen.ExpectLine("Seed", "done")

	// Empty data gets its seed again.
	if err := os.Remove(path("go")); err != nil {
		t.Fatal(err)
	}
	screen.Press("D")
	screen.Expect("Its seed runs again at its next start.")
	screen.Press("enter")
	screen.ExpectLine("◎ orders-db", "seeding")
	testkit.Write(t, path("go"), "")
	screen.ExpectLine("● orders-db")
	screen.ExpectLine("Seed", "done")
}

func TestSeedThatDoesNotRun(t *testing.T) {
	shop := newShopIn(t, testkit.Docker(t), "  orders-db: "+keeper()+"\n")
	shop.up()
	shop.running("orders-db")
	shop.write("  orders-db: " + strings.Replace(keeper(), "data: /data,", `data: /data, seed: { command: touch seeded },`, 1) + "\n")
	screen := shop.open(120, 35)
	screen.ExpectLine("● shop", "1 warning")
	screen.Press("1")
	screen.ExpectLine("the seed of orders-db did not run: it was not in the file")
	screen.Press("2", "0", "]", "]", "esc", "r")
	screen.ExpectLine("Seed", "did not run: LazyDev cannot be sure that its data is new")
	screen.ExpectLine("● shop", "1 warning")
	if _, err := os.Stat(filepath.Join(shop.dir, "seeded")); err == nil {
		t.Error("the seed ran")
	}
}

// In the logs of everything, a line says whose it is and that a seed printed
// it. A search is only in what the seed printed.
func TestSeedInAllLogs(t *testing.T) {
	shop := newShopIn(t, testkit.Docker(t), "  orders-db: "+
		strings.Replace(keeper(), "data: /data,", `data: /data, seed: { command: "echo add order 1" },`, 1)+"\n")
	shop.up()
	screen := testkit.NewScreen(t, tui.New(t.Context(), tui.Options{Home: shop.home, Workspace: api.OpenRequest{Dir: shop.dir}}),
		120, 35, tea.WithColorProfile(colorprofile.TrueColor))
	// The workspace has nothing but a database, so the UI opens on its tab.
	screen.Expect("orders-db")
	screen.Press("[")
	screen.ExpectLine("orders-db │ ── seed started, ")
	screen.ExpectLine("orders-db │ seed | add order 1")
	screen.ExpectLine("orders-db │ ── seed ended with exit code 0, ")
	search(screen, "order 1")
	expectMatch(screen, "order 1", 1, 1, "orders-db │ seed | add order 1")
	if got := painted(screen, "48;5;45"); got != "order 1" {
		t.Errorf("the match is %q", got)
	}
}
