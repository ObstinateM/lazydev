package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

// A file is one workspace, whatever the route that leads to it.
func TestOneIDPerFile(t *testing.T) {
	dir := realDir(t)
	file := write(t, filepath.Join(dir, "Dev/shop/lazydev.yaml"), minimal)
	if err := os.Symlink(filepath.Join(dir, "Dev"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "shop.yaml")); err != nil {
		t.Fatal(err)
	}
	routes := []string{"link/shop/lazydev.yaml", "shop.yaml", "Dev/../Dev/shop/lazydev.yaml"}
	if _, err := os.Stat(filepath.Join(dir, "dev/SHOP")); err == nil {
		routes = append(routes, "dev/SHOP/LazyDev.yaml")
	}
	want, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range routes {
		got, err := workspace.Load(filepath.Join(dir, route))
		if err != nil || got.ID != want.ID || got.File != file {
			t.Errorf("%s gives %+v, %v, want %s in %s", route, got, err, want.ID, file)
		}
	}

	// It stays the same one when its folder is gone.
	if err := os.RemoveAll(filepath.Join(dir, "Dev/shop")); err != nil {
		t.Fatal(err)
	}
	gone, err := workspace.Identify(filepath.Join(dir, "link/shop/lazydev.yaml"), "")
	if err != nil || gone.ID != want.ID || gone.File != file {
		t.Errorf("the missing file is %+v, %v, want %s in %s", gone, err, want.ID, file)
	}
}

func TestIdentifyNamesAFileThatCannotBeUsed(t *testing.T) {
	dir := realDir(t)
	mistake := "name: shop\nservices: { orders: { comand: run } }\n"
	for _, test := range []struct{ file, content, last, want string }{
		{"a/lazydev.yaml", mistake, "", "shop"},
		{"b/lazydev.yaml", mistake, "before", "shop"},
		{"c/lazydev.yaml", "name: shop\n\tservices: x\n", "before", "before"},
		{"d/lazydev.yaml", "name: [shop]\n", "", "d"},
		{"e/blog.yaml", "", "", "blog"},
	} {
		got, err := workspace.Identify(write(t, filepath.Join(dir, test.file), test.content), test.last)
		if err != nil || got.Name != test.want || len(got.Services) != 0 {
			t.Errorf("%s, known as %q: got %+v, %v, want the name %q", test.file, test.last, got, err, test.want)
		}
	}
}
