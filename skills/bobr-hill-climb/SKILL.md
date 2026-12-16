---
name: bobr-hill-climb
description: Improve one bobr operation's quality, cost or latency up to a bar the person sets, one measured change at a time, without touching production until the contract says so. Use it when an operation should answer right more often, cost less per good answer or answer faster, and an eval for it exists or can be built. It writes a contract (goal, primary metric, bar, guardrails, surface, budget, promote line), seals the eval, proves the eval can see a change (an A/A noise floor, a worse red candidate, the reach to the bar), tries one change per round as a weight-0 variant measured through the gateway, keeps or discards each against guardrails read from the ledger, confirms the best round on the held-out cases, writes a scorecard with a receipt for every number, and promotes only as the promote line says (none by default, ab or live). It works with a change key, never an admin key, keeps every run under the project's test spend caps, never copies captured text out of bobr, and follows the operation's eval gate.
---

# Climb an operation to a bar

bobr is a self-hosted control plane for the AI calls an app makes. Every call names an **operation** (like `support.triage`), and the operation's **variants** say which model, thinking level and settings a call runs with, each with a weight. A **climb** improves one operation up to a bar the person sets: one change per round, each as a variant at weight 0 that takes no production traffic, measured on a sealed eval through the gateway, kept or discarded against guardrails, and the best kept round confirmed on the held-out cases. Production moves only as the contract's `promote` line says.

You work through the `bobr` CLI, or the same commands as MCP tools. Every command takes `--json`: read its answer from the JSON, never from the text form. Below, `<op>` is the operation, `<run>` the climb's name (short, lower case, like `triage1`), `<n>` a round number, `<live>` the variant production serves, `<best>` the best kept variant (`<live>` until a round is kept), `<suite>` the suite and `<run-id>` an eval run's id.

## When to use it

- Use it to move one operation's quality, cost or latency up to a bar, with numbers the person can check.
- No suite or dataset for the operation yet: build them with the `bobr-evals` skill first (a suite with code scorers, a dataset with dev and held-out cases), then climb.
- An experiment is already running on the operation (`bobr ab list --op <op> --state running --json` lists one): stop and report it. A climb's variants and a running test must not mix.
- Only a switch of model, with no bar to reach: that is the `bobr-model-upgrade` skill. A change the person already decided: the `bobr` skill.

## Rules

1. **Check the key first.** Run `bobr whoami --json` and read `role`. With `change`, go on. A `read` key only reads: stop before the first write and say so. An `admin` key is refused: stop, and ask the person for a `change` key.
2. **Every write is traceable.** It carries a note that says why (`--note`; bobr does not require one, but always give it) and who it is for (`--on-behalf-of`, an issue or a person), and runs with `--dry-run` first. After it runs, write its change id in the ledger with the command that reverts it: `bobr audit revert <change-id>`.
3. **Read failures from the JSON.** On a non-zero exit, read `error.code` in the `--json` output.
   - Exits 4 and 6 may be retried later. Exits 1, 2, 3 and 5 may not: fix the cause first. `bobr schema` lists every exit code.
   - A 403 (`forbidden`) means the server keeps that change for an admin, the object is locked, or the case is held out. Stop and report it. Never look for another way to the same change or the same case.
   - `budget_exceeded` means a spend cap was reached. Stop and report it.
   - Never retry a write blind: read the object again first, then decide.
   - `bobr eval gate` and `bobr ab verdict` answer with exits of their own: 0 decided and passing, 7 decided and failing, 8 not decided yet. Read the answer and its numbers from the JSON all the same.
4. **The server decides what a key may change; you still ask before you raise production traffic.** A `change` key cannot touch vendors, keys, secrets, project settings, capture or sensitive settings. A locked object stays with admins. `bobr variant rm` refuses an arm of a running experiment. Ask the person for a written yes before you raise production traffic (a variant weight above 0, an A/B start or ramp, a switch of the operation) or delete anything you did not create, unless the instructions you run under say otherwise. The contract's `promote` line, which the person set, is such an instruction.
5. **Spend is capped by the server.** Every eval call counts against the project's test spend caps, `tests.run_cap_usd` and `tests.daily_cap_usd` in `bobr get settings --json` (absent or 0 means the defaults: 5 USD per run and 50 USD a day). A run that reaches the daily cap pauses until the next UTC day. You may pass a lower `--cap`, never a higher one. The climb's own total is in its contract, and each run's `--cap` is at most what is left of it. Never pass `--cap 0`: bobr reads it as no cap given and uses the suite's or the project's run cap. When nothing of the total is left, stop on the budget.
6. **Captured text never leaves bobr.** A sensitive operation (`spec.sensitive`) or a zero-retention one (`spec.settings.privacy.zdr`) has no captured text: its dataset comes from a file the person gives. A climb's files cite case ids and run ids, never the text of a case or an answer, not even a label.
7. **Receipts.** Every number in the contract, the ledger and the scorecard is copied from a command output saved under `.bobr-climb/<run>/`, and names that file.
8. **MCP tools are the same commands.** Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_` (`bobr variant add` is `variant_add`, `bobr dataset rm-case` is `dataset_rm_case`), with the same arguments. A command `bobr schema` marks `"mcp": false` has no tool: `bobr eval run`, `bobr eval gate`, `bobr ab verdict` and `bobr skills install`. With MCP only, start each run with `eval_start` and read it with `eval_show` until its `status` is no longer `running`, read an experiment's verdict from `ab_report`, and ask the person to run the gate.
9. **Follow the operation's eval gate.** Before a promote that moves production traffic (`ab` or `live`), read `spec.settings.eval_gate` in `bobr op show <op> --json`, or its group's (`bobr get group <group> --json`) when the operation sets none, or else the project default, `spec.defaults.eval_gate` in `bobr get settings --json`. Unset there too means `off`.
   - `required`: a passing `bobr eval gate --suite <suite> --candidate variant:<best> --baseline variant:<live>` (exit 0) comes first. A failing (7) or undecided (8) one stops the promote: the result stays `pending`, and you report why.
   - `advisory`: run the gate, write its answer into the scorecard, and let the person decide.
   - `off`: the confirm is enough.
   - When bobr refuses the promote with a 409 and `error.code` `check_failed` or `eval_gate`, read either as "run the eval first": run the gate, then retry the promote once.
   - Only code checks count in a gate: assertions, schemas, cost and latency limits. A judge's scores are shown, and count only for a judge at status `gate`, which needs people's labels.

## The climb's files

A climb lives in `.bobr-climb/<run>/` (git ignores `.bobr-climb/`):

| File | What it holds | Template |
| -- | -- | -- |
| `contract.md` | what the person agreed to, the sealed eval, the proof and the baseline | [references/contract.md](references/contract.md) |
| `ledger.md` | one entry per round, appended and never edited | [references/ledger.md](references/ledger.md) |
| `round-0/` | the proof's receipts: the A/A run, the red run, their calls and spend | |
| `round-<n>/` | one round's receipts: its variant, eval run, diff, calls, spend and numbers | |
| `confirm/` | the confirm's receipts | |
| `scorecard.md` | the result, every round, the confirm, the spend and the promote | [references/scorecard.md](references/scorecard.md) |

Read a template with `bobr skills show bobr-hill-climb --file references/contract.md` (or `references/ledger.md`, `references/scorecard.md`). Save every command output you will quote in the round's folder, and when you round numbers, save the rounded numbers with `jq` to a file there too (like `round-<n>/numbers.json`): that file is their receipt. Give a cost per call in USD per million calls (the cost per call times 1,000,000, rounded to 1 decimal): `jq` may print a number below 0.0001 in exponent form in one place and not in another, and then the scorecard and its receipt no longer match.

## 1. The contract

```sh
mkdir -p .bobr-climb/<run>/round-0 .bobr-climb/<run>/confirm
bobr whoami --json > .bobr-climb/<run>/whoami.json
bobr op show <op> --json > .bobr-climb/<run>/op.json
bobr get settings --json > .bobr-climb/<run>/settings.json
bobr ab list --op <op> --state running --json > .bobr-climb/<run>/experiments.json
```

- `whoami.json`: `role` is `change`, or stop (Rule 1).
- `op.json`: `spec.settings` (model, thinking, `eval_gate`), `spec.variants` (an operation that lists none has one, `default`, at weight 100: that is `<live>`), `spec.group`, `spec.sensitive` and `spec.settings.privacy`.
- `experiments.json`: an experiment listed here stops the climb (see "When to use it").
- `settings.json`: `spec.tests` holds the test caps (Rule 5).
- The gate: `spec.settings.eval_gate`, else `bobr get group <group> --json > .bobr-climb/<run>/group.json` and its `spec.settings.eval_gate`, else `spec.defaults.eval_gate` in `settings.json`, else `off`.

Write `contract.md` from the template: the operation; the goal in the owner's words; the primary metric (the suite's score on the dev split, or cost per good answer, the cost per call over the score); the bar; the guardrails (cost per call, p95 latency and error rate, each with its limit, by default at most 2 times the baseline's cost per call, at most 2 times its p95 latency or 50 ms, whichever is higher (a fast local vendor answers in about 0 ms, and a pure ratio of that is noise), and an error rate of at most 0.02); the surface (which variant settings may change: model, thinking, max tokens, prompt version, temperature, cache policy); the budget (8 rounds by default, and a total in USD within the test caps); `promote: none | ab | live` (`none` by default; `ab` names its share and primary metric); and the gate as read above.

Show the contract to the person and wait for their yes before round 1. When the person's request already sets the bar, the budget and the promote line, it is that yes: write "Confirmed by the person on: <date>, in their request" and go on.

## 2. Seal the eval

The eval does not change during the climb. Write down exactly what it is:

```sh
bobr get suite <suite> --json > .bobr-climb/<run>/round-0/suite.json
bobr get suite <suite> --json | jq -c .spec | sha256sum > .bobr-climb/<run>/round-0/suite-spec.sha256
bobr dataset show <ds> --json > .bobr-climb/<run>/round-0/dataset.json
bobr audit list --kind dataset --name <ds> --limit 1 --json > .bobr-climb/<run>/round-0/dataset-change.json
bobr judge status <judge> --json > .bobr-climb/<run>/round-0/judge.json
```

Into the contract's "Sealed eval": the dataset's name, `cases`, `dev` and `holdout`, and the `version` and `created_at` of its newest change; the split (dev for the rounds, holdout for the confirm); the suite's name, `version`, the sha256 of its spec and its scorers; and the judge's name, version and status, or none when the suite scores with code only. Where `sha256sum` cannot run, write the suite's `version` and `updated_at` and say the hash is missing. A suite or dataset that is missing, or that cannot score the goal, is built with the `bobr-evals` skill first. If the eval must change during the climb, the climb starts again under a new `<run>`.

## 3. Prove it

A climb on an eval that cannot see a change proves nothing.

**A/A.** One run of the live variant, three times on each dev case. Repeats are real samples, and the spread the run reports is the noise floor:

```sh
bobr eval run --suite <suite> --candidate variant:<live> --split dev --repeat 3 --cap <cap> --json > .bobr-climb/<run>/round-0/aa.json
bobr spend --run <run-id> --json > .bobr-climb/<run>/round-0/spend-aa.json
bobr calls list --run <run-id> --limit 500 --json > .bobr-climb/<run>/round-0/calls.json
```

In `aa.json`, `id` is the run id and `summary.candidates[0]` holds `score`, its interval `low` and `high`, `n` and `noise`: the baseline score and the noise floor. Each call the run made carries its id as its run tag (`X-Bobr-Run`). Read the baseline's guardrails from its calls with one program, and run the same program on every round, so each round reads its guardrails the same way. Save it as `.bobr-climb/<run>/guard.jq` (a file, because a shell variable may not live from one command to the next):

```jq
[.calls[] | select(.variant == $variant)] as $c
| ($c | length) as $n
| ($c | map(.latency_ms) | sort) as $l
| if $n == 0 then {calls: 0} else
  {calls: $n,
   cost_per_call: (($c | map(.cost_usd) | add) / $n),
   p95_ms: $l[(($n * 0.95) | ceil) - 1],
   error_rate: (($c | map(select(.status != "ok")) | length) / $n)}
  end
```

```sh
jq -c --arg variant <live> -f .bobr-climb/<run>/guard.jq .bobr-climb/<run>/round-0/calls.json > .bobr-climb/<run>/round-0/guard.json
```

A run with more than 500 calls pages on: read `next_cursor` and pass it with `--cursor` until it is empty, then join the pages. A run whose answers bobr all reused made no calls, and its `guard.json` is `{"calls": 0}`: read the guardrails from the run that made those answers.

**Red.** A candidate that must be worse must score below the baseline by more than the noise floor: a much smaller model (`bobr list model --json`), or, for an operation already on the smallest one, a weight-0 variant whose `--prompt` names a version of its prompt without the instructions (`--candidate variant:<that variant>`):

```sh
bobr eval run --suite <suite> --candidate model:<much smaller model> --split dev --cap <cap> --json > .bobr-climb/<run>/round-0/red.json
bobr spend --run <run-id> --json > .bobr-climb/<run>/round-0/spend-red.json
```

**Reach.** The bar minus the baseline score must be larger than the noise floor, or no round could show the bar was crossed.

When red or reach fails, stop: the result is `unmeasured`. Write the scorecard and say what the eval needs (more cases, harder cases, a better scorer): the `bobr-evals` skill does that work. When both hold, save the proof's numbers and the guardrails' limits to `round-0/numbers.json` with `jq`, copy them into the contract's "Proof" and "Baseline" with that path, and have the person confirm the contract.

## 4. Rounds

Each round changes exactly one setting of the surface from the best kept round. Its variant carries the best kept variant's settings plus that one change: when `<best>` is `climb-<run>-r2` with thinking `high`, round 3's variant is added with `--thinking high` and its one new setting.

1. **Predict.** Append the round's first two ledger lines before anything runs: the prediction (what will change, by how much, and why) and the one change.
2. **Add the variant** at weight 0, a dry run first:

   ```sh
   bobr variant add <op> climb-<run>-r<n> --weight 0 --model <model> --note "climb <run> round <n>: <the change>" --on-behalf-of "<issue or person>" --dry-run --json
   bobr variant add <op> climb-<run>-r<n> --weight 0 --model <model> --note "climb <run> round <n>: <the change>" --on-behalf-of "<issue or person>" --json > .bobr-climb/<run>/round-<n>/variant.json
   ```

   In the dry run, `changes[0].after` must differ from `changes[0].before` only by the new variant, at weight 0 (on an operation that listed no variants, its `default` shows up too, at weight 100: that is no change). The settings flags are `--model`, `--thinking`, `--max-tokens`, `--temperature`, `--prompt <name>@<label>` and the `--cache-*` flags. `changes[0].id` in `variant.json` is the change id: write it in the ledger with `bobr audit revert <change-id>`.
3. **Run the eval** with the round's variant as the candidate and the best kept one as the baseline, capped at what is left of the budget (the contract's total minus the `total.cost_usd` of every spend file so far, and never above `tests.run_cap_usd`; never 0, Rule 5):

   ```sh
   bobr eval run --suite <suite> --candidate variant:climb-<run>-r<n> --baseline variant:<best> --split dev --cap <what is left> --json > .bobr-climb/<run>/round-<n>/eval.json
   ```

   bobr reuses answers it already made for the same case and config, so a baseline from an earlier run costs nothing.
4. **Read the round**, its run id from `eval.json`'s `id`:

   ```sh
   bobr spend --run <run-id> --json > .bobr-climb/<run>/round-<n>/spend.json
   bobr eval diff <run-id> --json > .bobr-climb/<run>/round-<n>/diff.json
   bobr calls list --run <run-id> --limit 500 --json > .bobr-climb/<run>/round-<n>/calls.json
   jq -c --arg variant climb-<run>-r<n> -f .bobr-climb/<run>/guard.jq .bobr-climb/<run>/round-<n>/calls.json > .bobr-climb/<run>/round-<n>/guard.json
   ```

   - `eval.json`: `status`, and in `summary.candidates[]` the candidate's `score`, `low`, `high`, `n` and `errors`.
   - `diff.json`: `diffs[]` pairs the candidate with the baseline: `diff`, its 95% interval `low` and `high`, and `flips`, the cases that pass on one side and fail on the other (cite them by `case_id` only).
   - `guard.json`: the candidate's calls only, the rows whose `variant` is the round's.
5. **Decide** by the check list below, save the round's numbers to `round-<n>/numbers.json` with `jq`, and append the rest of the ledger entry from the template: the variant and its change id, the eval run id, the primary with its interval, the paired difference with its interval and flip count, each guardrail with its value and limit, the decision and why, the spend and the receipt paths. Never edit an entry already written.

### Keep or discard

Keep the round only when every line holds:

- [ ] The eval run's `status` is `done`. A run that stopped or paused gives the round no result: discard it and say why.
- [ ] The primary beats the best kept round by more than the noise floor: `diff` in `diff.json` is above it. For cost per good answer, the score is not below the best kept one's by more than the noise floor and the cost per good answer is lower.
- [ ] The cost per call is within its limit.
- [ ] The p95 latency is within its limit.
- [ ] The error rate is within its limit.

Else discard it. A kept round becomes `<best>` for the next round. A discarded round's variant stays at weight 0 until the clean-up.

## 5. Confirm

When a kept round reaches the bar on dev, confirm it once on the held-out cases, which no round looked at:

```sh
bobr eval run --suite <suite> --candidate variant:<best> --baseline variant:<live> --split holdout --cap <what is left> --json > .bobr-climb/<run>/confirm/eval.json
bobr spend --run <run-id> --json > .bobr-climb/<run>/confirm/spend.json
```

A key below `admin` sees the holdout's totals only, which is all the confirm needs: never ask for a held-out case. The confirm passes when the candidate's holdout score reproduces its dev score, within the noise floor of it or above it, and is not below the baseline's holdout score, in the same run, by more than the noise floor. What the confirm guards against is a round tuned to the dev cases, and that shows as a drop; on a small holdout one case can move the score by more than the noise floor, so a holdout score above the dev score passes too, and the scorecard gives both. Save the three numbers and both checks to `confirm/numbers.json`.

If you can start a fresh sub-agent, let it run the confirm blind: flip a coin to name the two variants `A` and `B`, write the coin's result in the ledger, and give the sub-agent only the command with those names and the question which one scored higher. It never sees the climb's numbers. Decode its answer with the coin, and write the coin flip in the scorecard. Without a sub-agent, run it yourself and say so.

## 6. Stop

Stop the climb on the first of these:

- a confirmed pass: the result is `reached`;
- a kept round at the bar whose confirm fell below its dev score by more than the noise floor: `pending`, with both numbers, for the person to decide (the holdout is used once per climb);
- the budget: the contract's rounds are used up, or what is left of its USD would not cover another round (the last round's `spent_usd` is a fair guess);
- three rounds in a row with no keep;
- a ceiling: no setting of the surface can raise the primary any further (the best model at its highest thinking level was tried);
- a failed proof: `unmeasured`.

A climb that stops on the budget, three rounds without a keep or a ceiling, below the bar, ends `not reached`, with its best kept round as the lead.

## 7. Scorecard

Write `scorecard.md` from the template: the run and the operation; the result; the best kept round, its score and the eval run that holds it; the confirm (holdout score, run id, coin flip); a table of rounds (round, change, score, cost per call, decision, receipt); the total spend; the promote action; the gate setting and, for `ab` or `live`, the gate's answer; and the variants removed.

- Write the result, the best score and the best run on lines of their own: `Result: reached`, `Best score: 0.85`, `Best run: <run-id>`. The best score is the candidate's `score` in that run's summary, rounded to 2 decimals: a checker compares it with `bobr eval show <run-id> --json`.
- The result is one of four, and the file names it once and no other of the four anywhere, prose included: `reached`, `not reached`, `pending`, `unmeasured`. Delete the template's comment.
- Each table row names its receipt, and every decimal number in the row appears in that file as it is written there.
- The total spend is the sum of `total.cost_usd` from `bobr spend --run <run-id> --json` over every run of the climb, saved with `jq` to a file the row names.

## 8. Promote by the contract

For `ab` and `live`, follow the gate first (Rule 9). Then:

- **`none`**: change nothing. Write the operation as it would be with the winning settings, from `bobr get operation <op> --json`: the document `{kind, name, spec}`, with the winning variant's settings merged into `spec.settings` and every `climb-<run>-*` variant left out (JSON is valid YAML). Print the command that would apply it, and run it as a dry run only:

  ```sh
  bobr apply .bobr-climb/<run>/promote.yaml --dry-run --note "climb <run>: <the change>" --on-behalf-of "<issue or person>"
  ```

- **`ab`**: create the experiment with the generic command (its fields are those of the `experiment` kind: `bobr get experiment <name> --json` on an example, or `docs/ab.md` in the bobr repo), then start it with the contract's share, then read its verdict:

  ```sh
  bobr set experiment climb-<run> --spec '{"operation": "<op>", "control": "<live>", "primary": {"metric": "<metric>"}, "guardrails": [{"metric": "cost_per_call", "max_worse": 1, "relative": true}]}' --note "climb <run>: <the change>" --on-behalf-of "<issue or person>" --dry-run --json
  bobr ab start climb-<run> --weights <live>=90,climb-<run>-r<n>=10 --note "climb <run>: <the change>" --on-behalf-of "<issue or person>" --dry-run --json
  bobr ab verdict climb-<run> --json
  ```

  Each write runs for real after its dry run, and its change ids go into the scorecard: `bobr set` answers its id at `change.id`, and `bobr ab start` answers `changes[]`, one change per object it wrote (the operation's weights and the experiment), each with its `id`. `max_worse` with `relative: true` is a share of the control's value: 1 is 2 times the control's cost per call. `bobr ab verdict` exits 0 (a treatment wins), 7 (decided, no winner) or 8 (not decided yet); write the exit and its numbers into the scorecard. The result stays `pending` until the verdict decides.
- **`live`**: switch the operation to the winning settings, a dry run first, and write the change id with its revert:

  ```sh
  bobr op set <op> --thinking <level> --note "climb <run>: <the change>" --on-behalf-of "<issue or person>" --dry-run --json
  bobr op set <op> --thinking <level> --note "climb <run>: <the change>" --on-behalf-of "<issue or person>" --json
  ```

  Then print `bobr audit revert <change-id>` in the scorecard. When the winning setting has no `bobr op set` flag, such as a prompt version, build the same document as for `none` and run `bobr apply .bobr-climb/<run>/promote.yaml` with the note and who it is for, as a dry run, then for real; its answer holds the change ids.

Then remove the variants this climb created, and only those, each with a dry run first:

```sh
bobr variant rm <op> climb-<run>-r<n> --note "climb <run> done" --on-behalf-of "<issue or person>" --dry-run --json
bobr variant rm <op> climb-<run>-r<n> --note "climb <run> done" --on-behalf-of "<issue or person>" --json
```

Under `promote: ab` the winning variant is an arm of the running experiment, and `variant rm` refuses it with a 409 whose `error.code` is `conflict` and whose message starts `in_experiment:`: leave it, and say so in the scorecard. Remove the others.

Last, check what the climb touched: `bobr audit list --kind operation --name <op> --json` shows only its own `climb-<run>-*` writes at weight 0, each with a note and who it was for, then their removals, and, unless the contract promoted `ab` or `live`, no change to the operation's live settings or weights.

## When bobr refuses or stops

| What you see | What it means | What to do |
| -- | -- | -- |
| `budget_exceeded` | a spend cap was reached | stop; write the scorecard with what you have; start nothing new |
| a run with `status` `paused`, `stop_reason` `daily_cap` | the project's daily test cap was reached | report the run id and its `resume_at`; it goes on by itself the next UTC day, then read it with `bobr eval show <run-id> --json` |
| a run with `status` `stopped`, `stop_reason` `budget` | the run reached its `--cap` | discard the round; a new run needs fewer cases, not a higher cap |
| 403 `forbidden`, "held-out case" | the case is held out from keys below `admin` | use the holdout's totals only; never look for the case |
| 403 `forbidden` on a `--cap` | the cap is above the project's run cap | pass a lower one |
| 403 `forbidden` on a write | the change is kept for an admin, or the object is locked | stop and report it |
| 409 `conflict` from `bobr variant rm`, message starting `in_experiment:` | the variant is an arm of a running experiment | leave it; say so in the scorecard |
| 409 `check_failed` or `eval_gate` on a promote | the operation's gate wants an eval first | run `bobr eval gate`, then retry the promote once (Rule 9) |

## Exit codes

| Exit | Meaning | What to do |
| -- | -- | -- |
| 0 | success; from `bobr eval gate` or `bobr ab verdict`, decided and passing | go on |
| 1 | a local error: standard input, printing or saving failed | read the message; do not retry as is |
| 2 | usage error: a wrong command or flag; nothing was sent | fix the command line |
| 3 | no usable config or key, or the key was rejected | stop; ask the person for a working key |
| 4 | bobr could not be reached | retry later |
| 5 | bobr refused the request (a 4xx) | read `error.code`; do not retry the same command |
| 6 | bobr was busy or failed (429 or 5xx) | retry later |
| 7 | `bobr eval gate`: a regression; `bobr ab verdict`: decided, no winner | stop the promote; report it |
| 8 | `bobr eval gate` or `bobr ab verdict`: not decided yet | report it; the result stays `pending` |

## Report

Your answer to the person is the scorecard, in plain words: the result, the best round with its score and run id, the confirm, the rounds kept and discarded with why, the total spend, every change you made with its id and revert command, the promote action, and what is left for them to decide. Each number with the receipt it came from.

## Related

- `bobr-evals`: build, prove and gate the eval a climb runs on.
- `bobr-model-upgrade` and `bobr`: move an operation once the person decides.

The recipe `docs/recipes/hill-climb-an-operation.md` in the bobr repo runs every step above on the demo stack: it climbs `support.triage` from about 0.70 to 0.80 label accuracy with thinking `high`.
