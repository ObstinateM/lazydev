package daemon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/home"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// actWithoutEnvironment does what a start decided by the daemon does: no
// client gives its environment.
func actWithoutEnvironment(t *testing.T, h home.Home, id, action string) api.ActionResult {
	t.Helper()
	body := testkit.Request(t, h, "POST", "/v1/workspaces/"+id+"/"+action, "{}")
	defer body.Close()
	var result api.ActionResult
	if err := json.NewDecoder(body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestStartWithoutAClientKeepsTheLastEnvironment(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	ws := open(t, c, "services: { a: { command: 'echo \"$COLOR\" > run.$$; sleep 1000' } }\n")
	expect := func(result api.ActionResult, err error, want string) {
		t.Helper()
		if err != nil || len(result.Failures) != 0 || len(result.Workspace.Services) != 1 {
			t.Fatalf("%+v, %v", result, err)
		}
		file := filepath.Join(filepath.Dir(ws.File), fmt.Sprintf("run.%d", *result.Workspace.Services[0].PID))
		testkit.WaitFor(t, "the service to write its variable", func() bool { return testkit.Read(file) != "" })
		if got := testkit.Read(file); got != want {
			t.Errorf("COLOR = %s, want %s", got, want)
		}
	}

	// The daemon of this test shares the variables of the test, so a daemon
	// that used its own would be caught too.
	t.Setenv("COLOR", "red")
	result, err := c.Up(t.Context(), ws.ID)
	expect(result, err, "red")
	t.Setenv("COLOR", "blue")
	expect(actWithoutEnvironment(t, h, ws.ID, "restart"), nil, "red")
	result, err = c.Restart(t.Context(), ws.ID)
	expect(result, err, "blue")
	t.Setenv("COLOR", "green")
	expect(actWithoutEnvironment(t, h, ws.ID, "restart"), nil, "blue")

	// The choice outlives a stop.
	if _, err := c.Down(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	expect(actWithoutEnvironment(t, h, ws.ID, "up"), nil, "blue")
}

func TestStartWithoutAnyClientUsesTheEnvironmentOfTheDaemon(t *testing.T) {
	c, h := testkit.Daemon(t, "")
	t.Setenv("COLOR", "red")
	ws := open(t, c, "services: { a: { command: 'echo \"$COLOR\" > color' } }\n")
	actWithoutEnvironment(t, h, ws.ID, "up")
	testkit.WaitFor(t, "the variable", func() bool {
		return testkit.Read(filepath.Join(filepath.Dir(ws.File), "color")) == "red"
	})
}

func TestVariablesThatDoNotReachAService(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	for _, name := range []string{"COLUMNS", "LINES", "LAZYDEV_HOME", "LAZYDEV_OTHER"} {
		t.Setenv(name, "41")
	}
	t.Setenv("COLUMNS_OF_A_TABLE", "kept")
	ws := open(t, c, "services: { a: { command: 'env > all.tmp; mv all.tmp all', env: { LINES: 99 } } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(filepath.Dir(ws.File), "all")
	testkit.WaitFor(t, "the variables", func() bool { return testkit.Read(file) != "" })
	lines := strings.Split(testkit.Read(file), "\n")
	for _, name := range []string{"COLUMNS", "LAZYDEV_HOME", "LAZYDEV_OTHER"} {
		if slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, name+"=") }) {
			t.Errorf("the service received %s", name)
		}
	}
	for _, want := range []string{"COLUMNS_OF_A_TABLE=kept", "LINES=99"} {
		if !slices.Contains(lines, want) {
			t.Errorf("the service did not receive %s", want)
		}
	}
}

// The environment of some shells is far above the usual size.
func TestVeryLargeEnvironment(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	for i := range 6 {
		// A control character takes six bytes in JSON.
		t.Setenv(fmt.Sprintf("LARGE_%d", i), strings.Repeat("\x01", 100_000))
	}
	ws := open(t, c, "services: { a: { command: 'echo \"${#LARGE_5}\" > size' } }\n")
	if _, err := c.Up(t.Context(), ws.ID); err != nil {
		t.Fatal(err)
	}
	testkit.WaitFor(t, "the size", func() bool {
		return testkit.Read(filepath.Join(filepath.Dir(ws.File), "size")) == "100000"
	})
}

// Programs keep their colours without a terminal, unless the user has another
// wish, in the terminal or in the workspace.
func TestColoursOfTheServices(t *testing.T) {
	variables := []string{"NO_COLOR", "FORCE_COLOR", "CLICOLOR_FORCE", "CLICOLOR", "PYTHONUNBUFFERED"}
	for name, test := range map[string]struct {
		terminal map[string]string
		env      string
		want     string
	}{
		"by default":             {nil, "", "- 1 1 1"},
		"colours for ls only":    {map[string]string{"CLICOLOR": "1"}, "", "- 1 1 1"},
		"none in the terminal":   {map[string]string{"NO_COLOR": "1"}, "", "1 - - 1"},
		"none for ls either":     {map[string]string{"CLICOLOR": "0"}, "", "- - - 1"},
		"none in the workspace":  {nil, "NO_COLOR: 1", "1 - - 1"},
		"another choice":         {map[string]string{"FORCE_COLOR": "3"}, "", "- 3 - 1"},
		"the workspace wins":     {map[string]string{"FORCE_COLOR": "3"}, "FORCE_COLOR: 0", "- 0 - 1"},
		"an empty value counts":  {nil, "FORCE_COLOR: ''", "-  - 1"},
		"the buffer of Python":   {nil, "PYTHONUNBUFFERED: ''", "- 1 1 "},
		"a name that looks like": {map[string]string{"MY_NO_COLOR": "1"}, "", "- 1 1 1"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, variable := range variables {
				t.Setenv(variable, "") // restored at the end
				os.Unsetenv(variable)
			}
			for variable, value := range test.terminal {
				t.Setenv(variable, value)
			}
			c, _ := testkit.Daemon(t, "")
			ws := open(t, c, "services: { a: { env: { "+test.env+" }, command: "+
				"'echo \"${NO_COLOR--} ${FORCE_COLOR--} ${CLICOLOR_FORCE--} ${PYTHONUNBUFFERED--}\"' } }\n")
			launch(t, c, ws)
			expectLogs(t, c, ws, "a", "[start]\n"+test.want+"\n[end ended with exit code 0]")
		})
	}
}
