package workspace_test

import (
	"errors"
	"path/filepath"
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

func TestFindByName(t *testing.T) {
	config := realDir(t)
	shop := write(t, filepath.Join(config, "shop.yaml"), minimal)
	pay := write(t, filepath.Join(config, "work.yml"), "name: payments\n"+minimal)
	write(t, filepath.Join(config, "broken.yaml"), "a: b: c\n")
	write(t, filepath.Join(config, "twin1.yaml"), "name: twin\n"+minimal)
	write(t, filepath.Join(config, "twin2.yaml"), "name: twin\n"+minimal)

	find := func(name string) (string, error) {
		return workspace.Find(workspace.Query{Dir: "/", Name: name, ConfigDir: config})
	}
	if got, err := find("shop"); err != nil || got != shop {
		t.Errorf("by file name: got %s, %v", got, err)
	}
	if got, err := find("payments"); err != nil || got != pay {
		t.Errorf("by the name in the file: got %s, %v", got, err)
	}
	if _, err := find("absent"); !errors.Is(err, workspace.ErrNotFound) || !strings.Contains(err.Error(), "payments") {
		t.Errorf("got %v, want a not found error that lists the known names", err)
	}
	if _, err := find("twin"); err == nil || !strings.Contains(err.Error(), "twin1.yaml") || !strings.Contains(err.Error(), "twin2.yaml") {
		t.Errorf("got %v, want an error that names both files", err)
	}
	if _, err := find("../shop"); err == nil {
		t.Error("a name with a path separator was accepted")
	}
}
