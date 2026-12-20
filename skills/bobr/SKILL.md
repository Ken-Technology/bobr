---
name: bobr
description: Operate a bobr server safely with the bobr CLI or its MCP tools. Use it to find an operation, read its config, its recent calls and its spend, switch its model or thinking level with a note that says why, check the result, and revert the change. It works with a change key, follows the operation's eval gate, and stops at any refusal.
---

# Operate bobr safely

bobr is a self-hosted control plane for the AI calls an app makes. Every call names an **operation** (like `support.triage`), and the operation says which model, thinking level and settings the call runs with. This skill reads an operation, changes its model or thinking level, checks the change, and undoes it when it goes wrong.

You work through the `bobr` CLI, or through the same commands as MCP tools. Every command takes `--json`: read its answer from the JSON, never from the text form.

## Rules

1. **Check the key first.** Run `bobr whoami --json` and read `role`.
   - `change`: go on.
   - `read`: you may read, never write. Say so before a step that writes.
   - `admin`: stop. Ask the person for a `change` key, and do not go on with this one.
2. **Every write is traceable.** It carries a note that says why (`--note`; bobr does not require one, but always give it) and who it is for (`--on-behalf-of`, an issue or a person). It runs with `--dry-run` first. After it runs, write down its change id together with the command that reverts it: `bobr audit revert <change-id>`.
3. **Read failures from the JSON.** On a non-zero exit, read `error.code` in the `--json` output.
   - Exits 4 and 6 may be retried later. Exits 1, 2, 3 and 5 may not: fix the cause first. `bobr schema` lists every exit code.
   - A 403 (`forbidden`) means the server keeps that change for an admin, or the object is locked. Stop and report it. Never look for another way to make the same change.
   - `budget_exceeded` means a spend cap was reached. Stop and report it.
   - Never retry a write blind: read the object again first, and only then decide.
4. **Ask before you raise production traffic or delete.** The server decides what a key may change. You still ask the person for a written yes before you raise production traffic (a variant weight above 0, a scope override that moves real calls) and before you delete anything you did not create, unless the instructions you run under say otherwise.
5. **Captured text never leaves bobr.** Do not ask for the text of calls, and do not copy it into a report. A sensitive or zero-retention operation has no text at all.
6. **Receipts.** Every number in your report is copied from a command output you saved to a file, and the report names that file.
7. **MCP tools are the same commands.** Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_` (`bobr op set` is `op_set`, `bobr calls list` is `calls_list`, `bobr tenant-key list` is `tenant_key_list`), with the same arguments. A command that `bobr schema` marks `"mcp": false` has no tool: ask the person to run it.
8. **Follow the operation's eval gate.** See "The eval gate" below. Never switch past a `required` gate.

## Before you start

Make a folder for receipts and save every answer you will quote:

```sh
mkdir -p bobr-receipts
bobr whoami --json > bobr-receipts/whoami.json
```

Read `role` (Rule 1), and `project`: every command acts in that project.

## The workflow

### 1. Find the operation

```sh
bobr list operation --json > bobr-receipts/operations.json
```

The answer is a list of objects. Each has `name`, `spec.group` and `spec.settings` (its `model`, `thinking` and `max_tokens`). When the person names an operation, find it by `name`; when they describe it, match `spec.group` and the name's words, and confirm your pick with them.

```sh
bobr get operation <name> --json
```

gives one operation the same way.

### 2. Read its config

```sh
bobr op show <op> --json > bobr-receipts/op-before.json
bobr resolve --op <op> --json > bobr-receipts/resolve-before.json
```

- In `op show`: `version`, `spec.settings.model`, `spec.settings.thinking`, `spec.settings.eval_gate` and `spec.sensitive`.
- In `resolve`: what a call of the operation runs with right now. `settings` holds the model and thinking level after every default; `model_name` is the model; `model.capabilities.thinking_levels` lists the levels that model takes; `model.price` holds its price; `model.route` lists its vendors.

### 3. Read its recent calls and spend

```sh
bobr calls list --op <op> --limit 20 --json > bobr-receipts/calls-before.json
bobr spend --op <op> --json > bobr-receipts/spend-before.json
```

- `calls` holds one row per vendor attempt, newest first. Read `model`, `status` (`ok`, `error` or `refused`), `error_kind` on a failed row, `cost_usd`, `latency_ms` and `thinking_sent`. `next_cursor` pages on with `--cursor`.
- One call in detail: `bobr calls show <id> --json`. `attempts` holds every vendor attempt of that call.
- `spend` sums the calls: read `total.calls`, `total.cost_usd` and `total.errors`. Add `--by model` to split them by model, and `--since <time>` to count only calls from that time on.

### 4. Switch a model or thinking level

Before you switch:

- Check the eval gate (below).
- Check the new model exists: `bobr get model <m> --json`. For a thinking level, check it is in `model.capabilities.thinking_levels` of `bobr resolve --op <op> --json`, or of the new model.

Run the change as a dry run first:

```sh
bobr op set <op> --model <m> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
```

Read `change.before` and `change.after`: only the setting you meant to change may differ. Then run it for real and save the answer:

```sh
bobr op set <op> --model <m> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/switch.json
```

Read `change.id` and `change.created_at`. Write down the change id with its revert command, `bobr audit revert <change-id>`.

A thinking level is the same command with `--thinking <level>` in place of `--model <m>`.

When the new model lacks the operation's thinking level, bobr refuses the switch and names the levels the model has. Add `--thinking <one of them>` to the same command, or `--thinking ''` when the model has none.

When the answer is `error.code` `no_change` (exit 0, `"changed": false`), the operation already had that setting: nothing changed, and there is nothing to revert.

### 5. Check the result

```sh
bobr resolve --op <op> --json > bobr-receipts/resolve-after.json
bobr calls list --op <op> --since <created_at> --limit 20 --json > bobr-receipts/calls-after.json
bobr spend --op <op> --since <created_at> --by model --json > bobr-receipts/spend-after.json
```

- `settings` in `resolve` shows the new model or level.
- Calls made after the change show the new `model` (or `thinking_sent`) and `status` `ok`. When there are none yet, wait for traffic and look again; do not make calls yourself to fill the list.
- `errors` in the spend rows of the new model stays at 0, or no higher than before the change.

When a new call fails, or the person asks, revert.

### 6. Revert

```sh
bobr audit revert <change-id> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr audit revert <change-id> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/revert.json
```

This writes the operation back to the state before that change. `bobr op revert <op>` undoes the operation's newest change instead: use it only when `bobr audit list --kind operation --name <op> --json` shows your change is still the newest. Check the result again as in step 5.

### 7. Report

Report in plain words, each number with the file it came from:

- what you changed, why, and for whom;
- the change id and the command that reverts it;
- the calls, cost and errors before and after the change;
- what is left for the person to decide.

## The eval gate

An operation can require an eval before its model or thinking level changes. Read `spec.settings.eval_gate` in `bobr op show <op> --json`. When the operation sets none, read the group's: `spec.group` in the same answer names it, and `bobr get group <group> --json` holds `spec.settings.eval_gate`. When neither sets it, read the project default, `spec.defaults.eval_gate` in `bobr get settings --json`. Unset there too means `off`.

- `required`: do not switch until an eval passes. Build and run it with the `bobr-evals` skill. When that skill is not installed, stop and ask the person.
- `advisory`: tell the person an eval is advised, and let them decide.
- `off`: offer an eval, never require one.

When bobr refuses a switch with a 409 and `error.code` `check_failed` or `eval_gate`, read either as "run the eval first". Run it with the `bobr-evals` skill (or, without it, stop and ask the person), then retry the switch once.

## Exit codes

| Exit | Meaning | What to do |
| -- | -- | -- |
| 0 | success, a `no_change` answer included | go on |
| 1 | a local error: standard input, printing or saving failed | read the message; fix it; do not retry as is |
| 2 | usage error: a wrong command or flag; nothing was sent | fix the command line; `bobr schema` lists every command |
| 3 | no usable config or key, or the key was rejected | stop; ask the person for a working key |
| 4 | bobr could not be reached | retry later |
| 5 | bobr refused the request (a 4xx) | read `error.code`; do not retry the same command |
| 6 | bobr was busy or failed (429 or 5xx) | retry later |

## Commands without an MCP tool

Some commands set a secret or read a local file, so they have no MCP tool. `bobr schema` marks them `"mcp": false`. Ask the person to run them in a terminal, and never ask them to paste a secret to you.
