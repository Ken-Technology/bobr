---
name: bobr-cache-tuning
description: Raise a bobr operation's prompt cache hit rate. It measures how much of the operation's prompts the vendor reads from its prompt cache, finds why calls miss from bobr's prompt fingerprints and the ledger without reading any prompt text, tells the app's owner what to move in the prompt, simulates cache levers (lifetime, breakpoints, affinity), reads the cache plan bobr chose, and measures again. Use it when an operation's cache reads are low or its input cost is high, or to answer why its calls miss the vendor's cache. It works with a change key and never an admin key, asks for a written yes before it changes how production calls are sent, and reports every number with its receipt.
---

# Raise an operation's prompt cache hit rate

bobr is a self-hosted control plane for the AI calls an app makes. Every call names an **operation** (like `support.answer`). A vendor with a **prompt cache** charges less for the start of a prompt it saw recently, and reports those tokens as cache reads. This skill measures how much of an operation's prompts the vendor reads from its cache, finds where and why calls miss, proposes the change that makes them hit, and measures again.

You work through the `bobr` CLI, or the same commands as MCP tools. Every command takes `--json`: read its answer from the JSON, never from the text form. Below, `<op>` is the operation, `<call-id>` one call, `<D>` a window start: a duration back from now (`10m`, `7d`), a date (`2026-11-01`, midnight UTC) or a UTC time (`2026-11-01T09:00:00Z`). `bobr spend` takes no duration: give it a date or a UTC time, `<time>` below.

## Rules

1. **Check the key first.** Run `bobr whoami --json` and read `role`. With `change`, go on. A `read` key only reads: stop before the first write and say so. An `admin` key is refused: stop, and ask the person for a `change` key.
2. **Every write is traceable.** It carries a note that says why (`--note`; bobr does not require one, but always give it) and who it is for (`--on-behalf-of`, an issue or a person), and runs with `--dry-run` first. After it runs, write down its change id with the command that reverts it: `bobr audit revert <change-id>`.
3. **Read failures from the JSON.** On a non-zero exit, read `error.code` in the `--json` output.
   - Exits 4 and 6 may be retried later. Exits 1, 2, 3 and 5 may not: fix the cause first. `bobr schema` lists every exit code.
   - A 403 (`forbidden`) means the server keeps that change for an admin, or the object is locked. Stop and report it. Never look for another way to make the same change.
   - `budget_exceeded` means a spend cap was reached. Stop and report it.
   - Never retry a write blind: read the object again first, then decide.
   - A check command, such as the eval gate of the `bobr-evals` skill, answers with exits of its own: 0 decided and passing, 7 decided and failing, 8 not decided yet. Read its answer from its JSON all the same.
4. **The server decides what a key may change; you still ask before you change production traffic.** A `change` key cannot touch vendors, keys, secrets, project settings (the project's cache settings, such as `cache_notify` and `cache_max_bytes`, among them), capture or sensitive settings, and a locked object stays with admins. On top of that, ask the person for a written yes before you change how production calls are sent (an operation's cache settings, such as `--cache-plan` or `--cache-hold`, a route vendor's `prompt_cache_rules`, or `bobr cache plan compute`, which puts the plan it chooses in force at once) and before you delete anything you did not create, unless the instructions you run under say otherwise.
5. **Spend is capped by the server.** Test calls count against the project's test spend caps, `tests.run_cap_usd` and `tests.daily_cap_usd` (a new project starts at 5 USD per run and 50 USD a day). You may lower a cap, never raise one. This skill makes no calls of its own: it reads the ledger, the fingerprints and the simulator.
6. **Captured text never leaves bobr.** bobr keeps prompt fingerprints (keyed hashes, offsets and lengths), never prompt text, and `bobr cache explain` answers with positions and counts. Never ask bobr for a prompt's text. To learn what sits at a position, read the app's own code that builds the prompt. Never copy prompt text into a report. A sensitive or zero-retention operation is fingerprinted too, and the same holds.
7. **Receipts.** Every number in your report is copied from a command output you saved to a file, and the report names that file.
8. **MCP tools are the same commands.** Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_` (`bobr cache report` is `cache_report`, `bobr cache plan show` is `cache_plan_show`, `bobr otel trace-url` is `otel_trace_url`), with the same arguments. A command `bobr schema` marks `"mcp": false` has no tool: `bobr model cache set`, `bobr skills install` and `bobr vendor key set` among them. With MCP only, change a route vendor's rules with the `get` and `set` tools on the model, or ask the person to run the command.
9. **Follow the operation's eval gate** when you propose a change that can alter answers. See "The eval gate" below.

## How bobr sees the vendor's prompt cache

**Fingerprints.** Every chat call that reaches a vendor gets a fingerprint of its prompt's shape, in the order the vendor reads it: the model, thinking level and response format first, then each tool, each system part and each message part. bobr keeps keyed marks every 256 bytes and at the end of every part, plus a signature (the mark at the end of the system parts). Two calls whose marks match up to a byte share their prompt up to there. Tokens are estimated from bytes.

**The vendor's rules.** How a vendor caches is `prompt_cache_rules` on the model's route vendor, read with `bobr get model <model> --json` (`spec.route[].vendors[].prompt_cache_rules`): `mode` (`auto` caches blocks from the prompt's start with no markers, as OpenAI does; `breakpoints` caches only up to marked points, as Anthropic does; `none`), `block_tokens`, `min_tokens` (the shortest prefix it caches), `ttl_seconds` and `long_ttl_seconds` (a long lifetime exists only when it is above 0), `max_breakpoints`, `lookback_blocks`, `readable_at`, `affinity` (how a call asks for the same replica) and `overflow_rpm` (the calls a minute per affinity key above which the vendor spreads them). A route vendor that sets none has its adapter's defaults; an OpenAI-format vendor's are `auto`, blocks of 128 tokens, at least 1024, 300 seconds, affinity by `prompt_cache_key`. The model's `capabilities.prompt_cache` says whether it caches at all.

**Shares.** The **achieved** read share is cache read tokens over all prompt tokens (input, cache read, cache write and long cache write) of the successful attempts. **Predicted** and **modeled** shares come from bobr's simulator. `bobr cache refresh` predicts a window from the 7 days before it, or from the window itself when those hold under 50 calls. So right after a change, `predicted_read` still describes the traffic before it, and `achieved_read` is the number that moved. A new plan is the exception: refresh replays those 7 days under it at once.

**Tiers**, by the latest predicted share: `hot` from 0.80, `warm` from 0.50, `cold` below; `none` when the vendors have no prompt cache or the prompts are under their minimum; `unknown` under 50 calls in 7 days.

**Levers** a plan may set per operation variant: `ttl` (`short`, `long`), `breakpoints` (up to 4: `tools`, `system`, `message:N`), `affinity` (`none`, `signature`, `tenant`, `entity`, `session`), `affinity_split` (k sub-keys, to stay under the vendor's `overflow_rpm`). Warm first (the operation's `cache.hold_ms`, set with `--cache-hold`) holds a call while an identical one is in flight; it trades latency for cost, so the planner never picks it. The planner runs every hour, or on `bobr cache plan compute`, and replaces a plan only when the new one saves at least 5% of the input cost and $0.10 a day. A plan is derived state, with no audit row. The operation's `cache.plan` (`auto` or `off`) is config, and audited.

**Never rewritten.** bobr never changes a caller's text or its order: it cannot know that a reordered prompt gets the same answer. Prompt layout is advice to the app's owner, who moves what varies after what every call shares.

## Before you start

Make a folder for receipts and save every answer you will quote:

```sh
mkdir -p bobr-receipts
bobr whoami --json > bobr-receipts/whoami.json
```

## 1. Key

Read `role` in `bobr-receipts/whoami.json`: `change`, or stop (Rule 1). `project` names the project every command acts in.

## 2. Measure

```sh
bobr op show <op> --json > bobr-receipts/op.json
bobr cache report --op <op> --since 7d --json > bobr-receipts/report-before.json
```

In `op.json`, read `spec.settings.model`, `spec.settings.cache` (`plan`, `hold_ms`, `predict`; `predict` false means bobr records no fingerprints for the operation, so there is nothing to explain) and `spec.sensitive`.

Each of `rows` in the report is one variant and vendor: `calls`, `predicted_read`, `modeled_read`, `achieved_read`, `tier`, `error_30d` (how far predictions missed over 30 days) and `plan_id` (0 for none). Rows are by UTC day. A background job writes today's predicted share every 10 minutes, and a day's achieved share once, after the day ends. So when the window falls in today, `rows` is empty or `computed_at` is old, recompute the window (needs a `change` key, though it writes no change row), then read the report again:

```sh
bobr cache refresh --op <op> --since <D> --json > bobr-receipts/refresh.json
```

The ledger gives the achieved share for any window, as cache read tokens over input plus cache read plus both cache write counts:

```sh
bobr spend --op <op> --since <time> --json > bobr-receipts/spend-before.json
```

Read `total`: `input_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_write_long_tokens`, `calls` and `cost_usd`.

## 3. Find the break

```sh
bobr calls list --op <op> --limit 20 --json > bobr-receipts/calls.json
```

Pick a few calls with `status` `ok` whose `usage.cache_read_tokens` is 0 or low, and explain each:

```sh
bobr cache explain <call-id> --json > bobr-receipts/explain-<call-id>.json
```

Read `prompt_cache`:

- `cause`: why the call read what it did (the table below).
- `read_tokens`: what the vendor read; `modeled_tokens`: what the simulator says it could have.
- `previous_call_id`: the earlier successful call sharing the longest start with this one. A call whose cache entry this one could still have read (same vendor, readable and not expired, sharing at least the vendor's minimum) is named before any other, so an older call sharing more but long expired does not hide the real cause.
- `shared_tokens`: how much they share, in tokens.
- `first_difference`: the last mark both prompts share, in bytes, in the fingerprint's order (model and settings, tools, system parts, messages); -1 when one prompt is a prefix of the other; 0, with no `previous_call_id`, when no earlier call shares a mark. Marks sit at the end of each part and every 256 bytes (a wider step on very long prompts), so the prompts part ways somewhere between this mark and the next one, not exactly at it.

Group the calls by cause. When the prompts part ways early, `first_difference` points into the app's prompt: a position a few dozen bytes in, at the end of the model and settings, means they part ways in the first tool or system part, before the next mark. Find in the app's own code what it writes there (a date, an id, a name, a request number). Never ask bobr for it.

## Causes and what to do

| Cause | What it means | What to do |
| -- | -- | -- |
| `hit` | the vendor read part of the prompt | compare `read_tokens` with `modeled_tokens`; nothing to fix when they are close |
| `first_call` | no earlier call shares at least the vendor's minimum (`min_tokens`) | no `previous_call_id`: the first call of its shape, nothing to fix. A `previous_call_id` with `first_difference` at the end of the model and settings: the prompt varies at its start, reorder in the app (step 4). A shared part under `min_tokens` further in: what follows it varies, so reorder to share more, or there is nothing to gain |
| `prefix_changed` | a breakpoint vendor: the prompts part ways before the earlier call's cache point | reorder in the app (step 4), or simulate `breakpoints` (step 6) |
| `expired` | the gap since the earlier call passed the lifetime | simulate `ttl=long` where the route vendor's `long_ttl_seconds` is above 0; or steadier traffic |
| `in_flight` | the earlier call had not finished writing when this one arrived | warm first (`--cache-hold`): the owner's choice, since it adds latency (Rule 4) |
| `other_replica` | the earlier call went to another of the vendor's replicas | simulate `affinity` (step 6), or the app sends `X-Bobr-Session` (step 5) |
| `other_vendor` | the earlier call went to another vendor of the route | the route spreads calls over vendors; say so, and leave the route to the person |
| `below_minimum` | the whole prompt is under the vendor's minimum | nothing to gain |
| `no_cache` | the vendor has no prompt cache (`mode: none`, or the model's `capabilities.prompt_cache` is off) | nothing to gain on this route |

## 4. Reorder

When the cause is `first_call` with a `previous_call_id` and a `first_difference` at the end of the model and settings, or `prefix_changed`, the fix is the app's: move what varies per call (a date, an id, a user's name) after what every call shares (tools, the policy, instructions), for example from the system prompt into the user message. bobr never does this. Propose it to the person: name the file and the place in the app's code, the position from explain, and what moves where, without quoting prompt text.

A reorder can change answers, so read the eval gate before you propose it (see "The eval gate").

## 5. Pin sessions

When the cause is `other_replica` or `expired` on the calls of one session (a chat, an agent run), the calls of that session should reach the same replica. The app can send the `X-Bobr-Session` header with the session's id on each call; or a plan's `affinity` lever does it (step 6).

## 6. Simulate a lever

Simulate the lever that matches the cause you found. The simulator replays the window's fingerprints under the vendor's rules, once as they ran and once with the lever:

```sh
bobr cache simulate --op <op> --since 7d --lever affinity=signature --json > bobr-receipts/simulate-affinity.json
```

- `expired`: `--lever ttl=long`, only where the route vendor's rules set `long_ttl_seconds` above 0.
- `other_replica`: `--lever affinity=signature`, or `--lever affinity=session` for sessions.
- a breakpoint vendor: `--lever breakpoints=system`, or a list such as `--lever breakpoints=system,message:-1`.
- a key over the vendor's `overflow_rpm`: `--lever affinity_split=<k>` with an affinity lever.

Read `calls`, then `baseline` and each of `plans`: `read_share`, `write_share`, `input_cost_usd_day` and `added_wait_ms`. A lever helps only when the misses have its cause: when the plan's `read_share` equals the baseline's, it saves nothing. The simulator counts tokens from bytes, so compare a plan with its baseline, never with the ledger. Simulate runs one at a time per project, 10 a minute: on exit 6, wait and run it again.

## 7. Read the plan

```sh
bobr cache plan show --op <op> --json > bobr-receipts/plan-show.json
bobr cache plan history --op <op> --json > bobr-receipts/plan-history.json
```

Each of `plans` has `variant`, `plan` (its levers), `expected_read_share`, `saving_usd_day`, `levers` (each lever tried), `reason`, `active`, `created_at`, and on an ended plan `ended_at` and `end_reason` (`replaced`, `reverted`, `off` or `no_model`, when the operation stopped setting a model). An empty list means no lever saves enough. bobr reverts a plan on its own when, after a day and 200 calls, the achieved share falls more than 0.05 below the plan before it (`end_reason` `reverted`); for 7 days after, the hourly planner chooses no new one.

`bobr cache plan compute` (needs a `change` key) runs the planner now. The plan it chooses is in force on production calls at once, with no audit row, and it skips the 7 quiet days after a revert. Treat it as a change to how production calls are sent (Rule 4): run it only with the person's written yes, and never when `plan-history.json` shows a plan that ended `reverted` in the last 7 days unless the person says so. Otherwise leave the choice to the hourly planner.

```sh
bobr cache plan compute --op <op> --json > bobr-receipts/plan-compute.json
```

Turning plans off or on for an operation, and warm first, are audited writes that change how production calls are sent. Ask for a written yes first (Rule 4), then dry run, then run:

```sh
bobr op set <op> --cache-plan off --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr op set <op> --cache-hold 500ms --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
```

Read `change.before` and `change.after`: only `settings.cache` may differ. Run it without `--dry-run`, save the answer, and write down `change.id` with `bobr audit revert <change-id>`.

## 8. Measure again

After the change (the app's reorder, a plan, a setting), wait for traffic: never make calls yourself to fill the window. Then run step 2's commands with `--since` the time of the change, `<changed-at>` (a UTC time; a setting's is `change.created_at` in its answer), and explain one call made since:

```sh
bobr spend --op <op> --since <changed-at> --json > bobr-receipts/spend-after.json
bobr cache refresh --op <op> --since <changed-at> --json > bobr-receipts/refresh-after.json
bobr cache report --op <op> --since <changed-at> --json > bobr-receipts/report-after.json
bobr calls list --op <op> --since <changed-at> --limit 20 --json > bobr-receipts/calls-after.json
bobr cache explain <call-id> --json > bobr-receipts/explain-after.json
```

Take the after share from the ledger, `spend-after.json`: it counts exactly the calls since `<changed-at>`. The report's rows are by UTC day, and when the day of the change has ended, refresh moves the window's start back to that day's midnight, so its row mixes calls from before the change with calls after it. Read the report's row as the window alone only when the change was made today and refresh has just run.

Expect the ledger's share and `achieved_read` up, and `cause` `hit`. `predicted_read` and the tier still describe the traffic before the change until the 7 days before the window fill with calls of the new shape. After a new plan they move at once, since refresh replays those days under it.

## 9. Report

Report in plain words, never with prompt text:

- the share before and after, each with its window and its receipt (`report-*.json`, `spend-*.json`);
- the causes found, with the calls explained, `first_difference` and `shared_tokens`, and their receipts;
- what changed and who changed it: the app (what moved where), a plan (its id and levers), or a setting (its change id and `bobr audit revert <change-id>`);
- the simulated shares and input cost a day of each lever tried, with their receipts;
- what is left for the person to decide.

## The eval gate

A cache setting or a plan changes cost and speed, not answers, so it needs no eval. A reorder of the app's prompt can change answers. When you propose one, read `spec.settings.eval_gate` in `bobr op show <op> --json`. When the operation sets none, read the group's: `spec.group` names it, and `bobr get group <group> --json` holds `spec.settings.eval_gate`. When neither sets it, read the project default, `spec.defaults.eval_gate` in `bobr get settings --json`. Unset there too means `off`. Say what the gate is:

- `required`: an eval of the reordered prompt comes first; point to the `bobr-evals` skill.
- `advisory`: an eval is advised; point to the `bobr-evals` skill and let the person decide.
- `off`: offer an eval, never require one.

When bobr refuses a change with a 409 and `error.code` `check_failed` or `eval_gate`, read either as "run the eval first": point to the `bobr-evals` skill (without it, stop and ask the person), and retry the change once after its eval passes.

## Exit codes

| Exit | Meaning | What to do |
| -- | -- | -- |
| 0 | success, a `no_change` answer included; a check decided and passing | go on |
| 1 | a local error: standard input, printing or saving failed | read the message; do not retry as is |
| 2 | usage error: a wrong command or flag; nothing was sent | fix the command line |
| 3 | no usable config or key, or the key was rejected | stop; ask the person for a working key |
| 4 | bobr could not be reached | retry later |
| 5 | bobr refused the request (a 4xx) | read `error.code`; do not retry the same command |
| 6 | bobr was busy or failed (429 or 5xx) | retry later |
| 7 | a check decided and failing | stop; report it |
| 8 | a check not decided yet | wait; do not move on |

## The same steps on the demo

The recipe `docs/recipes/raise-the-prompt-cache-hit-rate.md` in the bobr repo runs these steps on the demo's fake vendor, which keeps a real prompt cache, and measures the share before and after the app's change.
