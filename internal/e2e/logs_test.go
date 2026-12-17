package e2e

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/daemon"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

var dates = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`)

// logs runs lazydev logs, with DATE for the dates of the runs.
func (term *terminal) logs(args ...string) string {
	term.t.Helper()
	return dates.ReplaceAllString(term.must(append([]string{"logs"}, args...)...), "DATE")
}

func TestLogsOfACrashedService(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services: { mailer: { command: "printf '\\033[31mno SMTP server\\033[0m\\n'; exit 3" } }`+"\n")
	term.run("up")
	const want = "--- started, DATE ---\nno SMTP server\n--- ended with exit code 3, DATE ---\n"
	testkit.WaitFor(t, "the end of mailer", func() bool { return term.status()["mailer"].State == api.StateFailed })
	if got := term.logs("mailer"); got != want {
		t.Errorf("after the crash:\n%s", got)
	}
	// Also after the daemon stopped, and after it was killed.
	term.must("daemon", "stop")
	if got := term.logs("mailer"); got != want {
		t.Errorf("after the daemon stopped:\n%s", got)
	}
	kill(t, term.daemonPID())
	if got := term.logs(); got != want {
		t.Errorf("after the daemon was killed:\n%s", got)
	}

	// The colours are kept for a terminal, and for whoever asks for them.
	term.env = []string{"CLICOLOR_FORCE=1", "TERM=xterm-256color", "COLORTERM="}
	if got := term.logs("mailer"); !strings.Contains(got, "31mno SMTP server\x1b[") {
		t.Errorf("with colours: %q", got)
	}
}

func TestTailOfLogs(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services: { a: { command: "i=0; while [ $i -lt 11000 ]; do i=$((i+1)); echo line $i; done" } }`+"\n")
	term.run("up")
	testkit.WaitFor(t, "the end of the service", func() bool { return term.status()["a"].State == api.StateExited })
	for _, test := range []struct {
		args        []string
		count       int
		first, note string
	}{
		{nil, 200, "line 10802", "Only the last 200 lines"},
		{[]string{"--tail", "3"}, 3, "line 10999", ""},
		{[]string{"--tail", "0"}, 0, "", ""},
		{[]string{"--tail", "10500"}, 10500, "line 502", ""}, // more than one page
		{[]string{"--tail", "all"}, 11002, "--- started, DATE ---", ""},
		{[]string{"--since", "1h"}, 11002, "--- started, DATE ---", ""},
		{[]string{"--since", "1h", "--tail", "2"}, 2, "line 11000", ""},
		{[]string{"--since", "2100-01-01"}, 0, "", ""},
	} {
		stdout, stderr, code := term.run(append([]string{"logs", "a"}, test.args...)...)
		lines := strings.Split(strings.TrimSuffix(dates.ReplaceAllString(stdout, "DATE"), "\n"), "\n")
		if stdout == "" {
			lines = nil
		}
		if code != 0 || len(lines) != test.count || test.count > 0 && lines[0] != test.first {
			t.Errorf("logs %v: code %d, %d lines from %.40q, want %d from %q", test.args, code, len(lines), stdout, test.count, test.first)
		}
		if !strings.Contains(stderr, test.note) || test.note == "" && stderr != "" {
			t.Errorf("logs %v says %q, want %q", test.args, stderr, test.note)
		}
	}

	// The lines to come follow the last one, also after several pages.
	cmd := term.command("logs", "a", "--follow", "--tail", "10500")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer time.AfterFunc(testkit.Patience, func() { cmd.Process.Kill() }).Stop()
	count := 0
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if count++; count == 10500 {
			term.must("restart", "a")
		}
		if count > 10500 && strings.HasPrefix(lines.Text(), "line ") {
			if lines.Text() != "line 1" {
				t.Errorf("the next run begins with %q", lines.Text())
			}
			break
		}
	}
	cmd.Process.Kill()
	cmd.Wait()
	if count != 10502 {
		t.Errorf("%d lines until the next run began, want 10502", count)
	}

	for _, args := range [][]string{{"--tail", "many"}, {"--tail", "-1"}, {"--since", "yesterday"}, {"nope"}} {
		if stdout, stderr, code := term.run(append([]string{"logs"}, args...)...); code != 2 || stdout != "" || !strings.Contains(stderr, args[len(args)-1]) {
			t.Errorf("logs %v: code %d, %s%s", args, code, stdout, stderr)
		}
	}
}

// The names below are documented in docs/scripts-and-agents.md and used by scripts. A field
// may be added, none may change.
func TestLogsJSONFields(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, `services: { a: { command: "printf '\\033[31m<one>\\033[0m\\n'; sleep 0.2; printf 'go on? ' >&2; sleep 1000" } }`+"\n")
	term.must("up")
	var lines []map[string]any
	testkit.WaitFor(t, "the question", func() bool {
		lines = nil
		for line := range strings.Lines(term.must("logs", "--json")) {
			var fields map[string]any
			if err := json.Unmarshal([]byte(line), &fields); err != nil {
				t.Fatalf("%v in %s", err, line)
			}
			lines = append(lines, fields)
		}
		return len(lines) == 3
	})
	for i, want := range []map[string]any{
		{"type": "start", "stream": "", "text": "", "unfinished": false},
		{"type": "output", "stream": "stdout", "text": "<one>", "unfinished": false},
		{"type": "output", "stream": "stderr", "text": "go on? ", "unfinished": true, "seq": 0.0},
	} {
		got := lines[i]
		fields := []string{"cut", "run", "seq", "service", "source", "stream", "text", "time", "type", "unfinished"}
		if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, fields) {
			t.Errorf("fields = %v, want %v", keys, fields)
		}
		want["service"], want["source"], want["cut"], want["run"] = "a", "service", false, lines[0]["seq"]
		for name, value := range want {
			if got[name] != value {
				t.Errorf("line %d: %s is %v, want %v", i, name, got[name], value)
			}
		}
		if _, err := time.Parse(time.RFC3339, got["time"].(string)); err != nil {
			t.Error(err)
		}
	}
}

func TestFollowLogsOfSeveralServices(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	step := func(name string) string { return filepath.Join(term.dir, name) }
	wait := func(name string) string { return "until [ -e " + step(name) + " ]; do sleep 0.01; done; " }
	testkit.Write(t, step("lazydev.yaml"), "services:\n  orders: { command: '"+wait("1")+"echo first; "+wait("3")+"echo third; sleep 1000' }\n"+
		"  web: { command: '"+wait("2")+"echo second; exit 4' }\n  other: { command: echo never }\n")
	term.run("up")

	cmd := term.command("logs", "orders", "web", "--tail", "all", "--follow")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer time.AfterFunc(testkit.Patience, func() { cmd.Process.Kill() }).Stop()
	lines := bufio.NewScanner(out)
	expect := func(want string) {
		t.Helper()
		if !lines.Scan() || dates.ReplaceAllString(lines.Text(), "DATE") != want {
			t.Fatalf("got %q, want %q", lines.Text(), want)
		}
	}
	// The two services start at the same time, so their first lines come in any
	// order.
	for range 2 {
		if !lines.Scan() || !strings.HasSuffix(dates.ReplaceAllString(lines.Text(), "DATE"), " | --- started, DATE ---") {
			t.Fatalf("got %q", lines.Text())
		}
	}
	testkit.Write(t, step("1"), "")
	expect("orders | first")
	testkit.Write(t, step("2"), "")
	expect("web    | second")
	expect("web    | --- ended with exit code 4, DATE ---")
	testkit.Write(t, step("3"), "")
	expect("orders | third")

	term.must("daemon", "stop")
	for lines.Scan() {
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("after the daemon stopped: %v", err)
	}
}

func TestFollowLogsUntilTheDaemonDies(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "services: { a: { command: 'echo one; sleep 1000' } }\n")
	term.must("up")
	cmd := term.command("logs", "--follow")
	var errs strings.Builder
	cmd.Stderr = &errs
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer time.AfterFunc(testkit.Patience, func() { cmd.Process.Kill() }).Stop()
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if lines.Text() == "one" {
			kill(t, term.daemonPID())
		}
	}
	if cmd.Wait(); cmd.ProcessState.ExitCode() != 1 || !strings.Contains(errs.String(), "the daemon ended unexpectedly") {
		t.Errorf("code %d, %s", cmd.ProcessState.ExitCode(), errs.String())
	}
	// The next daemon stops the service that the dead one left behind.
	if a := term.status()["a"]; a.State.Active() {
		t.Errorf("unexpected service: %+v", a)
	}
}

// The daemon writes to its log for as long as it lives, and after a crash the
// next one goes on in the same file.
func TestDaemonLogHasALimit(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, twoServices)
	file := filepath.Join(term.home, "daemon.log")
	line := strings.Repeat("x", 99) + "\n"
	testkit.Write(t, file, strings.Repeat(line, 3*daemon.LogLimit/len(line))+"the last line before\n")
	term.must("up")
	if log := testkit.Read(file); !strings.HasPrefix(log, "time=") || !strings.Contains(log, "service started") {
		t.Errorf("daemon.log:\n%.300s", log)
	}
	if kept := testkit.Read(file + ".1"); !strings.HasSuffix(kept, "the last line before") || len(kept) > daemon.LogLimit {
		t.Errorf("daemon.log.1 has %d bytes", len(kept))
	}

	// The limit also holds while the daemon runs, and whoever else writes there.
	for range 2 {
		log, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(log, strings.Repeat(line, daemon.LogLimit/len(line)))
		log.Close()
		term.must("restart", "web")
		if info, err := os.Stat(file); err != nil || info.Size() > daemon.LogLimit/2 {
			t.Errorf("daemon.log after a restart: %v, %v", info.Size(), err)
		}
	}
}

// colours returns the colour of each service name at the beginning of a line.
func colours(t *testing.T, output string) map[string]string {
	t.Helper()
	found := map[string]string{}
	for line := range strings.Lines(output) {
		match := regexp.MustCompile(`^\x1b\[(?:0;)?([0-9;]+)m([\w-]+) *\x1b\[0?m \| `).FindStringSubmatch(line)
		if match == nil {
			t.Fatalf("no coloured name in %q", line)
		}
		if before, seen := found[match[2]]; seen && before != match[1] {
			t.Errorf("%s changes from %s to %s", match[2], before, match[1])
		}
		found[match[2]] = match[1]
	}
	return found
}

// Without a name, the lines of all the services come together.
func TestLogsOfAllServices(t *testing.T) {
	t.Parallel()
	const yaml = "services:\n  orders: { command: echo one }\n  web: { command: echo two }\n  mailer: { command: echo three }\n  late: { command: echo never }\n"
	term := newTerminal(t, yaml)
	for _, service := range []string{"web", "orders", "mailer"} {
		term.must("up", service)
		testkit.WaitFor(t, service+" to end", func() bool { return term.status()[service].State == api.StateExited })
	}
	// No colour goes into a pipe.
	const want = "web    | --- started, DATE ---\nweb    | two\nweb    | --- ended with exit code 0, DATE ---\n" +
		"orders | --- started, DATE ---\norders | one\norders | --- ended with exit code 0, DATE ---\n" +
		"mailer | --- started, DATE ---\nmailer | three\nmailer | --- ended with exit code 0, DATE ---\n"
	if got := term.logs(); got != want {
		t.Errorf("logs:\n%s", got)
	}

	term.env = []string{"CLICOLOR_FORCE=1", "TERM=xterm-256color", "COLORTERM="}
	found := colours(t, term.logs())
	if len(found) != 3 || found["orders"] == found["web"] || found["orders"] == found["mailer"] || found["web"] == found["mailer"] {
		t.Errorf("the colours must differ: %v", found)
	}
	// They depend on nothing but the file: not on the folder, the home or the
	// services that are shown. A service added at the end changes none.
	other := newTerminal(t, yaml+"  added: { command: echo four }\n")
	other.env = term.env
	other.run("up")
	testkit.WaitFor(t, "all to end", func() bool {
		return !slices.ContainsFunc(slices.Collect(maps.Values(other.status())), func(s api.Service) bool { return s.State != api.StateExited })
	})
	for _, args := range [][]string{nil, {"web", "mailer"}} {
		for name, colour := range colours(t, other.logs(args...)) {
			if before, seen := found[name]; seen && before != colour {
				t.Errorf("logs %v: %s has the colour %s, and %s before", args, name, colour, before)
			}
		}
	}
}
