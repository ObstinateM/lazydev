# LazyDev

Run your microservices on your dev machine, and choose service by service whether each one runs locally or points at a deployed environment.

LazyDev is under construction. Today it starts and stops the services of one workspace file in the background. The terminal UI, the logs, the start order and the switch to a deployed environment come next.

## Try it

It needs Go 1.27, on macOS or Linux.

```sh
go build ./cmd/lazydev
```

Describe the services in a `lazydev.yaml`, usually at the root of the repository:

```yaml
name: shop
services:
  orders:
    path: apps/orders        # relative to this file, its folder by default
    command: pnpm start:dev  # runs through sh -c
    port: 3001               # must be free before the start
    env: { LOG_LEVEL: info }
```

Then, from that folder or any folder below it:

```sh
lazydev up                 # start everything and give the terminal back
lazydev status             # see what runs
lazydev restart orders     # act on some services only
lazydev down               # stop everything
lazydev daemon stop        # stop the services of every workspace, and the daemon
```

`lazydev -f any-name.yaml` uses another file, and `lazydev -w shop` uses `~/.config/lazydev/shop.yaml`.

## Variables and tool versions

A service gets the environment of the terminal that starts it. After a change of `PATH` or of a variable, `lazydev restart` in that terminal is enough. What `env` sets in the file wins. Only `COLUMNS`, `LINES` and the names that begin with `LAZYDEV_` are left out, because they describe the terminal and LazyDev itself.

When the version of a tool depends on the folder, as with mise or direnv, say how to get it with `shell`. It is a prefix for the commands:

```yaml
name: shop
shell: mise exec --        # for every service
services:
  orders:
    path: apps/orders      # its mise.toml asks for Node 24
    command: pnpm install && pnpm start:dev
  legacy:
    path: apps/legacy      # its mise.toml asks for Node 18
    command: node server.js
  mailer:
    command: ./mailer
    shell: ""              # wins over the workspace, here with no prefix
```

The whole command runs inside the prefix, in the folder of the service. The prefix comes last, so a variable that `mise.toml` or `.envrc` sets replaces the one of `env`. For a tool that only the startup files of your shell provide, write `shell: zsh -lc '"$@"' sh`.

## How it works

The first command starts a daemon, one per user, which owns the services. They keep running when the terminal closes. Stopping a service stops every process that it started: first with SIGTERM, then by force after 10 seconds. If the daemon crashes, the next command starts a new one, which stops the processes left behind.

The daemon listens on a Unix socket that only you can open, never on a TCP port. The socket, the state and the logs live in `~/.local/state/lazydev`. Set `LAZYDEV_HOME` to move them, for example to run a second and separate LazyDev. The environment of your terminal is not written there: the daemon keeps it in memory. Until `lazydev logs` exists, the output of the last run of each service is in the `logs` folder there.

## Status for scripts

`lazydev status --json` prints one object. Fields may be added, but these keep their name and meaning. Every field is always present: `null` or `""` means that there is no value.

| Field | Meaning |
| --- | --- |
| `id`, `name`, `file` | The workspace. The id depends only on the path of the file. |
| `error` | Why the edited file is invalid. The rest then describes its last valid version. |
| `services` | A list, in the order of the file. |
| `services[].name` | The name of the service. |
| `services[].state` | `stopped`, `starting`, `running`, `stopping`, `exited` (ended by itself with code 0) or `failed` (ended with another code, or could not start). More states may come. |
| `services[].pid` | The process that leads the service, or `null`. |
| `services[].port` | The declared port, or `null`. |
| `services[].command`, `services[].path` | What runs, and the absolute folder it runs in. |
| `services[].started_at`, `services[].stopped_at` | RFC 3339 dates, or `null`. |
| `services[].exit_code` | The code of the last run that ended, or `null`. It is 128+n after signal n. |
| `services[].error` | Why the last start or stop failed. |

Commands end with code 0 when everything that was asked is done, and 1 otherwise. Errors go to the standard error.

## License

MIT
