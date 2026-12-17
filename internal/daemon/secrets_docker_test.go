package daemon_test

import (
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// The seed prints the secret and fails with it, which are two ways more to show
// it.
func TestNothingShowsTheSecretOfADatabase(t *testing.T) {
	t.Setenv("LAZY_TOKEN", theSecret)
	c, h := testkit.Daemon(t, testkit.Docker(t))
	ws := open(t, c, `services:
  db:
    image: `+testkit.SmallImage+`
    command: sh -c 'echo "container $TOKEN" | tee /a/seen; trap "exit 0" TERM; while true; do sleep 0.1; done'
    data: /a
    ready: { command: "grep container /a/seen" }
    env: { TOKEN: "${env.LAZY_TOKEN}" }
    seed: { command: 'echo "seed $KEY"; [ -e done ] || { echo "bad key $KEY" >&2; exit 3; }', env: { KEY: "${env.LAZY_TOKEN}" } }
`)
	look := func(when string) {
		t.Helper()
		for _, path := range []string{"", "/services/db/config", "/logs"} {
			body := testkit.Request(t, h, "GET", "/v1/workspaces/"+ws.ID+path, "")
			content, err := io.ReadAll(body)
			if body.Close(); err != nil || strings.Contains(string(content), theSecret) {
				t.Errorf("%s, %s shows the secret: %v\n%s", when, path, err, content)
			}
		}
		err := filepath.WalkDir(h.Dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() && strings.Contains(testkit.Read(path), theSecret) {
				t.Errorf("%s, the secret is in %s", when, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the seed to fail", func() bool { return seedOf(t, c, ws, "db").Error != "" })
	look("after the seed failed")
	if got := texts(logs(t, c, ws, api.LogQuery{}).Lines); !strings.Contains(got, "container "+api.Mask) || !strings.Contains(got, "seed "+api.Mask) {
		t.Errorf("the logs are\n%s", got)
	}
	kept := func() string {
		return testkit.RunDocker(t, "run", "--rm", "--volume", volumes(t, h)[0]+":/a:ro", testkit.SmallImage, "cat", "/a/seen")
	}
	if got := kept(); got != "container "+theSecret {
		t.Errorf("the container got %q", got)
	}

	// Only its environment has the secret, not what "docker ps" shows.
	testkit.Write(t, beside(ws, "done"), "")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	db := waitState(t, c, ws.ID, "db", api.StateRunning)
	if labels := testkit.RunDocker(t, "inspect", "--format", "{{json .Config.Labels}} {{json .Args}}", db.Container); strings.Contains(labels, theSecret) {
		t.Errorf("the container shows it outside its environment: %s", labels)
	}
	look("once it runs")

	// A start that cannot work must not cost the data.
	ws = reopen(t, c, ws, strings.ReplaceAll(testkit.Read(ws.File), "LAZY_TOKEN", "LAZY_MISSING"))
	if _, err := c.Reset(t.Context(), ws.ID, "db"); errorCode(err) != api.CodeMissingVariable || !strings.Contains(fmt.Sprint(err), "LAZY_MISSING") {
		t.Errorf("the reset gives %v", err)
	}
	if db := service(t, current(t, c, ws), "db"); db.State != api.StateRunning || len(volumes(t, h)) != 1 || kept() != "container "+theSecret {
		t.Errorf("the data is gone, or the database: %s", db.State)
	}
	look("after the refused reset")
}

// A value that does not suit the file is not repeated, however short it is.
func TestAWrongTypeDoesNotRepeatTheSecret(t *testing.T) {
	t.Setenv("LAZY_PIN", "s3cr")
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services: { a: { command: sleep 1000, files: [{ target: a.json, set: { pin: !!int "${env.LAZY_PIN}" } }] } }`+"\n")
	result, err := c.Up(t.Context(), ws.ID)
	if err != nil || len(result.Failures) != 1 {
		t.Fatalf("%+v, %v", result, err)
	}
	config, err := c.Config(t.Context(), ws.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	const want = "pin must be a number, and the value that it would get is something else"
	all := fmt.Sprintf("%+v %+v", result, config)
	if strings.Contains(all, "s3cr") || !strings.Contains(result.Failures[0].Message, want) || !strings.Contains(config.Files[0].Error, want) {
		t.Errorf("got %s", all)
	}
}
