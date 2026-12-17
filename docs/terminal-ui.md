# The terminal UI and the logs

`lazydev` opens a terminal UI in the style of LazyGit. The [README](../README.md#terminal-ui) has its keys and the symbols of the states. This page has the rest: the panels, the logs of a whole workspace, and the logs themselves, which `lazydev logs` prints too.

## Contents

- [Panels and rows](#panels-and-rows)
- [Marks](#marks)
- [All the logs](#all-the-logs)
- [Logs](#logs)

## Panels and rows

The Services panel has three tabs, as the panels of LazyGit have: `Apps` for the services that run a command, `Infra` for the Docker images and the commands with [`infra: true`](workspace-file.md#apps-infra-and-tasks), and `Tasks` for the services with `type: task`. `[` and `]` switch them while the panel has the focus, and a click on a name does too. Each tab keeps its own selection. The name of a tab that is not shown says when some of its services failed, as `Tasks ✗2`, so that nothing fails out of sight. Going into a workspace with `enter` shows a tab that has services.

In the main panel, and from Workspaces, `[` and `]` switch Logs, Config and Info. From Services, go to the main panel first with `0` or `enter`, or click on the name of the tab: the main panel keeps that tab when you come back to the list.

The services of an included file come under its name, in each tab, and the Info tab has its path. `for billing` means that a service only runs for that workspace: `space` then uses it here too. `as in billing` means that it runs with the choices of that workspace.

In a project, its workspace is selected. Elsewhere, what runs comes first. Moving in Workspaces shows the services of each one and starts nothing. When only some services of a workspace run, `space` stops them, and the bottom line says so: `lazydev up` or `R` gets them all running. The rows keep their place while you move in the list, and take their order again when you leave it.

The mouse selects, scrolls and changes tab. The smallest terminal is 50 columns by 12 lines.

The rows of Services show the mode of each service, and `outdated` when a restart would give it something new. `restarts soon`, `new files soon` and `stops soon` announce what the [switch](workspace-file.md#switch-while-everything-runs) under way will do. In a narrow panel, `local` is the first thing to go. A config that is not the one of the file comes after the mode, as `+debug`. The Config tab has the variables that the service receives from the file, with their final value, and the [files](workspace-file.md#config-files) that LazyDev writes for it. For a service with configs, it also has the other keys that a config can change, and says which config gives each value. Secrets are hidden, and `v` shows them until you look at something else.

The logs follow new lines. When you scroll up, they stay still and the bottom border says `Paused`. They follow again once you are back at the end, and `>` goes there at once. Older lines load as you go up, and `<` goes to the first one. Long lines wrap.

Quitting leaves the services running, and the next `lazydev` shows them again. When the daemon was stopped with `lazydev daemon stop`, the UI asks before it starts another one. After a crash it starts one by itself and says so.

## Marks

To start three services out of twenty, mark them with `x`, in every tab of Services, then press `s`. They start with one request, as with `lazydev up web orders search`: what they need starts once and in order, and nothing else does. `S` stops them, `r` restarts them, and `space` starts them when one of them is stopped, and stops them otherwise. The bottom line counts the marks and says what `space` will do. A marked row has `▌` before its state.

The marks stay while you move, go to another tab or panel, and after they served. `esc` in the list clears them, and they go when you select another workspace. Without marks, `s` and `S` act on the selected row. `a` and `A` start and stop the whole workspace from any panel, as `lazydev up` and `lazydev down` do.

## All the logs

The first row of the Apps tab is `All`. Its logs are those of every service of the workspace, whatever its tab, in the order in which the lines arrived. The other keys then act on the whole workspace: `space` starts or stops it, and the bottom line says which, `r` restarts it. `m` and `c` do nothing there, because each service has its own mode and config. The Info tab lists the state of every service.

**Full screen.** `enter` on the logs, or `+`, gives them the whole screen. Left and right go to the previous and the next service, from `All` through every tab, and the top border shows the one that you read. `esc` comes back to the same lines.

**Search.** `/` asks for a text, and looks for it in all the logs that LazyDev keeps for this row, not only in what the screen has loaded. It begins with the last match, or when the logs are paused, with the last one up to where you are. `n` goes to the next one, `N` to the previous one, and after the last comes the first. The bottom line has the number of the match and the total, which grows as lines arrive. The text is taken as it is, without any special character. Capital letters only count when you type one. The logs stay still while you go through the matches, `>` follows them again, and `esc` ends the search.

## Logs

The Logs tab of the terminal UI shows the selected service live, or all of them together, and `lazydev logs` prints the same lines:

```sh
lazydev logs                              # every service and database, in the order of arrival
lazydev logs orders                       # the last 200 lines of one
lazydev logs orders billing --follow      # two services together
lazydev logs orders --tail 50             # or --tail all
lazydev logs orders --since 10m           # or a date such as 2026-12-31T08:00:00Z
lazydev logs orders --stderr -n 50        # what it wrote on its standard error, with the start and end of each run
lazydev logs --grep timeout               # the lines with this text, as the search of the terminal UI finds them
```

A service does not have to run: the logs of its earlier runs stay, also after the daemon restarts. A line marks the start of each run, and another one its end with the exit code.

**Names.** When the lines come from several services, each one begins with the name of its service:

```
orders    | GET /orders 200 in 12 ms
billing   | invoice 1042 sent
orders-db | checkpoint complete
```

Each name has a colour, which is the same in the terminal UI and in `lazydev logs`, today and on the machine of your colleagues. It depends on the name and on the order of the file that defines the service, so a service that you add at the end changes no other colour, and an included file changes none of yours. Two names may share a colour when they come from different files, or from the ninth service of a file on. A name that is too long for the screen loses its middle, and two names never look the same. In a file or a pipe, the names are whole.

**What is kept.** LazyDev keeps 20 MB for each service, on disk and not in memory. When they are full, the oldest 2 MB go. A line of more than 64 KB is cut into several.

**Colours.** Services write to a pipe, not to a terminal, and most tools then turn their colours off. So LazyDev sets `FORCE_COLOR=1` and `CLICOLOR_FORCE=1`, which most tools of Node.js and many others follow. It sets neither as soon as your terminal or `env` has `NO_COLOR`, `FORCE_COLOR`, `CLICOLOR_FORCE` or `CLICOLOR=0`. To turn the colours of one service off, write `env: { NO_COLOR: 1 }`. Some tools have a variable of their own, such as `CARGO_TERM_COLOR: always` or `SPRING_OUTPUT_ANSI_ENABLED: always`. LazyDev also sets `PYTHONUNBUFFERED=1`, unless you did, because Python otherwise keeps its lines for a while. A Docker image gets none of these variables.

**Secrets.** Those that LazyDev knows show as `********`, also on the disk, with [some limits](workspace-file.md#what-is-hidden).

**Control sequences.** Colours and styles stay. Everything else that acts on a terminal is taken out: cursor moves, screen clears, window titles, links. A progress bar that rewrites its line leaves its last state only. `lazydev logs` prints colours on a terminal, and plain text to a file or a pipe.
