package daemon_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestReferencesToAnImage(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	port := testkit.FreePort(t)
	ws := open(t, c, fmt.Sprintf(`services:
  orders:
    command: echo "$URL $HOST $PORT" > seen; sleep 1000
    depends_on: [db]
    env: { URL: "${db.url}", HOST: "${db.host}", PORT: "${db.port}" }
  db: %s
`, image("nc -lk -p 5432 -e echo hello", fmt.Sprintf(`, port: %d, container_port: 5432, remotes: { int: "postgres://db.int.example.com:6543" }`, port))))

	// The port is the one of this machine, and not the one of the container.
	mustUp(t, c, ws)
	waitStates(t, c, ws, "orders=running db=running")
	waitFile(t, ws, "seen", fmt.Sprintf("http://localhost:%[1]d localhost %[1]d", port))
	setMode(t, c, ws, "int", "db")
	restart(t, c, ws, "orders")
	waitFile(t, ws, "seen", "postgres://db.int.example.com:6543 db.int.example.com 6543")
}

// Inside a container, localhost is the container.
func TestReferencesInsideAContainer(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	// Docker Desktop leads to the loopback of this machine. A plain engine only
	// leads to what listens on every address.
	host := "127.0.0.1"
	if runtime.GOOS == "linux" {
		host = "0.0.0.0"
	}
	listener, err := net.Listen("tcp4", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "reached") }))
	web.Listener.Close()
	web.Listener = listener
	web.Start()
	defer web.Close()
	webPort, port := listener.Addr().(*net.TCPAddr).Port, testkit.FreePort(t)

	ws := open(t, c, fmt.Sprintf(`services:
  web: { command: sleep 1000, port: %d, remotes: { int: https://web.int.example.com/v1 } }
  db: %s
`, webPort, image(idle, fmt.Sprintf(`, port: %d, ready: { command: "true" }, env: {
    WEB: "${web.url}/health", WEB_HOST: "${web.host}", WEB_PORT: "${web.port}", OWN: "${db.url}", TEXT: "$${web.url}" }`, port))))
	mustUp(t, c, ws, "db")
	waitStates(t, c, ws, "web=stopped db=running")
	seen := func() string { return in(t, c, ws, "db", `echo "$WEB $WEB_HOST $WEB_PORT $OWN $TEXT"`) }
	// What a service says of itself is for those that call it.
	if got, want := seen(), fmt.Sprintf("http://host.docker.internal:%[1]d/health host.docker.internal %[1]d http://localhost:%[2]d ${web.url}", webPort, port); got != want {
		t.Errorf("the container got %q, want %q", got, want)
	}
	if got := in(t, c, ws, "db", "wget -T 5 -qO- $WEB"); got != "reached" {
		t.Errorf("the address leads to %q", got)
	}
	// Docker Desktop would know the name without any help.
	if got := in(t, c, ws, "db", "cat /etc/hosts"); !strings.Contains(got, "host.docker.internal") {
		t.Errorf("a plain engine would not know the name:\n%s", got)
	}
	config, err := c.Config(t.Context(), ws.ID, "db")
	if err != nil || !slices.ContainsFunc(config.Variables, func(v api.Variable) bool {
		return v.Name == "WEB_HOST" && v.Value == "host.docker.internal"
	}) {
		t.Errorf("config = %+v, %v", config, err)
	}

	now := setMode(t, c, ws, "int", "web")
	if got := service(t, now, "db").Outdated; !slices.Equal(got, []string{"WEB", "WEB_HOST", "WEB_PORT"}) {
		t.Errorf("outdated = %v", got)
	}
	restart(t, c, ws, "db")
	waitStates(t, c, ws, "web=remote db=running")
	if got, want := seen(), fmt.Sprintf("https://web.int.example.com/v1/health web.int.example.com 443 http://localhost:%d ${web.url}", port); got != want {
		t.Errorf("the container got %q, want %q", got, want)
	}

	setMode(t, c, ws, "off", "web")
	result, err := c.Restart(t.Context(), ws.ID, "db")
	if err != nil || len(result.Failures) != 1 || !strings.Contains(result.Failures[0].Message, "WEB, WEB_HOST, WEB_PORT have no value, because web is off") {
		t.Errorf("restart with a service that is off: %+v, %v", result.Failures, err)
	}
	down(t, c, ws)
	if result, err = c.Up(t.Context(), ws.ID, "db"); err != nil || len(result.Failures) != 1 || service(t, result.Workspace, "db").State != api.StateFailed {
		t.Errorf("up with a service that is off: %+v, %v", result, err)
	}
}

func TestAnImageNeedsAnAddressToo(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  web: { command: sleep 1000, remotes: { int: https://example.com } }
  db: { image: x, env: { WEB: "${web.url}" } }
`)
	config, err := c.Config(t.Context(), ws.ID, "db")
	if err != nil || len(config.Variables) != 1 || config.Variables[0].Value != "" ||
		!strings.Contains(config.Variables[0].Error, "web runs locally without a port") {
		t.Errorf("%+v, %v", config, err)
	}
}

func TestDatabaseThatIsElsewhere(t *testing.T) {
	t.Parallel()
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, `services:
  orders: { command: sleep 1000, depends_on: [migrate, db] }
  migrate: { command: echo run >> migrate, type: task, depends_on: [db] }
  db: `+keeper(`, data: /a, remotes: { int: "postgres://db.int.example.com:5432" }`)+"\n")
	containers := func() string {
		return testkit.RunDocker(t, "ps", "--all", "--quiet", "--filter", "label="+testkit.HomeLabel(t, h.Dir))
	}
	mustUp(t, c, ws)
	waitStates(t, c, ws, "orders=running migrate=done db=running")
	in(t, c, ws, "db", "echo mine >> /a/runs")

	for _, mode := range []string{"int", "off"} {
		setMode(t, c, ws, mode, "db")
		now := current(t, c, ws)
		db := service(t, now, "db")
		if left := containers(); left != "" || db.Container != "" || db.Port != nil || db.Image == "" {
			t.Errorf("%s: containers %q, %+v", mode, left, db)
		}
		mustUp(t, c, ws)
		restart(t, c, ws)
		if left := containers(); left != "" {
			t.Errorf("%s: a start made the containers %s", mode, left)
		}
		if _, err := c.Up(t.Context(), ws.ID, "db"); err != nil || containers() != "" {
			t.Errorf("%s: a start by name: %v, containers %q", mode, err, containers())
		}
		for range 2 {
			_, err := c.Reset(t.Context(), ws.ID, "db")
			if want := map[string]string{"int": "db is remote (int)", "off": "db is off"}[mode]; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: reset gives %v, want %q", mode, err, want)
			}
		}
	}
	if len(volumes(t, h)) != 1 {
		t.Fatal("the data of the local database is gone")
	}
	setMode(t, c, ws, "", "db")
	mustUp(t, c, ws)
	waitStates(t, c, ws, "orders=running migrate=done db=running")
	if got := in(t, c, ws, "db", "cat /a/runs"); got != "run\nmine\nrun" {
		t.Errorf("the data after the way back is %q", got)
	}
}

// A task that uses something remote must not run, also when it did before.
func TestResetWithASkippedTask(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, `services:
  fill: { command: echo run >> fill, type: task, depends_on: [db, billing] }
  migrate: { command: echo run >> migrate, type: task, depends_on: [db] }
  db: `+keeper(", data: /a")+`
  billing: { command: sleep 1000, depends_on: [db], remotes: { int: https://example.com } }
  far: { command: echo run >> far, type: task, depends_on: [billing], allow_remote: true }
`)
	mustUp(t, c, ws)
	waitStates(t, c, ws, "fill=done migrate=done db=running billing=running far=done")
	setMode(t, c, ws, "int", "billing")
	result, err := c.Reset(t.Context(), ws.ID, "db")
	if err != nil || len(result.Failures) != 0 {
		t.Fatalf("%+v, %v", result.Failures, err)
	}
	if got := service(t, result.Workspace, "fill"); got.State != api.StateSkipped {
		t.Errorf("the answer hides the task that was skipped: %+v", got)
	}
	waitStates(t, c, ws, "fill=skipped migrate=done db=running billing=remote far=done")
	waitFile(t, ws, "migrate", "run\nrun")
	waitFile(t, ws, "fill", "run")
	// Behind a remote service, it has nothing to do with the local database.
	waitFile(t, ws, "far", "run")

	// Its work is gone with the data, so it is needed again.
	setMode(t, c, ws, "", "billing")
	if got := service(t, current(t, c, ws), "fill").State; got != api.StateStopped {
		t.Errorf("fill is %s, although its work is gone", got)
	}
}

func TestOutdatedImage(t *testing.T) {
	t.Parallel()
	c, _ := testkit.Daemon(t, testkit.Docker(t))
	port := testkit.FreePort(t)
	write := func(image string, inner int, data string) string {
		return fmt.Sprintf(`services: { db: { image: %s, command: "sh -c 'trap exit TERM; sleep 1000 & wait'", port: %d, container_port: %d, data: %s, ready: { command: "true" } } }`+"\n",
			image, port, inner, data)
	}
	ws := open(t, c, write(testkit.SmallImage, 5432, "[/a, /b]"))
	mustUp(t, c, ws)
	waitStates(t, c, ws, "db=running")
	for _, test := range []struct {
		content string
		want    []string
	}{
		{write(testkit.SmallImage, 5432, "[/a, /b]"), nil},
		{write(testkit.SmallImage, 5432, "[/b, /a]"), nil},
		{write("busybox", 5433, "/a"), []string{"container_port", "data", "image"}},
	} {
		got := service(t, reopen(t, c, ws, test.content), "db").Outdated
		slices.Sort(got)
		if !slices.Equal(got, test.want) {
			t.Errorf("outdated = %v, want %v, for:\n%s", got, test.want, test.content)
		}
	}
	// A service can also leave Docker, or go there.
	if got := service(t, reopen(t, c, ws, fmt.Sprintf("services: { db: { command: sleep 1000, port: %d } }\n", port)), "db").Outdated; !slices.Contains(got, "image") {
		t.Errorf("outdated = %v, want image too", got)
	}
}

// The download of an image must not go on for a service that left.
func TestSwitchDuringADownload(t *testing.T) {
	t.Setenv("PATH", testkit.FakeDocker(t, `
case "$1 $2" in
"context show") echo default ;;
"version "*) echo 1 ;;
"image inspect") echo "Error response from daemon: No such image" >&2; exit 1 ;;
"pull "*) echo pulling; exec sleep 1000 ;;
"create "*) echo "a container was created" >> "$CREATED" ;;
esac
`))
	created := t.TempDir() + "/created"
	t.Setenv("CREATED", created)
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { db: { image: postgres:18, remotes: { int: https://example.com } } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	waitNotReady(t, c, ws, "db", "downloading")
	setMode(t, c, ws, "int", "db")
	if got := service(t, current(t, c, ws), "db"); got.State != api.StateRemote || got.NotReady != "" {
		t.Errorf("%+v", got)
	}
	if said := testkit.Read(created); said != "" {
		t.Error(said)
	}
}
