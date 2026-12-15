---
test: demo
---

# Troubleshooting

This page finds out what is wrong when bobr or a call through it does not work. Start with two checks, the health check and `bobr status`, then read the CLI's exit code and error code, and look up the symptom in the list of common problems below.

## Start with two checks

`GET /healthz` needs no key and does not read the database. It answers when the process is up and serving HTTP:

```sh test
curl -fsS "$BOBR_URL/healthz"
```

```text output
{"ok":true,"sign_in":"key"}
```

`bobr status` needs a key of role `read` or higher, and asks the database. `"ready": true` says bobr reads its database and serves your key's project:

```sh test
bobr status --json
```

```text output
{
  "ready": true,
  "version": "<any>",
  "project": "demo",
  "last_change_id": <any>,
  "skipped_objects": [],
  "breaker": {
    "failures": 5,
    "cool_down_ms": 30000,
    "vendor_cool_down_ms": 300000,
    "max_open_ms": 3600000,
    "slow_timeout_ms": 5000
  }
}
```

Read the two together:

| `/healthz` | `bobr status` | Means |
| -- | -- | -- |
| no answer | exit 4, `unreachable` | the process is not running, or `BOBR_URL` points elsewhere: see [bobr does not start](#bobr-does-not-start) |
| answers | exit 3 | the key: see [`unauthorized`](#unauthorized) and [`config`](#config-exit-3) |
| answers | `"ready": false` | bobr is up but cannot read the database: its log says why |
| answers | `"ready": true` | bobr is fine; look at the call itself |

`skipped_objects` lists the registry objects bobr stored but cannot read, because they do not decode. bobr serves the rest of the registry without them, and its log names each one.

`breaker` gives the circuit breaker's thresholds: how many failures in a row open a vendor's circuit and for how long, in milliseconds ([Models, vendors and routes](../concepts/models-vendors-and-routes.md#retry-a-vendor-through-a-short-outage)).

## Exit codes

Every `bobr` command ends with one of these exit codes, which tell you what to do next. `bobr schema --json` prints them:

```sh test
bobr schema --json | jq '.exit_codes'
```

```text output
[
  {
    "code": 0,
    "meaning": "success, a \"no change\" answer included"
  },
...
  {
    "code": 8,
    "meaning": "a check could not decide yet"
  }
]
```

| Code | Meaning | What to do |
| -- | -- | -- |
| 0 | success, a "no change" answer included | go on |
| 1 | a local or internal error: standard input, printing or saving failed | read the message; fix the local problem |
| 2 | usage error: unknown command, unknown or missing flag, bad value; nothing was sent | fix the command line; `bobr <command> --help` or `bobr schema` |
| 3 | no usable config or key, or bobr rejected the key (401) | fix `BOBR_URL`, `BOBR_KEY` or the config file; do not retry as is |
| 4 | bobr could not be reached or did not answer in time | check that bobr runs and `BOBR_URL` is right; retry |
| 5 | bobr answered a 4xx error other than 401 and 429, or an answer that ignored an argument | do not retry the same command: read `error.code` and change the request |
| 6 | bobr answered 429 or a 5xx error | retry later; for a 5xx, read the server's log |
| 7 | a check ran and failed | read what failed; fix it; do not retry as is |
| 8 | a check could not decide yet | retry later, or decide by hand |

With `--json`, a failing command prints one JSON value with `error.code` and `error.message`. Without it, it prints `error: <code>: <message>` on standard error.

## Error codes

The CLI writes these codes itself, for failures that are not an answer from bobr:

| Code | Exit | When |
| -- | -- | -- |
| `usage` | 2 | the command line is wrong |
| `config` | 3 | no usable connection: the config file, a URL that is not `http://` or `https://`, `BOBR_URL` without `BOBR_KEY`, no key at all, `HOME` |
| `unreachable` | 4 | no answer from bobr |
| `local` | 1 | a local step failed: standard input, a file to read, printing, saving |
| `unsupported` | 5 | bobr answered without doing what an argument asked, as a server older than the argument does: `bobr eval list --tenant` against a server before v0.2.8, or `bobr eval list --operation` against a server older than the operation filter; upgrade the server |
| `http` | 3, 5 or 6 | an error answer whose body is not JSON, usually from a proxy in front of bobr or a `BOBR_URL` that points at another server |

Every other code comes from bobr: `unauthorized` (401, exit 3); `forbidden` (403), `not_found` (404), `invalid` (400, 413), `conflict` (409) and `check_failed` (409), exit 5; `internal` (500) and `unavailable` (503), exit 6; and `no_change` (200, exit 0). The [CLI page](../cli.md) has the full output contract.

## Common problems

### bobr does not start

- **Symptom:** `bobr serve` exits at once, or the container keeps restarting. `docker compose logs bobr` shows why.
- **Cause and fix:**
  - A `config:` line names each missing or malformed variable, and bobr exits 2: set them ([Configuration](configuration.md)). `BOBR_MASTER_KEY` must be the base64 of exactly 32 bytes.
  - `database:` means bobr could not connect. While it cannot reach the database, or the database answers that it is still starting, it retries once a second for 30 seconds, so a wrong host fails only after those 30 seconds. An error Postgres answers with, such as a wrong password, fails at once. Check `BOBR_DATABASE_URL`.
  - `migrate:` names the migration that failed ([Upgrades and migrations](upgrades-and-migrations.md#migrations)).
  - An address already in use: another process holds the port of `BOBR_LISTEN`.

### `config` (exit 3)

- **Symptom:** a command exits 3 with the code `config`, such as `BOBR_URL is http://bobr-b:8080, but the key in .../config.json was saved for http://bobr-a:8080`.
- **Cause:** `BOBR_URL` names another server than the one `bobr init` saved the key for, and `BOBR_KEY` is unset. The CLI sends the saved key only to the saved URL, so it sends nothing.
- **Fix:** set `BOBR_KEY` to a key for that server, or unset `BOBR_URL` to use the saved one:

```sh
BOBR_URL=http://bobr-b:8080 BOBR_KEY=<a key for bobr-b> bobr status
```

- **Symptom:** a command exits 3 with `no API key`.
- **Cause:** neither `BOBR_KEY` nor the config file holds a key. The CLI says so instead of sending a request bobr would refuse:

```sh test exit=3
BOBR_KEY= HOME=/nonexistent bobr status --json
```

```text output
{
  "error": {
    "code": "config",
    "message": "no API key: set BOBR_KEY, or run bobr init to create a project and save its key"
  }
}
```

- **Fix:** set `BOBR_KEY` to a key an admin made for you with `bobr key create`, or, on a new server, run `bobr init` to create a project and save its first key.

### `unreachable` (exit 4)

- **Symptom:** a command exits 4 with the code `unreachable`.
- **Cause:** nothing answers at `BOBR_URL`: bobr is not running, it listens on another address, or a proxy or firewall is in between. Here the key is set, so the config check passes, and nothing listens on port 9:

```sh test exit=4
BOBR_URL=http://127.0.0.1:9 bobr status --json
```

```text output
{
  "error": {
    "code": "unreachable",
    "message": "cannot reach bobr at http://127.0.0.1:9: <any>"
  }
}
```

- **Fix:** check `curl -fsS "$BOBR_URL/healthz"` from the same machine. Under Compose, bobr listens on `127.0.0.1` of the host only, so another machine cannot reach it without a proxy.

### `unauthorized`

- **Symptom:** a command exits 3, or a call answers 401, with the code `unauthorized`.
- **Cause:** the key is wrong, cut short, or revoked:

```sh test exit=3
BOBR_KEY=bobr_not_a_real_key bobr status --json
```

```text output
{
  "error": {
    "code": "unauthorized",
    "message": "invalid API key"
  }
}
```

- **Fix:** use a live key of the project. An admin sees the keys, by name and prefix, with `bobr key list`, and creates a new one with `bobr key create`.

### `forbidden`

- **Symptom:** a command exits 5, or a call answers 403, with the code `forbidden`.
- **Cause:** the key's role is below what the request needs: a `call` key on an admin route, a `read` key on a change, or a `change` key on a change only an admin may make, such as a vendor, the settings, `sensitive`, a capture setting or a locked family. A key bound to a tenant may also not use some routes. The message names the role it needs.
- **Fix:** ask someone with an `admin` key to make the change, or for a key with the role it needs ([Security](security.md)). Do not work around it.

### `not_found` for an operation

- **Symptom:** `bobr op show <name>` exits 5 with the code `not_found`:

```sh test exit=5
bobr op show no.such.op --json
```

```text output
{
  "error": {
    "code": "not_found",
    "message": "operation no.such.op does not exist"
  }
}
```

- **Cause:** usually a typo. A call that sends an operation the registry does not know is not refused: bobr registers it in the group `unsorted` and runs the model the request names. So a typo in an app's `X-Bobr-Operation` header shows up as a new operation in that group, not as an error.
- **Fix:** list the operations and look for one in `unsorted` you did not mean to make:

```sh test
bobr list operation
```

```text output
NAME            VERSION  UPDATED_AT            UPDATED_BY
support.triage  1        <any>  admin
```

Fix the name in the app, then delete the stray operation with `bobr delete operation <name> --reason ...`.

### A vendor failing

- **Symptom:** calls answer 502 or another error, or `X-Bobr-Fell-Back: true` says an attempt failed before the one that answered.
- **Cause:** the vendor refused or failed the attempt. Every attempt leaves a ledger row with its `error_kind` and the vendor's `http_status`. On the demo, make the fake vendor fail the next request with a 500, then call:

```sh test
curl -sS -X POST "$BOBR_FAKE_URL/_fake/script" -d '[{"status": 500}]' > /dev/null
curl -sS -o /dev/null -w '%{http_code}\n' "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}'
```

```text output
502
```

`bobr calls list --status error` lists the failed attempts. The ledger writes a row a moment after the answer, so this waits up to 5 seconds for it, then shows it with `bobr calls show`:

```sh test
for i in 1 2 3 4 5 6 7 8 9 10; do
  id=$(bobr calls list --status error --limit 1 --json | jq -r '.calls[0].id // empty')
  [ -n "$id" ] && break
  sleep 0.5
done
bobr calls show "$id"
```

```text output
...
vendor: fake-a
vendor_model: small-1
status: error
error_kind: server_error
...
http_status: 500
...
```

- **Fix:** `error_kind` says what failed. A `rate_limit`, `server_error` or `timeout` from one vendor is what a second vendor in the model's route is for ([Models, vendors and routes](../concepts/models-vendors-and-routes.md)). `auth` means the vendor refused its key: set it again with `bobr vendor key set <vendor> --value -`. `budget` and `limited` mean bobr itself held the call back, before any vendor saw it. A vendor URL that reaches a private address is refused when `BOBR_OUTBOUND_PRIVATE` is `deny`.

### Reading the logs

`bobr serve` writes JSON lines on standard error, one per request and one per event. Under Compose:

```sh
docker compose logs bobr
docker compose logs -f --since 10m bobr
```

Set `BOBR_LOG_LEVEL=debug` in `.env` and run `docker compose up -d` for more detail, and set it back to `info` after: the default `info` level already logs every request with its route, status and time. A request's line names its key by the key's name, never the key itself.

## Next

- [CLI](../cli.md): the output contract, every JSON shape.
- [Configuration](configuration.md): every variable `bobr serve` reads.
- [The ledger](../concepts/the-ledger.md): what a call row holds.
