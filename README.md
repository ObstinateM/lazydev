# LazyDev

Run your microservices on your dev machine, and choose service by service whether each one runs locally or points at a deployed environment.

LazyDev is under construction. Today it starts and stops the services of your workspaces in the background and in the right order, gives each one the address of the others, local or deployed, and keeps their logs in one place. It also runs databases in Docker. You drive it from a terminal UI in the style of LazyGit or from the command line.

## Try it

It needs Go 1.27, on macOS or Linux.

```sh
go build ./cmd/lazydev
```

Describe the services in a `lazydev.yaml`, usually at the root of the repository. `lazydev init` writes a commented one to start from, and `lazydev guide` explains the format with an example of each feature:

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
lazydev                    # open the terminal UI
lazydev up                 # start everything and give the terminal back
lazydev status             # see what runs
lazydev logs orders        # read what it prints, also after a crash
lazydev logs --follow      # follow all of them together
lazydev restart orders     # act on some services only
lazydev down               # stop everything
lazydev ls                 # list the workspaces, see below
```

For a small project with an Angular page, three Node.js services, Postgres and a fake integration environment, follow [examples/shop](examples/shop/README.md).

## Several workspaces

A workspace is one of these files. LazyDev lists them all, in the terminal UI and with `lazydev ls`:

- those that have something running, first;
- the last 20 that you opened, the most recent first. Every command opens its workspace, even `status`;
- those in `~/.config/lazydev`, under any name that ends with `.yaml` or `.yml`. It is the place for a workspace that stays out of the project, with full paths.

A workspace can also include others: see [Share services between workspaces](#share-services-between-workspaces).

```sh
lazydev ls                 # the state of every workspace
lazydev -w shop down       # act on one of them from any folder
lazydev down --all         # stop the services of every workspace
lazydev -w shop forget     # remove one from the list, its file and its data stay
lazydev daemon stop        # stop every service, and the daemon
```

Without `-w`, a command uses the `lazydev.yaml` of the folder or of the closest parent. `lazydev -f any-name.yaml` uses another file. `-w` takes a name of the list, or the name of a file in `~/.config/lazydev` without its extension. When several workspaces have that name, the command shows their paths and does nothing: choose one with `-f`.

A file with a mistake shows as `invalid file`, and the others keep working. A file that was moved or deleted shows as `missing file`: what it started still runs and can be stopped, then `forget` removes it.

Set `LAZYDEV_CONFIG_DIR` to use another folder than `~/.config/lazydev`. The daemon reads it when it starts, so run `lazydev daemon stop` after a change.

## Start order

A service says what it needs with `depends_on`. LazyDev starts that first, waits until it is ready, then starts the service. What does not depend on each other starts at the same time.

```yaml
name: shop
services:
  orders-db:
    command: ./scripts/database.sh
    port: 5433                 # ready when this port answers
  migrate:
    path: apps/orders
    command: pnpm db:migrate
    type: task                 # a command that ends, ready when it succeeds
    depends_on: [orders-db]
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    depends_on: [migrate]
    ready: { http: /health, timeout: 60s }
    restart: on-failure
```

A service with a port is ready when the port answers, and one without a port as soon as it is started. `ready` asks for one other thing instead:

| `ready` | The service is ready when |
| --- | --- |
| `http: /health` | a GET on this path, on the port of the service, answers with a code from 200 to 399. A redirect counts and is not followed. A full URL works too. |
| `log: "compiled in"` | a line of its output matches this [regular expression](https://pkg.go.dev/regexp/syntax). Colours are ignored. |
| `command: pg_isready -p 5433` | this command ends with code 0. It runs again and again, in the folder and with the variables of the service. For an image, it runs inside the container. |
| `timeout: 60s` | goes with one of the above, or with the port. After this time, 2 minutes by default, the service is stopped and counts as failed. |

`lazydev up orders` starts `orders` and what it needs, and nothing else. `lazydev up` gives the services 2 seconds to be ready or to fail, then shows where they are and gives the terminal back. The start goes on in the background, and `lazydev status` says what each service waits for. A command that fails within these 2 seconds makes `up` end with code 4. With `--wait`, `up` waits until everything is ready instead: see [Drive it from a script or an agent](#drive-it-from-a-script-or-an-agent).

When something fails:

- What needs it does not start, and says why.
- What already runs keeps running, since most servers connect again by themselves. The state becomes `running without orders-db`.
- With `restart: on-failure`, the service starts again by itself after 1 second, then 2, 4, 8 and 16. After 5 restarts in a row it stays down, and what waits for it gives up too. A run that lasts a minute starts the count again. By default nothing restarts.

`lazydev down` stops a service after those that need it. `lazydev down orders-db` stops only the database, and leaves what needs it running.

A task runs each time you ask for it: with `lazydev up` or `lazydev restart` for the whole workspace, or with its name. When it is only needed by the service that you start, it runs if it has not succeeded since the last `lazydev down` or the start of the daemon. So `lazydev restart orders` does not run the migrations again, unless their command, their variables or their files changed, for example the address of the database.

## Local or remote

A service can also run somewhere else, such as in the integration environment. Give its addresses in `remotes`, and write its address as `${billing.url}` in the variables of the others:

```yaml
name: shop
services:
  billing:
    path: apps/billing
    command: pnpm start:dev
    port: 3002
    depends_on: [billing-db]
    remotes:
      integration: https://billing.int.example.com
      staging: https://billing.staging.example.com
  billing-db:
    command: ./scripts/database.sh
    port: 5434
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    depends_on: [billing]
    env: { BILLING_URL: "${billing.url}" }
```

Each service has a mode: `local`, `off`, or the name of one of its remotes. It is `local` unless the file says otherwise, with `mode: integration` for example.

```sh
lazydev mode                       # the mode, the address and the other modes of each service
lazydev mode billing integration   # orders now gets https://billing.int.example.com
lazydev mode billing --default     # back to the mode of the file
lazydev mode --default             # the same for every service
```

In the terminal UI, `m` opens a menu that does the same.

LazyDev remembers the choice for this workspace, even when the daemon restarts, and never writes it in the file. When the file does not have the chosen mode any more, the default applies and `lazydev status` says so.

| Mode of `billing` | On this machine | `${billing.url}` | `${billing.host}` | `${billing.port}` |
| --- | --- | --- | --- | --- |
| `local` | it runs | `http://localhost:3002` | `localhost` | `3002` |
| `integration` | nothing runs | `https://billing.int.example.com` | `billing.int.example.com` | `443` |
| `off` | nothing runs | an error | an error | an error |

- The URL of a remote is the one of the file, with its path, and without a slash at the end. So `${billing.url}/invoices` works in every mode.
- When that URL has no port, `port` is 80 for http and 443 for https. With another scheme, such as `redis://`, write the port if something uses it.
- A local service without a `port` has no address, so using one is an error too.
- References work in `env` and in [`files`](#config-files). `$${` writes a literal `${`. In a `command`, `${NAME}` is left to the shell.

A remote service counts as ready for `depends_on`. One that is `off` is done without, except when something uses its address: that service does not start, and says why. What only a remote or `off` service needs does not start either: with `billing` in integration, `lazydev up` leaves `billing-db` alone.

When services run, the new mode reaches them at once: see [Switch while everything runs](#switch-while-everything-runs).

Using `${billing.url}` does not create a dependency, because two services may use each other. When `orders` runs and `billing` does not, `lazydev status` warns you. With `billing` in its `depends_on`, they start together.

### Tasks and remote databases

A migration must not change a shared database by accident. So a task does not run while something in its `depends_on`, or whose address it uses, is remote. What a task that it depends on needs counts too. It shows as `skipped` with the reason, and what needs the task starts normally. Asking for it with `lazydev up migrate` gives an error.

When a task is meant to run against a remote, say so in the file:

```yaml
services:
  migrate:
    type: task
    command: pnpm db:migrate
    depends_on: [orders-db]
    env: { DATABASE_HOST: "${orders-db.host}", DATABASE_PORT: "${orders-db.port}" }
    allow_remote: true      # it also runs when orders-db is remote
```

LazyDev only knows what the file says. A task that finds the database in another way, such as a `.env` file that LazyDev does not write, needs that database in its `depends_on` to be skipped.

### Docker images

A service with an `image` has the same modes, `remotes` and `${...}`. See [Databases in Docker](#databases-in-docker) for the rest.

- `${orders-db.port}` is the `port` of this machine, and not the `container_port`.
- For a database, use `host` and `port` rather than `url`. The local one always begins with `http://`.
- In the `env` of an image, the host of another local service is `host.docker.internal`, because `localhost` in a container is the container itself. Its own address stays with `localhost`: that is what it gives to the others. For an address that a browser opens, write `http://localhost:${web.port}`.
- Without Docker Desktop, on Linux, a container only reaches the services that listen on every address, such as `0.0.0.0`. The other images are out of its reach, since their port is only open on `127.0.0.1`.
- A database that is remote or `off` has no container here, and its local data waits for its return. `lazydev db reset` and `D` refuse it, so that nobody takes the local data for the remote one.
- The port of an image answers on `127.0.0.1` only. Node 17 to 19 try `::1` first for `localhost` and stop there: with them, write `127.0.0.1:${orders-db.port}`.

## Config files

Some tools do not read variables. With `files`, LazyDev writes the addresses in the file that they read, right before each start:

```yaml
name: shop
services:
  web:
    path: apps/web
    command: pnpm start
    port: 4200
    files:
      - target: src/environments/environment.development.ts
        template: environment.lazydev.ts.tmpl
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    files:
      - target: .env
        set: { BILLING_URL: "${billing.url}" }
      - target: config/local.json
        set: { services.billing.url: "${billing.url}", services.billing.retries: 3 }
  billing:
    path: apps/billing
    command: pnpm start:dev
    port: 3002
    remotes: { integration: https://billing.int.example.com }
```

`target` is the file to write, relative to the folder of the service. It must stay inside that folder. Each entry has one of these:

| Key | What LazyDev writes |
| --- | --- |
| `template` | The whole file, from a model with `${billing.url}` in it. The path is relative to the folder of the service too, but the model may be elsewhere. |
| `content` | The same, with the text of the model in the workspace file. |
| `set` | Only the keys that it names, in a `.env`, JSON or YAML file. Every other byte stays: comments, order, quotes, indentation, line endings. The file is created when it does not exist. |

A change of mode restarts the service, which writes the file again. For a service that reads its files again by itself, `on_change: none` [writes them without a restart](#services-that-reload-their-files). A content that is already right is not written, so a watcher does not wake up for nothing. A file is replaced in one step, so nobody reads half of it.

When a template is missing, or a target cannot be read or written, the error names the file and the service does not start. All the files are checked before the first one changes.

### The Angular example

`ng generate environments` makes the two files, and `fileReplacements` in `angular.json` takes the second one in development. Write the model next to them, as `apps/web/environment.lazydev.ts.tmpl`:

```ts
export const environment = {
  production: false,
  billingUrl: '${billing.url}',
  invoice: (id: string) => `/invoices/$${id}`,
};
```

In a template, `$${` writes a literal `${`. Any other `${...}` must be an address such as `${billing.url}`: a name that LazyDev does not know is an error with its line, and not a text that it lets through. Otherwise a typing mistake would end in your code.

### Your files are safe

LazyDev writes in your project, so it never replaces something that it did not write without a copy.

- **The original.** Before its first change, LazyDev copies the file to the `files` folder of `~/.local/state/lazydev`, which only you can read. `lazydev files restore` puts it back, with its rights. A file that did not exist is removed.
- **You edit the file, with `set`.** Your changes stay. LazyDev only changes its own keys, also in the next starts.
- **You edit the file, with `template` or `content`.** The next start writes the whole file again. Your version goes to the same folder first, and a warning says where until the start after. To change the file for good, edit the model.
- **A pull or another branch brings a new version.** When git tracks the file and says that it has no changes, this version is the new original.
- **Restore after an edit.** The original does not have your changes, so the restore leaves the file alone and says so. `--yes` restores it and keeps a copy of your version.
- **You delete the file.** The next start writes it again, and a restore still brings the original back.
- **An editor saves at the same moment.** LazyDev begins again with what was saved.
- **Links.** A link is followed and stays a link, as long as it leads to a place inside the folder of the service. Otherwise the start is refused.
- **Rights.** A file keeps its rights. A read-only file is not written, and the start says so.
- **A crash or a full disk.** You have the old file or the new one, never a mix.

`lazydev down` leaves the files as they are, so that your editor and your tools agree with the last run. LazyDev keeps the original and the 19 last versions that it replaced.

```sh
lazydev files                           # each file, its state, and what git does with it
lazydev files restore                   # every file of the workspace, as before LazyDev
lazydev files restore orders .env       # one of them
```

### Files that git tracks

The values change with each mode, so they should not end up in a commit. When git tracks the target, LazyDev writes it all the same, and warns you: in the terminal UI, with `lazydev files`, and after the commands that write files, such as `up`, `restart` and `mode`. It also does for a new file that `.gitignore` does not name. The warning has one line per service, whatever its number of files. You can:

- take the file out of git and name it in `.gitignore`. `git rm --cached` does not delete it from your disk, but a pull deletes it for your colleagues;
- tell git not to look at your changes, with `git update-index --skip-worktree <file>`. The warning stops too;
- run `lazydev files restore` before you commit.

**A file that receives a [secret](#what-is-hidden) is another matter.** When git tracks it, LazyDev does not write it, because the next `git commit -a` would take the secret. The service does not start, and one that runs keeps its old configuration after a switch. Use one of the first two ways above. When git does not track the file and does not ignore it either, LazyDev writes it, with a stronger warning, which is among the `warnings` of `lazydev status --json` and not among its `git_warnings`. A new file with a secret can only be read by you.

### The keys of set

For a `.env` file, a key is the name of a variable. For JSON and YAML, it is a path:

| Key | What it names |
| --- | --- |
| `services.billing.url` | `url` in `billing` in `services`. The maps that are missing are created. |
| `servers[0].url` | `url` in the first entry of the list `servers`. The entry must exist. |
| `level.org\.hibernate` | `org.hibernate` in `level`. `\.`, `\[`, `\]` and `\\` stand for the character itself. |

The name of the target tells the format: `.env`, `.env.local`, `test.env`, `.json`, `.yaml`, `.yml`. For another name, add `format: env`, `json` or `yaml`. For another format, use a template.

**Types.** In JSON and YAML, the value takes the type that the key has now: a port that was the text `"3002"` stays a text. For a new key, or when the value does not fit that type, the workspace file decides: `3` is a number, `true` a boolean, `"3"` a text. `"${billing.port}"` alone is a number, although YAML needs the quotes. To force a type, write `!!str`, `!!int` or `!!bool` before the value.

**JSON with comments**, as in `tsconfig.json`, works, with its last commas too. JSON5 is refused.

**.env files.** `export` stays, and so does a comment after the value. The quotes stay when the value suits them, and come when it needs some. A variable that is there twice changes in its last place, the one that counts.

**YAML** is refused, with a message, where a change could damage the rest: several documents in one file, a value inside an anchor or an alias, a text on several lines. Use a template there.

### Good to know

- Two services may write the same file when they give it the same content, or with `set`, when they agree on the keys that both have. Otherwise the workspace file is refused.
- Two workspaces that do not include each other may write the same file too. LazyDev then keeps the original and your own changes as always, the last start decides about the values, and while both services run, each workspace shows a warning.
- In an [included](#share-services-between-workspaces) file, `target` and `template` stay relative to that file, and a template only sees the services that the file sees.
- While nobody else changes the file, `set` starts from the original each time. So a key that you take out of `set` goes back to its first value.
- A shared service has one set of files. They have the values of the workspace that started it, as its variables do: another workspace that uses it does not write them again.
- A file that you take out of the workspace file stays as it is. A warning says so, and `lazydev files restore` puts the original back.
- A service with an `image` cannot have `files`, because the container does not see your project. Give it the values in `env`.

## Named configs

A service can be set up in several ways. Give each one a name under `configs`, with only what it changes:

```yaml
name: shop
services:
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    depends_on: [billing]
    ready: { http: /health }
    env: { LOG_LEVEL: info, BILLING_URL: "${billing.url}" }
    configs:
      debug:
        command: pnpm start:debug
        env: { LOG_LEVEL: debug }          # BILLING_URL stays
      mock-billing:
        depends_on: []                     # replaces the list
        env: { BILLING_URL: null, BILLING: mock }
  billing: { path: apps/billing, command: pnpm start:dev, port: 3002 }
```

```sh
lazydev config                    # the config of each service
lazydev config orders             # the configs of orders, and what it receives
lazydev config orders debug       # choose one
lazydev config orders --default   # back to the config of the file
lazydev config --default          # the same for every service
```

In the terminal UI, `c` opens a menu that does the same.

The service without any config is called `default`. `config: debug` next to `configs` makes another one the default of the file. LazyDev remembers the choice in the same way as a mode. When the file does not have the chosen config any more, the default applies and `lazydev status` says so.

| Key of a config | What it does |
| --- | --- |
| `env` | Each variable replaces or completes those of the base. `null` removes one: the service then gets the one of your terminal, if there is one. |
| `command` | Replaces the command. |
| `depends_on` | Replaces the whole list. `[]` empties it. |
| `ready` | Replaces the whole check, with its `timeout`. `{}` goes back to the port. |
| `files` | Replaces the whole list. `[]` empties it. The next start puts back the original of a file that only another config writes, unless somebody changed it since. |

These are the only keys. An image has the same ones, without `files`. The others, such as `port`, `image`, `data` or `seed`, would change the address of the service or the data that it keeps.

The mode says where a service runs, and the config how it is set up. They are two separate choices: the config of a remote or `off` service waits until it is `local` again.

A service that runs [restarts with its new config](#switch-while-everything-runs), once what this one needs in addition is ready. `lazydev up` for the whole workspace leaves out what only other configs need, such as a mock or the service that it replaces.

Every config is checked when the file is read, also those that are not in use. This includes cycles: a file is refused as soon as some combination of configs would make services wait for each other. So no choice of configs can make a cycle later.

## Presets

A preset chooses the mode and the config of every service at once:

```yaml
presets:
  front-only:
    web: local
    orders: integration
    billing: { mode: local, config: debug }
  orders-debug:
    orders: { config: debug }
    billing: integration
  everything: {}
```

```sh
lazydev preset                   # the presets, and what each would change now
lazydev preset front-only        # choose one
lazydev preset --default         # forget every choice, and go back to the file
lazydev up --preset front-only   # choose one, then start what is useful with it
```

In the terminal UI, `p` opens the list. Below it are the services that the selected preset would change, and those that would start, restart or stop. It also shows the [tasks](#tasks-and-remote-databases) that would be skipped, because they would use something remote, and the databases whose [seed](#fill-a-new-database) would be skipped for this reason, which matters if their data is new. `J` and `K` scroll them when there are many.

`web: local` gives a mode. The long form takes `mode`, `config` or both. Everything that the preset leaves out returns to the default of the service itself, which is its `mode:` and `config:` in the file, or else `local` and `default`:

- a service that is not in the preset gets its default mode and its default config;
- `orders: { config: debug }` also gives `orders` its default mode;
- `orders: integration` also gives `orders` its default config.

So a preset always gives the same result, whatever you chose before. An unknown service, mode or config is an error when the file is read.

A preset makes the same choices as `lazydev mode` and `lazydev config`, so the same rules apply: LazyDev remembers the choice without writing it in the file, and [brings it to what runs](#switch-while-everything-runs). It does so once for the whole preset, so a service restarts once at most.

The preset in force is shown by `lazydev status`, and next to the name of the workspace in the terminal UI. It is `modified`, or has a star, as soon as some service has another mode or config than the preset says. Going back to the same choices by hand removes the mark. An edit of the preset in the file moves no service: the preset shows as modified until you choose it again. When it leaves the file, the choices stay and `lazydev status` warns you.

`preset: front-only` at the top of the file sets a default preset. It applies as long as you have chosen no preset yourself, and an edit of it applies at once. A mode or a config that you choose by hand wins over it. `--default`, for `mode`, `config` and `preset`, goes back to what the file says, and so to this preset first.

## Switch while everything runs

When you choose a mode, a config or a preset while services run, LazyDev compares what each of them received with what it would receive now. Only those with a difference restart. The others keep their process.

```
$ lazydev mode billing integration
...
orders: restarted, for BILLING_URL
billing: stopped, because it is remote (integration) now
billing-db: stopped, because nothing needs it any more. To keep it: lazydev up billing-db
```

It happens in this order:

1. What becomes necessary starts. Nothing else moves until it is ready.
2. The services with a difference restart, each one after those that it needs.
3. What left this machine stops, and so does what became useless.

When something of step 1 does not become ready, the services that need it keep running with their old configuration. The command names them, ends with code 4, and `lazydev status` goes on warning you. Once the cause is gone, make the same choice again or restart the service.

- A restart changes nothing for those that use the service, since its address stays the same. So `web` keeps running when `orders` restarts.
- What becomes useless is what only ran because something needed it, such as a mock, when nothing does any more. A service that you started by its name, or that another workspace uses, keeps running. After a `lazydev up` for the whole workspace, what stays is what it would start now.
- A service that you stopped stays down, unless one that restarts has it in its `depends_on`.
- The last choice wins. When one comes while another is under way, LazyDev goes straight to the last one. `lazydev down` wins too.
- A task that succeeded does not run again, and neither does the seed of a database, unless its own command, variables or files changed and something that restarts needs it.
- A service that only says in another way when it is ready does not restart for that.
- A service that restarts keeps the variables of the terminal that started it. One that starts because of the choice gets those of the terminal where you choose.

In the terminal UI, the menus of `m`, `c` and `p` say what each choice would do before you press `enter`. The rows then follow the switch, with `restarts soon` and `stops soon`.

`--no-restart` only changes the choice, for a script that makes several of them:

```sh
lazydev mode billing integration --no-restart
lazydev config orders debug --no-restart
lazydev restart orders
```

What leaves this machine stops. The rest keeps running and shows as `outdated`, until you restart it or make the same choice without the flag.

**The workspace file is another matter.** LazyDev picks up an edit and checks it, and the services that would receive something else show as `outdated`. They only change when you restart them. With a mistake in the file, the error shows, what runs goes on, and a choice is refused until you fix it.

### Services that reload their files

Some tools read their files again by themselves, such as `ng serve` with its environment files. A restart would only cost time:

```yaml
services:
  web:
    path: apps/web
    command: pnpm start
    port: 4200
    on_change: none       # the default is restart
    files:
      - target: src/environments/environment.development.ts
        template: environment.lazydev.ts.tmpl
```

With `on_change: none`, a switch writes the files of the service, and its process stays. A process cannot see a new variable or a new command, so after such a change the service shows as `outdated` and waits for your restart.

`on_change` is for the whole service. LazyDev writes all its files and cannot know which ones the tool reads again: `ng serve` reads `environment.development.ts` again, and `proxy.conf.json` only when it starts. If the addresses that change are in a file of the second kind, leave `on_change` out, or restart the service yourself after a switch.

### Databases and other images

An image with `data` restarts like any other service when its own definition or variables change. Its data stays. A change elsewhere, such as the mode of another service, is no reason to restart it.

An image without `data` would come back empty. LazyDev cannot know whether it is a database or a mere web server, so a switch neither restarts it nor stops it as useless. It shows as `outdated`, and the command says why. `on_change: restart` in the file allows it, for an image that holds nothing. Choosing another mode for that very service still stops it.

## Your own file and secrets

`lazydev.yaml` is for the whole team, in git. A `lazydev.local.yaml` beside it is for you: your paths, your secrets, what you prefer. Every part of it is optional, and it wins over the shared file:

```yaml
# lazydev.yaml
name: shop
secrets: [API_KEY]
services:
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    env:
      LOG_LEVEL: info
      API_KEY: ""
      DATABASE_URL: "postgres://app:${env.DB_PASSWORD}@localhost:5432/orders"
```

```yaml
# lazydev.local.yaml
services:
  orders:
    path: ~/work/orders-v2
    port: 3101
    env: { LOG_LEVEL: debug, API_KEY: my-own-key }
```

Add `*.local.yaml` to your `.gitignore`. As long as git can see the local file, `lazydev status`, `lazydev validate` and the terminal UI show a warning.

- **Maps are merged, lists are replaced.** Above, `DATABASE_URL` stays. An `include` or a `depends_on` in the local file has to repeat what it keeps. `secrets` is the exception: the two lists add up, so that nobody shows a secret of the team by accident.
- **It may contain anything that the shared file may**, such as a service of your own, a `preset:` or a mode. `null` removes what the shared file has: `services: { mailer: null }`. Under `configs`, a variable that is `null` keeps the meaning that it has [there](#named-configs).
- **Each shared file has its own local file**, with its name: `databases.local.yaml` beside `databases.yaml`. It also counts in the workspaces that include `databases.yaml`, so change a service of an included file there.
- **Paths** are relative to the folder of both files.
- **Mistakes** show the file that they come from, with the line. When the shared file is only wrong because of yours, the message says so.
- **It is not a workspace.** LazyDev does not list it and does not open it alone. It follows its changes like those of the shared file: what they touch shows as `outdated`, and nothing restarts by itself.

### Variables of your environment

`${env.NAME}` reads a variable of your terminal, and `${env.NAME:-fallback}` has a value for when it is not set. As in a shell, `:-` also replaces an empty variable. Without it, an empty variable is an empty value, and one that is not set is an error: the command names the variable and every place that needs it, and starts nothing at all.

```
$ lazydev up
lazydev.yaml:12:21: variable DATABASE_URL of orders needs DB_PASSWORD, which is not set in your environment
Nothing was started. Set it in this terminal, or write a default value in the file: ${env.DB_PASSWORD:-value}
```

The command ends with code 3, as for a mistake in the file: with `--json`, the error has the code `missing_variable` and one problem per place.

It works in `env`, in the `env` of a seed, and in `content` and `set` of [files](#config-files). A template reads it too. It does not work in `port`, `path`, `remotes`, `command` and the other keys: where a service is must not depend on the terminal that looks at it. Write your own value in the local file instead, as `port: 3101` above. A service cannot have the name `env`.

Several terminals can have different values. A service keeps those of the terminal that started it, until you start or restart it yourself: looking at it from another terminal changes nothing and does not make it `outdated`. A [switch](#switch-while-everything-runs) from another terminal keeps them too, also for the services that it restarts. For what does not run, LazyDev shows the values of the terminal that used the workspace last. They stay in the memory of the daemon, and it does not write them to the disk.

### What is hidden

Wherever LazyDev shows a configuration, `********` takes the place of:

- what comes from `${env.NAME}`, its default value too. The rest stays readable: `postgres://app:********@localhost:5432/orders`;
- the whole value of a variable, or of a key of `set`, whose name is under `secrets`;
- the password in any address, such as `https://me:********@example.com`.

The daemon does it, so neither the terminal UI, nor `--json`, nor the messages, nor its own log have the value. The number of stars says nothing about the length. **A password that you write in the local file is only hidden when `secrets` has the name of its variable.**

To see the values, ask each time:

```sh
lazydev config orders            # what orders receives
lazydev config orders --reveal   # the same, with the secrets
lazydev render orders --reveal   # the final variables and files, with the secrets
```

In the terminal UI, `v` does it in the Config tab. They are hidden again as soon as you look at something else.

The program itself gets the real values, so some places have them by nature:

- **The logs.** What a service prints is its own output. LazyDev also puts `********` there, for the secrets that it knows and that have 8 characters or more: hiding a short one such as `dev` would damage every line that has this word. It does so before it writes the line. It is a help and not a guarantee, because a program can print a secret in another form. The values of `HOME`, `PATH`, `USER` and the like stay readable in the logs, or no path would be.
- **The generated files**, and the copies that LazyDev keeps of them. See [Files that git tracks](#files-that-git-tracks).
- **A container.** `docker inspect` shows its variables.

## Share services between workspaces

A workspace can include others. A team then describes its databases and its services once, and each project takes what it needs:

```yaml
# databases.yaml
services:
  orders-db: { image: postgres:18, port: 5433, container_port: 5432, data: /var/lib/postgresql, env: { POSTGRES_PASSWORD: dev } }
```

```yaml
# billing/lazydev.yaml
name: billing
include: [../databases.yaml]
services:
  billing:
    command: pnpm start:dev   # in the folder of this file
    port: 3002
    depends_on: [orders-db]
```

```yaml
# shop/lazydev.yaml
name: shop
include:
  - ../databases.yaml
  - ../billing/lazydev.yaml
services:
  shop:
    command: pnpm start:dev
    port: 3001
    depends_on: [orders-db, billing]
    env: { BILLING_URL: "${billing.url}" }
```

`shop` now has three services, and `lazydev up` starts them all. A path in `include` is relative to the file that contains it, and `~` is your home folder. Only files of this machine can be included.

- An included file keeps its meaning: its paths are relative to itself, and its `name` shows where its services come from. Its `shell` counts for its own services, and yours does not count for them.
- A file only sees its own services and those that it includes. So `billing` works in the same way alone and inside `shop`, and cannot use a service of `shop`.
- The presets of an included file do not count here, nor does its `preset:`, because a preset speaks for a whole workspace. A preset of your file can name the included services.
- The same file by two routes counts once. Files that include each other in a circle are refused.
- A mistake in an included file shows where it is and which files lead to it. What runs keeps running, with the last valid version.

**Two different services cannot have the same name.** The message gives the place of both. Rename one of them. If they are the same service, keep one description in a file of its own and include that file from both. If you only want a part of a file, move that part to its own file.

### One instance for all

A service that several workspaces include runs once, with one process, one log and one copy of its data. It belongs to the file that defines it. If you move it to another file, it becomes another service with an empty database. `lazydev restart orders-db` then stops the old one.

A workspace uses a service from the moment it starts it, or needs it and finds it up, until `lazydev down`. The service stops with the last workspace that uses it:

| You do this in `shop` | When `billing` also uses `orders-db` |
| --- | --- |
| `lazydev down` | `shop` stops, `orders-db` keeps running, and the answer names `billing`. |
| `lazydev down orders-db` | The same. The command ends with code 6, because the service that it names still runs. |
| `lazydev restart` | `orders-db` is left alone. |
| `lazydev restart orders-db` | It restarts for both. |
| `lazydev mode orders integration` | `orders-db` is not needed here any more, and keeps running for `billing`. |
| `lazydev db reset orders-db --yes` | Refused, because `billing` would lose its data. Stop `billing` first. |
| `lazydev down --all` | Everything stops. |

After a crash, the service still counts for every workspace that has something else running, and it can start again from any of them. A workspace whose file does not include the service any more keeps using it until `lazydev down`, like everything that an edit removes.

### Modes and configs of a shared service

Each workspace has its own choices. They count when it starts the service. One that already runs on this machine is taken as it is:

- If `shop` wants `orders-db` in integration while `billing` runs it here, `shop` uses the local one too, and gets its address. LazyDev says so, and the choice applies once the service has stopped. To use the remote one at once, run `lazydev down orders-db` in `shop`, then choose the mode.
- If `shop` already runs with the remote one, the start of `billing` changes nothing for it.
- A config, or a variable that another choice changes, stays the one of the workspace that started the service. `lazydev restart orders-db` gives it the choices of the workspace where you run it, for all.
- A switch in the workspace that started the service [restarts it](#switch-while-everything-runs) for all. In the other ones, it never does. The menus and `lazydev preset` name the workspaces that a restart would reach.
- A [preset](#presets) follows the same rules. `p` and `lazydev preset` say before you choose which services would stay as they are, and for which workspace.

A task never runs against something remote because of another workspace. One that has succeeded does not run again with `lazydev up` while another running workspace uses it, so that the start of one does not touch the data of the other. Its name runs it: `lazydev up migrate`.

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

**Secrets.** Those that LazyDev knows show as `********`, also on the disk, with [some limits](#what-is-hidden).

**Control sequences.** Colours and styles stay. Everything else that acts on a terminal is taken out: cursor moves, screen clears, window titles, links. A progress bar that rewrites its line leaves its last state only. `lazydev logs` prints colours on a terminal, and plain text to a file or a pipe.

## Terminal UI

`lazydev` opens it. `?` lists the keys of the focused panel, and the bottom line shows the main ones. The keys that LazyGit also has do the same thing here.

| Key | Action |
| --- | --- |
| `space` | Start or stop the selected service, or the whole workspace on its row and on `All` |
| `r`, `R` | Restart the selected service, or the whole workspace |
| `m` | Choose where the selected service runs, or go back to the modes of the file. The menu says what would start, restart and stop |
| `c` | The same for the config of the selected service |
| `p` | The same with a preset for the whole workspace |
| `v` | In the Config tab, show the [secrets](#what-is-hidden), or hide them again |
| `D` | Destroy the data of the selected database, after a confirmation |
| `e` | Edit the workspace file in `$EDITOR`, or the included file that defines the selected service, or the file that has a mistake |
| `ctrl+r` | Go to a recent workspace. Type to filter by name, state or path |
| `d` | In Workspaces, remove the selected one from the list. Its file and its data stay |
| `S` | In Workspaces, stop the services of every workspace |
| `1` to `3`, `0` | Go to a panel of the left, or to the main one |
| `h` `l`, left and right, `tab` | Previous or next panel |
| `j` `k`, up and down | Move or scroll |
| `[` `]` | Previous or next tab |
| `enter`, `esc` | Go into the selected row, come back |
| `+` `_` | Enlarge the focused panel, or make it smaller |
| `enter` or `+` in the main panel | Give it the whole screen, see [All the logs](#all-the-logs) |
| `/`, then `n` `N` | Search the logs, go to the next or the previous match |
| `?`, `q` | Show the keys, quit |

The services that run a Docker image are in the Databases panel, and the others in Services. Those of an included file come under its name, and the Info tab has its path. `for billing` means that a service only runs for that workspace: `space` then uses it here too. `as in billing` means that it runs with the choices of that workspace.

In a project, its workspace is selected. Elsewhere, what runs comes first. Moving in Workspaces shows the services of each one and starts nothing. When only some services of a workspace run, `space` stops them, and the bottom line says so: `lazydev up` or `R` gets them all running. The rows keep their place while you move in the list, and take their order again when you leave it.

The mouse selects, scrolls and changes tab. The smallest terminal is 50 columns by 12 lines.

The Services and Databases panels show the mode of each service, and `outdated` when a restart would give it something new. `restarts soon`, `new files soon` and `stops soon` announce what the [switch](#switch-while-everything-runs) under way will do. In a narrow panel, `local` is the first thing to go. A config that is not the one of the file comes after the mode, as `+debug`. The Config tab has the variables that the service receives from the file, with their final value, and the [files](#config-files) that LazyDev writes for it. For a service with configs, it also has the other keys that a config can change, and says which config gives each value. Secrets are hidden, and `v` shows them until you look at something else.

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

The logs follow new lines. When you scroll up, they stay still and the bottom border says `Paused`. They follow again once you are back at the end, and `>` goes there at once. Older lines load as you go up, and `<` goes to the first one. Long lines wrap.

Quitting leaves the services running, and the next `lazydev` shows them again. When the daemon was stopped with `lazydev daemon stop`, the UI asks before it starts another one. After a crash it starts one by itself and says so.

### All the logs

The first row of Services is `All`. Its logs are those of every service and database of the workspace, in the order in which the lines arrived. The other keys then act on the whole workspace: `space` starts or stops it, and the bottom line says which, `r` restarts it. `m` and `c` do nothing there, because each service has its own mode and config. The Info tab lists the state of every service.

**Full screen.** `enter` on the logs, or `+`, gives them the whole screen. Left and right go to the previous and the next service, through `All` and the databases too, and the top border shows the one that you read. `esc` comes back to the same lines.

**Search.** `/` asks for a text, and looks for it in all the logs that LazyDev keeps for this row, not only in what the screen has loaded. It begins with the last match, or when the logs are paused, with the last one up to where you are. `n` goes to the next one, `N` to the previous one, and after the last comes the first. The bottom line has the number of the match and the total, which grows as lines arrive. The text is taken as it is, without any special character. Capital letters only count when you type one. The logs stay still while you go through the matches, `>` follows them again, and `esc` ends the search.

## Databases in Docker

A service can run a Docker image instead of a command. It is meant for databases and other images that are ready to use:

```yaml
name: shop
services:
  orders-db:
    image: postgres:18
    port: 5433                 # on this machine
    container_port: 5432       # in the container, the same as port by default
    env: { POSTGRES_PASSWORD: dev }
    data: /var/lib/postgresql  # kept when the container is gone
    ready: { command: pg_isready -h localhost }
  orders:
    path: apps/orders
    command: pnpm start:dev
    port: 3001
    depends_on: [orders-db]
    env: { DATABASE_URL: "postgres://postgres:dev@${orders-db.host}:${orders-db.port}/postgres" }
```

LazyDev runs the `docker` command of your terminal, so your Docker context applies. Only the services that have an image need Docker. When it is missing or not running, they fail with a message that says so, and the others start.

| Key | With an image |
| --- | --- |
| `image` | The image. It is downloaded when it is not on this machine, and `lazydev status` shows the progress. |
| `port` | The port on this machine. Only this machine can reach it, through `127.0.0.1`. |
| `container_port` | The port inside the container. It is the same as `port` by default. |
| `data` | The folder of the container to keep, or a list of folders. |
| `seed` | A command that fills the data when it is new. See [below](#fill-a-new-database). |
| `env` | The variables of the container. It gets these only, not those of your terminal. |
| `command` | Replaces the default command of the image, as in Docker Compose: `redis-server --appendonly yes`. It is cut into words and no shell reads it. For a shell, write `sh -c '...'`. |
| `ready` | `command` runs inside the container, through its `sh`. Without `ready`, the service is ready when the port answers from inside the container. |

`path` and `shell` are for commands of this machine, so an image cannot have them. Its `seed` can.

For Postgres, keep `-h localhost` in `pg_isready`. During its very first start, the image runs a temporary server for its own setup, and `pg_isready` alone takes it for the real one.

**The data stays until you ask for its removal.** Each folder of `data` is a Docker volume that survives `lazydev down`, a crash, a reboot and another `image`. Without `data`, the content is lost each time the container stops. To start again from an empty database:

```sh
lazydev db reset orders-db --yes
```

This destroys the data of `orders-db` for good, and without `--yes` it does nothing. `D` in the Databases panel of the terminal UI does the same once you confirm. A database that runs is stopped first and started again after. The tasks that need it and that had run, such as migrations, run again too. If the database does not run, it stays stopped, and these tasks run again at its next start.

### Fill a new database

A database can have a `seed`: a command of your project that fills it when it is new.

```yaml
services:
  orders-db:
    image: postgres:18
    port: 5433
    container_port: 5432
    env: { POSTGRES_PASSWORD: dev }
    data: /var/lib/postgresql
    ready: { command: pg_isready -h localhost }
    seed:
      command: pnpm db:migrate && pnpm db:seed
      path: apps/orders      # the folder of this file by default
      env: { DATABASE_URL: "postgres://postgres:dev@localhost:${orders-db.port}/postgres" }
```

The seed runs on this machine and not in the container. It gets the environment of your terminal, and `env`, `shell` and `${...}` work as for a service. It starts once the database is ready. Until it ends, the database shows as `seeding` and what depends on it waits. That includes the tasks, so a seed that needs tables creates them itself, as above. `lazydev logs orders-db` shows what it prints, with `seed |` in front.

It runs by itself only when LazyDev knows that the data is new: LazyDev created the volume, and has not opened it for anything but a seed since. In practice:

| The database | Its seed at the next start |
| --- | --- |
| starts for the first time | runs |
| was seeded before | does not run, even if the command changed |
| was emptied with `lazydev db reset` or `D`, or its volume was removed with `docker` | runs |
| had a seed that failed or was interrupted, also by a crash | runs again, on what the first one left |
| had its data before `seed` was in the file | does not run, and LazyDev says so once |
| has one new folder in `data` among older ones | does not run |
| is remote or `off` | never runs |

When the seed fails, the database stops and what needs it does not start. The error has the exit code and the last lines. LazyDev never empties the data by itself, so write a seed that can run twice, or empty the database before the next start with `lazydev db reset orders-db --yes`.

To run the seed on the data that is there, start the database, then:

```sh
lazydev db seed orders-db          # add --yes when this data was already seeded
```

This is refused while another running workspace uses the database, as for `lazydev db reset`.

Workspaces that [include](#share-services-between-workspaces) the same database share its data and its seed. The seed runs once, with the modes of the workspace that started the database. One that joins waits for the end of it, and one that stops does not interrupt it for the others.

A seed that uses the address of something remote follows the rule of the [tasks](#tasks-and-remote-databases): it does not run, unless it has `allow_remote: true`. The database then opens without its seed. Its data does not count as new any more, so run the seed by hand later.

### Names and labels

The containers and the volumes have names that begin with `lazydev-` and carry labels. LazyDev uses, stops and removes only those with its own labels. The data belongs to the path of the file that defines the database, so two copies of a repository have separate databases, and a file that moves starts with a new one. `docker volume ls --filter label=lazydev.service` lists them all, and `docker volume rm` removes one that you no longer need.

## Variables and tool versions

A service gets the environment of the terminal that starts it. After a change of `PATH` or of a variable, `lazydev restart` in that terminal is enough. The terminal UI gives the environment of the terminal where it was opened: open it again after a change. What `env` sets in the file wins. Only `COLUMNS`, `LINES` and the names that begin with `LAZYDEV_` are left out, because they describe the terminal and LazyDev itself. To put a variable of your terminal in a value of the file, see [Variables of your environment](#variables-of-your-environment).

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

The whole command runs inside the prefix, in the folder of the service. What `env` sets also wins over what `mise.toml` or `.envrc` sets. `PATH` is the exception: the prefix has the last word on it, because that is how it gives the right tools. For a tool that only the startup files of your shell provide, write `shell: zsh -lc '"$@"' sh`.

## How it works

The first command starts a daemon, one per user, which owns the services. They keep running when the terminal closes. Stopping a service stops every process that it started: first with SIGTERM, then by force after 10 seconds. If the daemon crashes, the next command starts a new one, which stops the processes and the containers left behind.

The daemon listens on a Unix socket that only you can open, never on a TCP port. The socket, the state, the list of recent workspaces, the originals of the [files](#config-files) that LazyDev changed and the logs live in `~/.local/state/lazydev`. Set `LAZYDEV_HOME` to move them, for example to run a second and separate LazyDev. The environment of your terminal is not written there: the daemon keeps it in memory. What the services print is written there, in the `logs` folder. The daemon has a log of its own, `daemon.log`, limited to 1 MB plus the 1 MB before it in `daemon.log.1`. Only you can read this folder and each file in it: the daemon checks it at every start, also for the files of an older version.

## Drive it from a script or an agent

An AI agent or a script can do everything with the command line alone. `lazydev guide` prints a short guide for it: the format with an example of each feature, the usual commands, how to find out why something fails, and a paragraph to paste in the `AGENTS.md` or `CLAUDE.md` of a project.

```sh
lazydev init                          # write a commented lazydev.yaml, and lazydev.schema.json beside it
lazydev validate                      # check the file without starting anything
lazydev up --wait --json              # start, and answer once everything is ready or something failed
lazydev render orders                 # the command, variables and files that orders would receive, secrets masked
lazydev logs orders --stderr -n 50    # its last errors
```

Without a terminal, LazyDev shows no colour, no animation and asks no question. `NO_COLOR` turns the colours off on a terminal too.

### Wait for the services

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

### Errors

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

### Check a file

`lazydev validate` reads the file, those that it includes and the templates of its files, and reports every mistake at once, with the file, the line, the reason, and the name that was probably meant for a key, a service, a mode, a config or a field of `${...}`. It needs neither the daemon nor Docker. `lazydev validate other.yaml` checks another file, and `lazydev validate -` reads the standard input as if it was the `lazydev.yaml` of the current folder. It reads the [local file](#your-own-file-and-secrets) beside the file too, and its mistakes name it. A folder that does not exist on this machine, two services with the same port, or a local file that git does not ignore, are warnings: the file may still be right. Whether a command works or a port is free, only a start tells.

`lazydev schema` prints the [JSON Schema](https://json-schema.org) of the format, with a description of every key. It comes from the parser itself. `lazydev init` writes it as `lazydev.schema.json` beside the file, and the first line of the file points to it, so that editors with the YAML language server check and complete the file without a network:

```
# yaml-language-server: $schema=./lazydev.schema.json
```

After an upgrade of LazyDev, `lazydev schema > lazydev.schema.json` updates it.

### Every action of the terminal UI has its command

| In the terminal UI | On the command line |
| --- | --- |
| `space` on a service | `lazydev up orders`, `lazydev down orders` |
| `space` on a workspace | `lazydev -w shop up`, `lazydev -w shop down` |
| `r`, `R` | `lazydev restart orders`, `lazydev restart` |
| `m` | `lazydev mode orders`, then `lazydev mode orders integration` |
| `c` | `lazydev config orders`, then `lazydev config orders debug` |
| `p` | `lazydev preset`, then `lazydev preset front-only` |
| `D` in the Databases panel | `lazydev db reset orders-db --yes` |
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
| `local_files` | The paths of the [local files](#your-own-file-and-secrets) that complete it. |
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

Without `--json`, errors go to the standard error, followed by a hint when there is something to do. With `--json`, they go to the standard output in the shape of [errors](#errors).

## License

MIT
