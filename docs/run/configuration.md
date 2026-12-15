---
test: demo
---

# Configuration

bobr reads its server config from `BOBR_*` environment variables only, and the CLI finds its server and key in two more variables or a config file. This page lists what is required, the main variables with their defaults, how the CLI connects, and the project settings that live in the registry instead of the environment.

## How bobr reads its config

`bobr serve` reads the environment once, when it starts. There is no config file for the server and no command-line flag. It trims the spaces around each value, and when a variable is missing or malformed it names every problem at once and exits 2 without serving. To change a variable, change it and restart bobr; under Compose, edit `.env` and run `docker compose up -d` again.

Two variables are required by `bobr serve`:

| Variable | What it holds |
| -- | -- |
| `BOBR_DATABASE_URL` | the Postgres URL, such as `postgres://bobr:<password>@db.example.com:5432/bobr` |
| `BOBR_MASTER_KEY` | the base64 of 32 random bytes (`openssl rand -base64 32`), which seals the vendor keys, the secrets, the captures and the sign-in cookies |

The release `compose.yaml` builds `BOBR_DATABASE_URL` from `POSTGRES_PASSWORD` in `.env`, so there you set `BOBR_MASTER_KEY` and `POSTGRES_PASSWORD` only.

## The main variables

Every other variable is optional. An empty value counts as unset. The [configuration reference](../reference/config.md) lists every variable; these are the ones you are most likely to set.

### Listening and the public URL

| Variable | Default | Meaning |
| -- | -- | -- |
| `BOBR_LISTEN` | `:8080` | the address `bobr serve` listens on, such as `127.0.0.1:8080`; `:8080` is every interface |
| `BOBR_PUBLIC_URL` | none | the URL people open the app at, such as `https://bobr.example.com`; required for OpenID Connect sign-in |
| `BOBR_PORT` | `8080` | Compose only: the port on `127.0.0.1` of the host that `compose.yaml` publishes bobr on |

### The database and the ledger

| Variable | Default | Meaning |
| -- | -- | -- |
| `BOBR_DATABASE_URL` | none, required | the Postgres URL; bobr retries for up to 30 seconds while the database is still starting |
| `BOBR_LEDGER_SPILL` | `<user cache folder>/bobr/ledger-<port>.ndjson` | the file for call rows the database cannot take yet; bobr writes them later. Keep it on a disk that survives a restart. The release `compose.yaml` sets `/home/nonroot/ledger-spill.ndjson`, in the bobr home volume |

Each bobr process opens the connection pool the URL sizes (`pool_max_conns`, by default the larger of 4 and the number of CPUs), one more connection for the background jobs' locks, and up to 3 for the key check and the tenant key check. Count all of them when you size the database's `max_connections`.

The key check looks up the key of each request in the database, so a revoked key stops at once on every process ([Two processes on one database](two-processes.md#how-the-two-work-on-one-database)). It batches the lookups: each process runs one key check query at a time, which looks up every key that the requests waiting for it send, up to 1,000 different keys. So the database sees about one key check query per round trip from each process, however many requests and different keys call it. A key that bobr does not hold, such as a made-up one, is refused from memory with no lookup.

Measured with `GET /v1/models` on one machine, with a round trip to the database of about 0.45 ms:

| | requests a second | median at 64 requests at once | median at 512 at once |
| -- | -- | -- | -- |
| one key | 14,000 to 31,000 | 3 ms | 4 to 8 ms |
| 512 keys at once | 13,000 to 28,000 | 3 to 4 ms | 7 to 11 ms |

The tenant key check works the same way for a call that would run on a tenant's own key ([Tenancy](../tenancy.md#when-a-tenants-key-fails)): before the call is sent, the process checks that key in the database, in batches, on the same connections, so a revoked tenant key stops at once on every process too. A call on the operator's keys only makes no check.

### Keys and sign-in

| Variable | Default | Meaning |
| -- | -- | -- |
| `BOBR_MASTER_KEY` | none, required | the base64 of 32 bytes that seals what bobr stores encrypted; never change it on a database that holds keys |
| `BOBR_BOOTSTRAP_TOKEN` | none | when set, creating a project (`bobr init`) needs it; when unset, only the first project can be created |
| `BOBR_OIDC_ISSUER` | none | the OpenID Connect issuer URL; setting it turns sign-in on, and then `BOBR_OIDC_CLIENT_ID` and `BOBR_PUBLIC_URL` are required |
| `BOBR_OIDC_CLIENT_ID`, `BOBR_OIDC_CLIENT_SECRET` | none | the client bobr is registered as at the issuer |
| `BOBR_OIDC_ALLOWED_DOMAINS` | any | comma-separated email domains that may sign in |

[Security](security.md) covers sign-in and the project members who may use it.

### Timeouts and limits

| Variable | Default | Meaning |
| -- | -- | -- |
| `BOBR_SHUTDOWN_TIMEOUT` | `120s` | how long a stopping `bobr serve` waits for the calls in flight and the open [realtime sockets](../realtime.md#when-bobr-stops) before it cuts them off, as a Go duration such as `5m` |
| `BOBR_STREAM_IDLE_TIMEOUT` | `60s` | the longest a streamed answer may go without a chunk from its vendor before the attempt ends with `timeout` |
| `BOBR_BODY_BUDGET` | `512MiB` | the most bytes of call request bodies one process holds at once; at least `32MiB` |
| `BOBR_MEDIA_MAX_BYTES` | `100MiB`, or `BOBR_BODY_BUDGET` when that is smaller | the largest body a media route (audio, OCR, images) reads; from `1MiB` to `BOBR_BODY_BUDGET` |
| `BOBR_SPEECH_MAX_BYTES` | `25MiB` | the largest speech answer bobr holds; from `1MiB` to `1GiB` |
| `BOBR_REALTIME_MAX_SOCKETS` | `256` | the realtime sockets one process holds at once; from 1 to 100000; one over it is refused with 503 `limited` |
| `BOBR_BATCH_TICK` | `10s` | how often the batch scheduler runs a round; at least `1s` |
| `BOBR_BATCH_WORKERS` | `32` | the sync and flex batch rows one process runs at once; at least 1 |

Give each bobr process about 1 GiB of memory on top of `BOBR_BODY_BUDGET`.

### Outbound requests

| Variable | Default | Meaning |
| -- | -- | -- |
| `BOBR_OUTBOUND_PRIVATE` | `allow` | `deny` refuses vendor and webhook URLs that reach loopback or private addresses; link-local and cloud metadata addresses are refused either way |
| `BOBR_MEDIA_FETCH` | `on` | `off` stops bobr from fetching a media URL for a vendor that needs the bytes; such a URL is then refused |

### Logging

| Variable | Default | Meaning |
| -- | -- | -- |
| `BOBR_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

`bobr serve` writes its log as JSON lines on standard error. Under Compose, `docker compose logs bobr` shows them.

### The model catalog

`BOBR_CATALOG_DIR` (the folder a `file` catalog source reads, an absolute path), `BOBR_CATALOG_OFFLINE` (`true` fetches no public model catalog, default `false`) and `BOBR_CATALOG_ADMIN_PROJECT` (the project whose catalog sources every project shares, default the oldest project) set where bobr's model catalog comes from. The [catalog file format](../catalog-file.md) describes the files.

## Check what the server runs

`bobr status` asks the server whether it serves your project, which version it runs, and when it stops sending to a vendor that keeps failing ([Models, vendors and routes](../concepts/models-vendors-and-routes.md#retry-a-vendor-through-a-short-outage)):

```sh test
bobr status
```

```text output
ready: true
project: demo
version: <any>
last change: <any>
circuit: opens after 5 failures in a row for 30s; a billing or key failure skips the vendor for 5m; never open over 1h
```

`bobr version` prints the version of the CLI itself, which can differ from the server's:

```sh test
bobr version
```

```text output
bobr <any>
```

## How the CLI connects

The `bobr` CLI reads two variables of its own:

- `BOBR_URL`: the server, default `http://127.0.0.1:8080`.
- `BOBR_KEY`: the key it sends, as `Authorization: Bearer <key>`.

Whatever is unset comes from `$HOME/.config/bobr/config.json`, which `bobr init` writes with the URL and the admin key it created. The saved key is sent only to the saved URL: with `BOBR_URL` set to another server and no `BOBR_KEY`, the CLI sends nothing and exits 3 with the error code `config` ([Troubleshooting](troubleshooting.md)). `bobr mcp` connects the same way. The [CLI page](../cli.md) has the rest of the output contract.

## Project settings

Some config belongs to a project, not to the server: it lives in the registry as the `settings` object named `project`, so it is audited and revertible like any other change, and every bobr process on the database serves the same. Read it with `bobr get settings project`. On the demo it has never been written, so it is version 0 and empty:

```sh test
bobr get settings project
```

```text output
settings project, version 0: not stored (never written, or deleted)
{}
```

Its main fields:

| Field | Meaning |
| -- | -- |
| `defaults` | the settings every operation starts from (model, thinking, max tokens and more); a group, the operation, a variant and an override each change them in turn |
| `capture_days` | how many days captured call text is kept; 0 or unset means 30 |
| `change_webhook_url` | a URL bobr posts each registry change to |
| `webhook_secret_ref` | the name of the secret that signs those posts, in the `X-Bobr-Signature` header |
| `members` | who may sign in to the app, and with which role ([Security](security.md)) |

Only an `admin` key changes the settings. `bobr set settings project --patch` merges a JSON patch into them, with a reason:

```sh test
bobr set settings project --patch '{"capture_days": 14}' --reason "docs: keep captures 14 days"
bobr get settings project --json | jq .spec
```

```text output
settings project is now version 1 (change <any>)
{
  "capture_days": 14
}
```

`bobr member set` changes the members without writing the patch by hand.

## Next

- [Security](security.md): keys, roles, sealed secrets and sign-in.
- [Two processes](two-processes.md): two `bobr serve` processes on one database.
- [Configuration variables](../reference/config.md): the full list.
