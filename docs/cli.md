---
test: demo
---
# The bobr CLI

The `bobr` CLI drives a bobr server from a terminal or a script: it reads and changes the registry, lists calls and changes, and describes every command as JSON for a coding agent. This page covers installing it, connecting it to a server, reading and changing an operation, and the output contract every command keeps.

## Install

The CLI is the same `bobr` binary as the server: `bobr serve` runs the server, and most other commands talk to one. Get it one of two ways:

- **A release archive.** Each release of `Ken-Technology/bobr` on GitHub has an archive `bobr_<version>_<os>_<arch>.tar.gz` for Linux and macOS (`linux` or `darwin`) on `amd64` and `arm64`, and `checksums.txt` with the SHA-256 of each. The archive holds `bobr` and `fakevendor` at its top, with `LICENSE`, `THIRD_PARTY_NOTICES` and `README.md`.
- **From a checkout.** `make build` writes `bin/bobr` and `bin/fakevendor`. It fetches the pinned Go version by itself.

Download the archive and `checksums.txt`, check the archive's SHA-256, then unpack `bobr` (on macOS, `shasum -a 256` in place of `sha256sum`):

```sh
version=1.2.3
base="https://github.com/Ken-Technology/bobr/releases/download/v$version"
curl -fsSLO "$base/bobr_${version}_linux_amd64.tar.gz"
curl -fsSLO "$base/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
tar -xzf "bobr_${version}_linux_amd64.tar.gz" bobr
```

Put `bobr` on your `PATH` and check it:

```sh test
bobr version
```

```text output
bobr <any>
```

[Install](install.md) covers running the server itself.

## Connect

The CLI reaches bobr at `BOBR_URL` (default `http://127.0.0.1:8080`) with the key in `BOBR_KEY`. Whatever is unset comes from `$HOME/.config/bobr/config.json`, which `bobr init` writes. A URL whose host is `localhost` connects to `127.0.0.1`, and to `::1` only on a machine with no IPv4 loopback, where the dial to `127.0.0.1` fails and no network interface holds `127.0.0.1`: `localhost` resolves to `::1` first on many machines, and another process that holds the port on `::1` would get the key. The `Host` header and the TLS server name stay `localhost`. This holds for every command, `bobr mcp` and `bobr eval run` included, and for a config file saved with a `localhost` URL. To reach a bobr that listens on `::1` alone, use `http://[::1]:<port>`. The saved key is sent only to the saved URL: with `BOBR_URL` set to another server, set `BOBR_KEY` too, or the command exits 3. With no key at all, a command exits 3 with `no API key: set BOBR_KEY, or run bobr init to create a project and save its key`, and sends nothing.

On a fresh server, `bobr init` creates the first project and its first admin key:

```sh
BOBR_URL=https://bobr.example.com bobr init --project acme
```

```text
Created project acme.
Admin key (shown once, saved to /home/you/.config/bobr/config.json):
bobr_...
```

The key is shown this once. `bobr init` saves it with the server's URL in `$HOME/.config/bobr/config.json`, as `{"url": "...", "key": "..."}`, in a folder of mode 0700 and a file of mode 0600. It refuses to replace an existing file (exit 1) unless you pass `--force`. With `--json` it prints `{"project", "key", "config_path"}`.

- `BOBR_URL` and `BOBR_KEY` win over the file, one by one: set both to use another key or server for one command, with no file at all.
- A server without `BOBR_BOOTSTRAP_TOKEN` lets anyone create its first project, and refuses every other one. When the server sets `BOBR_BOOTSTRAP_TOKEN`, each new project needs it: set the same `BOBR_BOOTSTRAP_TOKEN` in your shell, and `bobr init` sends it as `Authorization: Bearer <token>`.

`bobr whoami` says which key you send, its project and its role:

```sh test
bobr whoami
```

```text output
admin (key) in project demo, role admin
```

`bobr status` says whether the server serves your project, its last change, and when it stops sending to a vendor that keeps failing (`breaker`):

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

## Read and change, by example

These commands run on the demo, whose operation `support.triage` runs on the model `small-1` with the thinking level `low`:

```sh test
bobr op show support.triage --json
```

```text output
{
  "project": "demo",
  "kind": "operation",
  "name": "support.triage",
  "version": 1,
  "spec": {
    "group": "support",
    "type": "chat",
    "settings": {
      "model": "small-1",
      "thinking": "low"
    }
  },
  "updated_at": "<any>",
  "updated_by": "admin"
}
```

Try the thinking level `high` with a dry run first. bobr checks the change and answers with what it would write: `object`, the operation as it would be, and `change`, the change row with change `id` 0. It writes nothing, so the stored operation is still on `low`:

```sh test
bobr op set support.triage --thinking high --note "docs: try high" --dry-run --json | jq -r '.change.id, .object.spec.settings.thinking'
bobr op show support.triage --json | jq -r .spec.settings.thinking
```

```text output
0
high
low
```

The same command without `--dry-run` writes it:

```sh test
bobr op set support.triage --thinking high --note "docs: try high"
```

```text output
operation support.triage is now version 2 (change <any>)
```

The change is in the audit trail, with who made it and why:

```sh test
bobr audit list --kind operation --name support.triage
```

```text output
ID<any>NOTE
<any>operation  support.triage  2<any>docs: try high
<any>operation  support.triage  1<any>demo setup
```

`op revert` undoes the operation's newest change, as a new change that can carry a note of its own:

```sh test
bobr op revert support.triage --note "docs: back to low"
bobr op show support.triage --json | jq -r .spec.settings.thinking
```

```text output
operation support.triage is now version 3 (change <any>)
low
```

## The output contract

The CLI is built for people and for coding agents. An agent reads stdout as JSON and branches on the exit code, so every command keeps four promises. A test (`internal/cli/contract_test.go`) checks all four for every command in the catalog, so a command added later cannot break them unnoticed.

1. **`--json` gives exactly one JSON value on stdout, whatever happens:** success, an error answer, a usage error, a bad config, a server that cannot be reached. The only exception is `--help`, which prints help text: use `bobr schema` for every command as JSON.
2. **Every write has a dry run.** A command that changes config takes `--note`, `--on-behalf-of` and `--dry-run`.
3. **No prompts.** `bobr` never asks a question, in a terminal or out of one. It reads standard input only for an argument given as `-`; the help of each such argument says so.
4. **The exit code says what to do next:** fix the command, fix the config, retry, or stop.

## Exit codes

| Code | Meaning | What to do |
| -- | -- | -- |
| 0 | success, a "no change" answer included | go on |
| 1 | a local or internal error: standard input, printing or saving failed | read the message; fix the local problem |
| 2 | usage error: unknown command, unknown or missing flag, bad value; nothing was sent | fix the command line; `bobr <command> --help` or `bobr schema` |
| 3 | no usable config or key, or bobr rejected the key (401) | fix `BOBR_URL`, `BOBR_KEY` or the config file; do not retry as is |
| 4 | bobr could not be reached or did not answer in time | retry |
| 5 | bobr answered a 4xx error other than 401 and 429, or an answer that ignored an argument | do not retry the same command: read `error.code` and change the request |
| 6 | bobr answered 429 or a 5xx error | retry later |
| 7 | a check ran and failed | read what failed; fix it; do not retry as is |
| 8 | a check could not decide yet | retry later, or decide by hand |

Codes 7 and 8 come only from commands that run a check, and each such command's help says which of them it uses.

Nothing is sent on exit 2, and on exit 3 except when bobr itself rejected the key (401). `bobr help` and `bobr` with no arguments list the same codes.

### Exit codes in practice

An object that does not exist is a 404 from bobr, so exit 5: read `error.code` and change the request rather than retry it.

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

`bobr schema` carries the same table, for a script to read:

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

## JSON shapes

Every example below is what `--json` prints on stdout. Under `--json`, stderr stays empty except for a usage error, where it also gets the command's help for a person. Without `--json`, the same failures print one line on stderr (`error: ...`), or for a usage error the problem and the help.

**Success** is the answer body, as bobr sent it (`{}` when the body is empty):

```sh
bobr op show support.reply --json
```

```json
{
  "kind": "operation",
  "name": "support.reply",
  "version": 1,
  "spec": {"group": "support", "type": "chat", "settings": {"model": "small-1", "thinking": "low", "max_tokens": 512}}
}
```

A write whose new spec equals the stored one answers 200 with `"changed": false` and the code `no_change`. It exits 0: nothing needed doing.

**An error answer from bobr** is its body, and the exit code follows its status (3, 5 or 6). A message that names a header the CLI sends from a flag names the flag instead: the admin API's `X-Bobr-On-Behalf-Of is required for a change key` is `--on-behalf-of is required for a change key`, and the same goes for `X-Bobr-Reason` (`--note`) and `Idempotency-Key` (`--idempotency-key`):

```json
{"error": {"code": "conflict", "message": "operation support.reply exists"}}
```

**A usage error** (exit 2), from an unknown command, an unknown flag, a missing argument, a bad value, an unexpected word, or a `--note` or an `--on-behalf-of` with a line break, which HTTP cannot carry:

```json
{"error": {"code": "usage", "message": "bobr group add: flag provided but not defined: -no-such-flag"}}
```

**No usable config** (exit 3): the config file cannot be read or parsed, the bobr URL is not an `http://` or `https://` URL, `BOBR_URL` names another server than the one the saved key is for and `BOBR_KEY` is unset, there is no key at all (`no API key: set BOBR_KEY, or run bobr init to create a project and save its key`, and nothing is sent), the key (`BOBR_KEY` or the config file) or `BOBR_BOOTSTRAP_TOKEN` holds a line break or another control character, or `bobr init` finds `HOME` unset:

```json
{"error": {"code": "config", "message": "BOBR_URL is http://bobr-b:8080, but the key in /home/dev/.config/bobr/config.json was saved for http://bobr-a:8080; set BOBR_KEY to a key for http://bobr-b:8080, so the saved key is not sent to another server"}}
```

**bobr cannot be reached** or does not answer in time (exit 4):

```json
{"error": {"code": "unreachable", "message": "cannot reach bobr at http://127.0.0.1:8080: Get \"http://127.0.0.1:8080/admin/v1/status\": dial tcp 127.0.0.1:8080: connect: connection refused"}}
```

**A local step failed** (exit 1): standard input or a file argument (`bobr apply <file>`) cannot be read, the answer cannot be printed, `bobr init` refuses to replace the config file or cannot save it:

```json
{"error": {"code": "local", "message": "/home/dev/.config/bobr/config.json exists; pass --force to replace it, or set BOBR_KEY instead"}}
```

When `bobr init` created the project but cannot save the key, the one value is the success body plus the error, so the key is still shown once:

```json
{"project": "demo", "key": "bobr_...", "config_path": "", "error": {"code": "local", "message": "save /home/dev/.config/bobr/config.json: permission denied"}}
```

**An error answer that is not JSON** (exit 3, 5 or 6 by its status), such as a proxy's error page. bobr itself always answers JSON, so this usually means a proxy in front of bobr, or a `BOBR_URL` that points at another server:

```json
{"error": {"code": "http", "message": "HTTP 502: <html><body>Bad Gateway</body></html>"}}
```

### Error codes

The CLI writes these codes itself, for failures that are not an answer from bobr:

| Code | Exit | When |
| -- | -- | -- |
| `usage` | 2 | the command line is wrong |
| `config` | 3 | no usable connection: the config file, a URL that is not `http://` or `https://`, `BOBR_URL` without `BOBR_KEY`, no key at all, `HOME` |
| `unreachable` | 4 | no answer from bobr |
| `local` | 1 | a local step failed: standard input, a file to read, printing, saving |
| `unsupported` | 5 | bobr answered without doing what an argument asked, as a server older than the argument does: `bobr eval list --tenant` against a server before v0.2.8, or `bobr eval list --operation` against a server older than the operation filter |
| `http` | 3, 5 or 6 | an error answer whose body is not JSON |

Every other code comes from bobr, as the admin API documents it (`api/openapi.yaml`): `unauthorized` (401, exit 3), `forbidden` (403), `not_found` (404), `invalid` (400, 413), `conflict` (409) and `check_failed` (409, a promotion check failed), all exit 5; `internal` (500) and `unavailable` (503), exit 6; and `no_change` (200, exit 0).

## Writes: `--dry-run` and `--note`

Every change to config is audited and can be reverted. A write command takes:

- `--dry-run`: bobr checks the change and answers with what it would write, with change `id` 0, and writes nothing. Run it first when you are not sure; the answer shows the object as it would be.
- `--note`: an optional note on the change, kept in its history; `bobr audit list` shows it. `--reason` is its older name. With neither, the change has no note.
- `--on-behalf-of`: the issue or person the change is made for, such as the ticket an agent works on. A key with the change role must give it; without it, bobr answers `invalid: --on-behalf-of is required for a change key` and writes nothing.

```sh
bobr op add support.reply --group support --model small-1 --note "new support flow" --dry-run --json
bobr op add support.reply --group support --model small-1 --note "new support flow" --json
```

A command that sends anything but a `GET` and has no dry run is a decision written down in the contract test (`contractNotAudited`), with the reason it changes no config, like posting ledger rows.

## Any registry object

Five commands work on an object of any kind: `settings`, `vendor`, `model`, `group`, `operation`, `override`, and the kinds other features add, such as `prompt`, `experiment`, `budget`, `rate_limit` and `alert` (`bobr get --help` lists every kind). For `settings` the name is `project`, and it can be left out. Each one is also an MCP tool of the same name, with `kind` and `name` as arguments.

| Command | What it does | Example |
| -- | -- | -- |
| `get <kind> <name>` | shows the object and its spec | `bobr get model small-1` |
| `list <kind>` | lists the objects of a kind, with version and last writer | `bobr list operation` |
| `set <kind> <name>` | merges a JSON patch into the spec (`--patch`), or writes the whole spec (`--spec`); an audited write | `bobr set model small-1 --patch '{"price":{"input":2}}' --note "new price"` |
| `delete <kind> <name>` | deletes the object, which a revert brings back; an audited write | `bobr delete group billing --note "unused"` |
| `revert <kind> <name>` | undoes the object's newest change | `bobr revert model small-1` |

`set` and `delete` take `--expected-version N`: the write answers `conflict` unless the object is at version N (0: it must not exist yet). The settings object always reads as existing: before its first write it is version 0 with the spec `{}`, so `bobr set settings --patch ...` creates it.

On the demo, list the models and show one:

```sh test
bobr list model
```

```text output
NAME<any>
judge-1<any>
small-1<any>
small-2<any>
tiny-1<any>
```

```sh test
bobr get model small-1 --json
```

```text output
{
  "project": "demo",
  "kind": "model",
  "name": "small-1",
  "version": 1,
  "spec": {
...
    "price": {
      "input": 1,
      "output": 2
    },
...
  "updated_by": "admin"
}
```

Merge a patch into `support.triage` with a dry run, which writes nothing:

```sh test
bobr set operation support.triage --patch '{"settings": {"max_tokens": 256}}' --note "docs: cap tokens" --dry-run
```

```text output
dry run: operation support.triage would be version <any>; nothing was written
```

Write it, then undo it with `revert`, which takes the kind and the name:

```sh test
bobr set operation support.triage --patch '{"settings": {"max_tokens": 256}}' --note "docs: cap tokens"
bobr revert operation support.triage --note "docs: no cap"
bobr get operation support.triage --json | jq -c .spec.settings
```

```text output
operation support.triage is now version <any> (change <any>)
operation support.triage is now version <any> (change <any>)
{"model":"small-1","thinking":"low"}
```

A write with a stale `--expected-version` changes nothing and exits 5 with `conflict`: someone changed the object since you read it, so read it again and decide.

```sh test exit=5
bobr set operation support.triage --patch '{"settings": {"max_tokens": 128}}' --expected-version 1 --note "docs: stale write" --json
```

```text output
{
  "error": {
    "code": "conflict",
    "message": "operation support.triage is at version <any>; the write expected version 1"
  }
}
```

`bobr model add swift-3 --tier fake-a --alias acme/Swift-3 --alias swift-3-0101` gives a model other names callers may use for it, matched in any case; repeat `--alias` for each. Change them later with `bobr set model swift-3 --patch '{"aliases": [...]}'`. [Aliases](concepts/models-vendors-and-routes.md#aliases) says how calls read them.

`bobr member set ana@example.com --role admin --note "first admin"` lets a person (or, with `@example.com`, everyone of a domain) sign in to the web app with a role; `member delete` and `member list` remove and show them.

### Where an object is used

Before you replace, rename or delete an object, `bobr refs <kind> <name>` lists every field of another object that names it: which object, the field in words, and the field's id, `<kind>/<name>#<pointer>`, where the pointer (RFC 6901) is the field's place in that object's spec. A model name may be a model or a family, so `refs model` and `refs family` both list it. A project or group default model also lists, under the table, the operations that take it. For `settings` the name is `project`, and it can be left out; its uses are the alerts' notify channels. Fields held outside registry objects, such as stored picks, tenant keys and secrets, are not listed. It is a read, and an MCP tool, `refs`, with `kind` and `name`; the API route is `GET /admin/v1/objects/{kind}/{name}/references`. `bobr rename <kind> <name> <to>` renames an operation, a model, a prompt, a group, a vendor, a budget, an alert, a rate limit, a suite or a judge and rewrites every one of those fields in one change set ([Renames](concepts/renames.md)). `bobr rename-many <kind> --pair <name>=<to>`, with `--pair` once per object, renames many of one kind in one change set, and is the MCP tool `rename_many`.

On the demo, only `support.triage` names `small-1`:

```sh test
bobr refs model small-1
```

```text output
OBJECT                    FIELD  ID
operation support.triage  model  operation/support.triage#/settings/model
```

When a group sets the model, the operations of the group that set none follow it:

```text
OBJECT                   FIELD         ID
group support            model         group/support#/settings/model
operation support.reply  budget model  operation/support.reply#/budget_model
follow group support's model: operation support.classify
```

When nothing names the object, it prints one line, `nothing names <kind> <name>`, such as `nothing names budget team-cap`.

## Batch jobs

A batch job runs one operation on many rows by a deadline, each row on the cheapest lane (`sync`, `flex` or a vendor's `batch` API) that meets it; [Batch jobs](batch.md) explains lanes, deadlines and escalation. Every batch command but `batch submit` is one request and an MCP tool of its words joined by `_` (`batch_create`, `batch_add`, `batch_start`, `batch_close`, `batch_cancel`, `batch_list`, `batch_show`, `batch_results`, `batch_plan`, `batch_explain`, `batch_targets`, `batch_repoll`). A job is not registry config, so the job commands are not audited writes: they take no `--dry-run`, and the `--reason` of `batch cancel` is stored on the job, not on an audit change. `batch repoll` is the one exception: it takes an optional `--note`, `--on-behalf-of` and `--dry-run`, and stores the note and `--on-behalf-of` on the job's `repoll` event, not on an audit change.

| Command | Request | What it does |
| -- | -- | -- |
| `bobr batch create --op <operation>` | `POST /v1/batch/jobs` | creates a draft job, with the flags below and up to 1,000 rows from `--rows`; 201 for a new job, 200 for a repeat of `--idempotency-key` |
| `bobr batch add <id> --rows FILE` | `POST /v1/batch/jobs/{id}/rows` | adds up to 10,000 rows to a job that takes rows: a draft, or a running open job |
| `bobr batch start <id>` | `POST /v1/batch/jobs/{id}/start` | starts a draft: its deadline counts from now |
| `bobr batch close <id>` | `POST /v1/batch/jobs/{id}/close` | closes an open job: it takes no more rows and ends once they are done |
| `bobr batch cancel <id>` | `POST /v1/batch/jobs/{id}/cancel` | cancels the job, with an optional `--reason`; rows not done yet are canceled. Another key's job needs role `change` |
| `bobr batch list` | `GET /v1/batch/jobs` | lists jobs, newest first, filtered by the optional `--state` and `--operation` and paged with `--cursor` and `--limit`: a `call` key sees its own, `read` and above every job of the project. It prints a table, then the next page's cursor, or `no batch jobs`; `--json` prints the answer |
| `bobr batch show <id>` | `GET /v1/batch/jobs/{id}` | shows a job: its state, row counts and cost |
| `bobr batch results <id>` | `GET /v1/batch/jobs/{id}/results` | shows the rows' results in the order they were added, up to 1,000 a page; the optional `--state` filters them, `--after` and `--limit` page them |
| `bobr batch submit <file> --op <operation>` | several | creates, fills and starts a job from a file of any size; CLI only |
| `bobr batch plan --rows FILE --op <operation>` | `POST /v1/batch/plan` | shows the lane, vendor, estimated cost and finish bobr would plan for up to 10,000 rows started now, next to their cost all on sync, with a note for each target it left out; stores nothing. It takes the flags of `batch create` that shape a plan: `--within`, `--deadline`, `--lanes`, `--escalate`, `--max-cost`, `--confidence` and `--max-concurrency` |
| `bobr batch explain <id>` | `GET /admin/v1/batch/jobs/{id}/explain` | lists the job's events, oldest first: each plan, vendor batch, failover, escalation and notification. With `--row <custom_id>`, also that row's attempts from the ledger. Role `read` |
| `bobr batch targets` | `GET /admin/v1/batch/targets` | lists each target (a vendor's route entry in one lane) with its turnaround, cancel time, row failure rate, latency, flex busy rate and batches in flight, `measured` or `prior`; filter with `--model` and `--vendor`. Role `read` |
| `bobr batch repoll <chunk> --note R` | `POST /admin/v1/batch/chunks/{id}/repoll` | polls an abandoned or canceling vendor batch again, so its billed answers are taken; another state is 409 `conflict`. Role `change` |

A job of another `call` key answers `not_found`. The flags of `batch create` set its spec, and only the flags given are sent:

| Flag | Spec key | Value |
| -- | -- | -- |
| `--op` | `operation` | the operation every row runs; required |
| `--within` | `within` | a duration from `5m` to `168h`, counted from the start, sent as given; default `24h` |
| `--deadline` | `deadline` | an RFC 3339 time, 5 minutes to 168 hours ahead; not with `--within` |
| `--lanes` | `lanes` | comma-separated, like `batch,flex,sync`, sent as an array; default all three |
| `--escalate` | `escalate` | `never` (the default) or `auto`, which moves the rows of a late vendor batch to a faster lane and needs `--max-cost` |
| `--max-cost` | `max_cost_usd` | the most the job may spend, in USD |
| `--confidence` | `confidence` | the quantile a vendor's turnaround is read at, 0.5 to 0.999; default 0.95 |
| `--open` | `open` | the job keeps taking rows after the start, until `batch close` |
| `--min-chunk-rows` | `min_chunk_rows` | an open job's rows a vendor batch waits for; default 1000 |
| `--max-wait` | `max_wait_s` | a duration of whole seconds, like `300s`, sent in seconds: the longest an open job's oldest queued row waits |
| `--max-concurrency` | `max_concurrency` | the job's sync and flex rows at once; default 8 |
| `--idempotency-key` | | sent as the `Idempotency-Key` header: a repeat answers the first job |

`--rows` names a JSONL file, or `-` for standard input (over MCP, the argument is the content itself). Each non-empty line is one row, a JSON object, sent in order as the `rows` array: a chat row `{"custom_id": "doc-001", "tenant": "t1", "entity": "e1", "unit": "u1", "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "..."}]}], "max_tokens": 64}}`, or an embedding row `{"custom_id": "doc-002", "embed": {"input": ["..."], "dimensions": 4}}`. `tenant`, `entity` and `unit` are optional, and no vendor sees them or the `custom_id`. A line that is not a JSON object is a usage error (exit 2) that names its line, and so is a file over the command's row cap or with no rows; nothing is sent.

`bobr batch submit FILE` takes `--op`, `--within`, `--deadline`, `--lanes`, `--escalate`, `--max-cost` and `--confidence` as `batch create` does, plus `--format` and `--wait`:

1. It reads the whole file before it sends anything. With `--format native` (the default) each non-empty line is a row as above; with `--format openai` each is an OpenAI batch line, `{"custom_id": ..., "method": "POST", "url": "/v1/chat/completions" or "/v1/embeddings", "body": {...}}`, whose chat body becomes the row's `request` and whose embeddings body's `input` and `dimensions` become its `embed`. A bad line exits 2 with `<file>:<line>: <why>`, and so does a file with no rows.
2. It creates the job with the spec and no rows.
3. It reads the file again and adds the rows in pages of at most 10,000 rows and 30 MiB. bobr skips a row whose `custom_id` the job already holds or the file repeats; without `--json`, stderr says how many.
4. It starts the job, and without `--wait` prints it and exits 0.
5. With `--wait` it reads the job every 2 seconds until it is `completed` or `canceled`, then prints it and exits 0, whatever its rows did: the job's `counts` say how many succeeded, failed or were canceled. Without `--json`, each read prints a progress line on stderr.

A request that fails exits with its code (3 to 6, as above). When the job was already created, stderr also says `job <id> is left as it is; cancel it with: bobr batch cancel <id>`. Ctrl-C exits 1 and, once the job is created, names it as above; a job it stops waiting for runs on.

`bobr batch plan` prints one line per target it would use, then the totals, then its notes; with `--json` it prints the plan as bobr sent it (`targets`, `rows`, `at_risk`, `est_usd`, `sync_equivalent_usd`, `est_finish`, `stats_source`, `notes` and one `assignments` entry per chunk):

```text
TARGET        ROWS  AT_RISK  EST_USD  EST_FINISH            STATS
fake-a@batch  100   0        $0.0021  2026-11-27T18:05:00Z  prior

total: 100 rows, 0 at risk, $0.0021 (all on sync: $0.0042), finish 2026-11-27T18:05:00Z, stats prior
```

A model's flex and batch lanes are entries of its route, and two local commands edit one entry, reading the model and writing it back with the version they read (a `--patch` would replace the whole route). They need role `change`, take `--note`, `--on-behalf-of`, `--dry-run` and `--json`, and are CLI only: an agent edits a route with the `get` and `set` tools.

| Command | What it does |
| -- | -- |
| `bobr model lane add MODEL --vendor V --lane flex\|batch --tier N` | adds the vendor's entry on that lane as the last entry of tier N, counted from 0. `--vendor-model` defaults to the vendor's sync entry in that tier, `--service-tier` sets what goes on the wire (such as `flex`), and `--price-input`, `--price-output`, `--price-cache-read` and `--price-cache-write` set the lane's own price. A second entry for the same vendor and lane is refused, exit 5 |
| `bobr model lane remove MODEL --vendor V --lane flex\|batch` | removes the vendor's entry on that lane, and a tier it leaves empty. A sync entry is never removed |

```sh
bobr model lane add small-1 --vendor fake-a --lane batch --tier 0 --price-input 0.5 --price-output 1 --note "batch at half price"
bobr model lane remove small-1 --vendor fake-a --lane batch --note "no batch for small-1"
```

`bobr model duplicate MODEL --to NEW` adds NEW as a copy of MODEL: its route, limits, prices and capabilities, without its aliases. `--catalog` sets NEW's catalog identity, and `--vendor-model vendor=id`, repeated for each vendor, its id at that vendor; an entry whose id was MODEL's own name gets NEW, with a warning that names those vendors, and any other keeps its id with a warning. It needs role `change`, takes `--note`, `--on-behalf-of` and `--dry-run`, and is the MCP tool `model_duplicate`. NEW must not exist: an existing name is refused 409 `conflict`, exit 5. [Duplicate a model](concepts/models-vendors-and-routes.md#duplicate-a-model) has the details.

`bobr model replace MODEL[,MODEL] --with NEW` replaces the models with NEW everywhere they are named, in one change set: written together or not at all. `--dry-run` previews it: a line for each model compared (prices, context, thinking levels, vendors), then a table of places (`PLACE`, `FIELD`, `CHANGE`, `THINKING`), then each problem, thinking note and warning. `--only place`, repeated, limits it to places from that table; `--thinking place=level` sets the level written at a place. A missing NEW is added as a copy of the first MODEL, and `--catalog` and `--vendor-model vendor=id` set the copy's catalog identity and vendor ids. It needs role `change` (a change to a budget, a rate limit or the settings object needs `admin`), takes `--note`, `--on-behalf-of` and `--dry-run`, and is the MCP tool `model_replace`. A ticked place that cannot take NEW, or an operation left out that a moved default would leave on a vendor NEW is not routed to, refuses the replace 400 `invalid`, exit 5; `--dry-run` prints why as its first line. [Replace a model everywhere](concepts/models-vendors-and-routes.md#replace-a-model-everywhere) has the details.

A vendor's `batch` block, an operation's `flex` setting and the project's `batch` settings go through `get` and `set`, like any registry field: for example `bobr set vendor fake-a --patch '{"batch": {"max_active": 10, "expected_minutes": 60}}' --note "fake-a takes batches"`.

## Realtime operations

An operation of type `realtime` is written like any other, as `bobr op add <name> --type realtime --model <model>`, on a model whose types include `realtime` and whose route names a vendor that relays sockets. Its model is priced per second (`--unit-kind second`) or per character (`--unit-kind character`) with `bobr price set`. The CLI opens no sockets: apps open them on `GET /v1/realtime/{kind}`, and each one leaves one ledger row, which `bobr calls list` and `bobr calls show` read like any other. [Realtime sockets](realtime.md) has the route, the limits and a full example.

## `bobr privacy check`

`bobr privacy check` lists each operation and variant that requires privacy, with the vendors of its route that meet it, and every pair no vendor meets: an override and an operation it reaches, or an operation whose own requirement nothing meets. A call of such a pair fails closed with `privacy_unmet`. `--op <operation>` keeps only that operation and its variants, and `--tenant <tenant>` only the overrides of that tenant. It is also the MCP tool `privacy_check`.

```
operation support.private: zdr, met by fake-z
eu-tenant: support.mixed needs region=eu; no vendor meets it: fake-a (region: none declared); fake-r (region: us is not in eu)
1 requirements, 1 unmet
```

It exits 0 when nothing is unmet and 7 when something is, or when an operation, group, override or the project settings are stored in a form the server cannot read: the check cannot see what such an object requires, and lists it under `skipped`. The server always decides, so it exits 8 only on an answer the CLI cannot read, one with no `unmet` list (such as a proxy's empty 200); any other failure keeps the codes above. `--json` prints the report as `GET /admin/v1/privacy/check` answers it.

## A/B tests

An experiment is created as a draft with the generic `bobr set experiment <name> --spec <json>`; these commands run it. [A/B tests](ab.md) explains the spec, the report and what bobr does on its own.

| Command | Flags | What it does |
| -- | -- | -- |
| `bobr variant add <op> <name>` | `--weight` (default 0, at most 1000000), `--model`, `--thinking`, `--max-tokens`, `--temperature`, `--prompt name@label` | add a variant, at weight 0 unless `--weight` says otherwise |
| `bobr variant set <op> <name>` | `--weight` and the settings flags of `variant add` | change one variant: its weight or its settings; settings not given stay |
| `bobr variant rm <op> <name>` | | remove a variant; refused for the control or a weighted arm of a running experiment |
| `bobr variant list <op>` | | list the variants with their weights and live share |
| `bobr ab start <name>` | `--weights default=90,concise=10` | start a draft experiment, optionally setting its operation's weights |
| `bobr ab ramp <name>` | `--weights default=50,concise=50`, required | change a running experiment's weights, which starts a new phase |
| `bobr ab stop <name>` | | stop a running experiment; the weights stay as they are |
| `bobr ab conclude <name>` | `--ship V`, required | ship V at 100 and every other variant at 0; the experiment cannot start again |
| `bobr ab list` | `--op`, `--state` | the experiments with their current phase and the summary of their newest stored report; the phase reads `2 (report 1)` when that report is of an earlier phase |
| `bobr ab show <name>` | | one experiment with every phase and its events |
| `bobr ab report <name>` | `--phase N`, `--fresh` | the report of a phase, led by its result in one sentence and what each arm sent: the newest stored one, or with `--fresh` one computed now |
| `bobr ab verdict <name>` | `--phase N` | CLI-only: the verdict as JSON, with the exit codes below |
| `bobr ab history <name>` | `--metric M`, required; `--phase N` | one metric's hourly values over a phase |
| `bobr ab plan` | `--op O --metric M --mde 0.05`, required; `--alpha` (default 0.05), `--power` (default 0.8), `--share` (default 1), `--since` (default 14d), `--variant` (default every variant), `--unit` (default unit) | the units per arm and the days a 50/50 test needs, from the operation's ledger |
| `bobr ab replay <name>` | `--suite S`, required; `--phase N` (the newest when left out), `--sample` (default 50, at most 1000) | run every arm of a phase on the same captured inputs, as an eval run of the suite under the replay's spend cap; the phase's report shows the newest replay |
| `bobr ab archive import <file>` | `--dry-run` | a local command, not an MCP tool: import archived experiments, readouts and assignments from NDJSON; see [The A/B archive](ab-archive.md) |
| `bobr ab archive list` | `--tenant`, `--kind`, `--limit` (default 50, at most 500), `--cursor` | the archived experiments, newest first, with their readout and assignment counts |
| `bobr ab archive show <name>` | `--after` | one archived experiment: its fields, its arms with their assignments and a page of its readouts, oldest first, at most 5,000 and at most 16 MiB of JSON; `more: --after <c>` reads the next page |
| `bobr outcome add` | `--name`, required; one of `--unit`, `--tenant`, `--entity` or `--call`; `--value` (default 1), `--at`, `--external-id` | report one outcome by hand, for tests and backfills |
| `bobr outcome list` | `--name`, `--unit`, `--tenant`, `--entity`, `--since` | list outcomes, newest first |

The audited writes are `bobr set experiment`, `bobr ab start`, `bobr ab ramp`, `bobr ab stop`, `bobr ab conclude`, `bobr variant add`, `bobr variant set` and `bobr variant rm`. Each takes `--note`, `--on-behalf-of` and `--dry-run`, and writes its change rows in one transaction: `bobr ab start --weights` writes the operation and the experiment together. An experiment's `state` changes only through `ab start`, `ab stop`, `ab conclude` and auto-stop; `bobr set` answers `conflict` (exit 5) when it tries. `bobr ab replay` takes `--note`, `--on-behalf-of` and `--dry-run` too: it changes no traffic, and writes the replay's dataset with that note. `bobr outcome add` stores data, not config: it is not audited and has no dry run, and a repeat of `--external-id` stores nothing.

`bobr ab verdict` reads the same verdict as `bobr ab report`, and exits:

| Code | When |
| -- | -- |
| 0 | a treatment arm is the winner: verdict `better`, or `equivalent` and cheaper |
| 7 | the verdict is decided with no winner: `worse`, `guardrail`, or `equivalent` and not cheaper |
| 8 | the verdict is not decided yet: `undecided` or `untrustworthy` |

These are the codes an eval gate also uses for a failed (7) or an undecided (8) check, so a CI step can wait on an experiment. Codes 1 to 6 keep their meaning: on such a failure it prints the error object, never a verdict.

## The inbox

The inbox lists what needs a decision in a project, and what bobr did on its own. [The inbox](inbox.md) explains the kinds, the states and each action.

| Command | Flags | What it does |
| -- | -- | -- |
| `bobr inbox list` | `--state` (default `open`), `--kind` (repeat for more), `--limit` (default 50, at most 500), `--cursor` | the counts, then one line per item, newest first: kind, title (a held catalog source's item adds its lines after it), actions and id; `more: --cursor <c>` reads the next page |
| `bobr inbox dismiss` | `--id`, required, repeat for more (at most 200); `--undo` | dismiss items, all or none; with `--undo`, restore dismissed ones |
| `bobr inbox apply <id>` | | apply a `price_change` item's new price, keeping who set the price |
| `bobr inbox follow-price <id>` | | apply a `price_change` item's new price and let the catalog keep it current; offered when a person set the price |
| `bobr inbox add-model <id>` | | add the model a `new_version` or `new_model` item names |
| `bobr inbox apply-limits <id>` | | apply a `limits_change` item's new limits to its model |
| `bobr inbox release <id>` | | release a held catalog source's item: run the source once without its guards and accept its guard items |
| `bobr inbox undo <id>` | | revert what an applied item changed |

The last six are audited writes: each takes the note flag every write takes, `--on-behalf-of` and `--dry-run`. `bobr inbox dismiss` changes no config: it writes no change row and takes no note.

## Observability commands

These commands send spans to your trace backend, report on the ledger, and watch it with alerts. [Observability](observability.md) explains each part. The role is the least a key needs.

| Command | Role | What it does | Example |
| -- | -- | -- | -- |
| `bobr otel exporter set <name>` | admin | send every call's spans to an OTLP/HTTP endpoint; replaces the whole exporter | `bobr otel exporter set local --endpoint https://otel.example.com/v1/traces --sample 0.5 --note "trace backend"` |
| `bobr otel exporter list` | read | list the exporters: where each sends spans, and how | `bobr otel exporter list` |
| `bobr otel exporter delete <name>` | admin | remove an exporter | `bobr otel exporter delete local --note "moved"` |
| `bobr otel test <name>` | admin | send one span named `bobr.test` and show what the backend answered | `bobr otel test local` |
| `bobr otel status` | read | each exporter's health per process, and today's ingest funnel | `bobr otel status --json` |
| `bobr otel replay <name>` | admin | export the stored calls of a window again, after the backend was down | `bobr otel replay local --since 2h --dry-run` |
| `bobr otel trace-url <template>` | admin | set the link to one trace that the web app shows on each call | `bobr otel trace-url 'https://traces.example.com/trace/{trace_id}' --note "trace links"` |
| `bobr query` | read | measures over a window, by up to two dimensions, with a filter, compare and top N | `bobr query --measure calls,errors,cost_usd --by vendor --since 1h` |
| `bobr explain cost` | read | what cost most more than in the window before | `bobr explain cost --since 1d` |
| `bobr explain cache` | read | what lost the most cache hits against the window before | `bobr explain cache --since 1d --by model` |
| `bobr explain errors` | read | what failed most more than in the window before | `bobr explain errors --since 2h --by vendor` |
| `bobr view save <name>` | read (change with `--shared`) | save a query as a view, your own or the project's; with `--expected-updated-at`, only over the view you read | `bobr view save errs --measure error_rate --by vendor --since 24h` |
| `bobr view list` | read | the presets, the shared views and your own | `bobr view list` |
| `bobr view show <name>` | read | one view: your own, else the shared one, else the preset | `bobr view show errs --json` |
| `bobr view delete <name>` | read (change with `--shared`) | delete a view; presets stay, and a name that is only the project's shared view is refused until `--shared` | `bobr view delete errs` |
| `bobr alert status` | read | each alert's state per series: ok, pending or firing | `bobr alert status support-errors` |
| `bobr alert events <name>` | read | an alert's state changes, newest first, with what each channel answered | `bobr alert events support-errors --limit 20` |
| `bobr alert mute <name>` | change | mute an alert for 1 minute to 30 days | `bobr alert mute support-errors --for 2h --note "known incident"` |
| `bobr channel set <name>` | admin | send notifications to a signed webhook or a Slack incoming webhook | `bobr channel set ops --type webhook --url https://hooks.example.com/bobr --secret hook-secret --note "ops"` |
| `bobr channel list` | read | the channels, and where health notifications go | `bobr channel list` |
| `bobr channel test <name>` | admin | send one test notification and show what the channel answered | `bobr channel test ops` |
| `bobr channel delete <name>` | admin | remove a channel; refused while an alert sends to it | `bobr channel delete ops --note "moved"` |
| `bobr analytics rebuild` | admin | recompute the hourly rollups of a window from the ledger | `bobr analytics rebuild --since 60d` |
| `bobr calls list --where` | read | only the rows that match a filter of the filter grammar | `bobr calls list --where 'vendor:fake-a status:error' --since 1h` |
| `bobr calls export` | read | write call rows as NDJSON for `bobr ledger import`; a local command, not an MCP tool | `bobr calls export --since 7d --where 'group:support' > calls.ndjson` |
| `bobr traces list` | read | list traces, newest first, filtered by the trace filter, and by their text when search is on ([Traces](traces.md)) | `bobr traces list --where 'status:error tool:refund' --since 24h` |
| `bobr traces show <trace-id>` | read | one trace: its failing steps first, then the tree of spans and gateway calls | `bobr traces show 4bf92f3577b34da6a3ce929d0e0e4736 --text` |
| `bobr traces graph <trace-id>` | read | one trace as a graph: its steps with runs, errors, time and cost, loops, and who called whom | `bobr traces graph 4bf92f3577b34da6a3ce929d0e0e4736 --mode expanded` |
| `bobr traces export` | read | write traces as NDJSON, one OTLP JSON export request a line; a local command, not an MCP tool | `bobr traces export --since 7d --content none > traces.ndjson` |
| `bobr traces send <exporter>` | admin | send stored traces again to one exporter, at most 100 a second | `bobr traces send local --since 2h --dry-run` |
| `bobr traces delete [trace-id]` | admin | delete one trace, or the traces a filter selects, with their spans, comments, scores and text; their calls stay | `bobr traces delete --where 'user:user-7' --since 90d --note "user asked for deletion"` |
| `bobr tenant delete <tenant>`, `bobr tenant delete-session-scores <tenant> <session>` | admin, or `tenant_data` grant | delete everything one tenant owns (ledger rows, traces, sessions' scores, imported runs, prompts, A/B outcomes, tenant keys, picks, cache entries, batch rows), or the scores of one of its sessions; `--keep-usage` keeps its ledger rows as usage records with their content cleared; `--dry-run` counts, a note is required; CLI only ([Tenancy](tenancy.md#deleting-a-tenants-data)) | `bobr tenant delete acme --note "acme closed its account"` |
| `bobr traces settings` | admin | change how the trace store keeps spans: retention, sampling, spans per trace, full-text search, and the attributes kept with capture off | `bobr traces settings --keep-days 30 --sample 0.5 --note "smaller store"` |
| `bobr traces settings --keep-attribute`, `--no-keep-attributes` | admin | set the attribute names, or prefixes ending in `.`, that spans keep while capture is off, beside the built-in allowlist; `--keep-attribute` repeats and replaces the list, and `--no-keep-attributes` empties it ([The capture-off allowlist](traces.md#the-capture-off-allowlist)) | `bobr traces settings --keep-attribute app.step --note "keep the step with capture off"` |
| `bobr sessions list`, `bobr sessions show <session-id>` | read | sessions: the traces that share a session id, and its calls outside traces | `bobr sessions list --where 'user:user-7 cost:>0.5' --since 7d` |
| `bobr users list`, `bobr users show <user-id>` | read | the user ids traces carry, with their traces, sessions, cost and errors | `bobr users show user-7` |
| `bobr comment add` | change | comment on a trace, a span of it, or a session; refused on a sensitive one. `--at` (an RFC 3339 time) and `--author` (1 to 128 characters) keep a comment's original time and author, for comments moved from another tool, and need an admin key | `bobr comment add --trace 4bf92f3577b34da6a3ce929d0e0e4736 --text "wrong refund amount"` |
| `bobr comment list` | read | the comments on a trace (and its spans), a span or a session, oldest first | `bobr comment list --session sess-42` |
| `bobr comment delete <id>` | change | delete your own comment; an admin key deletes any | `bobr comment delete 0193b3c4-5d6e-7f80-9a1b-2c3d4e5f6a7b` |
| `bobr score add --trace`, `--span`, `--session` | call | score a trace, a span of it (with `--trace`) or a session by hand, with source `feedback` | `bobr score add --trace 4bf92f3577b34da6a3ce929d0e0e4736 --name user_rating --choice good` |
| `bobr score list --trace`, `--span`, `--session` | read | every score on a trace (its spans' and calls' too), a span or a session, oldest first, 1,000 a page; a page with more after it ends in `more: --after <cursor>`, and `--after` reads the next one | `bobr score list --session sess-42` |
| `bobr score delete [id]`, `--external-id` | call | withdraw a score an app posted (source `feedback`), by its id or by the external id it was posted with | `bobr score delete --external-id fb-1` |
| `bobr dataset add <name> --from-calls --trace`, `--trace-where` | change | make eval cases from the calls of one trace, or of the traces a filter matches | `bobr dataset add refunds --from-calls --trace-where 'name:support-bot' --since 7d` |
| `bobr traces settings --search-text` | admin | turn full-text search over span and call text `on` or `off`. Its help names what on weakens: the words sit unsealed in the database, its WAL, replicas and backups, stay in backups after the text expires, and keep any secret the redactor missed ([Full-text search](traces.md#full-text-search)) | `bobr traces settings --search-text on --note "find traces by their text"` |
| `bobr dataset create <name> --subject` | change | make a dataset of `call` (the default), `trace` or `session` cases; a trace or session dataset needs no `--op` | `bobr dataset create agent-gold --subject trace` |
| `bobr dataset add <name> --from-traces` | change | make one case per trace, or per session on a session dataset: `--trace` (repeat it, up to 100), or `--where` with `--since` and `--until` (at most 1,000 traces read); `--sample N` (at most 500) and `--expected recorded`. Sensitive traces and traces with no text are skipped | `bobr dataset add agent-gold --from-traces --where 'tag:vip' --since 24h` |
| `bobr dataset rename <name> <to>` | change | rename a dataset: its cases, runs and history move, and every suite that names it follows, in one change set. A labels dataset keeps its name ([Evals](evals.md#rename)) | `bobr dataset rename support-gold support-gold-v2 --note "split by product"` |
| `bobr dataset add <name> --file --at` | admin | add a file of cases dated at an RFC 3339 time, for history from another tool: the cases are valid from it, and a dataset that holds no case yet (or was created after it) is dated then too. A dataset that holds a case valid after that time answers `conflict` (exit 5) | `bobr dataset add support-gold --file cases.jsonl --at 2025-03-01T10:00:00Z` |
| `bobr label enqueue --from-traces` | change | queue traces for people to label on a trace rubric, or their sessions on a session rubric: `--trace` (repeat it), or `--where` with `--since` and `--until`; `--n` 1 to 1000 (default 50, or every `--trace` given). Sensitive traces and traces with a zero-retention call are skipped | `bobr label enqueue --rubric agent-quality --from-traces --where 'tag:vip' --since 24h` |
| `bobr eval backfill` on a trace or session suite | change | the server runs it as a `trace_backfill` run over the traces (or sessions) that ended in the window and that the suite's `where` picks ([Evals](evals.md#backfill-and-online)) | `bobr eval backfill --suite agent-quality --since 24h --sample 1` |

Alerts are registry objects, written with the generic commands: `bobr set alert <name> --spec <json>` or `--patch <json>`, and `bobr get`, `bobr list`, `bobr delete` and `bobr revert` with kind `alert`.

## `--curl`

Every catalog command takes `--curl`: it prints the request the command would send as one `curl` line, and sends nothing. The line has the method, the URL with its query, the headers and the JSON body. The key is never printed: the line sends `"Authorization: Bearer $BOBR_KEY"`, so the shell fills it in when you run the line. Set `BOBR_KEY` in that shell when your key lives in the config file.

```sh
BOBR_URL=http://127.0.0.1:8080 bobr group add support --curl
```

```
curl -sS -X PUT 'http://127.0.0.1:8080/admin/v1/objects/group/support' -H "Authorization: Bearer $BOBR_KEY" -H 'Content-Type: application/json' --data-binary '{"expected_version":0,"spec":{}}'
```

With `--note`, the line also sends the note as `X-Bobr-Reason`. Under `--json` it prints `{"curl": "<line>"}`. A command that takes a secret from standard input (its help says to prefer `-`) refuses `--curl` as a usage error, since the line would hold the secret. `bobr apply - --curl` holds no secret: it reads the file from standard input and puts it in the line.

## `bobr schema`

`bobr schema` (the same as `bobr help --json`) prints every command and argument as one JSON object:

```json
{
  "commands": [
    {"words": ["init"], "summary": "create the first project and save its admin key", "write": false, "mcp": false,
     "usage": "bobr init --project <name> [--force] [--json]", "args": []},
    {"words": ["op", "show"], "summary": "Show an operation and its config", "write": false, "mcp": true,
     "args": [
       {"name": "name", "kind": "string", "help": "operation name", "required": true, "positional": true},
       {"name": "json", "kind": "bool", "help": "print the answer as JSON"},
       {"name": "curl", "kind": "bool", "help": "print the request as a curl line and send nothing"}
     ]}
  ],
  "exit_codes": [{"code": 0, "meaning": "success, a \"no change\" answer included"}]
}
```

- `mcp: true` marks a catalog command: its `args` are its flags (and the positional word), and the MCP server serves it as a tool with the same arguments.
- `mcp: false` marks a local command the CLI runs itself, such as `init` or `serve`, or a catalog command marked CLI-only, which the MCP server does not serve. A local command's `usage` line shows its flags, and it takes `--json` and `--help` like every other command. A CLI-only command's `args` are its flags, as for any catalog command.
- `write: true` marks an audited write, which takes `--note` (and `--reason`, its older name), `--on-behalf-of` and `--dry-run`.
- `kind` is `string`, `int`, `float`, `bool` or `list` (a repeatable flag).

### `bobr schema` for agents and scripts

An agent or a script reads `bobr schema` instead of parsing help text. It needs no server and no key. This lists the first commands an MCP client gets as tools:

```sh test
bobr schema --json | jq -r '.commands[] | select(.mcp) | .words | join(" ")' | head -n 5
```

```text output
ab <any>
...
```

The [CLI reference](reference/cli.md) lists every command with its flags, built from the same catalog.

## Skills

The bobr binary carries agent skills: instructions that teach a coding agent to do a bobr task with these commands. `bobr skills list` lists them with when to use each, `bobr skills show <name>` prints one, and `bobr skills install --agent <agent>` writes them into a coding agent's folder (`claude`, `codex`, `cursor`, `opencode` or `gemini`). [Skills](surfaces/skills.md) covers them.
