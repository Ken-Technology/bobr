---
test: demo
---
# MCP server

bobr serves its admin commands as [Model Context Protocol](https://modelcontextprotocol.io) tools, so a coding agent can change bobr the way a person does with the `bobr` CLI. Each tool is one command of the CLI, built from the same command list, and a tool call makes exactly the admin API request that CLI command makes, with the same key. It passes the same key and role checks and writes the same audit row. This page gives an agent a key of its own, sets up Claude Code, Codex, Cursor, opencode or any HTTP MCP client, and describes the tools.

It serves the CLI's command catalog except the commands that take a key or a secret (`bobr vendor key set`, `bobr vendor key rotate`, `bobr tenant-key set` and `bobr secret set`), the commands that delete a tenant's data (`bobr tenant delete` and `bobr tenant delete-session-scores`) and the commands the CLI runs itself, such as the ones that import a file or need several requests (`bobr price set`, `bobr price import`, `bobr ledger import` and `bobr batch submit`). `bobr schema` marks each of them with `"mcp": false`. Run those with the CLI.

There are two transports:

- **stdio:** `bobr mcp` runs on the agent's machine and sends each tool call to your bobr server, as the CLI does.
- **HTTP:** the bobr server answers MCP at `POST /mcp`.

## A key for an agent

Give each agent a key of its own with the role `change`, never an `admin` key. An admin creates it once, and bobr shows the key this once. In the app, Connect an agent on Spend > Keys and agents makes it, with the setup for each client next to it; with the CLI:

```sh
bobr key create triage-agent --role change --note "a key for the triage agent"
```

```text
Created key triage-agent with role change.
Key (shown once):
bobr_...
```

A `change` key can do what an agent needs to tune an operation, always on behalf of an issue or a person: switch its model, thinking level or vendor order, add and weigh variants, and add overrides. It cannot touch vendors, keys, secrets or the project's settings, and it cannot change a sensitive flag or a capture setting at any level: those writes stay with admins (`core.NeedsAdmin` decides, as for the CLI), and bobr answers them with `forbidden`. A key per agent also keeps the audit trail readable, since each change row names the key that made it, and `bobr key revoke <id>`, with the id from `bobr key list`, or ticking its row of the app's Spend > Keys and agents and choosing Revoke, ends one agent's access without touching the others ([Revoke an agent's key](#revoke-an-agents-key)). [Roles and the audit trail](concepts/roles-and-the-audit-trail.md) has the whole table.

On the demo, create one and keep it in `AGENT_KEY` instead of on the screen, then check its role:

```sh test
AGENT_KEY=$(bobr key create triage-agent --role change --note "docs: a key for the triage agent" --json | jq -r .key)
BOBR_KEY=$AGENT_KEY bobr whoami
```

```text output
triage-agent (key) in project demo, role change
```

## Connect a client over stdio

The agent starts `bobr mcp` and talks to it on standard input and output, one JSON message per line. `bobr mcp` reaches bobr at `BOBR_URL` with the key in `BOBR_KEY`; whatever is unset comes from the config file `bobr init` writes (`$HOME/.config/bobr/config.json`), exactly as for any other command.

Most clients take a block like this one; the exact keys differ by client:

```json
{
  "mcpServers": {
    "bobr": {
      "command": "bobr",
      "args": ["mcp"],
      "env": {
        "BOBR_URL": "https://bobr.example.com",
        "BOBR_KEY": "<key>"
      }
    }
  }
}
```

[Set up a client](#set-up-a-client) gives each client's own format, with the key read from the environment instead of written in the file.

Once it serves, `bobr mcp` writes only MCP messages on standard output; problems go to standard error. It exits when standard input closes. A config file it cannot read stops it before it serves, with the exit code and error any other command gets for it.

## Connect a client over HTTP

Point the client at `https://<your bobr>/mcp` and give it the key as a static header, `Authorization: Bearer <key>`. [Any HTTP MCP client](#any-http-mcp-client) has the block most clients take.

The route needs a key of any role: no key is `401`. A request that carries an `Origin` header must come from the server's own host, or it gets `403`; coding agents send no `Origin`. A message is at most 16 MiB. Every other method on `/mcp` (`GET`, `DELETE`, ...) answers `405` with `Allow: POST`.

## Set up a client

Each client keeps its MCP servers in a config file of its own. The blocks below keep the key out of that file: the client reads it from the environment variable `BOBR_KEY`, and the server's URL from `BOBR_URL`, so a config file you commit to a repo holds no key. Set both in the environment the client starts in. Over stdio the client starts `bobr mcp`, which needs `bobr` on the client's `PATH`; over HTTP it needs nothing installed.

### Claude Code

Claude Code reads a project's servers from `.mcp.json` at the project's root, and expands `${VAR}` in a server's `command`, `args`, `env`, `url` and `headers`. Over stdio:

```json
{
  "mcpServers": {
    "bobr": {
      "command": "bobr",
      "args": ["mcp"],
      "env": {
        "BOBR_URL": "${BOBR_URL}",
        "BOBR_KEY": "${BOBR_KEY}"
      }
    }
  }
}
```

Over HTTP:

```json
{
  "mcpServers": {
    "bobr": {
      "type": "http",
      "url": "${BOBR_URL}/mcp",
      "headers": {
        "Authorization": "Bearer ${BOBR_KEY}"
      }
    }
  }
}
```

To add it for yourself only, in one project, run `claude mcp add`. It stores the server, the key included, in `~/.claude.json` under that project, outside the repo:

```sh
claude mcp add --transport http bobr "$BOBR_URL/mcp" --header "Authorization: Bearer $BOBR_KEY"
```

The shell expands `$BOBR_KEY` before `claude` starts, so the key is on the command line, where other users of the machine can see it in the process list while it runs, and it stays in `~/.claude.json` in plain text. The `.mcp.json` form above keeps it out of both.

`claude mcp get bobr` shows whether Claude Code connected.

Documentation: <https://code.claude.com/docs/en/mcp>

### Codex

Codex reads MCP servers from `~/.codex/config.toml`, or from `.codex/config.toml` in a trusted project, one `[mcp_servers.<name>]` table each. The Codex CLI, its IDE extension and the desktop app share it. Over stdio, `env_vars` forwards `BOBR_URL` and `BOBR_KEY` from the environment Codex runs in:

```toml
[mcp_servers.bobr]
command = "bobr"
args = ["mcp"]
env_vars = ["BOBR_URL", "BOBR_KEY"]
```

Over HTTP, `bearer_token_env_var` names the variable Codex sends as `Authorization: Bearer <value>`:

```toml
[mcp_servers.bobr]
url = "https://bobr.example.com/mcp"
bearer_token_env_var = "BOBR_KEY"
```

`codex mcp list` lists the servers, and `/mcp` in the Codex terminal UI shows the active ones.

Documentation: <https://learn.chatgpt.com/docs/extend/mcp?surface=cli>

### Cursor

Cursor reads `.cursor/mcp.json` in a project, or `~/.cursor/mcp.json` for every project, and resolves `${env:NAME}` in a server's `command`, `args`, `env`, `url` and `headers`. Over stdio:

```json
{
  "mcpServers": {
    "bobr": {
      "type": "stdio",
      "command": "bobr",
      "args": ["mcp"],
      "env": {
        "BOBR_URL": "${env:BOBR_URL}",
        "BOBR_KEY": "${env:BOBR_KEY}"
      }
    }
  }
}
```

Over HTTP:

```json
{
  "mcpServers": {
    "bobr": {
      "url": "${env:BOBR_URL}/mcp",
      "headers": {
        "Authorization": "Bearer ${env:BOBR_KEY}"
      }
    }
  }
}
```

Documentation: <https://cursor.com/docs/mcp>

### opencode

opencode reads `opencode.json` or `opencode.jsonc` in a project, or `~/.config/opencode/opencode.json` for every project, with each server under `mcp.servers`, and replaces `{env:NAME}` with that variable. Over stdio:

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "bobr": {
        "type": "local",
        "command": ["bobr", "mcp"],
        "environment": {
          "BOBR_URL": "{env:BOBR_URL}",
          "BOBR_KEY": "{env:BOBR_KEY}"
        }
      }
    }
  }
}
```

Over HTTP, with OAuth off, since bobr takes the key as a header:

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "bobr": {
        "type": "remote",
        "url": "{env:BOBR_URL}/mcp",
        "oauth": false,
        "headers": {
          "Authorization": "Bearer {env:BOBR_KEY}"
        }
      }
    }
  }
}
```

opencode opens a server with the `initialize` handshake unless its `protocol` says otherwise, and bobr answers that as well as the 2026-07-28 revision (see [Protocol versions](#protocol-versions)). `opencode mcp list` shows whether it connected.

Documentation: <https://opencode.ai/docs/mcp-servers/>, and <https://opencode.ai/docs/config/> for where the config files live.

### Any HTTP MCP client

Most other clients that speak MCP over HTTP take a block like this one; the exact keys differ by client. Where the client can read an environment variable in its config, use that for the key instead of writing it in the file.

```json
{
  "mcpServers": {
    "bobr": {
      "type": "http",
      "url": "https://bobr.example.com/mcp",
      "headers": {
        "Authorization": "Bearer <key>"
      }
    }
  }
}
```

## Check the connection

Before you hand the key to an agent, list the tools with it over HTTP. This is the request a client of the 2026-07-28 revision sends: the `MCP-Protocol-Version` and `Mcp-Method` headers repeat what the body's `_meta` and `method` say. The names are kept in `names` for the next blocks:

```sh test
names=$(curl -sS "$BOBR_URL/mcp" \
  -H "Authorization: Bearer $AGENT_KEY" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -H "MCP-Protocol-Version: 2026-07-28" \
  -H "Mcp-Method: tools/list" \
  -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/list",
       "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28",
                            "io.modelcontextprotocol/clientCapabilities": {}}}}' |
  jq -c '[.result.tools[].name]')
echo "$names" | jq length
echo "$names" | jq -r '.[]' | grep -x -e op_set -e op_show -e whoami
```

```text output
<any>
op_set
op_show
whoami
```

No tool takes a key or a secret, so neither `vendor_key_set` nor `secret_set` is among them:

```sh test
echo "$names" | jq 'index("vendor_key_set"), index("secret_set")'
```

```text output
null
null
```

Then make one read-only call, `whoami`. A `tools/call` request also names the tool in the `Mcp-Name` header. The answer is the admin API's body as text, and it shows the key's role:

```sh test
curl -sS "$BOBR_URL/mcp" \
  -H "Authorization: Bearer $AGENT_KEY" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -H "MCP-Protocol-Version: 2026-07-28" \
  -H "Mcp-Method: tools/call" \
  -H "Mcp-Name: whoami" \
  -d '{"jsonrpc": "2.0", "id": 2, "method": "tools/call",
       "params": {"name": "whoami", "arguments": {},
                  "_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28",
                            "io.modelcontextprotocol/clientCapabilities": {}}}}' |
  jq -r '.result.isError, .result.content[0].text'
```

```text output
false
{
  "project": "demo",
  "name": "triage-agent",
  "kind": "key",
  "role": "change"
}
```

Over stdio, `bobr mcp` takes the same message on standard input, one per line, and skips the header checks:

```sh test
echo '{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "whoami", "arguments": {}, "_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": {}}}}' |
  BOBR_KEY=$AGENT_KEY bobr mcp | jq -r '.result.content[0].text | fromjson | .role'
```

```text output
change
```

A client of an older revision sends `initialize` first instead of the headers and `_meta`; bobr answers both forms (see [Protocol versions](#protocol-versions)).

## What a `change` key cannot do over MCP

The server, not the tool list, decides what a key may do: `tools/list` shows `key_create` to every key, and bobr refuses it for a `change` key. The refusal is a tool result with `isError: true` and the code `forbidden`, not a protocol error, so the agent reads it and stops:

```sh test
curl -sS "$BOBR_URL/mcp" \
  -H "Authorization: Bearer $AGENT_KEY" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -H "MCP-Protocol-Version: 2026-07-28" \
  -H "Mcp-Method: tools/call" \
  -H "Mcp-Name: key_create" \
  -d '{"jsonrpc": "2.0", "id": 4, "method": "tools/call",
       "params": {"name": "key_create",
                  "arguments": {"name": "another-agent", "role": "admin", "note": "docs: an agent tries to make an admin key"},
                  "_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28",
                            "io.modelcontextprotocol/clientCapabilities": {}}}}' |
  jq -r '.result.isError, .result.content[0].text'
```

```text output
true
{
  "error": {
    "code": "forbidden",
    "message": "needs the admin role; the caller has change"
  }
}
```

A change to a capture setting or a sensitive flag through `set` or `op_set` comes back the same way.

## Revoke an agent's key

When an agent is done, or its key leaks, an admin revokes the key, with `bobr key revoke`, or by ticking its row of the app's [Keys and agents](surfaces/app.md) table, under Spend, and choosing Revoke. `bobr key revoke` takes the key's id, which `bobr key list` shows, not its name: `bobr key revoke triage-agent` answers `not_found`, and the key keeps working.

```sh test
id=$(bobr key list --json | jq -r '.[] | select(.name == "triage-agent") | .id')
bobr key revoke "$id" --note "docs: the triage agent is done"
```

```text output
key triage-agent is revoked
```

The key stops working at once: its next MCP request gets `401`, on every bobr process that shares the database, not only the one that answered the revoke.

```sh test
curl -sS -o /dev/null -w '%{http_code}\n' "$BOBR_URL/mcp" \
  -H "Authorization: Bearer $AGENT_KEY" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc": "2.0", "id": 5, "method": "tools/list"}'
```

```text output
401
```

## Tools

One tool per command of the catalog, except a command marked CLI-only (`CLIOnly`), sorted by name:

- **name:** `catalog.ToolName` of the command: its words joined by `_`, with each `-` in a word made `_` too. `bobr group add` is `group_add`, `bobr secret list` is `secret_list`, `bobr calls list` is `calls_list`, `bobr tenant-key mode` is `tenant_key_mode`.
- **title:** `bobr` and the words, like `bobr group add`.
- **description:** the command's one-line help. A command that changes config adds that it is an audited write. A command that takes exactly one of some arguments says so, as `comment_list` does with `Give exactly one of trace and session.` and `score_list` with `Give exactly one of call, trace and session.`: the input schema has no `oneOf` at its top level, which several clients refuse.
- **inputSchema:** one property per argument, keyed by the flag's name without dashes (`max-tokens`, `on-behalf-of`, `dry-run`). The positional argument is a property too, by its name: `bobr op add support.reply` is `{"name": "support.reply"}`. A string flag takes a string, a number flag a number (a whole number where the CLI wants one), a yes-or-no flag `true` or `false`, and a repeatable flag an array of strings. An argument the schema does not list is refused. A description names the tool's other arguments as properties, `with trace: a span id`, where the CLI's help says `--trace`.
- **annotations:** `{"readOnlyHint": false, "destructiveHint": true}` on a tool that changes config, deletes or replaces data (`view_delete`, `comment_delete`, `score_delete`, and `view_save`, which replaces a saved view of the same name) or drops work not done yet (`batch_cancel`, `eval_stop`), `{"readOnlyHint": false, "destructiveHint": false}` on one that stores data without changing config (`outcome_add`, `comment_add`) or sends stored data or a test message to an outside endpoint (`otel_replay`, `traces_send`, `otel_test`, `channel_test`), and `{"readOnlyHint": true, "destructiveHint": false}` on every other. They are hints for the client to show; bobr's checks do not read them.

The A/B tools are `ab_list`, `ab_show`, `ab_report`, `ab_history`, `ab_plan`, `ab_start`, `ab_ramp`, `ab_stop`, `ab_conclude` and `ab_replay`, the archive tools `ab_archive_list` and `ab_archive_show`, the variant tools `variant_add`, `variant_set`, `variant_rm` and `variant_list`, and `outcome_add` and `outcome_list`. An agent creates an experiment with the `set` tool, kind `experiment`. [A/B tests](ab.md) explains them.

The upstream tools are `upstream_models`, `upstream_stats`, `upstream_rules` and `upstream_set`, and `vendor_models` and `vendor_add_models`. `upstream_rules` reads the rules out of the registry export and answers them alone, `{"project": {...}, "vendors": [...]}`. [Upstream changes](upstream.md) says what each does.

The observability tools are `otel_exporter_set`, `otel_exporter_list`, `otel_exporter_delete`, `otel_test`, `otel_status`, `otel_replay` and `otel_trace_url`; `query`, `explain_cost`, `explain_cache` and `explain_errors`; `view_list`, `view_show`, `view_save` and `view_delete`; `alert_status`, `alert_events` and `alert_mute`; `channel_set`, `channel_list`, `channel_test` and `channel_delete`; and `analytics_rebuild`. `calls_list` takes `where`, the filter grammar. An agent writes an alert with the `set` tool, kind `alert`. Two of the workstream's commands are not tools: `bobr calls export`, a local command that writes a file, and `bobr secret set`, which is CLI-only (below). [Observability](observability.md) explains them.

The trace tools are `traces_list`, `traces_show`, `traces_graph`, `traces_send`, `traces_delete` and `traces_settings`; `sessions_list` and `sessions_show`; `users_list` and `users_show`; and `comment_add`, `comment_list` and `comment_delete`. `score_add` and `score_list` take `trace`, `span` and `session` as well as `call`, `score_delete` withdraws a score an app posted, and `dataset_add` takes `trace` and `trace-where` with `from-calls`. `bobr traces export` is not a tool: it is a local command that writes a file, like `bobr calls export`. [Traces](traces.md) explains them.

`traces_graph` takes `trace-id` and `mode` (`aggregated`, the default, or `expanded`), and `traces_settings` takes `search-text` (`on` or `off`). The trace evals add arguments to three tools. `dataset_create` takes `subject`: `call`, `trace` or `session`. `dataset_add` takes `from-traces`, with `trace` (an array of trace ids) or `where`, `since` and `until`, and `sample` and `expected`. `label_enqueue` takes `from-traces`, with `trace` or `where`, `since` and `until`, and `n`. `eval_backfill` on a trace or session suite starts a `trace_backfill` run. [Evals](evals.md#whole-traces-and-sessions) explains them.

The inbox tools are `inbox_list`, `inbox_dismiss`, `inbox_apply`, `inbox_follow_price`, `inbox_add_model`, `inbox_apply_limits`, `inbox_release` and `inbox_undo`. `inbox_dismiss` takes `id`, an array of item ids, and `undo`; it stores a dismissal without changing config. [The inbox](inbox.md) explains them.

A tool never reads a file or standard input: a value is taken as given. `apply` takes the registry file's content itself in `file`, not a path to it, and `-` is refused, because on the CLI it means "read standard input".

The commands the CLI runs itself are not tools: `help`, `init`, `serve`, `version`, `mcp`, and the commands that make more than one request, like `bobr price set` and `bobr ledger import`. Nor is a catalog command marked CLI-only, such as one that opens a browser or waits on a terminal: the server neither lists it nor runs it, and a call naming it answers `unknown tool: <name>`, like a name no command makes. Use the CLI for those. `bobr ab verdict` is CLI-only too: it exists for its exit code, and `ab_report` carries the same verdict. The four commands that take a key or a secret, `bobr vendor key set`, `bobr vendor key rotate`, `bobr tenant-key set` and `bobr secret set`, are CLI-only: a key typed to an agent would sit in its transcript and its vendor's logs, while the CLI reads it from standard input. `secret_list` and `secret_delete` are tools. `bobr tenant delete` and `bobr tenant delete-session-scores` are CLI-only too: deleting a customer's data cannot be undone, so it is a step a person takes, never one an agent picks.

## Writes: note and dry run

Every tool that changes config is an audited write. Its change row records the key that made it, who it was for, and why when the call gives a note:

- `note` is optional on every write: why the change is made, kept on the change row and shown in its history. `reason` is its older name; when both are given, `note` wins. A write with neither, or with a blank note, is made and its change has no note. A note that is given must be at most 1,000 bytes of valid UTF-8 with no control characters. An agent should give one: it is how a person reading the history learns why.
- `on-behalf-of` names the issue or the person the agent acts for. It is stored on the change row. A key with the `change` role must give it: without it the write comes back as a tool error with the code `invalid` and the message `on-behalf-of is required for a change key: name the person or issue the change is for`. An `admin` key may leave it out.
- `dry-run: true` checks the change and shows it without writing anything.

## Roles

The key decides what succeeds. Over HTTP the key is the `Authorization` header of the MCP request; over stdio it is `BOBR_KEY`. Each tool call goes to the route its command uses, and that route checks the key's role as it does for the CLI: a key with the `read` role can call `op_show` and `calls_list`, and its `op_add` comes back as a tool error with code `forbidden`. `tools/list` shows every tool to every key.

## A tool call

This request adds the operation `support.reply` over HTTP, with the modern revision (the headers repeat the method, the tool and the version that the body carries):

```http
POST /mcp HTTP/1.1
Host: bobr.example.com
Authorization: Bearer <key>
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2026-07-28
Mcp-Method: tools/call
Mcp-Name: op_add

{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/call",
  "params": {
    "name": "op_add",
    "arguments": {
      "name": "support.reply",
      "group": "support",
      "model": "small-1",
      "note": "move support replies to small-1",
      "on-behalf-of": "OPS-7"
    },
    "_meta": {
      "io.modelcontextprotocol/protocolVersion": "2026-07-28",
      "io.modelcontextprotocol/clientCapabilities": {}
    }
  }
}
```

The result holds one text block, the admin API's answer as indented JSON (shortened here). The change keeps the note in its `reason` field:

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "{\n  \"change\": {\n    \"id\": 42,\n    \"kind\": \"operation\",\n    \"name\": \"support.reply\",\n    \"reason\": \"move support replies to small-1\",\n    \"on_behalf_of\": \"OPS-7\"\n  }\n}"
      }
    ],
    "isError": false,
    "resultType": "complete",
    "_meta": {
      "io.modelcontextprotocol/serverInfo": {"name": "bobr", "version": "1.0.0"}
    }
  }
}
```

Four list tools read their list out of a larger object, so they answer the list, as the CLI prints it, in the shape of the other list tools: `variant_list` answers `{"variants": [{"name", "weight", "share", "model", "settings"}]}` (`share` from 0 to 1), `member_list` `{"members": [{"who", "role"}]}`, `channel_list` `{"channels": [{"name", "type", ...}], "health_channel"}` and `otel_exporter_list` `{"exporters": [{"name", "endpoint", ...}]}`, with an empty list as `[]`. Variants come in the operation's order, members sorted by `who`, and channels and exporters sorted by name; `health_channel` is there only when one is set. `bobr <command> --json` prints the admin API's answer for them: the operation, or the project's settings.

A call that fails is still a result, with `isError: true` and the error in the text, in the admin API's format `{"error": {"code", "message"}}`:

- an error answer of the admin API (`not_found`, `conflict`, `forbidden`, ...) as it came, except that a message naming a header the tool sends from an argument names the argument: the admin API's `X-Bobr-On-Behalf-Of is required for a change key` is `on-behalf-of is required for a change key` over MCP. The CLI names the flag (`--on-behalf-of`), and an HTTP caller still reads the header's name;
- a 200 answer that holds a failed call, such as a `prompt_run` whose column a test spend cap refused (`budget_exceeded` in `columns[0].error`), as it came: the answers for which the CLI exits 5 or 6;
- `usage`: the arguments are wrong (a missing required argument, a string for a number, an unknown argument, a line break in `note`, neither or both of `trace` and `session` on `comment_list`), and nothing was sent. The message names arguments, not the CLI's flags: `name one target: trace or session`;
- `unreachable`: `bobr mcp` could not reach the bobr server;
- `unsupported`: the server answered without doing what an argument asked, as a server older than the argument does: `eval_list` with `tenant` against a server before v0.2.8, or with `operation` against a server older than the operation filter;
- `local`: a list tool above could not read the answer it got.

These are the codes `bobr <command> --json` prints for the same failures, so an agent reads one set of codes. A tool name bobr does not have, or a message it cannot read, is a JSON-RPC error instead.

## Protocol versions

bobr speaks three MCP revisions, chosen per message, and keeps no state between messages:

- **2026-07-28**, the current revision. Each request carries its version and the client's capabilities in `params._meta`; over HTTP the `MCP-Protocol-Version`, `Mcp-Method` and `Mcp-Name` headers must match the body. Methods: `server/discover`, `tools/list` and `tools/call`. Results carry `resultType` and, on `server/discover` and `tools/list`, the caching hints `ttlMs` and `cacheScope`.
- **2025-11-25** and **2025-06-18**, for clients that still open with `initialize`. bobr answers the handshake with the client's version when it is one of these two, and with 2025-11-25 otherwise. Methods: `initialize`, `tools/list`, `tools/call` and `ping`. bobr sends no `Mcp-Session-Id` and needs none.

A message with no `id` is a notification: bobr accepts it (`202` over HTTP) and does not answer.

## Not offered

- No event streams: every answer is one JSON object. No `GET` stream, no sessions, no `subscriptions/listen` and no list-changed notifications.
- No log messages, progress notifications or `input_required` results.
- No resources, prompts or completions, and no `outputSchema` or `structuredContent` on tools.
- No OAuth discovery: clients send a bobr key as a static header.
- No role rules of its own: the admin API's routes decide, as for the CLI.
