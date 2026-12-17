# Shop, a demo of LazyDev

An Angular page, three small Node.js services and a Postgres. Each service runs on your machine or in an integration environment, and the page shows at once where each answer comes from.

```mermaid
flowchart LR
  subgraph machine [Your machine]
    web[web, Angular<br/>14200]
    orders[orders<br/>13001]
    billing[billing<br/>13002]
    catalog[catalog<br/>13003]
    db[(orders-db, Postgres<br/>15432)]
  end
  subgraph integration [Fake integration environment, 18080]
    remote["/orders, /billing, /catalog"]
  end
  web --> orders & catalog
  web -- "proxy of ng serve" --> billing
  orders --> db & catalog & billing
  billing -. "lazydev mode billing integration" .-> remote
```

The integration environment is one more process of this demo, so nothing leaves your machine.

## What it needs

- Node.js 24.15 or later, or 22.22.3 or later, with npm
- Docker, for Postgres
- the `lazydev` command: see [Install](../../README.md#install), or at the root of this repository: `go build ./cmd/lazydev`, then `export PATH="$PWD:$PATH"`

## Step by step

### 1. Start everything

```sh
cd examples/shop
npm ci                             # once, it installs Angular and the Postgres client here
lazydev validate                   # checks the files, starts nothing
lazydev up --wait --timeout 5m     # ends once everything is ready
```

The first start downloads Postgres, then fills it with three orders. Then open http://localhost:14200: the three panels are green and say `local`.

Without `--wait`, `lazydev up` gives the terminal back after 2 seconds and the start goes on, which `lazydev status` follows. When a service fails, `--wait` ends with code 4 and shows its last lines.

`lazydev` alone opens the terminal UI, which does the same as the commands below. Keep it next to the browser. `m` switches a service, `c` chooses its config, `p` a preset, and `?` lists the keys.

### 2. Send billing to integration

```sh
lazydev mode billing integration --wait
```

The Billing panel turns violet and says `integration`. The invoice numbers of the orders change from `LOC-3` to `INT-3`, because `orders` calls billing too.

LazyDev wrote the new address in the files of the two services that use billing, and restarted them. The others keep their process:

```
web: restarted, for proxy.conf.json
orders: restarted, for config.json
billing: stopped, because it is remote (integration) now
```

`lazydev mode billing --default --wait` brings it back.

### 3. Keep the data

Press Order in the page, then:

```sh
lazydev down
lazydev up --wait
```

Your order is still there. The script that gave the first three orders did not run again, because the database is not new any more. To start from a new one: `lazydev db reset orders-db --yes`.

### 4. Choose another config

```sh
lazydev config catalog sale --wait     # 20 % off, in config.json
lazydev config orders debug --wait     # prints each SQL query
lazydev logs orders --tail 20
```

`lazydev config --default --wait` forgets both choices.

### 5. Choose a preset

A preset sets the mode and the config of every service at once:

```sh
lazydev preset                        # the presets, and what each would change now
lazydev preset front-only --wait
```

Only the page runs here now, next to the fake integration environment. The database stopped, because nothing on this machine needs it. `debug-orders` runs `orders` here with its `debug` config, the rest in integration. `lazydev preset --default --wait` brings back the choices of the file.

### 6. Make it yours

```sh
cp lazydev.local.yaml.example lazydev.local.yaml
lazydev validate
lazydev restart --wait
```

`lazydev.local.yaml` changes the shop for you only, and git ignores it. The example moves the page to http://localhost:14300 and gives `orders` its debug logs. Its line `preset:` would make `front-only` your default preset.

The password of the database is a secret. It comes from `SHOP_DB_PASSWORD` in your terminal, or is `dev`, and LazyDev hides it:

```console
$ lazydev config orders
...
DATABASE_URL   postgres://postgres:********@localhost:15432/postgres
...
******** hides a secret. To see it: lazydev config orders --reveal
```

Postgres only reads it when its data is new, so another password needs `lazydev db reset orders-db --yes`.

### 7. Stop

```sh
lazydev down        # the data stays
```

To remove the data too, run `lazydev db reset orders-db --yes` or delete its volume, which `docker volume ls --filter label=lazydev.service` shows.

## How each service gets its addresses

| Service | Reads | In `lazydev.yaml` |
| --- | --- | --- |
| `billing` | variables | `env` |
| `catalog` | `config.json` | `files`, with `set` |
| `orders` | both: variables for the database and the logs, `config.json` for the rest | `env` and `files` |
| `web` | `environment.development.ts` and `proxy.conf.json` | `files`, with `template` |

LazyDev writes these files before each start, so git ignores them. Look at `services/orders/config.json` before and after a switch. The models of the two files of `web` are `web/environment.lazydev.ts.tmpl` and `web/proxy.lazydev.json.tmpl`.

## A remote API that refuses localhost

A browser only gives the answer of another server to the page when that server allows it (CORS). Deployed servers often do not allow `http://localhost`. Here, the `catalog` and the `orders` of integration do, and `billing` does not.

So the page calls `catalog` and `orders` at their own address, from `environment.development.ts`, and `billing` at `/api/billing`. This address belongs to `ng serve`, which passes the request on to the real one. For the browser, it is the same server. The real address is in `proxy.conf.json`.

`ng serve` reads `proxy.conf.json` only when it starts. So after a switch of `billing`, `web` has to restart, which LazyDev does, and the open page then loads again by itself. A change of `environment.development.ts` alone would not need it, because `ng serve` watches that file, but `on_change: none` is for a whole service, so `web` keeps the restart.

## Ports

They are the usual ones plus 10000, so that they rarely clash with your other projects. When one is taken, `lazydev up` says by what. To change one, give the service another `port` in your `lazydev.local.yaml`, as the example does for `web`: everything else refers to it. The port of the fake integration environment, 18080, is in `integration/lazydev.yaml` and in the three `remotes` of `lazydev.yaml`. To change it, write `integration/lazydev.local.yaml` and the `remotes` in yours.

## The files

| Path | What it is |
| --- | --- |
| `lazydev.yaml` | The workspace. Start here. |
| `lazydev.local.yaml.example` | What a person may change for themselves, in a `lazydev.local.yaml`. |
| `integration/` | The fake integration environment: one process, in a workspace of its own that the first one includes. With real servers, you would only have their addresses in `remotes`. |
| `services/` | The three services, one file each, and `orders/seed.js`, which fills a new database. |
| `web/` | The page. |
