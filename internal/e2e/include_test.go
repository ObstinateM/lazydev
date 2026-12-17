package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// newTeamTerminal has the workspaces shop and blog, which include the same file.
func newTeamTerminal(t *testing.T, databases string) *terminal {
	term := newTerminal(t, "")
	for name, content := range map[string]string{
		"databases": "services: { db: " + databases + " }\n",
		"shop":      "include: [databases.yaml]\nservices: { web: { command: sleep 1000, depends_on: [db] } }\n",
		"blog":      "include: [databases.yaml]\nservices: { site: { command: sleep 1000, depends_on: [db] } }\n",
	} {
		testkit.Write(t, filepath.Join(term.dir, name+".yaml"), content)
	}
	return term
}

func TestTwoWorkspacesShareAService(t *testing.T) {
	t.Parallel()
	term := newTeamTerminal(t, "{ command: sleep 1000 }")
	out := term.must("-f", "shop.yaml", "up")
	line(t, out, "SERVICE", "UPTIME", "FROM")
	line(t, out, "db", "running", "databases")
	if strings.Contains(out, "also used") {
		t.Errorf("nobody else uses db:\n%s", out)
	}
	line(t, term.must("-f", "blog.yaml", "status"), "db", "running for shop", "databases")

	expect(t, term.must("-f", "blog.yaml", "up"), "also used by shop: db")
	list := term.must("ls")
	line(t, list, "shop", "running", "2/2")
	line(t, list, "blog", "running", "2/2")

	// By its name, the service does not do what was asked.
	stdout, stderr, code := term.run("-f", "shop.yaml", "down", "db")
	if code != 6 || stderr != "db: still runs, because the workspace blog uses it. It stops with the last workspace that uses it\n" {
		t.Errorf("code %d, %s", code, stderr)
	}
	line(t, stdout, "db", "running for blog")

	term.must("-f", "shop.yaml", "up")
	out = term.must("-f", "shop.yaml", "restart")
	expect(t, out, "db: not restarted, because the workspace blog uses it too. To restart it for all: lazydev restart db")
	if strings.Contains(out, "also used") {
		t.Errorf("the same thing is told twice:\n%s", out)
	}
	out = term.must("-f", "shop.yaml", "down")
	expect(t, out, "db: still runs, because the workspace blog uses it.")
	line(t, out, "db", "running for blog")
	line(t, term.must("ls"), "shop", "stopped", "0/2")

	out = term.must("-f", "blog.yaml", "down")
	line(t, out, "db", "stopped")
	if strings.Contains(out, "still runs") {
		t.Errorf("db stopped, and the answer says:\n%s", out)
	}
}

func TestModeOfASharedService(t *testing.T) {
	t.Parallel()
	port := testkit.FreePort(t)
	term := newTeamTerminal(t, fmt.Sprintf("{ command: %q, port: %d, remotes: { int: https://db.example.com } }",
		testkit.Helper(t, "listen", port), port))
	term.must("-f", "shop.yaml", "up")
	stdout, stderr, code := term.run("-f", "blog.yaml", "mode", "db", "int")
	if code != 6 || !strings.Contains(stderr, "db: stays local, because the workspace shop uses it. The mode int applies once it has stopped") {
		t.Errorf("code %d, %s", code, stderr)
	}
	line(t, stdout, "db", "local", "running for shop")
	expect(t, term.must("-f", "blog.yaml", "up"), "warning: db is local here too, because the workspace shop uses it. Its mode int applies once it has stopped")
	term.must("-f", "shop.yaml", "down")
	term.must("-f", "blog.yaml", "down")
	line(t, term.must("-f", "blog.yaml", "up"), "db", "int", "remote")
}

func TestResetNamesTheOtherWorkspaces(t *testing.T) {
	t.Parallel()
	term := newTeamTerminal(t, "{ image: postgres:18, data: /a }")
	term.must("-f", "shop.yaml", "status")
	_, stderr, code := term.run("-f", "blog.yaml", "db", "reset", "db")
	if code != 6 || !strings.Contains(stderr, "It is the same data in shop. Nothing was done.\nTo do it: lazydev -f blog.yaml db reset db --yes\n") {
		t.Errorf("code %d, %s", code, stderr)
	}
}

func TestErrorsOfIncludedFiles(t *testing.T) {
	t.Parallel()
	term := newTeamTerminal(t, "{ command: run }")
	testkit.Write(t, filepath.Join(term.dir, "billing.yaml"), "include: [cycle.yaml]\n")
	testkit.Write(t, filepath.Join(term.dir, "cycle.yaml"), "include: [billing.yaml]\n")
	testkit.Write(t, filepath.Join(term.dir, "twice.yaml"), "include: [databases.yaml]\nservices:\n  db: { command: other }\n")
	for file, wants := range map[string][]string{
		"cycle.yaml": {"billing.yaml:1:11: include makes a cycle: ", "included by ", "cycle.yaml:1:11"},
		"twice.yaml": {"twice.yaml:3:3: two different services are named \"db\": this one and the one at ", "databases.yaml:1:13. Rename one of them"},
	} {
		if _, stderr, code := term.run("-f", file, "status"); code != 3 {
			t.Errorf("%s: code %d", file, code)
		} else {
			expect(t, stderr, wants...)
		}
	}
}
