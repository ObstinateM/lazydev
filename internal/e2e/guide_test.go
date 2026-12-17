package e2e

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// Every example of the guide is true: the files pass validate and the schema,
// and the commands exist with their flags.
func TestGuide(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	guide := term.must("guide")
	if words := len(strings.Fields(guide)); words > 2000 {
		t.Errorf("the guide has %d words", words)
	}
	schema := term.schema()
	files := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(guide, -1)
	if len(files) < 6 {
		t.Fatalf("only %d examples", len(files))
	}
	local := filepath.Join(term.dir, "lazydev.local.yaml")
	for i, file := range files {
		if strings.HasPrefix(file[1], "# lazydev.local.yaml") {
			continue // it goes with the file before it
		}
		if i+1 < len(files) && strings.HasPrefix(files[i+1][1], "# lazydev.local.yaml") {
			testkit.Write(t, local, files[i+1][1])
		}
		cmd := term.command("validate", "-")
		cmd.Stdin = strings.NewReader(file[1])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%v: %s\n%s", err, out, file[1])
		}
		if err := conforms(t, schema, file[1]); err != nil {
			t.Errorf("%v\n%s", err, file[1])
		}
		if err := os.Remove(local); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}

	var lines []string
	for _, block := range regexp.MustCompile("(?s)```sh\n(.*?)```").FindAllStringSubmatch(guide, -1) {
		lines = append(lines, strings.Split(strings.TrimSpace(block[1]), "\n")...)
	}
	for _, quoted := range regexp.MustCompile("[\"`](lazydev [^\"`<]+)[\"`]").FindAllStringSubmatch(guide, -1) {
		lines = append(lines, quoted[1])
	}
	if len(lines) < 25 {
		t.Errorf("only %d commands", len(lines))
	}
	for _, line := range lines {
		line, _, _ = strings.Cut(line, " #")
		words := strings.Fields(line)
		if len(words) == 0 || words[0] != "lazydev" {
			t.Errorf("not a command: %q", line)
			continue
		}
		if _, stderr, code := term.run(append(words[1:], "--help")...); code != 0 {
			t.Errorf("%s: code %d, %s", line, code, stderr)
		}
	}
	if !strings.Contains(term.must("--help"), `Run "lazydev guide"`) {
		t.Error("the help does not mention the guide")
	}
}
