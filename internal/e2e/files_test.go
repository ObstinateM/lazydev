package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

func TestFilesOnTheCommandLine(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is missing")
	}
	term := newTerminal(t, `name: shop
services:
  billing: { command: sleep 1000, port: 3002, remotes: { int: https://billing.int.example.com } }
  orders:
    command: sleep 1000
    files:
      - target: .env
        set: { BILLING_URL: "${billing.url}" }
      - target: app.ini
        content: "url = ${billing.url}"
`)
	path := func(name string) string { return filepath.Join(term.dir, name) }
	expect := func(name, want string) {
		t.Helper()
		if got := testkit.Read(path(name)); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// row looks for a line of the list with these columns.
	row := func(out string, columns ...string) {
		t.Helper()
		if !slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool { return slices.Equal(strings.Fields(line), columns) }) {
			t.Errorf("no row %v in:\n%s", columns, out)
		}
	}
	testkit.Write(t, path(".env"), "# mine\nBILLING_URL=http://mine\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", ".env"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = term.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}

	out := term.must("files")
	row(out, "orders", ".env", "set", "untouched", "tracked")
	row(out, "orders", "app.ini", "content", "untouched", "untracked")
	if out := term.must("files", "restore"); !strings.Contains(out, "Nothing to restore") {
		t.Errorf("got %s", out)
	}

	// The warning does not prevent the write.
	term.must("mode", "billing", "int")
	out = term.must("up", "orders")
	const warning = "orders: git tracks .env and does not ignore app.ini, which LazyDev writes"
	if !strings.Contains(out, warning) || !strings.Contains(term.must("files"), warning) {
		t.Errorf("no warning in:\n%s", out)
	}
	// A command that writes nothing does not repeat it.
	if out := term.must("status"); strings.Contains(out, "git") {
		t.Errorf("status repeats it:\n%s", out)
	}
	expect(".env", "# mine\nBILLING_URL=https://billing.int.example.com")
	expect("app.ini", "url = https://billing.int.example.com")
	row(term.must("files", "orders"), "orders", ".env", "set", "generated", "tracked")

	testkit.Write(t, path(".env"), testkit.Read(path(".env"))+"\nMINE=1\n")
	row(term.must("files"), "orders", ".env", "set", "edited", "tracked")
	out, stderr, code := term.run("files", "restore", "orders")
	if code != 6 || !strings.Contains(stderr, "orders: .env was left alone: it was changed since LazyDev first wrote it") ||
		!strings.Contains(stderr, "lazydev files restore orders .env --yes") || !strings.Contains(out, "orders: app.ini is removed, because it did not exist before") {
		t.Errorf("code %d\n%s%s", code, out, stderr)
	}
	expect(".env", "# mine\nBILLING_URL=https://billing.int.example.com\nMINE=1")
	if _, err := os.Stat(path("app.ini")); !os.IsNotExist(err) {
		t.Errorf("app.ini is still there: %v", err)
	}

	out = term.must("files", "restore", "orders", ".env", "--yes")
	if !strings.Contains(out, "orders: .env has its original content again") || !strings.Contains(out, "Still running: orders") {
		t.Errorf("got %s", out)
	}
	expect(".env", "# mine\nBILLING_URL=http://mine")
	_, after, _ := strings.Cut(out, "what it had is in ")
	kept, _, _ := strings.Cut(after, "\n")
	if !strings.HasPrefix(kept, term.home) || !strings.Contains(testkit.Read(kept), "MINE=1") {
		t.Errorf("the copy %q has %q", kept, testkit.Read(kept))
	}
	if _, stderr, code := term.run("files", "restore", "orders", "other"); code != 2 || !strings.Contains(stderr, `LazyDev writes no file "other" there`) {
		t.Errorf("code %d: %s", code, stderr)
	}
}

func TestTemplateMistakeOnTheCommandLine(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "services: { orders: { command: touch ran, files: [{ target: out, template: out.tmpl }] } }\n")
	if _, stderr, code := term.run("up"); code != 4 || !strings.Contains(stderr, "the template "+filepath.Join(term.dir, "out.tmpl")+" does not exist") {
		t.Errorf("code %d: %s", code, stderr)
	}
	testkit.Write(t, filepath.Join(term.dir, "out.tmpl"), "one\ntwo ${order.url}\n")
	_, stderr, code := term.run("up")
	if code != 4 || !strings.Contains(stderr, "out.tmpl:2:5: ${order.url}, but no service is named \"order\"") || !strings.Contains(stderr, "write $${order.url}") {
		t.Errorf("code %d: %s", code, stderr)
	}
	for _, name := range []string{"ran", "out"} {
		if _, err := os.Stat(filepath.Join(term.dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists: %v", name, err)
		}
	}
}

// The system can stop a write halfway, as a full disk does. Here it is the limit
// that a shell sets for the size of a file, in blocks of 512 bytes.
func TestWriteThatStopsHalfway(t *testing.T) {
	t.Parallel()
	const limit = 200 * 512
	for _, test := range []struct {
		name  string
		size  int
		error string
	}{
		{"copy of the original", limit + 10, "cannot keep a copy of "},
		{"file of the project", limit - 10, "cannot write "},
	} {
		t.Run(test.name, func(t *testing.T) {
			term := newTerminal(t, `services: { orders: { command: touch ran, files: [{ target: big.env, set: { ADDRESS: "http://localhost:3002" } }] } }`)
			original := strings.Repeat("A", test.size-3) + "=1\n"
			path := testkit.Write(t, filepath.Join(term.dir, "big.env"), original)

			cmd := term.command("up")
			cmd.Args = []string{"sh", "-c", `ulimit -f 200; exec "$0" up`, binary}
			cmd.Path, _ = exec.LookPath("sh")
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), test.error+path) {
				t.Errorf("%v\n%s", err, out)
			}
			if content, _ := os.ReadFile(path); string(content) != original {
				t.Errorf("the file has %d bytes, and had %d", len(content), len(original))
			}
			left, _ := os.ReadDir(term.dir)
			if len(left) != 2 {
				t.Errorf("the folder has %v", left)
			}

			// The next daemon has no limit, and the original is still the right one.
			term.must("daemon", "stop")
			term.must("up")
			if content, _ := os.ReadFile(path); string(content) != original+"ADDRESS=http://localhost:3002\n" {
				t.Errorf("the next start gives %d bytes", len(content))
			}
			term.must("files", "restore")
			if content, _ := os.ReadFile(path); string(content) != original {
				t.Errorf("the restored file has %d bytes", len(content))
			}
		})
	}
}
