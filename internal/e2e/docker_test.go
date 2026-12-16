package e2e

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

const postgres = "postgres:17-alpine"

// dockerTerminal is a terminal that reaches the Docker of the user, although
// its home folder is another one.
func dockerTerminal(t *testing.T, yaml string, images ...string) *terminal {
	term := terminalWith(t, testkit.Docker(t, images...), yaml)
	user, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	term.env = append(term.env, "DOCKER_CONFIG="+cmp.Or(os.Getenv("DOCKER_CONFIG"), filepath.Join(user, ".docker")))
	return term
}

// sql runs a query as a person would, inside the container.
func (term *terminal) sql(query string) string {
	term.t.Helper()
	container := term.waitFor("orders-db", api.StateRunning).Container
	return testkit.RunDocker(term.t, "exec", container, "psql", "-h", "localhost", "-U", "postgres", "-tAc", query)
}

func TestPostgresKeepsItsData(t *testing.T) {
	t.Parallel()
	term := dockerTerminal(t, fmt.Sprintf(`name: shop
services:
  orders-db:
    image: %s
    port: %d
    container_port: 5432
    env: { POSTGRES_PASSWORD: dev }
    data: /var/lib/postgresql/data
    ready: { command: pg_isready -h localhost }
  cache: { image: %s, command: sleep 1000 }
`, postgres, testkit.FreePort(t), testkit.SmallImage), postgres)

	if out := term.must("up", "orders-db"); !strings.Contains(out, "orders-db") {
		t.Errorf("up prints:\n%s", out)
	}
	// Ready means that the first query works, also during the first start, when
	// the image runs a temporary server first.
	term.sql("create table orders (what text); insert into orders values ('book')")
	if out := term.must("status"); !strings.Contains(out, "orders-db   local   running") || strings.Contains(out, "0001") {
		t.Errorf("status prints:\n%s", out)
	}
	read := func() string { return term.sql("select what from orders") }
	term.must("down")
	term.must("up", "orders-db")
	if got := read(); got != "book" {
		t.Errorf("after down and up: %q", got)
	}

	// The daemon dies without a word, and the container with it. Not the data.
	lost := term.status()["orders-db"].Container
	kill(t, term.daemonPID())
	if got := term.status()["orders-db"]; got.State != api.StateStopped {
		t.Errorf("after a crash of the daemon: %+v", got)
	}
	if names := testkit.RunDocker(t, "ps", "--all", "--format", "{{.Names}}"); strings.Contains(names, lost) {
		t.Errorf("the container of the dead daemon is still there:\n%s", names)
	}
	term.must("up", "orders-db")
	if got := read(); got != "book" {
		t.Errorf("after a crash: %q", got)
	}

	// Without --yes, nothing happens.
	stdout, stderr, code := term.run("db", "reset", "orders-db")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "all the data of orders-db in shop (/var/lib/postgresql/data)") ||
		!strings.Contains(stderr, "--yes") {
		t.Errorf("reset without --yes: code %d\n%s%s", code, stdout, stderr)
	}
	if got := read(); got != "book" {
		t.Errorf("after a reset without --yes: %q", got)
	}
	for _, args := range [][]string{{"db", "reset", "--yes"}, {"db", "reset", "orders-db", "cache", "--yes"}, {"db", "reset", "cache", "--yes"}, {"db", "reset", "nope"}} {
		if _, stderr, code := term.run(args...); code != 1 || stderr == "" {
			t.Errorf("%v: code %d, %s", args, code, stderr)
		}
	}
	if got := read(); got != "book" {
		t.Errorf("after the refused commands: %q", got)
	}

	if out := term.must("db", "reset", "orders-db", "--yes"); !strings.Contains(out, "The data of orders-db is gone.") {
		t.Errorf("reset prints:\n%s", out)
	}
	if got := term.sql("select count(*) from pg_tables where tablename = 'orders'"); got != "0" {
		t.Errorf("the table is still there after a reset: %q", got)
	}
}

// The daemon dies and Docker does not answer to the next one. The record stays,
// and whoever comes next finishes the work.
func TestCrashWhileDockerIsAway(t *testing.T) {
	t.Parallel()
	term := dockerTerminal(t, "services:\n  db: { image: "+testkit.SmallImage+`, command: "sh -c 'trap exit TERM; sleep 1000 & wait'" }
  web: { command: sleep 1000 }
`)
	away := filepath.Join(term.dir, "away")
	path := testkit.FakeDocker(t, fmt.Sprintf(`[ ! -e '%s' ] || { echo "cannot connect" >&2; exit 1; }; exec '%s' "$@"`, away, testkit.RealDocker(t)))
	term.env = append(term.env, "PATH="+path)
	term.must("up")
	// On a slow machine, up answers before the container is there.
	container := term.waitFor("db", api.StateRunning).Container
	id := func() string { return testkit.RunDocker(t, "ps", "--quiet", "--filter", "name="+container) }
	first := id()

	testkit.Write(t, away, "")
	kill(t, term.daemonPID())
	term.must("up", "web")
	if first == "" || id() != first {
		t.Fatal("the container is gone, so this test proves nothing")
	}
	if _, stderr, code := term.run("up", "db"); code != 1 || !strings.Contains(stderr, "db: Docker is not running") {
		t.Errorf("up: code %d, %s", code, stderr)
	}
	os.Remove(away)
	term.must("up", "db")
	term.waitFor("db", api.StateRunning)
	if now := id(); now == "" || now == first {
		t.Errorf("up must replace container %s of the dead daemon, got %q", first, now)
	}
	term.must("down")
	if left := id(); left != "" {
		t.Errorf("down left a container: %s", left)
	}
}
