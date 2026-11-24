---
test: none
---
# MCP server

bobr serves its admin commands as [Model Context Protocol](https://modelcontextprotocol.io) tools, so a coding agent can change bobr the way a person does with the `bobr` CLI. Each tool is one command of the CLI, built from the same command list, and a tool call makes exactly the admin API request that CLI command makes, with the same key. It passes the same key and role checks and writes the same audit row.

It serves the CLI's command catalog except the commands that set a secret and the ones that import a file or need several requests: `bobr vendor key set`, `bobr secret set`, `bobr price set`, `bobr price import` and `bobr ledger import`. Run those with the CLI.

There are two transports:

- **stdio:** `bobr mcp` runs on the agent's machine and sends each tool call to your bobr server, as the CLI does.
- **HTTP:** the bobr server answers MCP at `POST /mcp`.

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

Once it serves, `bobr mcp` writes only MCP messages on standard output; problems go to standard error. It exits when standard input closes. A config file it cannot read stops it before it serves, with the exit code and error any other command gets for it.

## Connect a client over HTTP

Point the client at `https://<your bobr>/mcp` and give it the key as a static header:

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

The route needs a key of any role: no key is `401`. A request that carries an `Origin` header must come from the server's own host, or it gets `403`; coding agents send no `Origin`. A message is at most 16 MiB. Every other method on `/mcp` (`GET`, `DELETE`, ...) answers `405` with `Allow: POST`.

## Tools

One tool per command of the catalog, except a command marked CLI-only (`CLIOnly`), sorted by name:

- **name:** `catalog.ToolName` of the command: its words joined by `_`. `bobr group add` is `group_add`, `bobr secret list` is `secret_list`, `bobr calls list` is `calls_list`.
- **title:** `bobr` and the words, like `bobr group add`.
- **description:** the command's one-line help. A command that changes config adds that it is an audited write.
- **inputSchema:** one property per argument, keyed by the flag's name without dashes (`max-tokens`, `on-behalf-of`, `dry-run`). The positional argument is a property too, by its name: `bobr op add support.reply` is `{"name": "support.reply"}`. A string flag takes a string, a number flag a number (a whole number where the CLI wants one), a yes-or-no flag `true` or `false`, and a repeatable flag an array of strings. An argument the schema does not list is refused.
- **annotations:** `{"readOnlyHint": false, "destructiveHint": true}` on a tool that changes config, `{"readOnlyHint": true, "destructiveHint": false}` on every other. They are hints for the client to show; bobr's checks do not read them.

A tool never reads a file or standard input: a value is taken as given. `apply` takes the registry file's content itself in `file`, not a path to it, and `-` is refused, because on the CLI it means "read standard input".

The commands the CLI runs itself are not tools: `help`, `init`, `serve`, `version`, `mcp`, and the commands that make more than one request, like `bobr price set` and `bobr ledger import`. Nor is a catalog command marked CLI-only, such as one that opens a browser or waits on a terminal: the server neither lists it nor runs it, and a call naming it answers `unknown tool: <name>`, like a name no command makes. Use the CLI for those. The two commands that take a key or a secret, `bobr vendor key set` and `bobr secret set`, are CLI-only: a key typed to an agent would sit in its transcript and its vendor's logs, while the CLI reads it from standard input. `secret_list` and `secret_delete` are tools.

## Writes: reason and dry run

Every tool that changes config is an audited write, and its change row records why and for whom:

- `reason` is **required** over MCP, on every write. The CLI fills a missing reason with the command line; an agent says why instead. A missing or blank reason is refused before any request is sent.
- `on-behalf-of` names the issue or the person the agent acts for. It is stored on the change row.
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
      "reason": "move support replies to small-1",
      "on-behalf-of": "OPS-7"
    },
    "_meta": {
      "io.modelcontextprotocol/protocolVersion": "2026-07-28",
      "io.modelcontextprotocol/clientCapabilities": {}
    }
  }
}
```

The result holds one text block, the admin API's answer as indented JSON (shortened here):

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

A call that fails is still a result, with `isError: true` and the error in the text, in the admin API's format `{"error": {"code", "message"}}`:

- an error answer of the admin API (`not_found`, `conflict`, `forbidden`, ...) as it came;
- `usage`: the arguments are wrong (a missing `reason`, a string for a number, an unknown argument, a line break in `reason`), and nothing was sent;
- `unreachable`: `bobr mcp` could not reach the bobr server.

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
