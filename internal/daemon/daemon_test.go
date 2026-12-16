package daemon_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

// open writes a workspace file and opens it.
func open(t *testing.T, c *client.Client, content string) api.Workspace {
	t.Helper()
	dir := testkit.Dir(t)
	testkit.Write(t, filepath.Join(dir, "lazydev.yaml"), content)
	ws, err := c.Open(t.Context(), api.OpenRequest{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func service(t *testing.T, ws api.Workspace, name string) api.Service {
	t.Helper()
	for _, s := range ws.Services {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no service %s in %+v", name, ws)
	return api.Service{}
}

func errorCode(err error) api.ErrorCode {
	var failure *api.Error
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}

func waitState(t *testing.T, c *client.Client, id, name string, want api.State) api.Service {
	t.Helper()
	var got api.Service
	testkit.WaitFor(t, fmt.Sprintf("%s to be %s", name, want), func() bool {
		ws, err := c.Workspace(t.Context(), id, name)
		if err != nil {
			t.Fatal(err)
		}
		got = ws.Services[0]
		return got.State == want
	})
	return got
}

func TestSocketAndFolderArePrivate(t *testing.T) {
	dir := testkit.Home(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, h := testkit.Daemon(t, dir)
	for path, want := range map[string]os.FileMode{h.Dir: 0o700, h.Runs(): 0o700, h.Logs(): 0o700, h.Socket(): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
}

func TestStaleSocketDoesNotBlockTheStart(t *testing.T) {
	dir := testkit.Home(t)
	listener, err := net.Listen("unix", home.Home{Dir: dir}.Socket())
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	testkit.Daemon(t, dir)
}

func TestOnlyOneDaemonPerHome(t *testing.T) {
	_, h := testkit.Daemon(t, "")
	err := daemon.Run(t.Context(), daemon.Options{Home: h})
	if !errors.Is(err, daemon.ErrAlreadyRunning) {
		t.Errorf("got %v, want ErrAlreadyRunning", err)
	}
}

func TestHomeTooLongForASocket(t *testing.T) {
	h := home.Home{Dir: filepath.Join(testkit.Home(t), strings.Repeat("x", 100))}
	err := daemon.Run(t.Context(), daemon.Options{Home: h})
	if err == nil || !strings.Contains(err.Error(), home.Variable) {
		t.Errorf("got %v, want an error that mentions %s", err, home.Variable)
	}
}

func TestStopRequestStopsServicesThenTheDaemon(t *testing.T) {
	h := home.Home{Dir: testkit.Home(t)}
	ended := make(chan error, 1)
	go func() {
		ended <- daemon.Run(context.Background(), daemon.Options{Home: h, StopGrace: testkit.StopGrace})
	}()
	c := client.New(h)
	testkit.WaitFor(t, "the daemon to answer", func() bool { _, err := c.Daemon(t.Context()); return err == nil })

	ws := open(t, c, "services: { a: { command: sleep 1000 } }\n")
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	pid := *result.Workspace.Services[0].PID
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	if testkit.Exists(pid) {
		t.Error("the service outlived the daemon")
	}
	if err := <-ended; err != nil {
		t.Errorf("the daemon ended with %v", err)
	}
	if _, err := os.Stat(h.Socket()); !os.IsNotExist(err) {
		t.Errorf("the socket is still there: %v", err)
	}
}
