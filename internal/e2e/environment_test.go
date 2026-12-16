package e2e

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// program writes an executable script and returns its folder.
func program(t *testing.T, path, script string) string {
	t.Helper()
	testkit.Write(t, path, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(path)
}

func pathWith(folder string) string { return "PATH=" + folder + ":" + os.Getenv("PATH") }

// expectFile waits for a service to write a file.
func (term *terminal) expectFile(name, want string) {
	term.t.Helper()
	path := filepath.Join(term.dir, name)
	testkit.WaitFor(term.t, fmt.Sprintf("%s to contain %q", name, want), func() bool { return testkit.Read(path) == want })
}

func TestStartUsesTheEnvironmentOfItsClient(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  first: { command: 'echo "$COLOR $(tool)" > first; sleep 1000' }
  second: { command: 'echo "$COLOR $(tool)" > second; sleep 1000' }
`)
	tools := testkit.Dir(t)
	before := program(t, filepath.Join(tools, "v1/tool"), "echo v1")
	after := program(t, filepath.Join(tools, "v2/tool"), "echo v2")

	term.env = []string{"COLOR=red", pathWith(before)}
	term.must("up", "first")
	term.expectFile("first", "red v1")
	daemon := term.daemonPID()

	term.env = []string{"COLOR=blue", pathWith(after)}
	term.must("up", "second")
	term.expectFile("second", "blue v2")
	term.must("restart", "first")
	term.expectFile("first", "blue v2")
	if term.daemonPID() != daemon {
		t.Error("the daemon was replaced, so this test checks nothing")
	}
}

func TestWorkspaceVariablesWinOverThoseOfTheClient(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  a:
    command: echo "$COLOR $SHAPE" > seen
    env: { COLOR: from-the-file }
`)
	term.env = []string{"COLOR=from-the-client", "SHAPE=from-the-client"}
	term.must("up")
	term.expectFile("seen", "from-the-file from-the-client")
}

// The wrapper below does what `mise exec --` does: it reads the version that
// the current folder asks for, and puts that version first in PATH.
func TestShellGivesEachServiceTheToolsOfItsFolder(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `shell: versions exec --
services:
  orders:
    path: orders
    command: A=1 tool start > ../orders.txt && echo "it's done, $(tool)" >> ../orders.txt; sleep 1000
  web:
    path: web
    command: |
      tool start > ../web.txt
      echo "$(tool) again" >> ../web.txt
      sleep 1000
  plain:
    path: web
    shell: ""
    command: tool > ../plain.txt; sleep 1000
  script:
    path: web
    shell: sh -c '"$@"' sh
    command: tool "in a script" > ../script.txt && sleep 1000
`)
	tools := testkit.Dir(t)
	for _, version := range []string{"v1", "v2"} {
		program(t, filepath.Join(tools, version, "tool"), `echo "`+version+` $1$A"`)
	}
	program(t, filepath.Join(tools, "tool"), `echo "default $1"`)
	program(t, filepath.Join(tools, "versions"), `[ "$1 $2" = "exec --" ] || exit 64
shift 2
PATH="`+tools+`/$(cat .version):$PATH" exec "$@"`)
	testkit.Write(t, filepath.Join(term.dir, "orders/.version"), "v1")
	testkit.Write(t, filepath.Join(term.dir, "web/.version"), "v2")

	term.env = []string{pathWith(tools)}
	term.must("up")
	term.expectFile("orders.txt", "v1 start1\nit's done, v1")
	term.expectFile("web.txt", "v2 start\nv2  again")
	term.expectFile("plain.txt", "default")
	term.expectFile("script.txt", "default in a script")
	for name, service := range term.status() {
		if service.State != api.StateRunning {
			t.Errorf("%s is %s, want all of them side by side", name, service.State)
		}
		if strings.Contains(service.Command, "versions") {
			t.Errorf("the command of %s is shown as %q, want the one of the file", name, service.Command)
		}
	}
	term.must("down")
}

func TestCommandNotFound(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services:
  plain: { command: lazydev-absent-tool start }
  inside: { command: true && lazydev-absent-tool }
  changed: { command: lazydev-absent-tool, env: { PATH: /only/here } }
  wrapped: { command: lazydev-absent-tool, shell: env A=1 }
  wrapper: { command: echo hi, shell: lazydev-absent-wrapper exec -- }
  other: { command: exit 3 }
`)
	path := pathWith("/a/folder/of/the/client")
	// The message cannot depend on the language of the shell.
	term.env = []string{path, "LC_ALL=fr_FR.UTF-8", "LANG=fr_FR.UTF-8"}
	term.run("up") // which may already see some of the failures

	var services map[string]api.Service
	testkit.WaitFor(t, "every service to fail", func() bool {
		services = term.status()
		for _, service := range services {
			if service.State != api.StateFailed {
				return false
			}
		}
		return true
	})
	for name, wants := range map[string][]string{
		"plain":   {"not found", path[len("PATH="):], `"shell: mise exec --"`},
		"inside":  {"not found", path[len("PATH="):], "shell"},
		"changed": {"not found", "/only/here", "shell"},
		"wrapped": {"not found", path[len("PATH="):], `"shell: env A=1"`},
		"wrapper": {"not found", path[len("PATH="):], `"shell: lazydev-absent-wrapper exec --"`},
	} {
		for _, want := range wants {
			if !strings.Contains(services[name].Error, want) {
				t.Errorf("%s: %q does not contain %q", name, services[name].Error, want)
			}
		}
		if code := services[name].ExitCode; code == nil || *code != 127 {
			t.Errorf("%s: exit code %v, want 127", name, code)
		}
	}
	if strings.Contains(services["changed"].Error, "/a/folder/of/the/client") {
		t.Errorf("the message shows a PATH that was not used: %s", services["changed"].Error)
	}
	if services["other"].Error != "" {
		t.Errorf("another exit code got an explanation: %s", services["other"].Error)
	}
	if out := term.must("status", "plain"); !strings.Contains(out, services["plain"].Error) {
		t.Errorf("status does not print the reason:\n%s", out)
	}
	if log := testkit.Read(filepath.Join(term.home, "daemon.log")); strings.Contains(log, "/a/folder/of/the/client") {
		t.Errorf("the log of the daemon has the PATH of the client:\n%s", log)
	}
}

// The environment of a person often holds tokens.
func TestEnvironmentStaysInTheMemoryOfTheDaemon(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t-of-the-client"
	term := newTerminal(t, `services:
  proof: { command: 'echo "${#API_TOKEN}" > proof; sleep 1000' }
  wrapped: { command: 'echo "${#API_TOKEN}" > wrapped; sleep 1000', shell: env A=1 }
  absent: { command: lazydev-absent-tool }
  failing: { command: exit 2 }
  nowhere: { command: run, path: nowhere }
`)
	term.env = []string{"API_TOKEN=" + secret}
	h := home.Home{Dir: term.home}
	places := map[string]string{}
	keep := func(place string, content []byte) { places[place] += string(content) }
	record := func(args ...string) {
		stdout, stderr, _ := term.run(args...)
		keep("lazydev "+strings.Join(args, " "), []byte(stdout+stderr))
	}
	ask := func(method, path, body string) {
		answer := testkit.Request(t, h, method, path, body)
		defer answer.Close()
		content, _ := io.ReadAll(answer)
		keep(method+" "+path, content)
	}
	readHome := func() {
		err := filepath.WalkDir(term.home, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil // a record may leave at any moment
			}
			content, _ := os.ReadFile(path)
			keep(path, append([]byte(entry.Name()+"\n"), content...))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	record("status", "--json")
	var events bytes.Buffer
	stream := testkit.Request(t, h, "GET", "/v1/events", "")
	streamed := make(chan struct{})
	go func() { defer close(streamed); io.Copy(&events, stream) }()

	record("up")
	term.expectFile("proof", fmt.Sprint(len(secret)))
	term.expectFile("wrapped", fmt.Sprint(len(secret)))
	testkit.WaitFor(t, "a failure with its reason", func() bool { return term.status()["absent"].Error != "" })
	readHome()
	record("restart")
	record("status")
	record("status", "--json")
	ask("GET", "/v1/daemon", "")
	ask("GET", "/v1/workspaces", "")
	ask("POST", "/v1/workspaces", fmt.Sprintf(`{"dir": %q}`, term.dir))
	ask("POST", "/v1/workspaces/absent/up", `{"env": ["API_TOKEN=`+secret+`"]}`)
	ask("POST", "/v1/workspaces/absent/up", `{"env": "API_TOKEN=`+secret+`"}`)
	ask("POST", "/v1/workspaces/absent/up", `{"env": ["API_TOKEN=`+secret+`"], "unknown": 1}`)
	record("down")
	record("daemon", "stop")
	<-streamed
	stream.Close()
	keep("the events", events.Bytes())
	readHome()

	if len(places) < 12 || !strings.Contains(places["the events"], "running") {
		t.Fatalf("too little was read for this test to mean something: %d places", len(places))
	}
	for place, content := range places {
		if strings.Contains(content, secret) {
			t.Errorf("the secret is in %s:\n%s", place, content)
		}
	}
}

// A version manager reads its own file, which may set the same variables as
// the workspace.
func TestWorkspaceVariablesWinOverThoseOfTheShell(t *testing.T) {
	t.Parallel()
	const value = "it's \"$HOME\" `x` \\ %s;\n two  lines"
	// A shell may end when it is asked to write PPID, or a name that is not for it.
	env := fmt.Sprintf("{ BILLING_URL: %q, EMPTY: \"\", PATH: /from/the/workspace:/usr/bin:/bin, PPID: 77, not-a-name: 1 }", value)
	term := newTerminal(t, `shell: manager exec --
services:
  orders:
    command: A=1 tool && printf '%s|%s|%s' "$BILLING_URL" "${EMPTY-unset}" "$ONLY_MANAGER" > seen.tmp && env > all && mv seen.tmp seen; sleep 1000
    env: `+env+`
    ready: { command: '[ -e seen ] && printf %s "$BILLING_URL" > checked' }
  plain: { command: 'printf %s "$BILLING_URL" > plain; sleep 1000', shell: "", env: `+env+` }
  without: { command: 'printf %s "$BILLING_URL" > without; sleep 1000' }
  cleaned: { command: 'printf %s "${LEVEL-unset}" > cleaned; sleep 1000', shell: env -u LAZYDEV_KEEP_0 -u LEVEL, env: { LEVEL: info } }
`)
	tools := testkit.Dir(t)
	program(t, filepath.Join(tools, "own/tool"), "exit 0")
	program(t, filepath.Join(tools, "manager"), `printf '%s\n' "$@" >> `+tools+`/arguments
shift 2
export BILLING_URL=from-the-manager EMPTY=from-the-manager ONLY_MANAGER=kept PATH="`+tools+`/own:$PATH"
exec "$@"`)

	term.env = []string{pathWith(tools)}
	// The prefix is looked for in the PATH of the workspace too.
	testkit.Write(t, filepath.Join(term.dir, "lazydev.yaml"),
		strings.ReplaceAll(testkit.Read(filepath.Join(term.dir, "lazydev.yaml")), "/from/the/workspace", tools))
	term.must("up")
	term.expectFile("seen", value+"||kept")
	term.expectFile("checked", value)
	term.expectFile("plain", value)
	term.expectFile("without", "from-the-manager")
	term.expectFile("cleaned", "unset")

	if all := testkit.Read(filepath.Join(term.dir, "all")); strings.Contains(all, "LAZYDEV_KEEP") {
		t.Errorf("the service sees how its variables came:\n%s", all)
	}
	arguments := testkit.Read(filepath.Join(tools, "arguments"))
	if !strings.Contains(arguments, "BILLING_URL") || strings.Contains(arguments, "lines") {
		t.Errorf("the arguments of the prefix must have the names and no value:\n%s", arguments)
	}
	processes, err := exec.Command("ps", "-axww", "-o", "command=").Output()
	if err != nil || !strings.Contains(string(processes), "BILLING_URL") || strings.Contains(string(processes), "two  lines") {
		t.Errorf("ps must show no value: %v", err)
	}
}
