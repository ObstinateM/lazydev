// Package e2e drives the real binary, as a person in a terminal does.
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// binary is the path of the lazydev built for these tests.
var binary string

func TestMain(m *testing.M) {
	// The helper programs are run by the daemon under test and need no binary.
	if !testkit.IsHelper() {
		dir, err := os.MkdirTemp("", "lazydev-e2e-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		binary = filepath.Join(dir, "lazydev")
		if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/lazydev").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "cannot build lazydev: %v\n%s", err, out)
			os.Exit(1)
		}
	}
	testkit.Main(m)
}

// readSources makes go test run these tests again when lazydev changes. It
// reuses a past success until a file that the tests read is different, and does
// not see what `go build` reads. Reads made before the first test do not count.
var readSources = sync.OnceFunc(func() {
	for _, folder := range []string{"../../cmd", "../../internal"} {
		_ = filepath.WalkDir(folder, func(string, fs.DirEntry, error) error { return nil })
	}
})

// terminal is a folder to run commands from, with its own LazyDev home.
type terminal struct {
	t    *testing.T
	home string
	// user stands in for the home folder of the user.
	user string
	dir  string
	// env has the variables set in this terminal, as name=value.
	env []string
}

func newTerminal(t *testing.T, yaml string) *terminal { return terminalWith(t, testkit.Home(t), yaml) }

func terminalWith(t *testing.T, home, yaml string) *terminal {
	readSources()
	term := &terminal{t: t, home: home, user: testkit.Dir(t), dir: testkit.Dir(t)}
	if yaml != "" {
		testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"), yaml)
	}
	t.Cleanup(func() {
		if out, err := term.command("daemon", "stop").CombinedOutput(); err != nil {
			t.Errorf("cannot stop the daemon of the test: %v\n%s", err, out)
		}
		if t.Failed() {
			t.Logf("daemon log:\n%s", testkit.Read(filepath.Join(term.home, "daemon.log")))
		}
	})
	return term
}

func (term *terminal) command(args ...string) *exec.Cmd {
	cmd := exec.Command(binary, args...)
	cmd.Dir = term.dir
	// Without a value, the folder of the personal workspaces is below HOME.
	cmd.Env = append(os.Environ(), "LAZYDEV_HOME="+term.home, "HOME="+term.user, "LAZYDEV_CONFIG_DIR=")
	cmd.Env = append(cmd.Env, term.env...)
	return cmd
}

// run returns what the command prints on each output, and its exit code.
func (term *terminal) run(args ...string) (stdout, stderr string, code int) {
	term.t.Helper()
	cmd := term.command(args...)
	var out, err bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &err
	if failure := cmd.Run(); failure != nil && cmd.ProcessState == nil {
		term.t.Fatal(failure)
	}
	return out.String(), err.String(), cmd.ProcessState.ExitCode()
}

// must runs a command that has to succeed and returns its standard output.
func (term *terminal) must(args ...string) string {
	term.t.Helper()
	stdout, stderr, code := term.run(args...)
	if code != 0 {
		term.t.Fatalf("lazydev %s ended with code %d\n%s%s", strings.Join(args, " "), code, stdout, stderr)
	}
	return stdout
}

func (term *terminal) status() map[string]api.Service {
	term.t.Helper()
	var ws api.Workspace
	if err := json.Unmarshal([]byte(term.must("status", "--json")), &ws); err != nil {
		term.t.Fatal(err)
	}
	services := map[string]api.Service{}
	for _, service := range ws.Services {
		services[service.Name] = service
	}
	return services
}

// daemonPID reads the process id from the daemon itself.
func (term *terminal) daemonPID() int {
	term.t.Helper()
	fields := strings.Fields(term.must("daemon", "status"))
	for i, field := range fields {
		if field == "pid" {
			pid, _ := strconv.Atoi(strings.Trim(fields[i+1], ",)"))
			return pid
		}
	}
	term.t.Fatalf("no pid in %q", fields)
	return 0
}
