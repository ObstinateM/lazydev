package daemon_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/output"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// logs returns the page of a query.
func logs(t *testing.T, c *client.Client, ws api.Workspace, query api.LogQuery) api.LogPage {
	t.Helper()
	page, err := c.Logs(t.Context(), ws.ID, query)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// texts joins what a page shows, with the marks between brackets.
func texts(lines []api.LogLine) string {
	var all []string
	for _, line := range lines {
		switch line.Type {
		case api.LogOutput:
			all = append(all, line.Text)
		default:
			all = append(all, strings.TrimSpace(fmt.Sprintf("[%s %s", line.Type, line.Text))+"]")
		}
	}
	return strings.Join(all, "\n")
}

// expectLogs waits until the service printed exactly this.
func expectLogs(t *testing.T, c *client.Client, ws api.Workspace, service, want string) api.LogPage {
	t.Helper()
	var page api.LogPage
	var got string
	for deadline := time.Now().Add(testkit.Patience); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		page = logs(t, c, ws, api.LogQuery{Services: []string{service}})
		if got = texts(page.Lines); got == want {
			return page
		}
	}
	t.Fatalf("logs of %s:\n%q\nwant:\n%q", service, got, want)
	return page
}

// launch starts services that may end at once.
func launch(t *testing.T, c *client.Client, ws api.Workspace, services ...string) {
	t.Helper()
	if _, err := c.Up(t.Context(), ws.ID, services...); err != nil {
		t.Fatal(err)
	}
}

func TestLogsOfEachRun(t *testing.T) {
	began := time.Now().Add(-time.Millisecond)
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: 'echo out; sleep 0.1; echo err >&2; exit 3' }, b: { command: sleep 1000 } }\n")
	if page := logs(t, c, ws, api.LogQuery{}); len(page.Lines) != 0 || page.More {
		t.Errorf("logs before the first start: %+v", page)
	}

	launch(t, c, ws, "a")
	const run = "[start]\nout\nerr\n[end ended with exit code 3]"
	expectLogs(t, c, ws, "a", run)
	launch(t, c, ws, "a")
	page := expectLogs(t, c, ws, "a", run+"\n"+run)

	first, second := page.Lines[0], page.Lines[4]
	if first.Run != first.Seq || second.Run != second.Seq {
		t.Errorf("a run must have the number of its first line: %+v, %+v", first, second)
	}
	for i, line := range page.Lines {
		want, stream := first.Run, []string{"", "stdout", "stderr", ""}[i%4]
		if i >= 4 {
			want = second.Run
		}
		if line.Run != want || line.Stream != stream || line.Service != "a" || line.Source != api.LogSourceService {
			t.Errorf("line %d: %+v, want run %d and stream %q", i, line, want, stream)
		}
		if line.Time.Before(began) || line.Time.After(time.Now()) {
			t.Errorf("line %d arrived at %s", i, line.Time)
		}
		if i > 0 && (line.Seq <= page.Lines[i-1].Seq || line.Time.Before(page.Lines[i-1].Time)) {
			t.Errorf("line %d is not after the one before: %+v", i, line)
		}
	}

	// A stop on request is not a crash.
	launch(t, c, ws, "b")
	if _, err := c.Down(t.Context(), ws.ID, "b"); err != nil {
		t.Fatal(err)
	}
	expectLogs(t, c, ws, "b", "[start]\n[end stopped]")
}

func TestLogsOutliveTheDaemon(t *testing.T) {
	home := testkit.Home(t)
	dir := testkit.Dir(t)
	testkit.Write(t, filepath.Join(dir, "lazydev.yaml"), "services: { a: { command: 'echo \"no SMTP server\"; exit 3' } }\n")
	var last uint64
	for count := 1; count <= 2; count++ {
		t.Run(fmt.Sprint("daemon ", count), func(t *testing.T) {
			c, _ := testkit.Daemon(t, home)
			ws, err := c.Open(t.Context(), api.OpenRequest{Dir: dir})
			if err != nil {
				t.Fatal(err)
			}
			run := "[start]\nno SMTP server\n[end ended with exit code 3]"
			if count == 2 {
				expectLogs(t, c, ws, "a", run)
			}
			launch(t, c, ws)
			page := expectLogs(t, c, ws, "a", strings.TrimPrefix(strings.Repeat("\n"+run, count), "\n"))
			if newest := page.Lines[len(page.Lines)-3]; newest.Seq <= last {
				t.Errorf("the order starts again at %d, after %d", newest.Seq, last)
			}
			last = page.Cursor
		})
	}
}

// What a power cut leaves must not hide the rest.
func TestLogsWithATornLine(t *testing.T) {
	home, dir := testkit.Home(t), testkit.Dir(t)
	testkit.Write(t, filepath.Join(dir, "lazydev.yaml"), "services: { a: { command: echo one } }\n")
	const run = "[start]\none\n[end ended with exit code 0]"
	t.Run("before", func(t *testing.T) {
		c, _ := testkit.Daemon(t, home)
		ws, _ := c.Open(t.Context(), api.OpenRequest{Dir: dir})
		launch(t, c, ws)
		expectLogs(t, c, ws, "a", run)
	})
	files, _ := filepath.Glob(filepath.Join(home, "logs", "*", "*"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	content, _ := os.ReadFile(files[0])
	testkit.Write(t, files[0], string(content)+"garbage\n12 34")
	t.Run("after", func(t *testing.T) {
		c, _ := testkit.Daemon(t, home)
		ws, _ := c.Open(t.Context(), api.OpenRequest{Dir: dir})
		expectLogs(t, c, ws, "a", run)
		launch(t, c, ws)
		expectLogs(t, c, ws, "a", run+"\n"+run)
	})
}

func TestCleanLogs(t *testing.T) {
	const red, off = "\x1b[0;31m", "\x1b[0m"
	tests := map[string]struct{ printed, want string }{
		"plain":            {"one\ttab\n", "one\ttab"},
		"windows line end": {"one\r\ntwo\r\n", "one\ntwo"},
		"empty lines":      {"\n\none\n", "\n\none"},
		"unicode":          {"déjà ✓ 日本 👩‍👩‍👧\n", "déjà ✓ 日本 👩‍👩‍👧"},
		"invalid unicode":  {"a\xffb\xc3\n", "a\uFFFDb\uFFFD"},

		"colour":            {"\x1b[31mred\x1b[39m plain\n", red + "red" + off + " plain"},
		"all the styles":    {"\x1b[1;2;3;4;7;9mx\x1b[22;23;24;27;29my\n", "\x1b[0;1;2;3;4;7;9mx" + off + "y"},
		"bright background": {"\x1b[97;104mx\x1b[m\n", "\x1b[0;97;104mx" + off},
		"256 colours":       {"\x1b[38;5;208;1mx\x1b[0m\n", "\x1b[0;1;38;5;208mx" + off},
		"exact colours":     {"\x1b[38;2;1;2;3mx\x1b[48:2::4:5:6my\x1b[0m\n", "\x1b[0;38;2;1;2;3mx\x1b[0;38;2;1;2;3;48;2;4;5;6my" + off},
		"open colour":       {"\x1b[31mone\ntwo\x1b[0m three\n", red + "one" + off + "\n" + red + "two" + off + " three"},
		"useless colours":   {"\x1b[31m\x1b[32m\x1b[39mx\x1b[31m\n", "x"},
		"blink and conceal": {"\x1b[5;8mhidden\n", "hidden"},
		"broken colour":     {"\x1b[38;5mx\x1b[38;2;999;0;0my\x1b[>4;1mz\n", "xyz"},

		"cursor and screen":   {"a\x1b[2J\x1b[H\x1b[3Ab\x1b[5;10Hc\x1b[?1049h\x1b[?25ld\x1b7\x1b8\x1bce\n", "abcde"},
		"window title":        {"\x1b]0;owned\x07a\x1b]2;owned\x1b\\b\n", "ab"},
		"hyperlink":           {"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\\n", "link"},
		"clipboard":           {"\x1b]52;c;b3duZWQ=\x07a\n", "a"},
		"device string":       {"\x1bP+q544e\x1b\\a\x1b_hidden\x1b\\b\n", "ab"},
		"charset":             {"\x1b(0a\x1b)Bb\n", "ab"},
		"endless title":       {"\x1b]0;never ends\nnext\n", "\nnext"},
		"bell and backspace":  {"a\x07b\x08c\x00d\x7f\n", "abcd"},
		"control of 8 bits":   {"a\u009b2Jb\u0085c\n", "a2Jbc"},
		"text backwards":      {"a\u202eb\u2066c\u200fd\n", "abcd"},
		"hidden tags":         {"a\U000E0041\U000E0042b\n", "ab"},
		"unfinished sequence": {"a\x1b[3\nb\n", "a\nb"},

		"progress bar":        {"10%\r50%\r100%\ndone\n", "100%\ndone"},
		"progress that ends":  {"10%\r50%\r\ndone\n", "50%\ndone"},
		"progress by erasing": {"\x1b[31m10%\x1b[2K\x1b[1G100%\n", red + "100%" + off},
		"progress by column":  {"10%\x1b[0G20%\x1b[G30%\n", "30%"},
		"no end":              {"one\ntwo", "one\ntwo"},
	}
	dir, yaml, names := testkit.Dir(t), "services:\n", map[string]string{}
	for name, test := range tests {
		names[name] = fmt.Sprint("s", len(names))
		testkit.Write(t, filepath.Join(dir, names[name]), test.printed)
		// The output comes in one piece, then byte by byte.
		yaml += fmt.Sprintf("  %[1]s: { command: cat %[1]s }\n  %[1]s-bytes: { command: %[2]q }\n",
			names[name], testkit.Helper(t, "drip", names[name]))
	}
	testkit.Write(t, filepath.Join(dir, "lazydev.yaml"), yaml)
	c, _ := testkit.Daemon(t, "")
	ws, err := c.Open(t.Context(), api.OpenRequest{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	launch(t, c, ws)
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			want := "[start]\n" + test.want + "\n[end ended with exit code 0]"
			expectLogs(t, c, ws, names[name], want)
			expectLogs(t, c, ws, names[name]+"-bytes", want)
		})
	}
}

// A line without an end shows, for example a question that waits for an answer,
// and comes only once as a line.
func TestUnfinishedLine(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	dir := testkit.Dir(t)
	ws := open(t, c, fmt.Sprintf("services: { a: { command: %q } }\n",
		"printf '\\033[33mInstall it? '; until [ -e "+dir+"/answer ]; do sleep 0.01; done; echo yes; sleep 1000"))
	stream, err := c.FollowLogs(t.Context(), ws.ID, api.LogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	launch(t, c, ws)
	const question = "\x1b[0;33mInstall it? \x1b[0m"
	var lines []api.LogLine
	answered := false
	for len(lines) < 2 {
		page, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, page.Lines...)
		if len(page.Unfinished) > 0 && !answered {
			if line := page.Unfinished[0]; line.Text != question || !line.Unfinished || line.Seq != 0 || line.Stream != "stdout" {
				t.Errorf("unfinished line: %+v", line)
			}
			if page := logs(t, c, ws, api.LogQuery{}); texts(page.Lines) != "[start]" || texts(page.Unfinished) != question {
				t.Errorf("page with an unfinished line: %+v", page)
			}
			answered = true
			testkit.Write(t, filepath.Join(dir, "answer"), "")
		}
	}
	if got, want := texts(lines), "[start]\n\x1b[0;33mInstall it? yes\x1b[0m"; got != want || !answered {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A program that never ends its line must not fill the memory.
func TestVeryLongLine(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services: { a: { command: "head -c 300000 /dev/zero | tr '\\0' x; echo; echo after; sleep 1000" } }`+"\n")
	launch(t, c, ws)
	var page api.LogPage
	testkit.WaitFor(t, "the line after the long one", func() bool {
		page = logs(t, c, ws, api.LogQuery{})
		return len(page.Lines) > 0 && page.Lines[len(page.Lines)-1].Text == "after"
	})
	whole := ""
	for i, line := range page.Lines[1 : len(page.Lines)-1] {
		whole += line.Text
		if len(line.Text) > 64<<10 || line.Cut != (i < len(page.Lines)-3) {
			t.Errorf("part %d has %d bytes, cut %v", i, len(line.Text), line.Cut)
		}
	}
	if whole != strings.Repeat("x", 300000) {
		t.Errorf("the parts make %d bytes, want 300000", len(whole))
	}
}

// numbered prints lines with a number, count of them, with some width.
func numbered(count, width int) string {
	return fmt.Sprintf(`awk 'BEGIN { for (i = 1; i <= %d; i++) printf \"%%0%dd\n\", i }'`, count, width)
}

func TestPagesOfLogs(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services: { a: { command: "`+strings.ReplaceAll(numbered(5000, 6), `\n`, `\\n`)+`; sleep 1000" } }`+"\n")
	launch(t, c, ws)
	testkit.WaitFor(t, "the last line", func() bool {
		return strings.HasSuffix(texts(logs(t, c, ws, api.LogQuery{Limit: 1}).Lines), "005000")
	})
	all := logs(t, c, ws, api.LogQuery{Limit: api.MaxLogLimit})
	if len(all.Lines) != 5001 || all.More || all.Lost {
		t.Fatalf("%d lines, more %v, lost %v", len(all.Lines), all.More, all.Lost)
	}

	newest := logs(t, c, ws, api.LogQuery{})
	if len(newest.Lines) != api.DefaultLogLimit || !newest.More || texts(newest.Lines) != texts(all.Lines[4001:]) {
		t.Errorf("without a limit: %d lines, more %v", len(newest.Lines), newest.More)
	}
	// Backwards and forwards, page by page.
	var back, forth []api.LogLine
	for query := (api.LogQuery{Limit: 700}); ; query.Before = back[0].Seq {
		page := logs(t, c, ws, query)
		back = append(page.Lines, back...)
		if !page.More {
			break
		}
	}
	for query := (api.LogQuery{Limit: 700, First: true}); ; {
		page := logs(t, c, ws, query)
		forth = append(forth, page.Lines...)
		if query.After = page.Cursor; !page.More {
			break
		}
	}
	if texts(back) != texts(all.Lines) || texts(forth) != texts(all.Lines) {
		t.Errorf("%d lines backwards and %d forwards, want %d", len(back), len(forth), len(all.Lines))
	}
	between := logs(t, c, ws, api.LogQuery{After: all.Lines[10].Seq, Before: all.Lines[13].Seq})
	if texts(between.Lines) != "000011\n000012" || between.More {
		t.Errorf("between two lines: %q", texts(between.Lines))
	}
}

func TestLogsSinceADate(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: 'echo one; sleep 0.2; echo two; sleep 0.2; echo three; sleep 1000' } }\n")
	launch(t, c, ws)
	page := expectLogs(t, c, ws, "a", "[start]\none\ntwo\nthree")
	for _, first := range []bool{true, false} {
		since := logs(t, c, ws, api.LogQuery{Since: page.Lines[2].Time, First: first})
		if got := texts(since.Lines); got != "two\nthree" {
			t.Errorf("since the second line: %q", got)
		}
		if since := logs(t, c, ws, api.LogQuery{Since: time.Now(), First: first}); len(since.Lines) != 0 || since.More {
			t.Errorf("since now: %+v", since)
		}
	}
}

// A client reads a page, then follows from there.
func TestFollowLogsWithoutGapOrDuplicate(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	command := strings.ReplaceAll(numbered(30000, 60), `\n`, `\\n`)
	ws := open(t, c, fmt.Sprintf("services:\n  a: { command: \"%[1]s\" }\n  b: { command: \"%[1]s\" }\n  c: { command: sleep 1000 }\n", command))
	launch(t, c, ws)
	var lines []api.LogLine
	cursor := uint64(0)
	// The client connects again several times, in the middle.
	ended := 0
	receive := func(page api.LogPage) {
		lines, cursor = append(lines, page.Lines...), page.Cursor
		for _, line := range page.Lines {
			if line.Type == api.LogEnd {
				ended++
			}
		}
	}
	for ended < 2 {
		receive(logs(t, c, ws, api.LogQuery{Services: []string{"a", "b"}, After: cursor, First: true, Limit: 777}))
		stream, err := c.FollowLogs(t.Context(), ws.ID, api.LogQuery{Services: []string{"a", "b"}, After: cursor, First: true, Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		for pages := 0; pages < 50 && ended < 2; pages++ {
			page, err := stream.Next()
			if err != nil {
				t.Fatal(err)
			}
			if page.Lost {
				t.Fatal("lines were lost")
			}
			receive(page)
		}
		stream.Close()
	}
	next, last := map[string]int{"a": 1, "b": 1}, uint64(0)
	for _, line := range lines {
		if line.Seq <= last {
			t.Fatalf("line %d comes after line %d", line.Seq, last)
		}
		last = line.Seq
		if line.Type != api.LogOutput {
			continue
		}
		if want := fmt.Sprintf("%060d", next[line.Service]); line.Text != want {
			t.Fatalf("%s prints %s, want %s", line.Service, line.Text, want)
		}
		next[line.Service]++
	}
	if next["a"] != 30001 || next["b"] != 30001 {
		t.Errorf("next lines: %v", next)
	}
}

// folder returns the size of the output of the only service.
func folder(t *testing.T, logs string) (size int64) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(logs, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		// A file may be removed in between.
		if info, err := os.Stat(file); err == nil {
			size += info.Size()
		}
	}
	return size
}

// A client that does not read must not slow the service, and a service that
// prints a lot must not fill the disk.
func TestFastServiceAndSlowClient(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services: { a: { command: "`+strings.ReplaceAll(numbered(60000, 1000), `\n`, `\\n`)+`; echo done; sleep 1000" } }`+"\n")
	follow := func(query api.LogQuery) *client.LogStream {
		stream, err := c.FollowLogs(t.Context(), ws.ID, query)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stream.Close() })
		return stream
	}
	every, newest := follow(api.LogQuery{First: true}), follow(api.LogQuery{Limit: 10})
	launch(t, c, ws)
	testkit.WaitFor(t, "the service to print 60 MB", func() bool {
		if size := folder(t, h.Logs()); size > output.Limit {
			t.Fatalf("the files take %d bytes", size)
		}
		return texts(logs(t, c, ws, api.LogQuery{Limit: 1}).Lines) == "done"
	})
	if size := folder(t, h.Logs()); size < output.Limit/2 {
		t.Errorf("only %d bytes are kept", size)
	}

	// Both clients then reach the last line, and know that they missed some.
	for name, stream := range map[string]*client.LogStream{"every": every, "newest": newest} {
		missed, last := false, ""
		for last != "done" {
			page, err := stream.Next()
			if err != nil {
				t.Fatal(err)
			}
			missed = missed || page.Lost || name == "newest" && page.More
			for _, line := range page.Lines {
				last = line.Text
			}
		}
		if !missed {
			t.Errorf("the client %q was not told about the missing lines", name)
		}
	}

	// The first lines are gone, and the rest can still be read from one end to
	// the other.
	page := logs(t, c, ws, api.LogQuery{Limit: api.MaxLogLimit})
	if size := len(texts(page.Lines)); size < 1<<20 || size > 1<<20+2000 || !page.More {
		t.Errorf("one page has %d bytes", size)
	}
	page = logs(t, c, ws, api.LogQuery{First: true, Limit: 1})
	if first := page.Lines[0].Text; first <= fmt.Sprintf("%01000d", 1) {
		t.Errorf("the oldest line is %s", first)
	}
	if old := logs(t, c, ws, api.LogQuery{After: 1, First: true}); !old.Lost {
		t.Error("a client that comes back late was not told about the missing lines")
	}

	// Somebody may remove a file by hand.
	files, _ := filepath.Glob(filepath.Join(h.Logs(), "*", "*"))
	if err := os.Remove(files[len(files)/2]); err != nil {
		t.Fatal(err)
	}
	lost, last := false, ""
	for query := (api.LogQuery{First: true}); ; {
		page := logs(t, c, ws, query)
		lost, last = lost || page.Lost, page.Lines[len(page.Lines)-1].Text
		if query.After = page.Cursor; !page.More {
			break
		}
	}
	if !lost || last != "done" {
		t.Errorf("without one of the files, lost is %v and the last line is %.20q", lost, last)
	}
}

// Fast output comes in few and large pages, which are cheap to show.
func TestPaceOfFollowedLogs(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: yes } }\n")
	launch(t, c, ws)
	stream, err := c.FollowLogs(t.Context(), ws.ID, api.LogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	began := time.Now()
	for range 11 {
		if _, err := stream.Next(); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(began); elapsed < 450*time.Millisecond {
		t.Errorf("11 pages in %s", elapsed)
	}
}

// Files are removed while a client reads them.
func TestReadWhileOldLinesGo(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services: { a: { command: "`+strings.ReplaceAll(numbered(200000, 500), `\n`, `\\n`)+`" } }`+"\n")
	launch(t, c, ws)
	for ended := false; !ended; {
		for _, query := range []api.LogQuery{{First: true, Limit: 5000}, {Limit: 5000}, {Limit: 5000, Before: 100000}} {
			previous := 0
			for _, line := range logs(t, c, ws, query).Lines {
				if line.Type == api.LogEnd {
					ended = true
				}
				if line.Type != api.LogOutput {
					continue
				}
				value := 0
				if _, err := fmt.Sscan(strings.TrimLeft(line.Text, "0"), &value); err != nil || previous > 0 && value != previous+1 {
					t.Fatalf("line %d follows line %d: %v", value, previous, err)
				}
				previous = value
			}
		}
	}
}

func TestLogsEndWithTheDaemon(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: 'trap \"echo bye; exit 0\" TERM; echo hello; while true; do sleep 0.01; done' } }\n")
	launch(t, c, ws)
	expectLogs(t, c, ws, "a", "[start]\nhello")
	stream, err := c.FollowLogs(t.Context(), ws.ID, api.LogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	var lines []api.LogLine
	for {
		page, err := stream.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("the stream broke: %v", err)
		}
		lines = append(lines, page.Lines...)
	}
	// The shell may also say that its command was terminated. That comes through
	// the other output, so before or after the last word of the service.
	if got := texts(lines); !strings.HasPrefix(got, "[start]\nhello\n") || !strings.Contains(got, "\nbye\n") || !strings.HasSuffix(got, "\n[end stopped]") {
		t.Errorf("the last lines are missing: %q", got)
	}
}

func TestInvalidLogRequests(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: echo one } }\n")
	if _, err := c.Logs(t.Context(), ws.ID, api.LogQuery{Services: []string{"nope"}}); errorCode(err) != api.CodeServiceNotFound {
		t.Errorf("unknown service: %v", err)
	}
	if _, err := c.FollowLogs(t.Context(), "nope", api.LogQuery{}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown workspace: %v", err)
	}
	for _, query := range []string{"limit=0", "limit=10001", "limit=x", "after=-1", "before=x", "since=yesterday", "first=x"} {
		for _, path := range []string{"/logs?", "/logs/follow?"} {
			body := testkit.Request(t, h, "GET", "/v1/workspaces/"+ws.ID+path+query, "")
			content, _ := io.ReadAll(body)
			body.Close()
			if name, _, _ := strings.Cut(query, "="); !strings.Contains(string(content), string(api.CodeBadRequest)) || !strings.Contains(string(content), "invalid "+name) {
				t.Errorf("%s%s answers %s", path, query, content)
			}
		}
	}
}
