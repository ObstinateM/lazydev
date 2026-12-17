package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestSeedOfPostgres(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	// The seed is a command of this machine, which may have no client for this
	// database. So it finds the one of the container.
	term := dockerTerminal(t, fmt.Sprintf(`name: shop
services:
  orders-db:
    image: %s
    port: %d
    container_port: 5432
    env: { POSTGRES_PASSWORD: dev }
    data: /var/lib/postgresql/data
    ready: { command: pg_isready -h localhost }
    seed:
      command: sh ./seed.sh
      path: scripts
      env: { PORT: "${orders-db.port}" }
  orders: { command: sleep 1000, depends_on: [orders-db] }
`, postgres, port), postgres)
	if err := os.Mkdir(filepath.Join(term.dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(term.dir, "scripts", "seed.sh"), `
exec docker exec "$(docker ps --quiet --filter "publish=$PORT")" psql -h localhost -U postgres -v ON_ERROR_STOP=1 \
  -c "create table orders (what text)" -c "insert into orders values ('book')"
`)
	orders := func() string { return term.sql("select string_agg(what, ' ') from orders") }

	term.must("up")
	term.waitFor("orders", api.StateRunning)
	if got := orders(); got != "book" {
		t.Errorf("after the first start: %q", got)
	}
	// What others write since then must never meet another seed.
	term.sql("insert into orders values ('pen')")
	term.must("restart")
	term.waitFor("orders", api.StateRunning)
	if got := orders(); got != "book pen" {
		t.Errorf("after a restart: %q", got)
	}
	lines := term.must("logs", "orders-db", "--tail", "all")
	expect(t, lines, "--- seed started, ", "--- seed | CREATE TABLE seed | INSERT 0 1 --- seed ended with exit code 0, ")
	if count := strings.Count(lines, "seed started"); count != 1 {
		t.Errorf("%d seeds in the logs:\n%s", count, lines)
	}
	if all := term.must("logs", "--tail", "all"); !strings.Contains(all, "\norders-db | seed | CREATE TABLE\n") {
		t.Errorf("logs of the workspace:\n%s", all)
	}
	var line api.LogLine
	for text := range strings.Lines(term.must("logs", "orders-db", "--tail", "all", "--json")) {
		if strings.Contains(text, "CREATE TABLE") {
			if err := json.Unmarshal([]byte(text), &line); err != nil {
				t.Fatal(err)
			}
		}
	}
	if line.Source != "seed" || line.Service != "orders-db" || line.Text != "CREATE TABLE" {
		t.Errorf("line = %+v", line)
	}

	stdout, stderr, code := term.run("db", "seed", "orders-db")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "already seeded") || !strings.Contains(stderr, "--yes") {
		t.Errorf("a second seed: code %d\n%s%s", code, stdout, stderr)
	}
	_, stderr, code = term.run("db", "seed", "orders-db", "--yes")
	if code != 1 || !strings.Contains(stderr, "orders-db: the seed failed with exit code 1:\n") || !strings.Contains(stderr, `relation "orders" already exists`) {
		t.Errorf("a seed on its own data: code %d\n%s", code, stderr)
	}
	if got := orders(); got != "book pen" {
		t.Errorf("after the refused seeds: %q", got)
	}

	term.must("db", "reset", "orders-db", "--yes")
	term.waitFor("orders-db", api.StateRunning)
	if got := orders(); got != "book" {
		t.Errorf("after a reset: %q", got)
	}
	term.sql("drop table orders")
	if out := term.must("db", "seed", "orders-db", "--yes"); out != "The seed of orders-db succeeded.\n" {
		t.Errorf("db seed prints:\n%s", out)
	}
	if got := orders(); got != "book" {
		t.Errorf("after a seed by hand: %q", got)
	}
	for _, args := range [][]string{{"db", "seed"}, {"db", "seed", "orders-db", "orders"}, {"db", "seed", "orders", "--yes"}, {"db", "seed", "nope"}} {
		if _, stderr, code := term.run(args...); code != 1 || stderr == "" {
			t.Errorf("%v: code %d, %s", args, code, stderr)
		}
	}
}

func TestEndOfTheDaemonDuringASeed(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(t *testing.T, term *terminal){
		"crash": func(t *testing.T, term *terminal) { kill(t, term.daemonPID()) },
		"stop":  func(t *testing.T, term *terminal) { term.must("daemon", "stop") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			child := filepath.Join(testkit.Dir(t), "child")
			term := dockerTerminal(t, fmt.Sprintf(`services:
  db:
    image: %s
    command: sh -c "trap exit TERM; sleep 1000 & wait"
    data: /data
    seed: { command: %q }
  web: { command: touch web, depends_on: [db] }
`, testkit.SmallImage, "echo run >> runs; [ -e go ] || "+testkit.Helper(t, "stubborn", child)), testkit.SmallImage)
			term.must("up")
			container := term.waitFor("db", api.StateSeeding).Container
			testkit.WaitFor(t, "the child of the seed", func() bool { return testkit.Read(child) != "" })
			pid, _ := strconv.Atoi(testkit.Read(child))

			end(t, term)
			if db := term.status()["db"]; db.State != api.StateStopped || db.Seed.Done != nil {
				t.Errorf("after the end of the daemon: %+v, %+v", db, db.Seed)
			}
			testkit.WaitFor(t, "the leftovers to disappear", func() bool { return !testkit.Exists(pid) })
			if names := testkit.RunDocker(t, "ps", "--all", "--format", "{{.Names}}"); strings.Contains(names, container) {
				t.Errorf("the container is still there:\n%s", names)
			}
			runs, web := filepath.Join(term.dir, "runs"), filepath.Join(term.dir, "web")
			if _, err := os.Stat(web); err == nil {
				t.Error("web started before the end of the seed")
			}

			testkit.Write(t, filepath.Join(term.dir, "go"), "")
			term.must("up", "db")
			term.waitFor("db", api.StateRunning)
			if got := testkit.Read(runs); got != "run\nrun" {
				t.Errorf("the seed must run again once: %q", got)
			}
			term.must("restart", "db")
			term.waitFor("db", api.StateRunning)
			if got := testkit.Read(runs); got != "run\nrun" {
				t.Errorf("the second seed counts: %q", got)
			}
		})
	}
}
