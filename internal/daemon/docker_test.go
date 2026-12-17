package daemon_test

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// image writes a service that runs a line of shell in a container. The first
// process of a container ignores SIGTERM unless it has a handler.
func image(line, more string) string {
	script := "trap 'exit 0' TERM; " + line + " & wait $!"
	arguments, _ := json.Marshal("sh -c '" + strings.ReplaceAll(script, "'", `'\''`) + "'")
	return fmt.Sprintf("{ image: %s, command: %s%s }", testkit.SmallImage, arguments, more)
}

// idle is a container that does nothing.
const idle = "sleep 1000"

// up starts a workspace and waits until its services are ready.
func up(t *testing.T, c *client.Client, ws api.Workspace, want string) api.Workspace {
	t.Helper()
	if result, err := c.Up(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
		t.Fatalf("up: %+v, %v", result, err)
	}
	return waitStates(t, c, ws, want)
}

func down(t *testing.T, c *client.Client, ws api.Workspace, services ...string) {
	t.Helper()
	if result, err := c.Down(t.Context(), ws.ID, services...); err != nil || len(result.Failures) != 0 {
		t.Fatalf("down: %+v, %v", result, err)
	}
}

// in runs a line of shell in the container of a service.
func in(t *testing.T, c *client.Client, ws api.Workspace, name, line string) string {
	t.Helper()
	container := ""
	testkit.WaitFor(t, "the container of "+name, func() bool {
		container = service(t, current(t, c, ws), name).Container
		return container != ""
	})
	return testkit.RunDocker(t, "exec", container, "sh", "-c", line)
}

// volumes returns the names of the volumes of a daemon.
func volumes(t *testing.T, h home.Home) []string {
	t.Helper()
	return strings.Fields(testkit.RunDocker(t, "volume", "ls", "--quiet", "--filter", "label="+testkit.HomeLabel(t, h.Dir)))
}

func TestImageRunsAsAService(t *testing.T) {
	t.Setenv("FROM_THE_TERMINAL", "secret")
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, `name: shop
services:
  db:
    image: `+testkit.SmallImage+`
    command: sh -c 'env; echo "args $0 $1"; echo oops >&2; trap "echo bye; exit 4" TERM; while :; do sleep 0.1; done' one 'two three'
    env: { PLAIN: "a \"b\" $HOME ", EMPTY: "", "LINES_OF_TEXT": "first\nsecond", PATH_LIKE: "a:b" }
    ready: { log: oops }
`)
	now := up(t, c, ws, "db=running")
	db := service(t, now, "db")
	if db.PID != nil || db.Container == "" || db.Image != testkit.SmallImage || db.Path != "" || db.StartedAt == nil || !db.Ready {
		t.Errorf("unexpected service: %+v", db)
	}
	// The two outputs come apart, so the last line of one may come after the
	// other.
	var page api.LogPage
	var said string
	testkit.WaitFor(t, "the whole output", func() bool {
		page = logs(t, c, ws, api.LogQuery{})
		said = texts(page.Lines) + "\n"
		return strings.Contains(said, "args one two three\n") && strings.Contains(said, "oops\n")
	})
	for _, want := range []string{"PLAIN=a \"b\" $HOME \n", "EMPTY=\n", "LINES_OF_TEXT=first\nsecond\n", "PATH_LIKE=a:b\n"} {
		if !strings.Contains(said, want) {
			t.Errorf("the output misses %q:\n%s", want, said)
		}
	}
	for _, line := range page.Lines {
		if line.Type == api.LogOutput && (line.Stream == "stderr") != (line.Text == "oops") {
			t.Errorf("%q came from %s", line.Text, line.Stream)
		}
	}
	if strings.Contains(said, "FROM_THE_TERMINAL") {
		t.Errorf("the container got the variables of the terminal:\n%s", said)
	}

	down(t, c, ws)
	if got := service(t, current(t, c, ws), "db"); got.State != api.StateStopped || *got.ExitCode != 4 || got.Container != "" {
		t.Errorf("after down: %+v", got)
	}
	if said := texts(logs(t, c, ws, api.LogQuery{}).Lines); !strings.HasSuffix(said, "\nbye\n[end stopped]") {
		t.Errorf("the end of the output is lost:\n%s", said)
	}
	if len(volumes(t, h)) != 0 {
		t.Error("a service without data has a volume")
	}
}

func TestImageThatEndsByItself(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	run := "{ image: " + testkit.SmallImage + ", command: "
	ws := open(t, c, `services:
  good: `+run+`"true" }
  bad: `+run+`sh -c 'exit 7' }
  code127: `+run+`sh -c 'exit 127' }
  missing: `+run+`no-such-program }
  task: `+run+`"true", type: task }
  after: { command: sleep 1000, depends_on: [task] }
`)
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	now := waitStates(t, c, ws, "good=exited bad=failed code127=failed missing=failed task=done after=running")
	if bad := service(t, now, "bad"); *bad.ExitCode != 7 || bad.Error != "" {
		t.Errorf("%+v", bad)
	}
	// The advice about version managers is for commands of this machine.
	if got := service(t, now, "code127"); *got.ExitCode != 127 || got.Error != "" {
		t.Errorf("%+v", got)
	}
	if got := service(t, now, "missing").Error; !strings.Contains(got, "the container did not start") || !strings.Contains(got, "no-such-program") {
		t.Errorf("error = %q", got)
	}
}

func TestPortOfAContainer(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	port, same := testkit.FreePort(t), testkit.FreePort(t)
	listen := "while [ ! -e /go ]; do sleep 0.05; done; nc -lk -p %d -e echo hello"
	ws := open(t, c, fmt.Sprintf("name: shop\nservices:\n  db: %s\n  same: %s\n",
		image(fmt.Sprintf("{ "+listen+"; }", 5432), fmt.Sprintf(", port: %d, container_port: 5432", port)),
		image(fmt.Sprintf("{ "+listen+"; }", same), fmt.Sprintf(", port: %d", same))))
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	// Docker accepts connections for a container that does not listen yet.
	waitNotReady(t, c, ws, "db", fmt.Sprintf("port %d does not answer yet inside the container", port))
	for _, name := range []string{"db", "same"} {
		in(t, c, ws, name, "touch /go")
	}
	waitStates(t, c, ws, "db=running same=running")

	dial := func(host string) bool {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
		if err == nil {
			conn.Close()
		}
		return err == nil
	}
	if !dial("127.0.0.1") {
		t.Error("the port does not answer on this machine")
	}
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		if ip, _, _ := net.ParseCIDR(address.String()); ip.To4() != nil && !ip.IsLoopback() && dial(ip.String()) {
			t.Errorf("the network reaches the database through %s", ip)
		}
	}

	// Another service with the same port learns who has it.
	other := open(t, c, fmt.Sprintf("services:\n  command: { command: sleep 1000, port: %d }\n  image: %s\n",
		port, image(idle, fmt.Sprintf(", port: %d", port))))
	if _, err := c.Up(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	for _, service := range waitStates(t, c, other, "command=failed image=failed").Services {
		if !strings.Contains(service.Error, fmt.Sprintf("port %d is already used by", port)) || !strings.Contains(service.Error, "service shop/db") {
			t.Errorf("%s: %s", service.Name, service.Error)
		}
	}
}

func TestReadyCommandRunsInsideTheContainer(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+image(idle,
		`, env: { FLAG: /ready }, ready: { command: 'echo "no $FLAG on $(hostname)"; [ -e "$FLAG" ]' }`)+"\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitNotReady(t, c, ws, "db", "ready.command ends with code 1 (no /ready on")
	waitNotReady(t, c, ws, "db", in(t, c, ws, "db", "hostname"))
	in(t, c, ws, "db", "touch /ready")
	waitStates(t, c, ws, "db=running")
}

// keeper writes one line in each of its folders at each start.
func keeper(more string) string {
	return image("{ for folder in /a /b; do echo run >> $folder/runs; done; sleep 1000; }", ", ready: { command: test -e /a/runs }"+more)
}

func TestDataSurvivesTheContainer(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	write := func(service string) string { return "services:\n  db: " + service + "\n" }
	ws := open(t, c, write(keeper(", data: [/a, /b]")))
	counts := func() string {
		return strings.Join(strings.Fields(in(t, c, ws, "db", "wc -l < /a/runs; wc -l < /b/runs")), " ")
	}

	up(t, c, ws, "db=running")
	first := service(t, current(t, c, ws), "db").Container
	if got := service(t, current(t, c, ws), "db").Data; !slices.Equal(got, []string{"/a", "/b"}) {
		t.Errorf("data = %v", got)
	}
	down(t, c, ws)
	if names := testkit.RunDocker(t, "ps", "--all", "--format", "{{.Names}}"); strings.Contains(names, first) {
		t.Errorf("the container is still there after down:\n%s", names)
	}
	kept := volumes(t, h)
	if len(kept) != 2 {
		t.Fatalf("volumes after down: %v", kept)
	}
	up(t, c, ws, "db=running")
	if got := counts(); got != "2 2" {
		t.Errorf("runs = %s, want 2 in each folder", got)
	}
	if result, err := c.Restart(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	waitStates(t, c, ws, "db=running")
	if got := counts(); got != "3 3" {
		t.Errorf("runs = %s, want 3 in each folder", got)
	}

	// Neither another image, nor another order of the folders changes the data.
	digest := testkit.RunDocker(t, "image", "inspect", "--format", "{{index .RepoDigests 0}}", testkit.SmallImage)
	testkit.Write(t, ws.File, strings.ReplaceAll(write(keeper(", data: [/b, /a]")), testkit.SmallImage, digest))
	if _, err := c.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)}); err != nil {
		t.Fatal(err)
	}
	in(t, c, ws, "db", "echo more >> /a/runs")
	if result, err := c.Restart(t.Context(), ws.ID); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	now := waitStates(t, c, ws, "db=running")
	if got := counts(); got != "5 4" || service(t, now, "db").Image != digest {
		t.Errorf("runs = %s with %s, want 5 and 4 with the new image", got, service(t, now, "db").Image)
	}
	if now := volumes(t, h); !slices.Equal(now, kept) {
		t.Errorf("volumes = %v, want the same %v", now, kept)
	}
}

func TestTwoHomesShareNothing(t *testing.T) {
	t.Parallel()
	one, _ := testkit.Daemon(t, testkit.Docker(t))
	two, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, one, "services:\n  db: "+keeper(", data: [/a, /b]")+"\n")
	if _, err := two.Open(t.Context(), api.OpenRequest{Dir: filepath.Dir(ws.File)}); err != nil {
		t.Fatal(err)
	}
	up(t, one, ws, "db=running")
	in(t, one, ws, "db", "echo mine >> /a/runs")
	up(t, two, ws, "db=running")
	if got := in(t, two, ws, "db", "cat /a/runs"); got != "run" {
		t.Errorf("the second daemon sees the data of the first one: %q", got)
	}
	if result, err := two.Reset(t.Context(), ws.ID, "db"); err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	down(t, two, ws)
	if got := in(t, one, ws, "db", "cat /a/runs"); got != "run\nmine" {
		t.Errorf("the first daemon lost its data: %q", got)
	}
}

// What has the right name without the labels belongs to somebody else.
func TestForeignContainersAndVolumesAreLeftAlone(t *testing.T) {
	t.Parallel()
	dir := testkit.Docker(t)
	c, h := testkit.Daemon(t, dir)
	ws := open(t, c, "services:\n  db: "+keeper(", data: /a")+"\n")
	container := service(t, up(t, c, ws, "db=running"), "db").Container
	down(t, c, ws)
	volume := volumes(t, h)[0]
	testkit.RunDocker(t, "volume", "rm", volume)

	refused := func(what, name string) {
		t.Helper()
		want := fmt.Sprintf("the %s %s exists and LazyDev did not create it", what, name)
		if _, err := c.Up(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
		if got := service(t, waitStates(t, c, ws, "db=failed"), "db").Error; !strings.Contains(got, want) {
			t.Errorf("up: want %q, got %q", want, got)
		}
		result, err := c.Reset(t.Context(), ws.ID, "db")
		if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, want) {
			t.Errorf("reset: want %q, got %+v, %v", want, result.Failures, err)
		}
	}
	// The labels of another service are no better than none.
	testkit.RunDocker(t, "volume", "create", "--label", testkit.HomeLabel(t, dir), "--label", "lazydev.service=other", volume)
	refused("volume", volume)
	testkit.RunDocker(t, "volume", "rm", volume)

	testkit.RunDocker(t, "create", "--name", container, testkit.SmallImage)
	defer testkit.RunDocker(t, "rm", container)
	refused("container", container)
}

// Nothing is emptied when one of the volumes cannot be.
func TestResetIsAllOrNothing(t *testing.T) {
	t.Parallel()
	dir := testkit.Docker(t)
	c, h := testkit.Daemon(t, dir)
	ws := open(t, c, "services:\n  db: "+keeper(", data: [/a, /b]")+"\n")
	up(t, c, ws, "db=running")
	for _, volume := range volumes(t, h) {
		user := "user-of-" + volume
		testkit.RunDocker(t, "create", "--name", user, "--mount", "type=volume,src="+volume+",dst=/x", testkit.SmallImage)
		result, err := c.Reset(t.Context(), ws.ID, "db")
		testkit.RunDocker(t, "rm", user)
		if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "is used by another container: "+user) {
			t.Errorf("%+v, %v", result, err)
		}
		if left := volumes(t, h); len(left) != 2 {
			t.Errorf("volumes = %v, want both", left)
		}
	}
	up(t, c, ws, "db=running")
	if got := in(t, c, ws, "db", "wc -l < /b/runs"); got != "2" {
		t.Errorf("runs = %s, want 2", got)
	}
}

// The death of a docker command does not stop the container that it follows.
func TestContainerWithoutItsFollower(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+image(idle, "")+"\n")
	container := service(t, up(t, c, ws, "db=running"), "db").Container
	var record struct{ Leader struct{ PID int } }
	files, _ := filepath.Glob(filepath.Join(h.Runs(), "*.db.json"))
	if len(files) != 1 || json.Unmarshal([]byte(testkit.Read(files[0])), &record) != nil || record.Leader.PID <= 1 {
		t.Fatalf("no record of the follower in %v: %+v", files, record)
	}
	if err := syscall.Kill(record.Leader.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	got := service(t, waitStates(t, c, ws, "db=failed"), "db")
	if got.Error != "the docker command that followed the container ended" {
		t.Errorf("error = %q", got.Error)
	}
	if said := texts(logs(t, c, ws, api.LogQuery{}).Lines); !strings.HasSuffix(said, "\n[end ended, "+got.Error+"]") {
		t.Errorf("logs:\n%s", said)
	}
	if names := testkit.RunDocker(t, "ps", "--all", "--format", "{{.Names}}"); strings.Contains(names, container) {
		t.Errorf("the container still runs, and nobody follows it:\n%s", names)
	}
}

const removedOutside = "the container was removed outside LazyDev"

func TestContainerLostWhileItRuns(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, "services:\n  db: "+image(idle, "")+"\n")
	container := service(t, up(t, c, ws, "db=running"), "db").Container
	testkit.RunDocker(t, "rm", "--force", container)
	if got := service(t, waitStates(t, c, ws, "db=failed"), "db").Error; got != removedOutside {
		t.Errorf("error = %q", got)
	}
	if said := texts(logs(t, c, ws, api.LogQuery{}).Lines); !strings.HasSuffix(said, "\n[end ended, "+removedOutside+"]") {
		t.Errorf("logs:\n%s", said)
	}
	up(t, c, ws, "db=running")

	// This one leaves the container, so its exit code is all there is to say.
	testkit.RunDocker(t, "kill", container)
	if got := service(t, waitStates(t, c, ws, "db=failed"), "db"); *got.ExitCode != 137 || got.Error != "" {
		t.Errorf("after a kill: %+v", got)
	}
}

// A removal has several steps, and LazyDev may look between any two of them.
// Here a docker command plays the other program: it removes the container right
// after a look of LazyDev, and lets the real one answer. Nothing that a start
// does goes through the script.
func TestContainerThatSomebodyIsRemoving(t *testing.T) {
	for name, test := range map[string]struct {
		// script runs before the real docker, with a folder for its marks in $D.
		// The id is the last argument.
		script string
		// begin is the mark that starts the removal, after which the container
		// gets a kill when kill is true.
		begin string
		kill  bool
	}{
		// Docker refuses the logs of a container that is marked for removal, and
		// says that it runs until its end.
		"before its end": {
			script: `case "$1" in
logs) until [ -e $D/begin ]; do sleep 0.02; done; echo "Error response from daemon: can not get logs from container which is dead or marked for removal" >&2; exit 1 ;;
container) [ -e $D/gone ] || { "$REAL" "$@"; touch $D/gone; "$REAL" rm --force "$5" >/dev/null 2>&1 & exit; } ;;
esac`,
			begin: "begin",
		},
		// Docker refuses to remove a container that another program removes, and
		// then says "removing".
		"after its end": {
			script: `case "$1" in
rm) [ -e $D/refused ] || { touch $D/refused; echo "Error response from daemon: removal of container x is already in progress" >&2; exit 1; } ;;
container) [ ! -e $D/refused ] || { said=$("$REAL" "$@") || exit 1; echo "$said" | sed 's/"exited"/"removing"/'
  [ -e $D/gone ] || { touch $D/gone; "$REAL" rm "$5" >/dev/null 2>&1 & }; exit; } ;;
esac`,
			kill: true,
		},
		// Docker then removes nothing, and says nothing.
		"just before LazyDev does": {
			script: `[ "$1" != rm ] || "$REAL" "$@" >/dev/null`,
			kill:   true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			marks, real := testkit.Dir(t), testkit.RealDocker(t)
			home := testkit.Docker(t)
			t.Setenv("PATH", testkit.FakeDocker(t, fmt.Sprintf("D='%s' REAL='%s'\n%s\nexec \"$REAL\" \"$@\"", marks, real, test.script)))
			c, _ := testkit.Daemon(t, home)
			ws := open(t, c, "services:\n  db: "+image(idle, "")+"\n")
			container := service(t, up(t, c, ws, "db=running"), "db").Container
			if test.begin != "" {
				testkit.Write(t, filepath.Join(marks, test.begin), "")
			}
			if test.kill {
				testkit.RunDocker(t, "kill", container)
			}
			if got := service(t, waitStates(t, c, ws, "db=failed"), "db").Error; got != removedOutside {
				t.Errorf("error = %q", got)
			}
		})
	}
}

// Docker Desktop releases the port of a container after its removal, seconds
// later when it is busy. The next start must not take that for another program.
func TestRestartWhileDockerStillHoldsThePort(t *testing.T) {
	for name, again := range map[string]func(t *testing.T, c *client.Client, ws api.Workspace) (api.ActionResult, error){
		"restart": func(t *testing.T, c *client.Client, ws api.Workspace) (api.ActionResult, error) {
			return c.Restart(t.Context(), ws.ID)
		},
		"start after a removal outside LazyDev": func(t *testing.T, c *client.Client, ws api.Workspace) (api.ActionResult, error) {
			testkit.RunDocker(t, "rm", "--force", service(t, current(t, c, ws), "db").Container)
			waitStates(t, c, ws, "db=failed")
			return c.Up(t.Context(), ws.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			removed := filepath.Join(testkit.Dir(t), "removed")
			t.Setenv("PATH", testkit.FakeDocker(t, fmt.Sprintf(`'%s' "$@"; code=$?; [ "$1" != rm ] || touch '%s'; exit $code`, testkit.RealDocker(t), removed)))
			c, _ := testkit.Daemon(t, testkit.Docker(t))
			port := testkit.FreePort(t)
			ws := open(t, c, "services:\n  db: "+image(idle, fmt.Sprintf(`, port: %d, ready: { command: "true" }`, port))+"\n")
			up(t, c, ws, "db=running")

			// The container is on the other loopback address.
			held, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", port))
			if err != nil {
				t.Skip(err)
			}
			defer held.Close()
			go func() {
				for t.Context().Err() == nil {
					if _, err := os.Stat(removed); err == nil {
						time.Sleep(3 * time.Second) // longer than the stop waits
						held.Close()
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			}()
			if result, err := again(t, c, ws); err != nil || len(result.Failures) != 0 {
				t.Fatalf("%+v, %v", result.Failures, err)
			}
			waitStates(t, c, ws, "db=running")
		})
	}
}
