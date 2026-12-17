package tui_test

import (
	"fmt"
	"net"
	"path/filepath"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

func TestMain(m *testing.M) { testkit.Main(m) }

// shop is a workspace named shop, with its daemon.
type shop struct {
	t      *testing.T
	client *client.Client
	home   home.Home
	dir    string
	file   string
}

const twoServices = "  orders: { command: sleep 1000 }\n  web: { command: sleep 1000 }\n"

func newShop(t *testing.T, services string, change ...func(*daemon.Options)) *shop {
	t.Helper()
	return newShopIn(t, "", services, change...)
}

// newShopIn gives the daemon a home that exists already.
func newShopIn(t *testing.T, dir, services string, change ...func(*daemon.Options)) *shop {
	t.Helper()
	c, h := testkit.Daemon(t, dir, change...)
	s := &shop{t: t, client: c, home: h, dir: testkit.Dir(t)}
	s.file = filepath.Join(s.dir, "lazydev.yaml")
	s.write(services)
	return s
}

func (s *shop) write(services string) {
	s.t.Helper()
	testkit.Write(s.t, s.file, "name: shop\nservices:\n"+services)
}

// start opens the UI from the folder of the workspace.
func (s *shop) start(width, height int) *testkit.Screen {
	s.t.Helper()
	return s.startWith(api.OpenRequest{Dir: s.dir}, width, height)
}

func (s *shop) startWith(request api.OpenRequest, width, height int) *testkit.Screen {
	s.t.Helper()
	return testkit.NewScreen(s.t, tui.New(s.t.Context(), tui.Options{
		Home: s.home, Version: "v1.2.3", Workspace: request,
	}), width, height)
}

// open starts the UI, waits for the workspace and goes to its first service,
// which is after the row of all of them.
func (s *shop) open(width, height int) *testkit.Screen {
	s.t.Helper()
	screen := s.openOnAll(width, height)
	screen.Press("j")
	return screen
}

// openOnAll stays on the row that is selected at first.
func (s *shop) openOnAll(width, height int) *testkit.Screen {
	s.t.Helper()
	screen := s.start(width, height)
	screen.ExpectLine("shop", "/")
	return screen
}

// workspace asks the daemon, not the UI.
func (s *shop) workspace() api.Workspace {
	s.t.Helper()
	ws, err := s.client.Open(s.t.Context(), api.OpenRequest{Dir: s.dir})
	if err != nil {
		s.t.Fatal(err)
	}
	return ws
}

func (s *shop) service(name string) api.Service {
	s.t.Helper()
	for _, service := range s.workspace().Services {
		if service.Name == name {
			return service
		}
	}
	s.t.Fatalf("no service named %s", name)
	return api.Service{}
}

func (s *shop) up(services ...string) {
	s.t.Helper()
	result, err := s.client.Up(s.t.Context(), s.workspace().ID, services...)
	if err != nil || len(result.Failures) > 0 {
		s.t.Fatal(err, result.Failures)
	}
}

// tryUp starts services that end at once. The daemon may answer before they do
// or after, so the answer tells nothing.
func (s *shop) tryUp(services ...string) {
	s.t.Helper()
	if _, err := s.client.Up(s.t.Context(), s.workspace().ID, services...); err != nil {
		s.t.Fatal(err)
	}
}

func TestFirstScreen(t *testing.T) {
	screen := newShop(t, twoServices).open(120, 35)
	screen.Expect("[1]─Workspaces", "[2]─Apps - Infra - Tasks", "[0]─Logs - Config - Info")
	screen.ExpectLine("○ orders")
	screen.ExpectLine("○ web")
	// What has nothing to show yet says so.
	screen.Expect("No logs yet")
	screen.ExpectLine("Start/stop: <space>", "Keybindings: ?", "v1.2.3")
}

func TestStartAndStop(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)

	screen.Press("j", "space")
	screen.ExpectLine("● web")
	screen.ExpectLine("shop", "1/2")
	if orders, web := shop.service("orders"), shop.service("web"); orders.State != api.StateStopped || web.State != api.StateRunning {
		t.Errorf("orders is %s and web is %s", orders.State, web.State)
	}

	screen.Press("space")
	screen.ExpectLine("○ web")
	if state := shop.service("web").State; state != api.StateStopped {
		t.Errorf("web is %s", state)
	}
}

func TestRestartOneServiceOrAll(t *testing.T) {
	shop := newShop(t, twoServices+"  late: { command: sleep 1000 }\n")
	shop.up("orders", "web")
	screen := shop.open(120, 35)
	screen.ExpectLine("shop", "2/3")
	orders, web := *shop.service("orders").PID, *shop.service("web").PID

	screen.Press("r")
	testkit.WaitFor(t, "a new process for orders", func() bool {
		pid := shop.service("orders").PID
		return pid != nil && *pid != orders
	})
	if *shop.service("web").PID != web {
		t.Error("r must restart the selected service only")
	}

	screen.Press("R")
	screen.ExpectLine("shop", "3/3")
	if *shop.service("web").PID == web {
		t.Error("R must restart the whole workspace")
	}
}

// An edited file counts at the next start, as it does for the command line.
func TestStartReadsTheFileAgain(t *testing.T) {
	shop := newShop(t, "  orders: { command: exit 4 }\n")
	screen := shop.open(120, 35)
	shop.write("  orders: { command: sleep 1000 }\n")
	screen.Press("space")
	screen.ExpectLine("● orders")
	screen.Press("0", "]", "]", "esc")
	for _, key := range []string{"r", "R"} {
		command := "sleep 1000 # " + key
		shop.write("  orders: { command: '" + command + "' }\n")
		screen.Press(key)
		screen.ExpectLine("Command", command)
		screen.ExpectLine("● orders")
	}
}

func TestListFollowsTheDaemon(t *testing.T) {
	shop := newShop(t, twoServices+"  mailer: { command: exit 3 }\n  done: { command: exit 0 }\n")
	screen := shop.open(120, 35)

	// Another client acts, and each state has its own symbol.
	shop.tryUp()
	screen.ExpectLine("● orders")
	screen.ExpectLine("✗ mailer", "exit 3")
	screen.ExpectLine("✓ done", "exited")
	if _, err := shop.client.Down(t.Context(), shop.workspace().ID, "orders"); err != nil {
		t.Fatal(err)
	}
	screen.ExpectLine("○ orders")
	screen.ExpectLine("● web")
}

// A service that takes its time to stop does not freeze the UI.
func TestSlowStop(t *testing.T) {
	dir := testkit.Dir(t)
	pid := filepath.Join(dir, "pid")
	shop := newShop(t, "  slow: { command: \""+testkit.Helper(t, "stubborn", pid)+"\" }\n  web: { command: sleep 1000 }\n")
	shop.up()
	testkit.WaitFor(t, "slow to ignore signals", func() bool { return testkit.Read(pid) != "" })
	screen := shop.open(120, 35)
	screen.ExpectLine("● slow")

	screen.Press("space")
	screen.ExpectLine("◕ slow", "stopping")
	screen.ExpectLine("Stopping slow...")
	screen.Press("space")
	screen.ExpectLine("Disabled: slow is stopping")
	screen.Press("j", "0", "]", "]", "esc")
	screen.ExpectLine("Command", "sleep 1000")
	screen.ExpectLine("○ slow")
	screen.ExpectNo("Stopping slow...")
}

func TestErrorsOfTheDaemonAreShown(t *testing.T) {
	port := testkit.FreePort(t)
	shop := newShop(t, fmt.Sprintf("  first: { command: \"%s\", port: %d }\n  second: { command: sleep 1000, port: %d }\n",
		testkit.Helper(t, "listen", port), port, port))
	shop.up("first")
	testkit.WaitFor(t, "first to listen", func() bool {
		conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	screen := shop.open(120, 35)

	screen.Press("j", "space")
	taken := fmt.Sprintf("port %d is already used", port)
	screen.Expect("Error", "Starting second failed", taken)
	screen.ExpectLine("Close: <esc>")
	// A popup takes the keys.
	screen.Press("k")
	screen.ExpectLine("✗ second", "failed")
	screen.Press("esc")
	screen.ExpectNo("Starting second failed")
	// The reason stays in the Info tab.
	screen.Press("0", "[")
	screen.ExpectLine("Error", taken)
}

// The daemon refuses the whole request, unlike a service that cannot start.
func TestRefusalOfTheDaemonIsShown(t *testing.T) {
	shop := newShop(t, twoServices)
	screen := shop.open(120, 35)
	shop.write("  orders: { comand: sleep 1000 }\n")
	for key, label := range map[string]string{"space": "Starting orders", "r": "Restarting orders", "R": "Restarting shop"} {
		screen.Press(key)
		screen.Expect(label+" failed", `"comand"`)
		screen.Press("esc")
		screen.ExpectNo(label + " failed")
	}
}

func TestQuitLeavesTheServicesRunning(t *testing.T) {
	for _, key := range []string{"q", "ctrl+c"} {
		shop := newShop(t, twoServices)
		screen := shop.open(120, 35)
		screen.Press("space")
		screen.ExpectLine("● orders")
		pid := *shop.service("orders").PID
		screen.Press(key)
		screen.WaitEnd()

		if !testkit.Exists(pid) {
			t.Errorf("orders ended when %s closed the UI", key)
		}
		shop.open(120, 35).ExpectLine("● orders")
		if *shop.service("orders").PID != pid {
			t.Error("orders is another process after the UI opened again")
		}
	}
}

func TestInfoTab(t *testing.T) {
	port := testkit.FreePort(t)
	listen := testkit.Helper(t, "listen", port)
	shop := newShop(t, fmt.Sprintf("  web: { path: apps/web, command: \"%s\", port: %d }\n  mailer: { command: exit 3 }\n", listen, port))
	testkit.Write(t, filepath.Join(shop.dir, "apps/web/index.ts"), "")
	shop.up("web")
	shop.tryUp("mailer")
	screen := shop.open(200, 35)

	screen.Press("0", "]", "]", "esc")
	web := shop.service("web")
	screen.ExpectLine("State", "● running")
	screen.ExpectLine("Type", "service")
	screen.ExpectLine("Command", "LAZYDEV_TESTKIT_HELPER=listen")
	screen.ExpectLine("Folder", filepath.Join(shop.dir, "apps/web"))
	screen.ExpectLine("Port", fmt.Sprint(port))
	screen.ExpectLine("Process id", fmt.Sprint(*web.PID))
	screen.ExpectLine("Last exit code", "-")
	// The uptime moves by itself.
	screen.ExpectLine("Uptime", "1s")
	screen.ExpectLine("Uptime", "2s")

	// The tab follows the selection.
	screen.Press("j")
	screen.ExpectLine("State", "✗ failed")
	screen.ExpectLine("Last exit code", "3")
	screen.ExpectLine("Process id", "-")
}
