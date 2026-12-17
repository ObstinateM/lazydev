package workspace_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

func TestInfraKeyMistakes(t *testing.T) {
	service := func(lines string) string { return "services:\n  idp:\n    command: run\n" + lines }
	tests := []struct {
		name         string
		content      string
		line, column int
		reason       string
	}{
		{"typo", service("    infr: true\n"), 4, 5, `unknown key "infr" in service "idp"`},
		{"text", service("    infra: database\n"), 4, 12, `infra of service "idp" must be true or false, not "database"`},
		{"task", service("    type: task\n    infra: true\n"), 5, 12,
			`infra of service "idp" does not go with type: task, which is always in the Tasks tab`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { refuses(t, test.content, test.line, test.column, test.reason) })
	}

	_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), service("    Infra: true\n")))
	var problems workspace.Problems
	if !errors.As(err, &problems) || problems[0].Suggestion != "infra" {
		t.Errorf("got %v, want a problem that suggests infra", err)
	}
}
