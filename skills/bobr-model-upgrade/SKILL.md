---
name: bobr-model-upgrade
description: Move one bobr operation to a new model safely. It reads the operation, compares the old and new models (capabilities, price, route), tries the new model on one tenant as a canary through a scope override, compares calls, cost and errors in the ledger, switches, watches, and reverts when a guardrail breaks. Use it to upgrade an operation's model, to try a vendor's new model on real traffic, or to roll a model change back. It works with a change key and never an admin key, follows the operation's eval gate, asks for a written yes before it moves real calls, and reports every change id with its revert command.
---

# Upgrade an operation's model

bobr is a self-hosted control plane for the AI calls an app makes. Every call names an **operation** (like `support.triage`), and the operation says which model and thinking level it runs. This skill moves one operation from its model to a new one in small steps, each checked before the next: read, compare, canary, compare in the ledger, switch, watch, revert.

You work through the `bobr` CLI, or the same commands as MCP tools. Every command takes `--json`: read its answer from the JSON, never from the text form. Below, `<op>` is the operation, `<old>` its model now, `<new>` the model to move to, `<t>` the canary tenant.

## Rules

1. **Check the key first.** Run `bobr whoami --json` and read `role`. With `change`, go on. A `read` key only reads: stop before the first write and say so. An `admin` key is refused: stop, and ask the person for a `change` key.
2. **Every write is traceable.** It carries a note that says why (`--note`; bobr does not require one, but always give it) and who it is for (`--on-behalf-of`, an issue or a person), and runs with `--dry-run` first. After it runs, write down its change id with the command that reverts it: `bobr audit revert <change-id>`.
3. **Read failures from the JSON.** On a non-zero exit, read `error.code` in the `--json` output.
   - Exits 4 and 6 may be retried later. Exits 1, 2, 3 and 5 may not: fix the cause first. `bobr schema` lists every exit code.
   - A 403 (`forbidden`) means the server keeps that change for an admin, or the object is locked. Stop and report it. Never look for another way to make the same change.
   - `budget_exceeded` means a spend cap was reached. Stop and report it.
   - Never retry a write blind: read the object again first, then decide.
   - A check command, such as the eval gate of the `bobr-evals` skill, answers with exits of its own: 0 decided and passing, 7 decided and failing, 8 not decided yet. Read the answer and its numbers from its JSON all the same.
4. **The server decides what a key may change; you still ask before you raise production traffic.** A `change` key cannot touch vendors, keys, secrets, project settings, capture or sensitive settings, and a locked object stays with admins. On top of that, ask the person for a written yes before the canary (it moves real calls), before the switch, and before you delete anything you did not create, unless the instructions you run under (the repo's own agent instructions) say otherwise.
5. **Spend is capped by the server.** Test calls count against the project's test spend caps, `tests.run_cap_usd` and `tests.daily_cap_usd` in `bobr get settings --json` (unset means the defaults, 5 USD per run and 50 USD a day). You may lower a cap, never raise one. This skill makes no test calls of its own: the canary is production traffic, which is why Rule 4 asks first.
6. **Captured text never leaves bobr.** Never ask for the text of calls and never copy it into a report. A sensitive or zero-retention operation has no text at all.
7. **Receipts.** Every number in your report is copied from a command output you saved to a file, and the report names that file.
8. **MCP tools are the same commands.** Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_` (`bobr op set` is `op_set`, `bobr override add` is `override_add`, `bobr tenant-key list` is `tenant_key_list`), with the same arguments. A command `bobr schema` marks `"mcp": false`, such as `bobr skills install` or `bobr vendor key set`, has no tool: ask the person to run it.
9. **Follow the operation's eval gate.** See "The eval gate" below. Never canary or switch past a `required` gate.

## Before you start

Make a folder for receipts and save every answer you will quote:

```sh
mkdir -p bobr-receipts
bobr whoami --json > bobr-receipts/whoami.json
```

## 1. Key

Read `role` in `bobr-receipts/whoami.json`: `change`, or stop (Rule 1). `project` names the project every command acts in.

## 2. Read the operation

```sh
bobr op show <op> --json > bobr-receipts/op-before.json
```

Read `spec.settings.model`, `spec.settings.thinking`, `spec.settings.max_tokens`, `spec.settings.eval_gate`, `spec.group`, `spec.sensitive` and `spec.variants` (each with `name`, `weight` and its own `settings`).

- **An experiment is running** when two or more variants have a weight above 0. Stop and report it: an upgrade during an experiment mixes two changes.
- **The variant blocks the switch** when the variant that takes the calls sets its own `settings.model`: a variant's settings win over the operation's, so `op set --model` cannot move its calls. Stop and report it.
- **The model is a family** when `bobr get model <old> --json` answers `error.code` `not_found` and the family answers:

  ```sh
  bobr get family <old> --json > bobr-receipts/family.json
  bobr resolve --op <op> --json > bobr-receipts/resolve-before.json
  ```

  Then the catalog moves the operation, not you: make no override and no switch. Report the family's `spec.current` (the model it runs now) and `spec.follow`, and the `model_name` that `resolve` answers, then go to step 7 and watch the ledger from the time the family moves.

## 3. Parity

```sh
bobr get model <old> --json > bobr-receipts/model-old.json
bobr get model <new> --json > bobr-receipts/model-new.json
bobr resolve --model <new> --json > bobr-receipts/resolve-new.json
```

Compare the two models:

- `spec.types`: the new model has the operation's type (`chat`, ...).
- `spec.capabilities`: `thinking_levels`, `tools`, `json_schema`, `streaming`, `prompt_cache`, `max_output_tokens`. Say what the operation uses that the new model lacks. A thinking level the new model does not declare is rounded to a level it declares, or dropped when it declares none: name the level. A `max_tokens` above the new `max_output_tokens` is a problem to report.
- `spec.price`: USD per million tokens, `input` and `output`. Write down the cost ratio, new over old, for each.
- In `resolve-new.json`, `model.route` lists the vendors a call of the new model would take. (With `--op`, `resolve` answers the operation's own model and ignores `--model`.)

When the person wants a quality check before any real call, or the gate is `required`, point to the `bobr-evals` skill (an offline eval of `<new>` as a candidate) and wait for its answer. This skill runs no eval itself.

## 4. Canary

Ask the person for a written yes and for the tenant (or entity, with `--entity`) to canary on. Then:

```sh
bobr override add <name> --tenant <t> --op <op> --model <new> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
```

Read `change.after`: one override, for that tenant and operation, with `settings.model` the new model and nothing else. Then run it for real:

```sh
bobr override add <name> --tenant <t> --op <op> --model <new> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/canary.json
```

Write down `change.id` with its reverts, `bobr override delete <name>` or `bobr audit revert <change-id>`, and `change.created_at`: the canary's start time. Check that the tenant's calls now resolve to the new model:

```sh
bobr resolve --op <op> --tenant <t> --json > bobr-receipts/resolve-canary.json
```

## 5. Compare in the ledger

Wait for traffic: the person decides how many calls are enough. Say that a few dozen calls is a smoke test of the route and the cost, not proof of quality. Never make calls yourself to fill the ledger, unless the person asks you to, as on a demo with no app traffic.

```sh
bobr spend --by model --op <op> --since <canary start> --json > bobr-receipts/spend-canary.json
bobr calls list --op <op> --tenant <t> --since <canary start> --json > bobr-receipts/calls-canary.json
```

- In `spend-canary.json`, each of `rows` is one model: `key` is the model, then `calls`, `cost_usd` and `errors`. Cost per call is `cost_usd / calls`; error rate is `errors / calls`.
- In `calls-canary.json`, each of `calls` is one vendor attempt: `model`, `status` (`ok`, `error` or `refused`), `error_kind` on a failed row, `latency_ms`, `thinking_asked` and `thinking_sent`. Page on with `--cursor` and `next_cursor`.

Compare against step 3: the cost ratio the prices gave, the error rate, the latency. Report each number with its receipt.

## 6. Switch

Ask the person for a written yes, and check the eval gate again. Then:

```sh
bobr op set <op> --model <new> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
```

When the new model lacks the operation's thinking level, bobr refuses the switch and names the levels the model has. Add `--thinking <one of them>` to the same command, or `--thinking ''` when the model has none.

Read `change.before` and `change.after`: only `settings.model` may differ, and `settings.thinking` when you added `--thinking`. Then:

```sh
bobr op set <op> --model <new> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/switch.json
```

Write down `change.id` with its revert, `bobr audit revert <change-id> --note "<why>" --on-behalf-of "<issue or person>"`, and `change.created_at`: the switch time. A `no_change` answer (exit 0, `"changed": false`) means the operation already ran `<new>`: nothing to revert.

Then delete the canary override you created:

```sh
bobr override delete <name> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr override delete <name> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/canary-delete.json
```

## 7. Watch

```sh
bobr spend --by model --op <op> --since <switch time> --json > bobr-receipts/spend-after.json
bobr calls list --op <op> --status error --since <switch time> --json > bobr-receipts/errors-after.json
```

Every call since the switch is on the new model, and errors and cost per call are what the canary said. When there are no calls yet, wait and look again.

An override wins over the operation, so a tenant or entity whose override sets a model stays on that model. Save the overrides with `bobr override list --json > bobr-receipts/overrides-after.json`. Name in the report each one that sets `spec.settings.model` and applies to `<op>`: its `spec.operation` is `<op>`, its `spec.group` is the operation's group, or it names neither. Those tenants and entities did not move.

## 8. Revert

When a guardrail the person set breaks (an error rate, a cost per call, a latency), or the person asks:

```sh
bobr audit revert <switch-change-id> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr audit revert <switch-change-id> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/revert.json
bobr op show <op> --json > bobr-receipts/op-after-revert.json
```

`spec.settings.model` is `<old>` again. A canary that is still there comes out with `bobr override delete <name>`, or by reverting its change.

## 9. Report

Report in plain words:

- what changed, why, and for whom;
- each change id with the command that reverts it (canary, switch, override delete, revert);
- the parity: what the new model lacks, the thinking level it rounds or drops, the cost ratio;
- calls, errors, cost per call and latency of each model, before and after, each number with its receipt path in `bobr-receipts/`;
- what is left for the person to decide.

## The eval gate

Read `spec.settings.eval_gate` in `bobr op show <op> --json`. When the operation sets none, read the group's: `spec.group` names it, and `bobr get group <group> --json` holds `spec.settings.eval_gate`. When neither sets it, read the project default, `spec.defaults.eval_gate` in `bobr get settings --json`. Unset there too means `off`.

- `required`: an eval of the new model comes first, through the `bobr-evals` skill, and the canary and the switch go on only when it passes. A failing or undecided result stops them.
- `advisory`: point to that eval, report what it says, and let the person decide.
- `off`: offer an eval, never require one.

When bobr refuses the canary or the switch with a 409 and `error.code` `check_failed` or `eval_gate`, read either as "run the eval first": run it through the `bobr-evals` skill (without it, stop and ask the person), then retry the move once. Only code checks count (assertions, schema, cost and latency limits). Judge scores are shown, and count only for a judge at status `gate`, which needs people's labels.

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
| 7 | a check decided and failing | stop the move; report it |
| 8 | a check not decided yet | wait; do not move on |

## The same steps on the demo

The recipe `docs/recipes/upgrade-a-model.md` in the bobr repo runs every step above on the demo stack, moving `support.triage` from `small-1` to `small-2`.
