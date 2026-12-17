# LazyDev

Run the microservices of a project on your machine, and choose for each one whether it runs here, uses a deployed environment, or is off. The others follow: LazyDev gives them the right address, in their variables or in the config files that they read, and restarts only those that need it.

![The terminal UI of LazyDev: billing goes to the integration environment, orders restarts with its new address, and the other services keep running](docs/demo/demo.gif)

Say that you work on `web` and `orders`, and that `billing` is not your concern today. It can run in the integration environment, and `orders` then gets its address there:

```
$ lazydev mode billing integration --wait
...
orders: restarted, for BILLING_URL, .env
billing: stopped, because it is remote (integration) now
```

- A daemon starts the services in the background, in the order of their `depends_on`, waits until each one is ready, and keeps their logs.
- A terminal UI in the style of LazyGit, and a command for each of its actions.
- Databases in Docker, whose data stays until you ask for its removal, with a seed for new data.
- Made to be driven by an AI agent too: `lazydev guide`, `lazydev validate` and `lazydev up --wait` tell it what it needs, and every command answers in JSON.

It runs on macOS and Linux, and on Windows through WSL.

## Contents

- [Install](#install)
- [A running stack in five minutes](#a-running-stack-in-five-minutes)
- [Drive it with an AI agent](#drive-it-with-an-ai-agent)
- [Commands](#commands)
- [Terminal UI](#terminal-ui)
- [Exit codes](#exit-codes)
- [How it works](#how-it-works)
- [Compared with corgi and process-compose](#compared-with-corgi-and-process-compose)
- [Reference](#reference)

## Install

LazyDev is one program, `lazydev`, for macOS and Linux, on arm64 and amd64. Windows works through [WSL](https://learn.microsoft.com/windows/wsl/) only: install the Linux version inside it.

**From a release.** Each release has one archive per system, and a file of checksums:

```sh
curl -fsSLO https://github.com/ObstinateM/lazydev/releases/latest/download/lazydev_darwin_arm64.tar.gz
curl -fsSLO https://github.com/ObstinateM/lazydev/releases/latest/download/checksums.txt
shasum -a 256 --check --ignore-missing checksums.txt
tar -xzf lazydev_darwin_arm64.tar.gz lazydev
mv lazydev ~/.local/bin/      # or any other folder of your PATH
```

Choose `darwin` for macOS or `linux`, then `arm64` or `amd64`: `uname -sm` tells which. On Linux, `sha256sum --check --ignore-missing checksums.txt` checks the archive. The [GitHub CLI](https://cli.github.com) downloads the same files: `gh release download --repo ObstinateM/lazydev --pattern lazydev_darwin_arm64.tar.gz --pattern checksums.txt`.

**macOS.** The program is not signed by Apple yet, which is planned. When a browser downloaded it, macOS refuses to open it, because the developer "cannot be verified". Take the mark of the download away, once:

```sh
xattr -d com.apple.quarantine ~/.local/bin/lazydev
```

`gh` and `curl` do not put this mark, so what they download runs at once.

**With Go 1.27.** `go install` builds it from the source:

```sh
go install github.com/ObstinateM/lazydev/cmd/lazydev@latest
```

`lazydev version` prints the version and the commit of the program, and the version of the daemon.

### Update

Replace the program. The daemon that runs in the background keeps its version until it stops, so the next command compares it with its own:

- When nothing runs, it replaces the daemon at once.
- When services run, it asks first. They stop, then start again with the variables of your terminal. If you say no, the next commands only remind you, in one line.
- In a script, which has no terminal, it never replaces the daemon: it says so on the standard error, and goes on with the old one. With `--json` it says nothing, and `lazydev version --json` tells. `lazydev daemon restart --yes` replaces it.
- A daemon newer than the command stays: an older `lazydev` is probably first in your PATH.

The terminal UI asks the same question in a window. `lazydev daemon restart` does it any time.

### Shell completion

LazyDev completes its commands, and the names of the services, modes, configs and presets of the workspace of the current folder. Add the line of your shell to its startup file:

```sh
source <(lazydev completion bash)   # ~/.bashrc, with the bash-completion package
source <(lazydev completion zsh)    # ~/.zshrc, after compinit
lazydev completion fish | source    # ~/.config/fish/config.fish
```

A completion reads the workspace file itself, and never starts the daemon. `lazydev completion zsh --help` shows how to write the script to a file instead.

## A running stack in five minutes

### Two services and a switch

This needs nothing but `python3`, whose small web server stands for your services. In an empty folder, write this `lazydev.yaml`:

```yaml
name: hello
services:
  api:
    command: python3 -m http.server --bind 127.0.0.1 41801
    port: 41801
    remotes:
      staging: https://api.staging.example.com
  web:
    command: python3 -m http.server --bind 127.0.0.1 41802
    port: 41802
    depends_on: [api]
    env:
      API_URL: "${api.url}"
```

Then, in that folder:

```
$ lazydev validate
lazydev.yaml is valid. Workspace hello, services: api, web

$ lazydev up --wait
hello  /private/tmp/hello-18/lazydev.yaml

SERVICE   MODE    STATE     PORT    PID     UPTIME
api       local   running   41801   76124   0s
web       local   running   41802   76125   0s

$ lazydev render web
command: python3 -m http.server --bind 127.0.0.1 41802
API_URL=http://localhost:41801
```

`web` gets the address of `api` through `${api.url}`. Now send `api` to its staging environment:

```
$ lazydev mode api staging --wait
hello  /private/tmp/hello-18/lazydev.yaml

SERVICE   MODE      STATE     PORT    PID     UPTIME
api       staging   remote    -       -       -
web       local     running   41802   76129   0s

web: restarted, for API_URL
api: stopped, because it is remote (staging) now

$ lazydev render web
command: python3 -m http.server --bind 127.0.0.1 41802
API_URL=https://api.staging.example.com
```

`lazydev` alone opens the terminal UI, where `m` does the same. `lazydev mode api --default` brings `api` back, and `lazydev down` stops everything. The services run in the background until then, also when the terminal closes.

### Your own project

At the root of the project:

```sh
lazydev init        # writes a commented lazydev.yaml, and lazydev.schema.json for editors
lazydev guide       # the format, with an example of each feature
lazydev validate    # every mistake at once, with the line and the name that was meant
lazydev up --wait   # starts everything, and ends once it is ready or something failed
```

Replace the example service of `lazydev.yaml` with yours: the folder, the command and the port of each one, then what it needs in `depends_on`, and the addresses of the others as `${name.url}`. [The workspace file](docs/workspace-file.md) describes every key.

### The demo

[examples/shop](examples/shop/README.md) is a small shop: an Angular page, three Node.js services, Postgres with a seed, and a fake integration environment. Its README goes through modes, configs, presets and the data of the database in a few steps. It needs Node.js and Docker:

```sh
cd examples/shop
npm ci
lazydev up --wait --timeout 5m
```

## Drive it with an AI agent

An agent can do everything with the command line alone. `lazydev guide` prints a guide for it: the format with an example of each feature, the usual commands, and how to find out why a service fails. It ends with a paragraph to paste in the `AGENTS.md` or `CLAUDE.md` of a project:

> This project runs its services with LazyDev. Read `lazydev guide` once. Start
> them with `lazydev up --wait --json` and read the `error` and `failures` of the
> answer; stop them with `lazydev down`. After a change of `lazydev.yaml`, run
> `lazydev validate`, then `lazydev restart <service> --wait`. To find out why a
> service fails: `lazydev status <service>`, then `lazydev logs <service> --stderr
> -n 50`. Never run `lazydev db reset`, a command with `--yes` or `--reveal`
> without asking.

What makes it work for an agent:

- `lazydev validate` lists every mistake of the file at once, with its line and the name that was probably meant. It needs neither the daemon nor Docker.
- `lazydev up --wait` returns once everything is ready, or as soon as a service fails, with the reason and its last lines. `--timeout 2m` sets the limit.
- `lazydev render orders` shows the command, the variables and the files that a service would receive, without a start. Secrets show as `********`.
- With `--json`, every command prints one JSON object, also for an error, and an error has one shape everywhere. The [exit codes](#exit-codes) tell what happened without reading a message.
- Without a terminal, there is no colour, no animation and no question.

[Scripts and agents](docs/scripts-and-agents.md) has the shape of each answer and the fields of `status --json` and `logs --json`.

## Commands

A command uses the `lazydev.yaml` of the current folder or of the closest parent. `-f file` uses another file, and `-w name` a workspace of `lazydev ls` from any folder. Every command takes `--json`, and `--help` describes it.

| Command | What it does |
| --- | --- |
| `lazydev` | Open the terminal UI. |
| `lazydev up [service...]` | Start services and what they need, all of them by default. `--wait` waits until they are ready, `--preset name` chooses a preset first. |
| `lazydev down [service...]` | Stop services, all of them by default. `--all` stops every workspace. |
| `lazydev restart [service...]` | Stop then start services, all of them by default. |
| `lazydev status [service...]` | Their state, mode, port and process, and why one is not ready. |
| `lazydev logs [service...]` | What they printed, also after a crash: `--follow`, `-n 50`, `--since 10m`, `--stderr`, `--grep text`. |
| `lazydev mode [service] [mode]` | Show the modes, or choose where a service runs: `local`, `off` or a remote. |
| `lazydev config [service] [config]` | Show what a service receives, or choose one of its configs. |
| `lazydev preset [name]` | Show the presets, or choose the mode and the config of every service at once. |
| `lazydev render service` | Print what a service would receive, without starting it. |
| `lazydev files`, `files restore` | The files that LazyDev writes in your projects, and their originals. |
| `lazydev db ls`, `db reset`, `db seed` | The data of the databases in Docker. |
| `lazydev ls`, `forget` | Every workspace of this machine, and take one out of the list. |
| `lazydev init`, `validate`, `schema`, `guide` | Write a first file, check one, print its JSON Schema, print the guide. |
| `lazydev daemon status`, `stop`, `restart` | The background process that owns the services. |
| `lazydev version` | The version of `lazydev` and of the daemon. |
| `lazydev completion bash`, `zsh`, `fish` | The [completion](#shell-completion) script of a shell. |

### Every action of the terminal UI has its command

| In the terminal UI | On the command line |
| --- | --- |
| `space` on a service | `lazydev up orders`, `lazydev down orders` |
| `space` on a workspace | `lazydev -w shop up`, `lazydev -w shop down` |
| `s`, `S` with marks on orders, web and billing | `lazydev up orders web billing`, `lazydev down orders web billing` |
| `a`, `A` | `lazydev up`, `lazydev down` |
| `r`, `R` | `lazydev restart orders`, `lazydev restart` |
| `m` | `lazydev mode orders`, then `lazydev mode orders integration` |
| `c` | `lazydev config orders`, then `lazydev config orders debug` |
| `p` | `lazydev preset`, then `lazydev preset front-only` |
| `D` in the Infra tab | `lazydev db reset orders-db --yes` |
| `S` in the Workspaces panel | `lazydev down --all` |
| `d` in the Workspaces panel | `lazydev -w shop forget` |
| `enter` on a workspace, `ctrl+r` | `lazydev -w shop status`, `lazydev ls` |
| `e` | the `file` of `lazydev status --json`, in any editor |
| Info tab | `lazydev status orders` |
| Logs tab | `lazydev logs orders --follow` |
| `/`, `n`, `N` in the logs | `lazydev logs orders --grep text` |
| Config tab | `lazydev config orders`, and `lazydev render orders` for the final values |
| `v` in the Config tab | `lazydev config orders --reveal`, `lazydev render orders --reveal` |
| Files of the Config tab | `lazydev files`, `lazydev files restore orders` |

## Terminal UI

`lazydev` opens it. `?` lists the keys of the focused panel, and the bottom line shows the main ones. The keys that LazyGit also has do the same thing here.

| Key | Action |
| --- | --- |
| `space` | Start or stop the selected service, or the whole workspace on its row and on `All`. With marks, start them when one of them is stopped, and stop them otherwise: the bottom line says which |
| `r`, `R` | Restart the selected service, or the marked ones, or the whole workspace |
| `x` | Mark or unmark the selected service. Mark as many as you want, in every tab. Another workspace forgets them |
| `esc` | In the list of the services, clear the marks |
| `s`, `S` | Start or stop the marked services, or the selected one when none is marked, with what they need |
| `a`, `A` | Start or stop every service of the workspace, from any panel |
| `m` | Choose where the selected service runs, or go back to the modes of the file. The menu says what would start, restart and stop |
| `c` | The same for the config of the selected service |
| `p` | The same with a preset for the whole workspace |
| `v` | In the Config tab, show the [secrets](docs/workspace-file.md#what-is-hidden), or hide them again |
| `D` | In the Infra tab, destroy the data of the selected database, after a confirmation |
| `e` | Edit the workspace file in `$EDITOR`, or the included file that defines the selected service, or the file that has a mistake |
| `ctrl+r` | Go to a recent workspace. Type to filter by name, state or path |
| `d` | In Workspaces, remove the selected one from the list. Its file and its data stay |
| `S` | In Workspaces, stop the services of every workspace |
| `1` `2`, `0` | Go to Workspaces or Services, or to the main panel |
| `h` `l`, left and right, `tab` | Previous or next panel |
| `j` `k`, up and down | Move or scroll |
| `[` `]` | Previous or next tab of the focused panel: Apps, Infra and Tasks in Services, Logs, Config and Info in the main panel and from Workspaces |
| `enter`, `esc` | Go into the selected row, come back |
| `+` `_` | Enlarge the focused panel, or make it smaller |
| `enter` or `+` in the main panel | Give it the whole screen, see [All the logs](docs/terminal-ui.md#all-the-logs) |
| `/`, then `n` `N` | Search the logs, go to the next or the previous match |
| `?`, `q` | Show the keys, quit |

| Symbol | State |
| --- | --- |
| `●` | running |
| `◌` | waiting for what it needs, whose names are shown |
| `◔` `◕` | starting, stopping |
| `◎` | seeding: the database runs, and its seed fills it |
| `△` | failed, and starts again after the delay that is shown |
| `○` | stopped |
| `✓` | ended with code 0 |
| `✗` | failed, with its exit code when it has one |
| `◇` | remote: the mode says where |
| `–` | off |
| `»` | a task that is skipped, because it would use something remote |
| `▌` | before the name: marked with `x` |

Quitting leaves the services running, and the next `lazydev` shows them again. [The terminal UI and the logs](docs/terminal-ui.md) describes the panels, the logs of a whole workspace and the search.

## Exit codes

A script can act on the code without reading a message. `lazydev --help` has the same list.

| Code | Meaning |
| --- | --- |
| 0 | Done. Without `--wait`, `up`, `restart`, `mode`, `config` and `preset` also end with 0 while services are still starting: look at `ready` and `next`, or use `--wait`. |
| 1 | LazyDev itself failed, such as a daemon that cannot start. |
| 2 | A wrong command, flag or name. Nothing was done. |
| 3 | The workspace file is missing or has mistakes, or a `${env.NAME}` that it reads is not set. Nothing was started. |
| 4 | A service failed, or could not start or stop. |
| 5 | The time of `--timeout` is over. The services go on starting. |
| 6 | Refused, because something would be lost, or because another workspace uses the service. The hint says how to insist. |

Without `--json`, errors go to the standard error, followed by a hint when there is something to do. With `--json`, they go to the standard output in the shape of [errors](docs/scripts-and-agents.md#errors).

## How it works

The first command starts a daemon, one per user, which owns the services. They keep running when the terminal closes. Stopping a service stops every process that it started: first with SIGTERM, then by force after 10 seconds. If the daemon crashes, the next command starts a new one, which stops the processes and the containers left behind.

The daemon listens on a Unix socket that only you can open, never on a TCP port. The socket, the state, the list of recent workspaces, the originals of the [files](docs/workspace-file.md#config-files) that LazyDev changed and the logs live in `~/.local/state/lazydev`. Set `LAZYDEV_HOME` to move them, for example to run a second and separate LazyDev. The environment of your terminal is not written there: the daemon keeps it in memory. What the services print is written there, in the `logs` folder. The daemon has a log of its own, `daemon.log`, limited to 1 MB plus the 1 MB before it in `daemon.log.1`. Only you can read this folder and each file in it: the daemon checks it at every start, also for the files of an older version.

A service gets the environment of the terminal that starts it, then the `env` of the file. After a change of `PATH` or of a tool version, `lazydev restart` from that terminal is enough. See [Variables and tool versions](docs/workspace-file.md#variables-and-tool-versions) for mise and direnv.

When a workspace file is deleted or moved, what LazyDev kept for it stays a while, in case it comes back. When the daemon starts, it removes the logs and the [choices](docs/workspace-file.md#local-or-remote) of a workspace whose file is gone and that nobody used for 30 days: nobody opened it, and none of its services printed anything. `daemon.log` names each one. It never removes the data of a database: `lazydev db ls` shows the volumes whose file is gone, with the command that removes them.

## Compared with corgi and process-compose

Two tools come close. This comparison was checked on 2026-12-17 against the README and the docs of [corgi](https://github.com/Andriiklymiuk/corgi) 2.78.2 and [process-compose](https://github.com/F1bonacc1/process-compose) 1.124.0. An issue is welcome when it is out of date.

| | LazyDev | corgi | process-compose |
| --- | --- | --- | --- |
| File | `lazydev.yaml` | `corgi-compose.yml` | `process-compose.yaml` |
| Each service runs locally or uses a deployed environment | Yes, chosen per service at any time, also while the others run. The others get the new address and restart if they need to. | Per run: an env tier is a folder of `.env` files that you write for each service, and `--services` limits what runs locally. | No |
| Where the addresses go | Variables, `.env`, JSON and YAML keys, or whole files from a template. The originals are kept. | `.env` files that it writes for each service | Variables, with `envsubst`, and `.env` files that it reads |
| Databases | Any image in Docker, with kept data and a seed command | 38 drivers in Docker, with seed, snapshot and restore | Not built in: a process can run `docker` |
| In the background | One daemon per user on a Unix socket, for every workspace | Detached processes and a state file per project. A separate daemon serves its agents and apps. | A server with a REST API, on TCP port 8080 by default or on a Unix socket. Detached mode with `-D`. |
| Terminal UI | In the style of LazyGit, with every action | Status views, such as `corgi status -w` | A full terminal UI |
| Readiness | Port, HTTP, a log line or a command | Health checks, which `corgi status --ready` waits for | Readiness and liveness probes, by HTTP or command |
| For an AI agent | `lazydev guide`, `validate`, `up --wait`, JSON and exit codes | JSON, exit codes, a Claude Code plugin, agents that turn a ticket into draft pull requests, an MCP server | An MCP server, the REST API |
| Several projects | A workspace can include others. A shared service runs once for all. | One file per project, which can clone several repositories | Merged configuration files, namespaces |
| Also | Config files written for tools that do not read variables | Clones repositories, runs feature branches across them, tunnels, apps for phone and desktop | Scheduled processes, replicas, restart on file changes |
| Systems | macOS, Linux, Windows through WSL | macOS, Linux, Windows | macOS, Linux, Windows |

In short: process-compose is a general and mature process runner, the better choice when you do not need Docker or deployed environments. corgi covers more ground around the code itself: repositories, branches, databases with snapshots, and agents that work on tickets. LazyDev does less, and focuses on one thing: moving each service between your machine and a deployed environment while you work, with the other services and their config files kept right.

## Reference

- [The workspace file](docs/workspace-file.md): every key, the start order, modes and remotes, config files, configs, presets, the switch while services run, your own file and secrets, shared services, databases in Docker.
- [The terminal UI and the logs](docs/terminal-ui.md): the panels, the logs of a whole workspace, the search, what LazyDev keeps of the logs.
- [Scripts and agents](docs/scripts-and-agents.md): waiting, the shape of errors and answers, the fields of `status --json` and `logs --json`.
- [examples/shop](examples/shop/README.md): a demo to follow step by step.

## License

MIT
