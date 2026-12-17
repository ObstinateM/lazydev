package e2e

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
	"github.com/ObstinateM/lazydev/internal/tui"
)

var (
	releasesMu sync.Mutex
	releases   = map[string]string{}
)

// release builds lazydev as the release workflow does, with a version and a
// commit, once for all the tests.
func release(t *testing.T, version string) string {
	t.Helper()
	releasesMu.Lock()
	defer releasesMu.Unlock()
	if path := releases[version]; path != "" {
		return path
	}
	path := filepath.Join(filepath.Dir(binary), "lazydev-"+version)
	flags := "-X main.version=" + version + " -X main.commit=0123456789abcdef0123456789abcdef01234567"
	if out, err := exec.Command("go", "build", "-ldflags", flags, "-o", path, "../../cmd/lazydev").CombinedOutput(); err != nil {
		t.Fatalf("cannot build lazydev %s: %v\n%s", version, err, out)
	}
	releases[version] = path
	return path
}

// runWith runs another lazydev in this terminal.
func (term *terminal) runWith(program string, args ...string) (stdout, stderr string, code int) {
	term.t.Helper()
	cmd := term.command(args...)
	cmd.Path, cmd.Args[0] = program, program
	var out, err strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &err
	if failure := cmd.Run(); failure != nil && cmd.ProcessState == nil {
		term.t.Fatal(failure)
	}
	return out.String(), err.String(), cmd.ProcessState.ExitCode()
}

func (term *terminal) mustWith(program string, args ...string) (stdout, stderr string) {
	term.t.Helper()
	stdout, stderr, code := term.runWith(program, args...)
	if code != 0 {
		term.t.Fatalf("lazydev %s ended with code %d\n%s%s", strings.Join(args, " "), code, stdout, stderr)
	}
	return stdout, stderr
}

func TestVersionOfARelease(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	program := release(t, "v0.2.0")
	out, _ := term.mustWith(program, "version")
	want := regexp.MustCompile(`^lazydev v0\.2\.0\ncommit  0123456789ab\nbuilt   with go1\.\S+ for \w+/\w+\ndaemon  not running\n$`)
	if !want.MatchString(out) {
		t.Errorf("version of a release:\n%s", out)
	}
	if out, _ := term.mustWith(program, "--version"); out != "lazydev version v0.2.0\n" {
		t.Errorf("--version: %q", out)
	}
	out, _ = term.mustWith(program, "version", "--json")
	var answer struct {
		Version, Commit string
		Daemon          *struct{ Version, Order string }
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Version != "v0.2.0" ||
		answer.Commit != "0123456789abcdef0123456789abcdef01234567" || answer.Daemon != nil {
		t.Errorf("version --json: %v\n%s", err, out)
	}
	term.mustWith(program, "up")
	out, _ = term.mustWith(release(t, "v0.1.0"), "version", "--json")
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Daemon == nil ||
		answer.Daemon.Version != "v0.2.0" || answer.Daemon.Order != "newer" {
		t.Errorf("version --json with a daemon: %v\n%s", err, out)
	}
}

// A build from the source has the version and the commit that Go records.
func TestVersionOfABuildFromSource(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	out := term.must("version")
	first, _, _ := strings.Cut(out, "\n")
	if first == "lazydev dev" || !strings.HasPrefix(first, "lazydev v") {
		t.Errorf("version of a build from source:\n%s", out)
	}
}

// In a script, an older daemon is only told about: its services keep running.
// The restart asks for --yes, then starts them again.
func TestOlderDaemonInAScript(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	older, newer := release(t, "v0.1.0"), release(t, "v0.2.0")
	term.mustWith(older, "up")
	before := term.status()["orders"].PID

	out, said := term.mustWith(newer, "status")
	if !strings.Contains(said, "The daemon runs v0.1.0, older than this lazydev v0.2.0.") ||
		!strings.Contains(said, "lazydev daemon restart --yes") || !strings.Contains(said, "It stops orders, web in shop") {
		t.Errorf("status with an older daemon says:\n%s", said)
	}
	if !strings.Contains(out, "running") {
		t.Errorf("status:\n%s", out)
	}
	if now := term.status()["orders"].PID; *now != *before {
		t.Fatal("orders was restarted without a question")
	}
	// With --json, the standard error stays empty: version --json tells.
	if _, said := term.mustWith(newer, "status", "--json"); said != "" {
		t.Errorf("status --json with an older daemon writes on the standard error:\n%s", said)
	}
	if _, said, code := term.runWith(newer, "daemon", "restart", "--json"); code != 6 || said != "" {
		t.Errorf("restart --json without --yes: code %d\n%s", code, said)
	}

	_, said, code := term.runWith(newer, "daemon", "restart")
	if code != 6 || !strings.Contains(said, "Nothing was done: add --yes") {
		t.Errorf("restart without --yes: code %d\n%s", code, said)
	}
	out, _ = term.mustWith(newer, "daemon", "restart", "--yes")
	if !strings.Contains(out, "The daemon runs v0.2.0 now.") || !strings.Contains(out, "orders, web in shop started again.") {
		t.Errorf("restart says:\n%s", out)
	}
	if out, _ := term.mustWith(newer, "version"); !strings.Contains(out, "daemon  v0.2.0, pid") {
		t.Errorf("version after the restart:\n%s", out)
	}
	for name, service := range term.status() {
		if service.State != api.StateRunning || *service.PID == *before {
			t.Errorf("%s is %s with pid %d after the restart", name, service.State, *service.PID)
		}
	}
}

// A newer daemon is never replaced by an older client.
func TestNewerDaemon(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	older, newer := release(t, "v0.1.0"), release(t, "v0.2.0")
	term.mustWith(newer, "up", "orders")
	_, said := term.mustWith(older, "up", "web")
	if !strings.Contains(said, "The daemon runs v0.2.0, newer than this lazydev v0.1.0. This command goes on with it.") {
		t.Errorf("up with a newer daemon says:\n%s", said)
	}
	if out, _ := term.mustWith(older, "version"); !strings.Contains(out, "daemon  v0.2.0, pid") || !strings.Contains(out, "newer") {
		t.Errorf("version:\n%s", out)
	}
	if web := term.status()["web"]; web.State != api.StateRunning {
		t.Errorf("web is %s", web.State)
	}
}

// The UI asks, names what runs, and starts it again with the new daemon.
func TestUIReplacesAnOlderDaemon(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	older, newer := release(t, "v0.1.0"), release(t, "v0.2.0")
	term.mustWith(older, "up")
	before := term.status()["web"].PID

	screen := testkit.NewScreen(t, tui.New(t.Context(), tui.Options{
		Home: home.Home{Dir: term.home}, Program: newer, Version: "v0.2.0", Workspace: api.OpenRequest{Dir: term.dir},
	}), 120, 35)
	screen.Expect("Daemon out of date", "The daemon runs v0.1.0, older than this lazydev v0.2.0", "orders, web in shop")
	screen.Press("enter")
	testkit.WaitFor(t, "the new daemon", func() bool {
		out, _, _ := term.runWith(newer, "version")
		return strings.Contains(out, "daemon  v0.2.0, pid")
	})
	screen.ExpectNo("Daemon out of date", "Restarting the daemon...")
	screen.ExpectLine("● shop", "2/2")
	if now := term.status()["web"].PID; now == nil || *now == *before {
		t.Error("web did not start again")
	}
}
