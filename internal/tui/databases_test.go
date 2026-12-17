package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// pulling is a Docker that never ends its download.
const pulling = `
case "$1 $2" in
"context show") echo default ;;
"version "*) echo 1 ;;
"image inspect") echo "Error response from daemon: No such image" >&2; exit 1 ;;
"pull "*)
  for layer in a b c; do echo "00000000000$layer: Pulling fs layer"; done
  echo "00000000000a: Already exists"
  exec sleep 1000 ;;
esac
`

func TestInfraTab(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	port := testkit.FreePort(t)
	shop := newShop(t, fmt.Sprintf(`  orders: { command: sleep 1000 }
  orders-db: { image: postgres:18, port: %d, data: [/a, /b] }
  cache: { image: redis:8, command: redis-server --save 60 }
`, port))
	screen := shop.open(120, 35)
	// The images have their own tab.
	screen.ExpectLine("○ orders")
	screen.ExpectNo("orders-db", "cache")
	screen.Press("D", "?")
	screen.Expect("─── Services")
	screen.ExpectNo("Empty")

	screen.Press("esc", "]")
	if lines := strings.Count(screen.Text(), "○ orders-db"); lines != 1 {
		t.Errorf("orders-db is shown %d times", lines)
	}
	screen.Expect("1 of 2")
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("Start/stop: <space>", "Empty: D")
	screen.ExpectLine("Image", "postgres:18")
	screen.ExpectLine("Command", "-")
	screen.ExpectLine("Data", "/a, /b")
	screen.ExpectLine("Port", fmt.Sprint(port))
	screen.ExpectLine("Container", "-")
	screen.ExpectNo("Process id", "Folder")

	// The count matters more than the name, which can be long.
	screen.Press("space")
	screen.ExpectLine("◔ orders-db", "downloading 1 of 3 layers")
	screen.ExpectLine("Ready", "no, downloading 1 of 3 layers of postgres:18")
	// A stop ends the download, once the daemon has answered to the start.
	screen.ExpectNo("Starting orders-db...")
	screen.Press("space")
	screen.ExpectLine("○ orders-db")

	screen.Press("j")
	screen.ExpectLine("Command", "redis-server --save 60")
	screen.ExpectLine("Data", "-")
	screen.Press("D")
	screen.ExpectLine("Disabled: cache keeps no data")
}

// keeper is a database that counts its starts in its data.
func keeper() string {
	return fmt.Sprintf(`{ image: %s, data: /data, command: "sh -c 'echo run >> /data/runs; trap exit TERM; sleep 1000 & wait'", ready: { command: test -s /data/runs } }`,
		testkit.SmallImage)
}

// running waits for a service: on a slow machine, the daemon answers to a start
// before its end.
func (s *shop) running(name string) api.Service {
	s.t.Helper()
	var service api.Service
	testkit.WaitFor(s.t, name+" to run", func() bool {
		service = s.service(name)
		return service.State == api.StateRunning
	})
	return service
}

// runs returns how many times a database started with its present data.
func (s *shop) runs(name string) int {
	s.t.Helper()
	return strings.Count(testkit.RunDocker(s.t, "exec", s.running(name).Container, "cat", "/data/runs"), "run")
}

func TestEmptyADatabase(t *testing.T) {
	shop := newShopIn(t, testkit.Docker(t), "  cache: "+keeper()+"\n  orders-db: "+keeper()+"\n")
	shop.up()
	shop.running("cache")
	shop.running("orders-db")
	if _, err := shop.client.Restart(t.Context(), shop.workspace().ID); err != nil {
		t.Fatal(err)
	}
	screen := shop.open(120, 35)
	screen.ExpectLine("● shop", "2/2")
	// The workspace has nothing but images, so their tab comes first.
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("Container", shop.service("orders-db").Container)
	screen.ExpectLine("Uptime", "1s")

	// Nothing happens without the confirmation.
	screen.Press("D")
	screen.Expect("Empty orders-db", "This destroys all the data of orders-db in shop")
	screen.ExpectLine("Confirm: <enter>", "Close/Cancel: <esc>")
	screen.Press("esc")
	screen.ExpectNo("This destroys")
	before := shop.running("orders-db")
	if runs := shop.runs("orders-db"); runs != 2 {
		t.Fatalf("orders-db ran %d times with its data, want 2", runs)
	}

	screen.Press("D", "enter")
	screen.ExpectLine("Emptying orders-db...")
	screen.ExpectNo("Emptying orders-db...")
	screen.ExpectLine("● orders-db")
	if after := shop.running("orders-db"); !after.StartedAt.After(*before.StartedAt) {
		t.Errorf("orders-db did not start again: %+v", after)
	}
	if empty, other := shop.runs("orders-db"), shop.runs("cache"); empty != 1 || other != 2 {
		t.Errorf("runs kept in the data: orders-db %d, want 1, and cache %d, want 2", empty, other)
	}
}

// The selection moves to the next row when a stopped database leaves the file.
// The answer must not.
func TestEmptyTheDatabaseOfTheQuestion(t *testing.T) {
	shop := newShopIn(t, testkit.Docker(t), "  first: "+keeper()+"\n  second: "+keeper()+"\n")
	shop.up("second")
	shop.running("second")
	screen := shop.open(120, 35)
	screen.Press("k", "D")
	screen.Expect("all the data of first in shop")
	shop.write("  second: " + keeper() + "\n")
	shop.workspace()
	screen.ExpectNo("○ first")
	screen.Press("enter")
	screen.Expect("Emptying first failed", `"first"`)
	if runs := shop.runs("second"); runs != 1 {
		t.Errorf("second ran %d times with its data, want 1", runs)
	}
	// Its own data would show a second run if it had been started again.
	if _, err := shop.client.Restart(t.Context(), shop.workspace().ID, "second"); err != nil {
		t.Fatal(err)
	}
	if runs := shop.runs("second"); runs != 2 {
		t.Errorf("the data of second was emptied: %d runs, want 2", runs)
	}
}

func TestModeOfADatabase(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	shop := newShop(t, `  orders: { command: sleep 1000, env: { DB: "${orders-db.url}" } }
  orders-db: { image: postgres:18, port: `+fmt.Sprint(testkit.FreePort(t))+`, data: /a, remotes: { int: "postgres://db.int.example.com" } }
`)
	screen := shop.open(120, 35)
	screen.Press("]")
	screen.ExpectLine("○ orders-db", "local")
	screen.ExpectLine("Mode: m", "Empty: D")
	screen.Press("D")
	screen.Expect("This destroys all the data of orders-db")
	// The question is still open when somebody else changes the mode.
	shop.setMode("int", "orders-db")
	screen.Press("enter")
	screen.Expect("orders-db is remote (int), and LazyDev only empties")
	screen.Press("esc")
	screen.ExpectLine("◇ orders-db", "int")

	screen.Press("D")
	screen.ExpectLine("Disabled: orders-db is remote, D only empties a local database")
	screen.Press("space")
	screen.ExpectLine("Disabled: orders-db is remote, m chooses another mode")
	screen.Press("0", "]", "]", "esc")
	screen.ExpectLine("Image", "postgres:18")
	screen.ExpectLine("Mode", "int, and local in the file")
	screen.ExpectLine("Address", "postgres://db.int.example.com")

	screen.Press("m")
	screen.Expect("Mode of orders-db")
	screen.ExpectLine("* int", "postgres://db.int.example.com")
	screen.Press("j", "enter")
	screen.ExpectLine("– orders-db", "off")
	screen.Press("D")
	screen.ExpectLine("Disabled: orders-db is off, D only empties a local database")
	screen.Press("m", ">", "k", "enter")
	screen.ExpectLine("○ orders-db", "local")
}
