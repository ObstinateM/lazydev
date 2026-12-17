# Scripts and agents

Everything that the terminal UI does has a command, and every command can answer in JSON. This page has what a script or an AI agent relies on: how to wait, the shape of errors and answers, and the fields of the status and of the logs. The [README](../README.md#drive-it-with-an-ai-agent) shows how an agent starts.

## Contents

- [Wait for the services](#wait-for-the-services)
- [Errors](#errors)
- [Check a file](#check-a-file)
- [Versions](#versions)
- [Status for scripts](#status-for-scripts)
- [Logs for scripts](#logs-for-scripts)

The exit codes are in the [README](../README.md#exit-codes), and in `lazydev --help`.

## Wait for the services

`--wait` makes `up`, `restart`, `db reset`, `mode`, `config` and `preset` end once every service that the command is about is ready: a service whose check passed, a task that succeeded, a database whose seed is done. For a switch, it also waits for the end of all its steps. It ends sooner, with code 4, as soon as one of them can no longer become ready, and gives the reason and the last lines of each one that failed:

```
$ lazydev up --wait
shop  /src/shop/lazydev.yaml

SERVICE   MODE    STATE                    PORT    PID     UPTIME
billing   local   running                  41601   81537   13s
orders    local   failed                   41602   -       -
web       local   running without orders   41603   81539   11s
orders: ended with exit code 1 before it was ready
  | Error: BILLING_URL is required
To read more: lazydev logs orders
```

The table goes to the standard output, the failures and the hint to the standard error.

`--timeout 2m` sets how long to wait, 90 seconds by default, and implies `--wait`. When the time is over, the command ends with code 5, says what each service still waits for, and the services go on starting.


## Errors

With `--json`, every command prints one object on the standard output, and nothing on the standard error, also when it fails: for a wrong flag, a file with mistakes or a daemon that cannot start. An error has one shape everywhere:

```json
{"error": {"code": "invalid_workspace", "message": "1 problem in lazydev.yaml", "hint": "To check it again without starting anything: lazydev validate", "problems": [{"file": "/src/shop/lazydev.yaml", "line": 4, "column": 5, "message": "unknown key \"prot\" in service \"orders\"", "suggestion": "port", "included_by": []}]}}
```

`code` does not change from one version to the next: `wrong_usage`, `workspace_not_found`, `invalid_workspace`, `service_not_found`, `mode_not_found`, `config_not_found`, `preset_not_found`, `ambiguous_name`, `service_failed`, `timeout`, `in_use`, `confirmation_needed`, `already_seeded`, `file_exists`, `file_not_restored`, `daemon_unavailable`, `daemon_stopping`, `bad_request` and `internal`. `hint` says what to do next, when that is known. `problems` comes with `invalid_workspace`, and `suggestion` is the name that was probably meant, or `""`.

`up`, `down`, `restart`, `db reset`, `db seed`, `mode`, `config` and `preset` answer with:

| Field | Meaning |
| --- | --- |
| `workspace` | Its name. |
| `services` | Those that the command is about, each with `name`, `state`, `ready`, `mode`, `config`, `url`, `outdated` and `next`, as in [`status --json`](#status-for-scripts). |
| `steps` | What a switch did, in order, each with `service`, `action` and `reason`. |
| `failures` | Each with `service`, `code`, `message` and `logs`, its last lines without colours. `code` is `failed`, or `not_ready` when the time of `--timeout` was over. |
| `kept` | What was left to other workspaces: `service`, `used_by` and `message`. |
| `warnings` | Texts about what may surprise. |
| `error` | `null` when everything that was asked is done, or an error as above. The exit code says the same. |


## Check a file

`lazydev validate` reads the file, those that it includes and the templates of its files, and reports every mistake at once, with the file, the line, the reason, and the name that was probably meant for a key, a service, a mode, a config or a field of `${...}`. It needs neither the daemon nor Docker. `lazydev validate other.yaml` checks another file, and `lazydev validate -` reads the standard input as if it was the `lazydev.yaml` of the current folder. It reads the [local file](workspace-file.md#your-own-file-and-secrets) beside the file too, and its mistakes name it. A folder that does not exist on this machine, two services with the same port, or a local file that git does not ignore, are warnings: the file may still be right. Whether a command works or a port is free, only a start tells.

`lazydev schema` prints the [JSON Schema](https://json-schema.org) of the format, with a description of every key. It comes from the parser itself. `lazydev init` writes it as `lazydev.schema.json` beside the file, and the first line of the file points to it, so that editors with the YAML language server check and complete the file without a network:

```
# yaml-language-server: $schema=./lazydev.schema.json
```

After an upgrade of LazyDev, `lazydev schema > lazydev.schema.json` updates it.


## Versions

`lazydev version --json` tells which LazyDev runs, and which daemon. It does not start the daemon, so `daemon` is `null` when none runs:

```json
{"version":"v0.3.0","commit":"783d397358e2064d657634e9ae991c2b61157a8e","modified":false,"go":"go1.27.3","platform":"darwin/arm64","daemon":{"version":"v0.2.0","commit":"783d397358e2064d657634e9ae991c2b61157a8e","pid":78760,"order":"older"}}
```

`order` says how the daemon stands to this `lazydev`: `same`, `older`, `newer`, or `other` when one of the two is not a version number, as for a build from a copy with changes. Without a terminal, a command never replaces an older daemon: it says so on the standard error, and goes on with it. With `--json`, it goes on without a word, so that the standard error stays empty. `lazydev daemon restart --yes --json` replaces it, starts again what ran, and answers with the new `daemon`, a list of what was `restarted`, and `error`. Without `--yes`, it does nothing while services run, and ends with code 6.

## Status for scripts

`lazydev status --json` prints one object, and `lazydev ls --json` a list of them in the order of the screen. Fields may be added, but these keep their name and meaning. Every field is always present: `null` or `""` means that there is no value.

| Field | Meaning |
| --- | --- |
| `id`, `name`, `file` | The workspace. The id depends only on the path of the file. |
| `error` | Why the file cannot be used. The rest then describes its last valid version, if there is one. |
| `problems` | The mistakes of `error` one by one, each with its `file`, `line`, `column`, `message` and `included_by`, the places that lead to an included file. |
| `missing` | `true` when the file was moved or deleted. Only the services that still run are left. |
| `personal` | `true` for a file of `~/.config/lazydev`. |
| `opened_at` | When the workspace was last opened, or `null`. |
| `warnings` | A list of texts about what may surprise. |
| `git_warnings` | Which files that LazyDev writes git may put in a commit, one text per service at most. |
| `includes` | The files that it includes, directly or not, each with its `id`, `name` and `file`. |
| `local_files` | The paths of the [local files](workspace-file.md#your-own-file-and-secrets) that complete it. |
| `preset`, `preset_modified` | The name of the preset in force, or `""`, and whether some mode or config differs from it. |
| `default_preset` | The one that the file sets with `preset`, or `""`. |
| `presets` | Those of the file, each with its `name` and its `changes`: what choosing it now would do. |
| `presets[].changes` | A list of services, each with `service`, `from_mode`, `mode`, `from_config`, `config`, and `outdated` as below. `restarts`, `starts`, `stops` and `updates` say what would happen to it, `updates` being for its files alone. `unneeded` tells that it stops because nothing needs it any more, and `keeps` names what would stay `outdated` until you restart it. `also_for` names the other workspaces for which it would restart, and `problem` says why it could not. `stays_for` names the workspaces that keep the service local for now, and `runs_as` the one whose choices its run keeps. `skips` is `task` or `seed` when this one would not run any more. |
| `default_changes` | The same list, for `lazydev preset --default`. |
| `services` | A list, in the order of the file, then of the included ones. |
| `services[].id` | The same in every workspace that shares the service. |
| `services[].name` | The name of the service. |
| `services[].file`, `services[].origin` | The file that defines it, and the name of its workspace. |
| `services[].used_by` | The workspaces that it runs for, each with its `id`, `name` and `file`. Without this one in the list, it only runs for others. |
| `services[].shared_with` | The other known workspaces that have this service, whether they run or not. |
| `services[].started_by` | The workspace whose modes and configs its current run has, or `null`. |
| `services[].type` | `service`, or `task` for a command that ends. |
| `services[].tab` | Where the terminal UI shows it: `apps`, `infra` or `tasks`. More may come: show an unknown one with the apps. |
| `services[].mode`, `services[].default_mode` | `local`, `off` or the name of a remote: the current mode, and the one of the file, with its default preset. |
| `services[].wanted_mode` | The mode that was chosen here. `mode` is `local` instead while the service runs here for another workspace. |
| `services[].modes` | Those that can be chosen, each with its `name` and its `url`. |
| `services[].url` | Where the other services reach it in its current mode. |
| `services[].config`, `services[].default_config` | `default` or the name of a config: the current one, and the one of the file, with its default preset. |
| `services[].configs` | Those that can be chosen, each with its `name` and its `changes`: the names of the variables and of the other keys that it sets. |
| `services[].outdated` | What changed since its start: names of variables, targets of `files`, or `command`, `path`, `port`, `shell`, `image`, `container_port`, `data`, `depends_on`, `ready` and `mode`. |
| `services[].differs` | The same for what it has because another workspace started it with other choices. |
| `services[].next` | What the switch under way will do: `restart`, `update` for the files alone, `stop`, or `""`. |
| `services[].on_change` | `restart` when a switch restarts the service for what is outdated, `none` when that is left to you. |
| `services[].skipped` | Why a task does not run in the current modes. Empty unless its state is `skipped`. |
| `services[].state` | One of the states below. More may come. |
| `services[].ready` | `true` when the services that need this one may start. |
| `services[].not_ready` | Why a `starting` service is not ready yet. |
| `services[].depends_on` | Names, as in the file. |
| `services[].missing` | The services that it needs and that are not ready now: what a `waiting` service waits for, what a `running` one lost. |
| `services[].pid` | The process that leads the service, or `null`. Always `null` for an image. |
| `services[].port` | The declared port, or `null`. It is `null` when the service is remote or `off`. |
| `services[].command`, `services[].path` | What runs, and the absolute folder it runs in. For an image, what replaces its command, and `""`. |
| `services[].image` | The Docker image, or `""` for a command of this machine. |
| `services[].container` | The name of the container while it runs, or `""`. |
| `services[].data` | The folders of the container that are kept. |
| `services[].seed` | The command that fills a new database, or `null`. An object with `command`, `path`, `done`, `skipped` and `error`. `done` is `null` when the database does not run. `skipped` says why the seed did not run by itself, and `error` why the last one failed. |
| `services[].files` | The files that LazyDev writes before the start, without their values. |
| `services[].files[].target`, `services[].files[].path` | As in the file, and absolute. |
| `services[].files[].source` | `template`, `content` or `set`, or `original` when only another config writes it and the next start puts the original back. |
| `services[].files[].state` | `untouched`: nothing from LazyDev is in it. `generated`: it is as LazyDev wrote it. `edited`: somebody changed it since. `deleted`: somebody removed it. |
| `services[].files[].git` | `tracked`, `ignored`, `untracked` for a file that git shows as new, `hidden` when git was told not to look at its changes, or `""`. |
| `services[].started_at`, `services[].stopped_at` | RFC 3339 dates, or `null`. |
| `services[].exit_code` | The code of the last run that ended, or `null`. It is 128+n after signal n. |
| `services[].error` | Why the service failed, or could not be stopped. Empty when the exit code says it all. |
| `services[].restarts` | How many times it started again by itself since you started it. |
| `services[].restart_at` | When the next automatic restart comes, or `null`. |

| State | Meaning |
| --- | --- |
| `stopped` | It never ran, or was stopped on request. |
| `waiting` | It starts once what it needs is ready. |
| `starting` | It was started, and is not ready yet. |
| `seeding` | The database runs, and its seed fills it. |
| `running` | It runs and is ready. A task is `running` until it ends. |
| `restarting` | It failed, and starts again at `restart_at`. |
| `stopping` | Some of its processes are still ending. |
| `done` | The task succeeded. |
| `exited` | It ended by itself with code 0, and is not a task. |
| `failed` | It ended with another code or before it was ready, or it could not start. |
| `remote` | It is not on this machine, and the others use its `url`. |
| `off` | Its mode is `off`, so nothing runs. |
| `skipped` | The task does not run, because it would use something remote. What needs it starts without it. |

The values are not there. `lazydev config orders --json` has them, with `********` for the secrets unless you add `--reveal`. `lazydev config --help` describes its fields.

## Logs for scripts

`lazydev logs --json` prints one object per line, with the same promise: fields may be added, these keep their name and meaning, and every field is always present.

```json
{"seq":42,"time":"2026-12-16T22:15:11.277161+01:00","service":"mailer","run":40,"source":"service","type":"output","stream":"stderr","text":"no SMTP server","cut":false,"unfinished":false}
```

| Field | Meaning |
| --- | --- |
| `seq` | A number that grows with each line, whatever the service. It gives the order of arrival, also after a restart of the daemon. |
| `time` | When the line arrived, an RFC 3339 date. |
| `service` | The name of the service. |
| `run` | The same number for all the lines of one run: the `seq` of the line that marks its start. |
| `source` | What printed the line. `service` is the service itself or its container, `seed` the command that fills a database, and more may come. |
| `type` | `output` for a line of the service, `start` and `end` for the marks around a run. |
| `stream` | `stdout` or `stderr`, and `""` for the marks. |
| `text` | The line without its colours. For `end`, how the run ended. |
| `cut` | `true` when a very long line goes on in the next object of the same run and stream. |
| `unfinished` | `true` for a last line that has no end yet, such as a question that waits for an answer. Its `seq` is 0. With `--follow`, the line comes once it has an end. |
