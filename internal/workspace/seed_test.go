package workspace_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/workspace"
)

func TestLoadReadsASeed(t *testing.T) {
	ws := load(t, `shell: mise exec --
services:
  orders-db:
    image: postgres:18
    port: 5433
    container_port: 5432
    data: /var/lib/postgresql
    seed:
      command: pnpm db:migrate && pnpm db:seed
      path: apps/orders
      env: { DATABASE_URL: "postgres://postgres:dev@localhost:${orders-db.port}/postgres", SIZE: small }
  cache:
    image: redis:8
    data: /data
    seed: { command: ./fill, shell: "", allow_remote: true }
  bare: { image: redis:8, data: /data }
`)
	dir := filepath.Dir(ws.File)
	db, cache := ws.Service("orders-db").Seed, ws.Service("cache").Seed
	if db == nil || cache == nil || ws.Service("bare").Seed != nil {
		t.Fatalf("seeds: %+v, %+v and %+v", db, cache, ws.Service("bare").Seed)
	}
	if db.Command.Value != "pnpm db:migrate && pnpm db:seed" || db.Dir != filepath.Join(dir, "apps/orders") ||
		db.Shell.Value != "mise exec --" || db.AllowRemote.Value || len(db.Env) != 2 || !db.IsTask() {
		t.Errorf("seed of orders-db = %+v", db)
	}
	// Without a path, it runs next to the file. Its shell wins over the one of
	// the workspace.
	if cache.Dir != dir || cache.Shell.Value != "" || !cache.AllowRemote.Value {
		t.Errorf("seed of cache = %+v", cache)
	}
	if references := db.Env["DATABASE_URL"].Value.References(); len(references) != 1 || references[0].Field != "port" {
		t.Errorf("references = %v", references)
	}
	// A seed is a part of its database, and not a service.
	if len(ws.Services) != 3 {
		t.Errorf("%d services, want 3", len(ws.Services))
	}
}

// The data of a database is the same in every config.
func TestSeedIsTheSameInEveryConfig(t *testing.T) {
	ws := load(t, `shell: mise exec --
services:
  db:
    image: postgres:18
    data: /a
    seed: { command: ./fill }
    configs: { verbose: { env: { LOG: debug } } }
`)
	db := ws.Service("db")
	if seed := db.With("verbose").Seed; seed == nil || seed != db.Seed || seed.Shell.Value != "mise exec --" {
		t.Errorf("seed = %+v, want %+v", seed, db.Seed)
	}
}

func TestLoadRefusesMistakesAboutSeeds(t *testing.T) {
	for keys, want := range map[string]string{
		"image: x, data: /a, configs: { b: { seed: { command: run } } }":     `unknown key "seed" in config "b" of service "a"`,
		"image: x, data: /a, seed: run":                                      `3:34: seed of service "a" must be a map, not "run"`,
		"image: x, data: /a, seed: {}":                                       `3:34: seed of service "a" has no command`,
		"image: x, data: /a, seed: { command: run, port: 1 }":                `3:50: unknown key "port" in seed of service "a", the known keys are: command, path, shell, env, allow_remote`,
		"image: x, data: /a, seed: { command: 3 }":                           `3:45: command of service "a.seed" must be text`,
		"image: x, data: /a, seed: { command: run, shell: bash -c }":         `is a prefix for the commands`,
		"command: run, seed: { command: run }":                               `3:28: seed of service "a" needs an image`,
		"image: x, seed: { command: run }":                                   `3:24: seed of service "a" needs data`,
		"image: x, data: /a, type: task, seed: { command: run }":             `3:46: service "a" is a task, which ends, so it cannot have a seed`,
		`image: x, data: /a, seed: { command: run, env: { A: "${b.url}" } }`: `3:61: variable A of service "a.seed" uses ${b.url}, but no service is named "b"`,
		`image: x, data: /a, seed: { command: run, env: { A: "${a.url}" } }`: `variable A of service "a.seed" uses ${a.url}, but "a" has neither a port nor a remote`,
	} {
		content := "services:\n  # the mistakes are on the next line\n  a: { " + keys + " }\n"
		_, err := workspace.Load(write(t, filepath.Join(realDir(t), "lazydev.yaml"), content))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s gives %v, want %q", keys, err, want)
		}
	}
}
