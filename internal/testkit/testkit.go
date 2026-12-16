// Package testkit holds what the tests of several packages need: an isolated
// home, free ports, waiting without fixed sleeps, and small programs that
// behave badly on purpose.
package testkit

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Patience is how long WaitFor waits. It is long because several test suites
// may share the machine.
const Patience = 20 * time.Second

// Home returns a private folder for LAZYDEV_HOME. t.TempDir is often too long
// for a Unix socket.
func Home(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "lazydev-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// Dir returns a temporary folder without symbolic links in its path, as the
// daemon shows it.
func Dir(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// Write creates a file and its parent folders.
func Write(t testing.TB, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Read returns the content of a file, or "" when it does not exist yet.
func Read(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

// FreePort returns a port that nobody listens on.
func FreePort(t testing.TB) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// WaitFor polls until the condition holds, and fails the test when it never
// does.
func WaitFor(t testing.TB, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(Patience); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if condition() {
			return
		}
	}
	t.Fatalf("waited %s for: %s", Patience, what)
}

// Exists tells whether a process is in the process table, zombies included.
func Exists(pid int) bool { return syscall.Kill(pid, 0) == nil }
