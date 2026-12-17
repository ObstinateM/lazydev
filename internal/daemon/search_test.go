package daemon_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/client"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

func searchLogs(t *testing.T, c *client.Client, ws api.Workspace, search api.LogSearch) *client.Stream[api.LogMatches] {
	t.Helper()
	stream, err := c.SearchLogs(t.Context(), ws.ID, search)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	return stream
}

// matches returns the first answer to a search.
func matches(t *testing.T, c *client.Client, ws api.Workspace, search api.LogSearch) api.LogMatches {
	t.Helper()
	found, err := searchLogs(t, c, ws, search).Next()
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestSearchInLogs(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	dir := testkit.Dir(t)
	testkit.Write(t, filepath.Join(dir, "a.txt"), strings.Join([]string{
		"Payment refused",
		"pay\x1b[31mment ref\x1b[1mused\x1b[0m, payment lost",
		"nothing here",
		"31m is not a colour",
		"DÉJÀ VU, déjà vu",
		"aaaa",
		"tab\tbed  (a.b) ",
	}, "\n")+"\n")
	ws := open(t, c, fmt.Sprintf("services: { a: { command: 'cat %s; sleep 1000' }, b: { command: 'echo payment of b; exit 3' } }\n",
		filepath.Join(dir, "a.txt")))
	launch(t, c, ws)
	testkit.WaitFor(t, "every line", func() bool { return len(logs(t, c, ws, api.LogQuery{}).Lines) == 11 })

	for _, test := range []struct {
		text     string
		services []string
		// want has the lines that match, with a star for each match in it.
		want []string
	}{
		{"payment", []string{"a"}, []string{"*Payment refused", "**payment refused, payment lost"}},
		{"Payment", []string{"a"}, []string{"*Payment refused"}},
		{"payment refused", nil, []string{"*Payment refused", "*payment refused, payment lost"}},
		{"payment of b", nil, []string{"*payment of b"}},
		{"payment of b", []string{"a"}, nil},
		{"31m", nil, []string{"*31m is not a colour"}},
		{"déjà", nil, []string{"**DÉJÀ VU, déjà vu"}},
		{"Déjà", nil, nil},
		{"aa", []string{"a"}, []string{"**aaaa"}},
		{"(a.b) ", nil, []string{"*tab\tbed  (a.b) "}},
		{"a.*", nil, nil},
		// The marks around a run are lines too.
		{"started", nil, []string{"*", "*"}},
		{"exit code 3", nil, []string{"*ended with exit code 3"}},
	} {
		found := matches(t, c, ws, api.LogSearch{Text: test.text, Services: test.services})
		shown := map[uint64]string{}
		for _, line := range logs(t, c, ws, api.LogQuery{}).Lines {
			shown[line.Seq] = strings.NewReplacer("\x1b[0;31m", "", "\x1b[0;1;31m", "", "\x1b[0m", "").Replace(line.Text)
		}
		var got []string
		total := 0
		for _, line := range found.Lines {
			got = append(got, strings.Repeat("*", line.Count)+shown[line.Seq])
			total += line.Count
		}
		if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(test.want))) || found.Total != total || found.Before != 0 {
			t.Errorf("%q in %v: %q, total %d and %d before, want %q", test.text, test.services, got, found.Total, found.Before, test.want)
		}
		if !slices.IsSortedFunc(found.Lines, func(a, b api.LogMatch) int { return int(a.Seq) - int(b.Seq) }) {
			t.Errorf("%q: the lines are not in order: %v", test.text, found.Lines)
		}
	}
}

// When there are too many matches for one answer, it has those around a line.
func TestSearchNearALine(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	command := strings.ReplaceAll(numbered(10000, 6), `\n`, `\\n`) + "; sleep 1000"
	ws := open(t, c, fmt.Sprintf("services: { a: { command: \"%[1]s\" }, b: { command: \"%[1]s\" } }\n", command))
	launch(t, c, ws)
	for _, service := range []string{"a", "b"} {
		testkit.WaitFor(t, "the last line of "+service, func() bool {
			return texts(logs(t, c, ws, api.LogQuery{Services: []string{service}, Limit: 1}).Lines) == "010000"
		})
	}
	// Each line has one match, but the last ones which have two.
	var all []api.LogMatch
	total := 0
	for query := (api.LogQuery{First: true, Limit: 10000}); ; {
		page := logs(t, c, ws, query)
		for _, line := range page.Lines {
			if line.Type == api.LogOutput {
				count := strings.Count(line.Text, "00")
				if count > 0 {
					all = append(all, api.LogMatch{Seq: line.Seq, Count: count})
				}
				total += count
			}
		}
		if query.After = page.Cursor; !page.More {
			break
		}
	}
	const side = api.LogMatchesNear
	for _, middle := range []int{0, 1, side - 1, side, len(all) / 2, len(all) - side, len(all) - 1, len(all)} {
		near := uint64(1 << 63)
		if middle < len(all) {
			near = all[middle].Seq
		}
		found := matches(t, c, ws, api.LogSearch{Text: "00", Near: near})
		first := max(0, middle-side)
		want := all[first:min(len(all), middle+side)]
		before := 0
		for _, line := range all[:first] {
			before += line.Count
		}
		if !slices.Equal(found.Lines, want) || found.Total != total || found.Before != before {
			t.Errorf("near match %d: %d lines, %d before, total %d, want %d, %d and %d",
				middle, len(found.Lines), found.Before, found.Total, len(want), before, total)
		}
	}
}

// The answer comes again when new lines match, and only then.
func TestSearchGoesOnWithTheLogs(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	dir := testkit.Dir(t)
	step := func(name string) string { return filepath.Join(dir, name) }
	ws := open(t, c, fmt.Sprintf("services: { a: { command: 'echo match 1; for i in 2 3; do until [ -e %s/$i ]; do sleep 0.01; done; echo match $i; done; sleep 1000' } }\n", dir))
	stream := searchLogs(t, c, ws, api.LogSearch{Text: "match"})
	expect := func(total int) {
		t.Helper()
		for {
			found, err := stream.Next()
			if err != nil {
				t.Fatal(err)
			}
			if found.Total > total {
				t.Fatalf("%d matches, want %d", found.Total, total)
			}
			if found.Total == total {
				return
			}
		}
	}
	expect(0) // it never ran
	launch(t, c, ws)
	expect(1)
	testkit.Write(t, step("2"), "")
	expect(2)
	testkit.Write(t, step("3"), "")
	expect(3)
	if err := c.StopDaemon(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("after the end of the daemon: %v", err)
	}
}

// A service that prints without a limit must not make the daemon search all
// the time.
func TestPaceOfASearch(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: yes } }\n")
	launch(t, c, ws)
	stream := searchLogs(t, c, ws, api.LogSearch{Text: "y"})
	began := time.Now()
	var last api.LogMatches
	for range 4 {
		found, err := stream.Next()
		if err != nil {
			t.Fatal(err)
		}
		if reflect.DeepEqual(found, last) {
			t.Errorf("the same answer again: %d matches", found.Total)
		}
		last = found
	}
	if elapsed := time.Since(began); elapsed < 1200*time.Millisecond {
		t.Errorf("4 answers in %s", elapsed)
	}
}

// The files go away and change while they are read.
func TestSearchWhileOldLinesGo(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, `services: { a: { command: "`+strings.ReplaceAll(numbered(100000, 500), `\n`, `\\n`)+`; echo done; sleep 1000" } }`+"\n")
	launch(t, c, ws)
	for ended := false; !ended; {
		ended = texts(logs(t, c, ws, api.LogQuery{Limit: 1}).Lines) == "done"
		matches(t, c, ws, api.LogSearch{Text: "0000"})
	}
	// Only what is kept counts.
	kept := 0
	for query := (api.LogQuery{First: true, Limit: 10000}); ; {
		page := logs(t, c, ws, query)
		kept += len(page.Lines)
		if query.After = page.Cursor; !page.More {
			break
		}
	}
	found := matches(t, c, ws, api.LogSearch{Text: fmt.Sprintf("%0400d", 0)})
	if found.Total != kept-1 { // the last line is the word done
		t.Errorf("%d matches in %d lines", found.Total, kept)
	}
	files, _ := filepath.Glob(filepath.Join(h.Logs(), "*", "*"))
	if err := os.Remove(files[3]); err != nil {
		t.Fatal(err)
	}
	if fewer := matches(t, c, ws, api.LogSearch{Text: fmt.Sprintf("%0400d", 0)}); fewer.Total >= found.Total || fewer.Total == 0 {
		t.Errorf("%d matches without one of the files, %d before", fewer.Total, found.Total)
	}
}

func TestInvalidSearches(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: echo one } }\n")
	if _, err := c.SearchLogs(t.Context(), ws.ID, api.LogSearch{Text: "x", Services: []string{"nope"}}); errorCode(err) != api.CodeServiceNotFound {
		t.Errorf("unknown service: %v", err)
	}
	if _, err := c.SearchLogs(t.Context(), "nope", api.LogSearch{Text: "x"}); errorCode(err) != api.CodeWorkspaceNotFound {
		t.Errorf("unknown workspace: %v", err)
	}
	for query, reason := range map[string]string{"": "text", "text=": "text", "text=x&near=-1": "invalid near"} {
		body := testkit.Request(t, h, "GET", "/v1/workspaces/"+ws.ID+"/logs/search?"+query, "")
		content, _ := io.ReadAll(body)
		body.Close()
		if !strings.Contains(string(content), string(api.CodeBadRequest)) || !strings.Contains(string(content), reason) {
			t.Errorf("%q answers %s", query, content)
		}
	}
}
