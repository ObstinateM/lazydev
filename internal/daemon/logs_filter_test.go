package daemon_test

import (
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/testkit"
)

// An agent reads the errors alone, or the lines about one thing, without the
// rest.
func TestLogsFilters(t *testing.T) {
	c, _ := testkit.Daemon(t, "")
	ws := open(t, c, `services:
  a: { command: "echo GET /orders; sleep 0.1; echo 'Error: no database' >&2; sleep 0.1; echo GET /health; exit 3" }
  b: { command: "sleep 0.5; echo no error here; sleep 0.1; echo warning >&2" }
`)
	launch(t, c, ws, "a", "b")
	expectLogs(t, c, ws, "a", "[start]\nGET /orders\nError: no database\nGET /health\n[end ended with exit code 3]")
	expectLogs(t, c, ws, "b", "[start]\nno error here\nwarning\n[end ended with exit code 0]")

	for _, test := range []struct {
		query api.LogQuery
		want  string
	}{
		{api.LogQuery{Services: []string{"a"}, Stream: "stderr"}, "[start]\nError: no database\n[end ended with exit code 3]"},
		{api.LogQuery{Services: []string{"a"}, Grep: "get /"}, "GET /orders\nGET /health"},
		{api.LogQuery{Services: []string{"a"}, Grep: "Get /"}, ""},
		{api.LogQuery{Grep: "error"}, "Error: no database\nno error here"},
		{api.LogQuery{Grep: "error", Stream: "stderr"}, "Error: no database"},
		{api.LogQuery{Services: []string{"a"}, Grep: "get", Limit: 1}, "GET /health"},
	} {
		if got := texts(logs(t, c, ws, test.query).Lines); got != test.want {
			t.Errorf("%+v:\n%s\nwant\n%s", test.query, got, test.want)
		}
	}
	if _, err := c.Logs(t.Context(), ws.ID, api.LogQuery{Stream: "both"}); errorCode(err) != api.CodeBadRequest {
		t.Errorf("got %v", err)
	}
}
