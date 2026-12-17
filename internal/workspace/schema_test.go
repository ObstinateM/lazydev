package workspace_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// schema returns the schema of the format, ready to validate documents.
func schema(t *testing.T) *jsonschema.Resolved {
	t.Helper()
	data, err := workspace.Schema()
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// conforms validates a YAML document against the schema.
func conforms(t *testing.T, s *jsonschema.Resolved, content string) error {
	t.Helper()
	var document any
	if err := yaml.Unmarshal([]byte(content), &document); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var instance any
	if err := json.Unmarshal(data, &instance); err != nil {
		t.Fatal(err)
	}
	return s.Validate(instance)
}

// Every map and every key has a description, so that an editor shows it.
func TestSchemaDescribesEveryKey(t *testing.T) {
	data, err := workspace.Schema()
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	objects := []map[string]any{root}
	for _, definition := range root["definitions"].(map[string]any) {
		objects = append(objects, definition.(map[string]any))
	}
	count := 0
	for _, object := range objects {
		properties, _ := object["properties"].(map[string]any)
		for name, property := range properties {
			count++
			if about, _ := property.(map[string]any)["description"].(string); len(about) < 20 {
				t.Errorf("%s has no real description: %q", name, about)
			}
		}
	}
	if count < 40 {
		t.Errorf("only %d keys", count)
	}
}

// The loader and the schema agree on what they accept.
func TestSchemaAgreesWithTheLoader(t *testing.T) {
	s := schema(t)
	dir := realDir(t)
	every := `name: shop
shell: mise exec --
include: [other.yaml]
preset: demo
services:
  db:
    image: postgres:18
    port: 5433
    container_port: 5432
    data: [/var/lib/postgresql]
    env: { POSTGRES_PASSWORD: dev }
    ready: { command: pg_isready, timeout: 1m30s }
    on_change: none
    infra: true
    seed: { command: run, path: ., shell: "", env: { A: 1 }, allow_remote: true }
  migrate: { command: run, type: task, depends_on: [db], allow_remote: true }
  orders:
    path: .
    command: run
    shell: ""
    port: 3001
    env: { URL: "${db.url}", RETRIES: 3, DEBUG: true }
    files:
      - { target: a.json, set: { a.b: 1 }, format: json }
      - { target: b.txt, content: "${db.port}" }
      - { target: c.txt, template: c.tmpl }
    config: debug
    configs: { debug: { command: run, env: { DEBUG: null }, files: [], depends_on: [], ready: { log: up } } }
    mode: int
    remotes: { int: https://orders.example.com }
    depends_on: [migrate]
    ready: { http: /health }
    restart: on-failure
presets:
  demo: { orders: int, db: { mode: local, config: default } }
`
	write(t, filepath.Join(dir, "other.yaml"), "services: { other: { command: run } }\n")
	write(t, filepath.Join(dir, "c.tmpl"), "x\n")
	valid := []string{every, "services: { web: { command: run } }\n",
		"secrets: [A]\nservices: { web: { command: run, env: { A: \"${env.A:-x}\" }, files: [{ target: a.txt, content: \"${env.B}\" }, { target: .env, set: { C: \"${env.C}\" } }] } }\n",
	}
	for i, content := range valid {
		if _, err := workspace.Load(write(t, filepath.Join(dir, "lazydev.yaml"), content)); err != nil {
			t.Errorf("valid %d: the loader refuses it: %v", i, err)
		}
		if err := conforms(t, s, content); err != nil {
			t.Errorf("valid %d: the schema refuses it: %v", i, err)
		}
	}

	wrong := []string{
		"servces: { web: { command: run } }\n",
		"services: { web: { command: run, prot: 1 } }\n",
		"services: { web: { command: run, port: high } }\n",
		"services: { web: { command: run, port: 70000 } }\n",
		"services: { web: { port: 1 } }\n",
		"services: { web: { command: run, type: job } }\n",
		"services: { web: { command: run, restart: always } }\n",
		"services: { web: { command: run, ready: { tcp: 1 } } }\n",
		"services: { web: { command: run, ready: { timeout: soon } } }\n",
		"services: { web: { command: run, files: [{ target: a, content: x, set: { a: 1 } }] } }\n",
		"services: { web: { command: run, files: [{ content: x }] } }\n",
		"services: { web: { command: run, files: [{ target: a.txt, content: x, format: toml }] } }\n",
		"services: { web: { command: run, configs: { debug: { port: 1 } } } }\n",
		"services: { db: { image: x, data: /a, seed: { path: . } } }\n",
		"services: { web: { command: run, depends_on: web } }\n",
		"services: { web: { command: run, env: [A=1] } }\n",
		"services: { web: { command: \"${env.CMD}\" } }\n",
		"services: { web: { command: run, path: \"${env.HOME}/web\" } }\n",
		"services: { web: { command: run, port: \"${env.PORT}\" } }\n",
		"services: { web: { command: run, remotes: { int: \"https://${env.HOST}\" } } }\n",
		"services: { we.b: { command: run } }\n",
		"services: { web: { command: run } }\npresets: { demo: { web: { mode: local, cfg: x } } }\n",
		"services: { web: { command: run } }\ninclude: other.yaml\n",
	}
	for i, content := range wrong {
		_, err := workspace.Load(write(t, filepath.Join(dir, "lazydev.yaml"), content))
		if !errors.As(err, &workspace.Problems{}) {
			t.Errorf("wrong %d: the loader accepts it: %v", i, err)
		}
		if err := conforms(t, s, content); err == nil {
			t.Errorf("wrong %d: the schema accepts it:\n%s", i, content)
		}
	}
}

// The examples of the README and of docs show the format as it is.
func TestSchemaAcceptsTheExamplesOfTheReadme(t *testing.T) {
	s := schema(t)
	pages, err := filepath.Glob("../../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var content []byte
	for _, page := range append([]string{"../../README.md"}, pages...) {
		text, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, text...)
	}
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(string(content), -1)
	if len(blocks) < 10 {
		t.Fatalf("only %d examples", len(blocks))
	}
	for _, block := range blocks {
		if strings.HasPrefix(block[1], "# lazydev.local.yaml") {
			continue // its services only change keys: the schema does not fit it
		}
		if err := conforms(t, s, block[1]); err != nil {
			t.Errorf("%v\n%s", err, strings.TrimSpace(block[1]))
		}
	}
}
