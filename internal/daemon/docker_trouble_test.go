package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// These tests need no Docker: they are about what happens without it, or with
// one that misbehaves.

func TestServicesWithoutAnImageDoNotNeedDocker(t *testing.T) {
	for name, test := range map[string]struct{ variable, value, want string }{
		"missing":     {"PATH", testkit.Dir(t), "an image needs Docker, and PATH has no docker command"},
		"not running": {"DOCKER_HOST", "unix:///nowhere/docker.sock", "Docker is not running, or cannot be reached: "},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "not running" {
				t.Setenv("PATH", testkit.FakeDocker(t, `[ "$1" = version ] && echo "failed to connect to $DOCKER_HOST" >&2 && exit 1; echo default`))
			}
			t.Setenv(test.variable, test.value)
			c, _ := testkit.Daemon(t, "")
			ws := open(t, c, `services:
  db: { image: postgres:18, data: /data }
  orders: { command: exec /bin/sleep 1000, depends_on: [db] }
  web: { command: exec /bin/sleep 1000 }
`)
			result, err := c.Up(t.Context(), ws.ID)
			if err != nil {
				t.Fatal(err)
			}
			now := waitStates(t, c, ws, "db=failed orders=failed web=running")
			if got := service(t, now, "db").Error; !strings.HasPrefix(got, test.want) {
				t.Errorf("error = %q, want %q", got, test.want)
			}
			if len(result.Failures) != 2 || result.Failures[0].Message != service(t, now, "db").Error {
				t.Errorf("failures = %+v", result.Failures)
			}
			result, err = c.Reset(t.Context(), ws.ID, "db")
			if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "the data was not removed: "+test.want) {
				t.Errorf("reset: %+v, %v", result.Failures, err)
			}
			down(t, c, ws)
		})
	}
}

func TestFrozenDockerBlocksNothing(t *testing.T) {
	asked := filepath.Join(testkit.Dir(t), "asked")
	t.Setenv("PATH", testkit.FakeDocker(t, "sleep 1000 & echo $$ $! >> "+asked+"; wait"))
	c, _ := testkit.Daemon(t, "", func(options *daemon.Options) { options.DockerLimit = 2 * time.Second })
	ws := open(t, c, "services:\n  db: { image: postgres:18 }\n  web: { command: sleep 1000 }\n")
	began := time.Now()
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "db=failed web=running")
	if got := service(t, now, "db").Error; got != `Docker does not answer to "docker context show" within 2s` {
		t.Errorf("error = %q", got)
	}
	if elapsed := time.Since(began); elapsed > testkit.Patience/2 {
		t.Errorf("it took %s", elapsed)
	}
	pids := strings.Fields(testkit.Read(asked))
	if len(pids) < 2 {
		t.Fatalf("nothing asked Docker: %v", pids)
	}
	for _, pid := range pids {
		var id int
		_, _ = fmt.Sscan(pid, &id)
		testkit.WaitFor(t, "the frozen command to be gone", func() bool { return !testkit.Exists(id) })
	}
}

// The docker commands of some services start while others look at their port.
// As for TestFreePortsAreFreeWhileOthersStart, this matters on Linux.
func TestFreePortsAreFreeWhileDockerStarts(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, `
case "$1" in
context) echo default ;;
create) echo "enough for this test" >&2; exit 1 ;;
esac
`))
	c, _ := testkit.Daemon(t, "")
	const count = 12
	var services strings.Builder
	want := make([]string, count)
	for i := range count {
		fmt.Fprintf(&services, "  s%d: { image: postgres:18, port: %d }\n", i, testkit.FreePort(t))
		want[i] = fmt.Sprintf("s%d=failed", i)
	}
	ws := open(t, c, "services:\n"+services.String())
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	for _, service := range waitStates(t, c, ws, strings.Join(want, " ")).Services {
		if service.Error != "the container did not start: enough for this test" {
			t.Errorf("%s: %s", service.Name, service.Error)
		}
	}
}

// pulling is a docker that has no image, and whose download waits for files.
const pulling = `
case "$1 $2" in
"context show") echo default ;;
"version "*) echo 1 ;;
"ps "*) ;;
"image inspect") echo "Error response from daemon: No such image" >&2; exit 1 ;;
"pull "*)
  echo "18: Pulling from library/postgres"
  for layer in a b c; do echo "00000000000$layer: Pulling fs layer"; done
  echo "00000000000a: Already exists"
  echo $$ > "$STEPS/started"
  while [ ! -e "$STEPS/two" ]; do sleep 0.02; done
  echo "00000000000b: Verifying Checksum"; echo "00000000000b: Download complete"
  while [ ! -e "$STEPS/three" ]; do sleep 0.02; done
  echo "00000000000c: Download complete"
  while [ ! -e "$STEPS/fail" ]; do sleep 0.02; done
  echo "Error response from daemon: no space left on device" >&2; exit 1 ;;
*) echo "unexpected: docker $*" >&2; exit 1 ;;
esac
`

func TestDownloadOfAnImage(t *testing.T) {
	steps := testkit.Dir(t)
	t.Setenv("STEPS", steps)
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	step := func(name string) { testkit.Write(t, filepath.Join(steps, name), "") }
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { db: { image: postgres:18, ready: { timeout: 1ms, log: x } } }\n")
	startNow(t, h, ws)
	waitNotReady(t, c, ws, "db", "downloading 1 of 3 layers of postgres:18")
	step("two")
	waitNotReady(t, c, ws, "db", "downloading 2 of 3 layers of postgres:18")
	step("three")
	waitNotReady(t, c, ws, "db", "unpacking 1 of 3 layers of postgres:18")
	step("fail")
	want := "cannot download postgres:18: no space left on device"
	if got := service(t, waitStates(t, c, ws, "db=failed"), "db").Error; got != want {
		t.Errorf("error = %q", got)
	}
	// The output has the two ends of the download, not its steps.
	expectLogs(t, c, ws, "db", "[start]\nlazydev: downloading postgres:18\n[end not started: "+want+"]")
}

func TestDownInterruptsADownload(t *testing.T) {
	steps := testkit.Dir(t)
	t.Setenv("STEPS", steps)
	t.Setenv("PATH", testkit.FakeDocker(t, pulling))
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { db: { image: postgres:18 } }\n")
	startNow(t, h, ws)
	started := filepath.Join(steps, "started")
	testkit.WaitFor(t, "the download to start", func() bool { return testkit.Read(started) != "" })
	down(t, c, ws)
	waitStates(t, c, ws, "db=stopped")
	expectLogs(t, c, ws, "db", "[start]\nlazydev: downloading postgres:18\n[end stopped before it started]")
	var pid int
	_, _ = fmt.Sscan(testkit.Read(started), &pid)
	if testkit.Exists(pid) {
		t.Error("the download goes on after down")
	}
	if records, _ := os.ReadDir(h.Runs()); len(records) != 0 {
		t.Errorf("records left behind: %v", records)
	}
}

// Docker freezes while a container runs. The stop fails in a limited time, and
// the next one finishes the work.
func TestStopWithAFrozenDocker(t *testing.T) {
	dir := testkit.Docker(t)
	frozen := filepath.Join(testkit.Dir(t), "frozen")
	real := testkit.RealDocker(t)
	t.Setenv("PATH", testkit.FakeDocker(t, fmt.Sprintf(`[ -e '%s' ] && exec sleep 1000; exec '%s' "$@"`, frozen, real)))
	c, h := testkit.Daemon(t, dir, func(options *daemon.Options) { options.DockerLimit = 2 * time.Second })
	ws := open(t, c, "services:\n  db: "+image(idle, "")+"\n")
	up(t, c, ws, "db=running")

	testkit.Write(t, frozen, "")
	result, err := c.Down(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, `Docker does not answer to "docker stop`) {
		t.Errorf("down: %+v, %v", result, err)
	}
	if got := service(t, current(t, c, ws), "db"); got.State != api.StateFailed || got.Error != result.Failures[0].Message {
		t.Errorf("%+v", got)
	}
	os.Remove(frozen)
	down(t, c, ws)
	if records, _ := os.ReadDir(h.Runs()); len(records) != 0 {
		t.Errorf("records left behind: %v", records)
	}
	// testkit.Docker checks that the container is gone.
}
