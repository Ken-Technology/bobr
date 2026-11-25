---
test: none
---
# The bobr CLI: output contract

The `bobr` CLI is built for people and for coding agents. An agent reads stdout as JSON and branches on the exit code, so every command keeps four promises. A test (`internal/cli/contract_test.go`) checks all four for every command in the catalog, so a command added later cannot break them unnoticed.

1. **`--json` gives exactly one JSON value on stdout, whatever happens:** success, an error answer, a usage error, a bad config, a server that cannot be reached. The only exception is `--help`, which prints help text: use `bobr schema` for every command as JSON.
2. **Every write has a dry run.** A command that changes config takes `--reason`, `--on-behalf-of` and `--dry-run`.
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
| 5 | bobr answered a 4xx error other than 401 and 429 | do not retry the same command: read `error.code` and change the request |
| 6 | bobr answered 429 or a 5xx error | retry later |
| 7 | a check ran and failed | read what failed; fix it; do not retry as is |
| 8 | a check could not decide yet | retry later, or decide by hand |

Codes 7 and 8 come only from commands that run a check, and each such command's help says which of them it uses.

Nothing is sent on exit 2, and on exit 3 except when bobr itself rejected the key (401). `bobr help` and `bobr` with no arguments list the same codes.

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

**An error answer from bobr** is its body, and the exit code follows its status (3, 5 or 6):

```json
{"error": {"code": "conflict", "message": "operation support.reply exists"}}
```

**A usage error** (exit 2), from an unknown command, an unknown flag, a missing argument, a bad value, an unexpected word, or a `--reason`, an `--on-behalf-of` or a written object's name with a line break, which HTTP cannot carry (a write's default reason repeats the name):

```json
{"error": {"code": "usage", "message": "bobr group add: flag provided but not defined: -no-such-flag"}}
```

**No usable config** (exit 3): the config file cannot be read or parsed, the bobr URL is not an `http://` or `https://` URL, `BOBR_URL` names another server than the one the saved key is for and `BOBR_KEY` is unset, the key (`BOBR_KEY` or the config file) or `BOBR_BOOTSTRAP_TOKEN` holds a line break or another control character, or `bobr init` finds `HOME` unset:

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
| `config` | 3 | no usable connection: the config file, a URL that is not `http://` or `https://`, `BOBR_URL` without `BOBR_KEY`, `HOME` |
| `unreachable` | 4 | no answer from bobr |
| `local` | 1 | a local step failed: standard input, a file to read, printing, saving |
| `http` | 3, 5 or 6 | an error answer whose body is not JSON |

Every other code comes from bobr, as the admin API documents it (`api/openapi.yaml`): `unauthorized` (401, exit 3), `forbidden` (403), `not_found` (404), `invalid` (400, 413), `conflict` (409) and `check_failed` (409, a promotion check failed), all exit 5; `internal` (500) and `unavailable` (503), exit 6; and `no_change` (200, exit 0).

## Writes: `--dry-run` and `--reason`

Every change to config is audited and can be reverted. A write command takes:

- `--dry-run`: bobr checks the change and answers with what it would write, with change `id` 0, and writes nothing. Run it first when you are not sure; the answer shows the object as it would be.
- `--reason`: why the change is made. It is stored on the change, and `bobr audit list` shows it. Without it, the reason is the command line, such as `bobr op add support.reply`. An agent should always give a real reason.
- `--on-behalf-of`: the issue or person the change is made for, such as the ticket an agent works on.

```sh
bobr op add support.reply --group support --model small-1 --reason "new support flow" --dry-run --json
bobr op add support.reply --group support --model small-1 --reason "new support flow" --json
```

A command that sends anything but a `GET` and has no dry run is a decision written down in the contract test (`contractNotAudited`), with the reason it changes no config, like posting ledger rows.

## Any registry object

Five commands work on an object of any kind: `settings`, `vendor`, `model`, `group`, `operation` or `override`. For `settings` the name is `project`, and it can be left out. Each one is also an MCP tool of the same name, with `kind` and `name` as arguments.

| Command | What it does | Example |
| -- | -- | -- |
| `get <kind> <name>` | shows the object and its spec | `bobr get model small-1` |
| `list <kind>` | lists the objects of a kind, with version and last writer | `bobr list operation` |
| `set <kind> <name>` | merges a JSON patch into the spec (`--patch`), or writes the whole spec (`--spec`); a write that needs `--reason` | `bobr set model small-1 --patch '{"price":{"input":2}}' --reason "new price"` |
| `delete <kind> <name>` | deletes the object, which a revert brings back; needs `--reason` | `bobr delete group billing --reason "unused"` |
| `revert <kind> <name>` | undoes the object's newest change | `bobr revert model small-1` |

`set` and `delete` take `--expected-version N`: the write answers `conflict` unless the object is at version N (0: it must not exist yet). The settings object always reads as existing: before its first write it is version 0 with the spec `{}`, so `bobr set settings --patch ...` creates it.

`bobr member set ana@example.com --role admin --reason "first admin"` lets a person (or, with `@example.com`, everyone of a domain) sign in to the web app with a role; `member delete` and `member list` remove and show them.

## Batch jobs

A batch job runs one operation on many rows by a deadline, each row on the cheapest lane (`sync`, `flex` or a vendor's `batch` API) that meets it. Every batch command but `batch submit` is one request and an MCP tool of its words joined by `_` (`batch_create`, `batch_add`, `batch_start`, `batch_close`, `batch_cancel`, `batch_list`, `batch_show`, `batch_results`). A job is not registry config, so none of them is an audited write: they take no `--dry-run`, and the `--reason` of `batch cancel` is stored on the job, not on an audit change.

| Command | Request | What it does |
| -- | -- | -- |
| `bobr batch create --op <operation>` | `POST /v1/batch/jobs` | creates a draft job, with the flags below and up to 1,000 rows from `--rows`; 201 for a new job, 200 for a repeat of `--idempotency-key` |
| `bobr batch add <id> --rows FILE` | `POST /v1/batch/jobs/{id}/rows` | adds up to 10,000 rows to a job that takes rows: a draft, or a running open job |
| `bobr batch start <id>` | `POST /v1/batch/jobs/{id}/start` | starts a draft: its deadline counts from now |
| `bobr batch close <id>` | `POST /v1/batch/jobs/{id}/close` | closes an open job: it takes no more rows and ends once they are done |
| `bobr batch cancel <id>` | `POST /v1/batch/jobs/{id}/cancel` | cancels the job, with an optional `--reason`; rows not done yet are canceled. Another key's job needs role `change` |
| `bobr batch list` | `GET /v1/batch/jobs` | lists jobs, newest first, filtered by the optional `--state` and `--operation` and paged with `--cursor` and `--limit`: a `call` key sees its own, `read` and above every job of the project |
| `bobr batch show <id>` | `GET /v1/batch/jobs/{id}` | shows a job: its state, row counts and cost |
| `bobr batch results <id>` | `GET /v1/batch/jobs/{id}/results` | shows the rows' results in the order they were added, up to 1,000 a page; the optional `--state` filters them, `--after` and `--limit` page them |
| `bobr batch submit <file> --op <operation>` | several | creates, fills and starts a job from a file of any size; CLI only |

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

## `bobr privacy check`

`bobr privacy check` lists each operation and variant that requires privacy, with the vendors of its route that meet it, and every pair no vendor meets: an override and an operation it reaches, or an operation whose own requirement nothing meets. A call of such a pair fails closed with `privacy_unmet`. `--op <operation>` keeps only that operation and its variants, and `--tenant <tenant>` only the overrides of that tenant. It is also the MCP tool `privacy_check`.

```
operation support.private: zdr, met by fake-z
eu-tenant: support.mixed needs region=eu; no vendor meets it: fake-a (region: none declared); fake-r (region: us is not in eu)
1 requirements, 1 unmet
```

It exits 0 when nothing is unmet and 7 when something is. It always decides, so it never exits 8; any other failure keeps the codes above. `--json` prints the report as `GET /admin/v1/privacy/check` answers it.

## `--curl`

Every catalog command takes `--curl`: it prints the request the command would send as one `curl` line, and sends nothing. The line has the method, the URL with its query, the headers and the JSON body. The key is never printed: the line sends `"Authorization: Bearer $BOBR_KEY"`, so the shell fills it in when you run the line. Set `BOBR_KEY` in that shell when your key lives in the config file.

```sh
BOBR_URL=http://127.0.0.1:8080 bobr group add support --curl
```

```
curl -sS -X PUT 'http://127.0.0.1:8080/admin/v1/objects/group/support' -H "Authorization: Bearer $BOBR_KEY" -H 'X-Bobr-Reason: bobr group add support' -H 'Content-Type: application/json' --data-binary '{"expected_version":0,"spec":{}}'
```

Under `--json` it prints `{"curl": "<line>"}`. A command that takes a secret from standard input (its help says to prefer `-`) refuses `--curl` as a usage error, since the line would hold the secret. `bobr apply - --curl` holds no secret: it reads the file from standard input and puts it in the line.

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
- `write: true` marks an audited write, which takes `--reason`, `--on-behalf-of` and `--dry-run`.
- `kind` is `string`, `int`, `float`, `bool` or `list` (a repeatable flag).

## Connection

The CLI reaches bobr at `BOBR_URL` (default `http://localhost:8080`) with the key in `BOBR_KEY`. Whatever is unset comes from `$HOME/.config/bobr/config.json`, which `bobr init` writes. The saved key is sent only to the saved URL: with `BOBR_URL` set to another server, set `BOBR_KEY` too, or the command exits 3.
