package workspace_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

func TestLoadReadsImages(t *testing.T) {
	file := write(t, filepath.Join(realDir(t), "lazydev.yaml"), `shell: mise exec --
services:
  orders-db:
    image: postgres:18
    port: 5433
    container_port: 5432
    env: { POSTGRES_PASSWORD: dev }
    data: /var/lib/postgresql/
    ready: { command: pg_isready -h localhost }
  cache:
    image: redis:8
    port: 6379
    command: redis-server --save "60 1" --appendonly 'yes'
    data: [/data, /etc/redis]
  worker: { image: registry.example.com:5000/team/worker@sha256:0123 }
  web: { command: run }
`)
	ws, err := workspace.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	db, cache, worker, web := ws.Services[0], ws.Services[1], ws.Services[2], ws.Services[3]
	if !db.IsImage() || db.Image.Value != "postgres:18" || db.Port.Value != 5433 || db.ContainerPort.Value != 5432 ||
		!slices.Equal(db.DataPaths(), []string{"/var/lib/postgresql"}) || len(db.Arguments) != 0 {
		t.Errorf("orders-db = %+v", db)
	}
	if cache.ContainerPort.Value != 6379 || !slices.Equal(cache.DataPaths(), []string{"/data", "/etc/redis"}) {
		t.Errorf("cache = %+v", cache)
	}
	if want := []string{"redis-server", "--save", "60 1", "--appendonly", "yes"}; !slices.Equal(cache.Arguments, want) {
		t.Errorf("arguments of cache = %q, want %q", cache.Arguments, want)
	}
	if !worker.IsImage() || worker.ContainerPort.Value != 0 {
		t.Errorf("worker = %+v", worker)
	}
	// The prefix of the workspace is for commands of this machine.
	if db.Shell.Value != "" || db.Dir != "" || web.Shell.Value != "mise exec --" || web.IsImage() {
		t.Errorf("shell of orders-db = %q, folder %q, shell of web = %q", db.Shell.Value, db.Dir, web.Shell.Value)
	}
}

func TestLoadSplitsTheCommandOfAnImage(t *testing.T) {
	for command, want := range map[string][]string{
		`one  two`:                     {"one", "two"},
		`sh -c 'echo "$A" && sleep 1'`: {"sh", "-c", `echo "$A" && sleep 1`},
		`a "b \"c\" \$d \n" e\ f ''`:   {"a", `b "c" $d \n`, "e f", ""},
		`--name='x y'z`:                {"--name=x yz"},
	} {
		content := "services:\n  a:\n    image: x\n    command: |\n      " + command + "\n"
		ws, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), content))
		if err != nil {
			t.Errorf("%s: %v", command, err)
			continue
		}
		if got := ws.Services[0].Arguments; !slices.Equal(got, want) {
			t.Errorf("%s gives %q, want %q", command, got, want)
		}
	}
}

func TestLoadRefusesMistakesAboutImages(t *testing.T) {
	for keys, want := range map[string]string{
		"image: x, path: apps/x":                   `3:24: service "a" runs an image, so it cannot have path, which is a folder of this machine`,
		"image: x, shell: env":                     `3:25: service "a" runs an image, so it cannot have shell, which is for commands of this machine`,
		"image: -privileged":                       `3:15: image of service "a" must be the name of an image, such as postgres:18, not "-privileged"`,
		"image: 'x y'":                             `must be the name of an image`,
		"image: [x]":                               `image of service "a" must be text`,
		"container_port: 1, command: run, port: 2": `3:24: container_port of service "a" needs an image`,
		"data: /x, command: run":                   `3:14: data of service "a" needs an image`,
		"image: x, container_port: 1":              `3:34: container_port of service "a" needs port, the one to use on this machine`,
		"image: x, port: 1, container_port: 70000": `container_port of service "a" must be between 1 and 65535`,
		"image: x, data: data":                     `3:24: data of service "a" must be an absolute path of the container, such as /var/lib/postgresql, not "data"`,
		"image: x, data: /":                        `must be an absolute path of the container`,
		"image: x, data: '/a,b'":                   `must be an absolute path of the container`,
		"image: x, data: '/a:ro'":                  `must be an absolute path of the container`,
		"image: x, data: {}":                       `data of service "a" must be a path or a list of paths, not a map`,
		"image: x, data: []":                       `data of service "a" is empty`,
		"image: x, data: [/a, /b, /a/]":            `3:33: "/a" appears twice in data of service "a"`,
		"image: x, command: \"sh -c 'oops\"":       `3:27: command of service "a" has a ' without its end`,
		"port: 1":                                  `3:3: service "a" has no command and no image`,
	} {
		content := "services:\n  # the mistakes are on the next line\n  a: { " + keys + " }\n"
		_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), content))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s gives %v, want %q", keys, err, want)
		}
	}
}
