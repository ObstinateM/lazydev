package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/testkit"
)

// schemaOf returns the schema that the binary prints.
func (term *terminal) schema() *jsonschema.Resolved {
	term.t.Helper()
	var s jsonschema.Schema
	if err := json.Unmarshal([]byte(term.must("schema")), &s); err != nil {
		term.t.Fatal(err)
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		term.t.Fatal(err)
	}
	return resolved
}

// conforms validates a YAML document against a schema.
func conforms(t *testing.T, s *jsonschema.Resolved, content string) error {
	t.Helper()
	var document any
	if err := yaml.Unmarshal([]byte(content), &document); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(document)
	var instance any
	if err := json.Unmarshal(data, &instance); err != nil {
		t.Fatal(err)
	}
	return s.Validate(instance)
}

func TestInit(t *testing.T) {
	t.Parallel()
	term := newTerminal(t, "")
	dir := filepath.Join(term.dir, "my shop")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	term.dir = dir
	out := term.must("init")
	if out != "Wrote lazydev.yaml\nWrote lazydev.schema.json\nNext: edit lazydev.yaml, then: lazydev validate, then: lazydev up --wait\n" {
		t.Errorf("got\n%s", out)
	}
	starter := testkit.Read(filepath.Join(dir, "lazydev.yaml"))
	if !strings.HasPrefix(starter, "# yaml-language-server: $schema=./lazydev.schema.json\n") || !strings.Contains(starter, "\nname: my-shop\n") {
		t.Errorf("starter:\n%s", starter)
	}
	if testkit.Read(filepath.Join(dir, "lazydev.schema.json")) != strings.TrimSpace(term.must("schema")) {
		t.Error("the schema file is not the one of the binary")
	}
	if err := conforms(t, term.schema(), starter); err != nil {
		t.Error(err)
	}
	// Valid, without a warning, and harmless.
	if out := term.must("validate"); out != "lazydev.yaml is valid. Workspace my-shop, services: api\n" {
		t.Errorf("validate: %s", out)
	}
	if got, code := term.act("up", "--wait"); code != 0 || got.Error != nil {
		t.Errorf("up: code %d, %+v", code, got)
	}

	// It never changes a file.
	testkit.Write(t, filepath.Join(dir, "lazydev.yaml"), "mine")
	if failure := term.fails(6, "init"); failure.Error.Code != "file_exists" || failure.Error.Hint != "To check it: lazydev validate" {
		t.Errorf("%+v", failure.Error)
	}
	if testkit.Read(filepath.Join(dir, "lazydev.yaml")) != "mine" {
		t.Error("the file changed")
	}
	testkit.Write(t, filepath.Join(dir, "lazydev.schema.json"), "old")
	out = term.must("init", "-f", "other.yaml")
	if !strings.Contains(out, "Wrote other.yaml\nKept lazydev.schema.json, which is older. To update it: lazydev schema > lazydev.schema.json\n") ||
		testkit.Read(filepath.Join(dir, "lazydev.schema.json")) != "old" || !strings.Contains(testkit.Read(filepath.Join(dir, "other.yaml")), "\nname: other\n") {
		t.Errorf("got\n%s", out)
	}
}
