package workspace_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

const minimal = "services: { a: { command: run } }\n"

func TestFindTakesTheClosestParent(t *testing.T) {
	dir := realDir(t)
	outer := write(t, filepath.Join(dir, "lazydev.yaml"), minimal)
	inner := write(t, filepath.Join(dir, "apps/lazydev.yml"), minimal)
	write(t, filepath.Join(dir, "apps/web/src/index.ts"), "")

	for from, want := range map[string]string{
		"":             outer,
		"apps":         inner,
		"apps/web/src": inner,
	} {
		got, err := workspace.Find(workspace.Query{Dir: filepath.Join(dir, from)})
		if err != nil || got != want {
			t.Errorf("from %q: got %s, %v, want %s", from, got, err, want)
		}
	}
}

func TestFindWithoutAnyFile(t *testing.T) {
	dir := realDir(t)
	_, err := workspace.Find(workspace.Query{Dir: dir})
	if !errors.Is(err, workspace.ErrNotFound) || !strings.Contains(err.Error(), dir) {
		t.Errorf("got %v, want a not found error that names the folder", err)
	}
}

func TestFindTakesAFileDirectly(t *testing.T) {
	dir := realDir(t)
	want := write(t, filepath.Join(dir, "conf/any-name.yaml"), minimal)
	for _, file := range []string{want, "conf/any-name.yaml", "./conf/../conf/any-name.yaml"} {
		got, err := workspace.Find(workspace.Query{Dir: dir, File: file})
		if err != nil || got != want {
			t.Errorf("file %q: got %s, %v, want %s", file, got, err, want)
		}
	}
}

func TestFilesOfAFolder(t *testing.T) {
	dir := realDir(t)
	want := []string{write(t, filepath.Join(dir, "blog.yml"), minimal), write(t, filepath.Join(dir, "shop.yaml"), "a: b: c\n")}
	write(t, filepath.Join(dir, "notes.md"), "")
	write(t, filepath.Join(dir, "old.yaml/lazydev.yaml"), minimal)
	if got := workspace.Files(dir); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := workspace.Files(filepath.Join(dir, "absent")); len(got) != 0 {
		t.Errorf("a missing folder has %q", got)
	}
}
