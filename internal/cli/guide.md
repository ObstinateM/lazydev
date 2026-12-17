# LazyDev, a guide for agents

LazyDev runs the services of a project on this machine, in the background and in
the order of their depends_on. Each service runs locally, uses a deployed instance
(a remote), or is off. The others receive its address through ${name.url}. A
daemon does the work: every command returns, and the services keep running.

## The file

lazydev.yaml, at the root of the project; paths are relative to it. "lazydev init"
writes a commented one, with lazydev.schema.json for editors. "lazydev validate"
checks a file without starting anything and lists every mistake at once, with the
name that was probably meant. "lazydev schema" prints the JSON Schema, with a
description of each key.

A service is a command of this machine:

```yaml
name: shop
services:
  orders:
    path: apps/orders             # where the command runs, this folder by default
    command: pnpm start:dev       # run by sh -c, with the environment of the caller
    port: 3001                    # ready once it answers; it must be free
    env: { LOG_LEVEL: debug }
```

Order, readiness, tasks and restarts:

```yaml
services:
  db: { command: ./scripts/db.sh, port: 5433, infra: true }   # with the images in the UI
  migrate:
    command: pnpm db:migrate
    type: task                    # it ends, and is ready once it succeeds
    depends_on: [db]              # db starts first, and must be ready
  orders:
    command: pnpm start:dev
    port: 3001
    depends_on: [migrate]
    ready: { http: /health, timeout: 60s }    # or log: "listening", or command: ...
    restart: on-failure           # 5 tries, 1 to 16 seconds apart
```

A Docker image, whose data is kept, with a seed that fills new data:

```yaml
services:
  db:
    image: postgres:18
    port: 5433                    # on this machine
    container_port: 5432          # in the container
    env: { POSTGRES_PASSWORD: dev }
    data: /var/lib/postgresql     # kept until "lazydev db reset"
    ready: { command: pg_isready -h localhost }
    seed:                         # runs on this machine, in the folder of path
      command: pnpm db:seed
      path: apps/orders
      env: { DATABASE_URL: "postgres://postgres:dev@localhost:${db.port}/postgres" }
```

Remotes and addresses. ${billing.url}, ${billing.host} and ${billing.port} work in
env and in files, and follow the mode of billing:

```yaml
services:
  billing:
    command: pnpm start:dev
    port: 3002
    remotes: { integration: https://billing.int.example.com }
    mode: integration             # the default mode: local, off or a remote
  orders:
    command: pnpm start:dev
    port: 3001
    env: { BILLING_URL: "${billing.url}" }
```

Files that a tool reads instead of variables. LazyDev writes them before each start
and "lazydev files restore" puts the originals back:

```yaml
services:
  orders: { command: pnpm start:dev, port: 3001 }
  web:
    command: pnpm start
    port: 4200
    files:
      - target: src/environments/environment.development.ts
        template: environment.lazydev.ts.tmpl     # the whole file, with ${orders.url}
      - target: .env
        set: { ORDERS_URL: "${orders.url}" }      # these keys only, the rest stays
      - target: config/local.json
        set: { api.orders: "${orders.url}" }      # a dotted path in JSON or YAML
```

Configs are variants of a service; presets choose modes and configs at once:

```yaml
services:
  orders:
    command: pnpm start:dev
    port: 3001
    env: { LOG_LEVEL: info }
    remotes: { integration: https://orders.int.example.com }
    configs:
      debug: { command: pnpm start:debug, env: { LOG_LEVEL: debug } }
  web: { command: pnpm start, port: 4200, env: { API_URL: "${orders.url}" } }
presets:
  front-only: { orders: integration }
  debug-orders: { orders: { mode: local, config: debug } }
```

Other keys: shell (a prefix such as "mise exec --", for the workspace or one
service), include (other workspace files whose services this one uses; a shared
service runs once for all), on_change: none (a switch leaves the service as it is),
allow_remote: true (a task runs even when what it uses is remote), infra: true or
false (the terminal UI shows the service with the images, or with the apps; a task
is always with the tasks).

## Your own values and secrets

${env.NAME} reads a variable of the terminal that starts the service, in env and
in files only; ${env.NAME:-value} has a default. "secrets" names the variables and
the keys of set whose values must stay hidden:

```yaml
secrets: [API_KEY]
services:
  orders:
    command: pnpm start:dev
    port: 3001
    env:
      API_KEY: dev-key
      DATABASE_URL: "postgres://app:${env.DB_PASSWORD}@localhost:5432/orders"
      REGION: "${env.REGION:-eu}"
```

What comes from ${env.NAME} and what secrets names shows as ******** everywhere:
status, config, render, logs, the screen and every --json. Only "lazydev config
orders --reveal" and "lazydev render orders --reveal" show the values, once. Do
not use --reveal unless the person asks. A start that lacks a variable is refused
before anything starts, with code 3 and the place that reads it. A generated file
that git tracks never receives a secret: the start of that service fails and says
how to take the file out of git.

What belongs to one person goes in lazydev.local.yaml, beside lazydev.yaml (an
included file has its own). It has the same keys, only those that change, laid
over the shared file:

```yaml
# lazydev.local.yaml
services:
  orders:
    port: 3101
    env: { API_KEY: my-own-key }
```

git must ignore it: add *.local.yaml to .gitignore. "lazydev validate" reads it
too, names it in its mistakes, and warns when git does not ignore it.

## Commands

```sh
lazydev up --wait                 # start everything, return once it is ready
lazydev up orders --timeout 2m    # orders and what it needs, waiting 2 minutes at most
lazydev restart orders --wait     # after a change of the file or of the environment
lazydev down                      # stop everything; with names, only those
lazydev status                    # state, mode and address of every service
lazydev logs orders -n 50         # the last lines; also --stderr, --grep, --since, --follow
lazydev mode billing integration --wait    # use the deployed billing; local, off
lazydev config orders debug --wait
lazydev preset front-only --wait
lazydev render orders             # its command, variables and files, without a start
lazydev validate
lazydev ls                        # every workspace of this machine
lazydev down --all                # stop every workspace
```

-f file and -w name choose another workspace than the one of the current folder.

Every command takes --json and then prints one JSON object on the standard output,
and nothing else, also for an error (logs --json prints one per line): {"error": {"code", "message", "hint",
"problems"}}. An action answers {workspace, services, steps, failures, kept,
warnings, error}. Without a terminal there is no colour, no animation and no
question; NO_COLOR is followed too.

Exit codes:

EXIT_CODES

## When something fails

1. "lazydev validate" for the file: file:line:column, the reason, the suggestion.
2. "lazydev up --wait" names the service that failed, why, and its last lines. It
   stops waiting as soon as nothing can make a service ready any more.
3. "lazydev status orders": its state and why, such as what it waits for, or "port
   3001 is already used by process 4242".
4. "lazydev logs orders --stderr -n 50": what it printed. Logs stay after a crash
   and after a restart of the daemon, 20 MB per service, in the logs folder of
   LAZYDEV_HOME, which is ~/.local/state/lazydev by default.
5. "lazydev render orders": the values that it receives, with ******** for the
   secrets.

A service gets the environment of the command that starts it, then env. After a
change of PATH or of a tool version, run "lazydev restart" from the right shell.
Only a start tells whether a port is free or a command works.

## Never without --yes

- "lazydev db reset db --yes" destroys the data of db, for good.
- "lazydev db seed db --yes" runs the seed on data that was seeded already.
- "lazydev files restore orders .env --yes" puts back the original of a file that
  somebody edited since LazyDev wrote it, and keeps a copy of the edited one.

Without --yes they do nothing and end with code 6. db reset and db seed are refused
while another running workspace uses the database.

## Local and remote

A service has the modes local, off and one per remote. "lazydev mode billing
integration" stops the local billing and restarts what uses its address, with the
new one. A remote counts as ready, and what only a remote or off service needs does
not start. A task never runs against something remote unless it has allow_remote:
true; it shows as skipped. The choice is kept for this workspace, also after a
restart of the daemon, and never written in the file. "lazydev mode --default" goes
back to the file.

## Seeds

A seed runs by itself when the data of its database is new: at the first start, and
after "lazydev db reset". It does not run again when its command changes. Until it
ends, the database is seeding: active but not ready, so what depends on it waits,
and "up --wait" too. A seed that fails stops the database, and runs again at the
next start on what it left. "lazydev db seed db --yes" runs it by hand.

## For AGENTS.md or CLAUDE.md

Paste this in the instructions of a project that has a lazydev.yaml:

> This project runs its services with LazyDev. Read `lazydev guide` once. Start
> them with `lazydev up --wait --json` and read the `error` and `failures` of the
> answer; stop them with `lazydev down`. After a change of `lazydev.yaml`, run
> `lazydev validate`, then `lazydev restart <service> --wait`. To find out why a
> service fails: `lazydev status <service>`, then `lazydev logs <service> --stderr
> -n 50`. Never run `lazydev db reset`, a command with `--yes` or `--reveal`
> without asking.
