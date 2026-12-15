---
name: bobr-evals
description: Design, prove, run and read an offline eval of one bobr operation, and gate CI on it. Use it to build a dataset of cases for an operation (from a file, or from captured production calls), write a suite with code scorers and an optional judge, prove the eval can see a worse candidate (an A/A run for the noise floor, then a red candidate), compare candidates such as another model, a thinking level, a variant or a registry file, explain the cases that flipped, and run bobr eval gate in CI. It works with a change key and never an admin key, keeps every run under the project's test spend caps, never copies captured text out of bobr, follows the operation's eval gate, and reports run ids, case ids and the files every number came from.
---

# Build, prove and run an eval

bobr is a self-hosted control plane for the AI calls an app makes. Every call names an **operation** (like `support.triage`). An **eval** runs a **dataset** of cases for one operation through one or more **candidates** (ways to produce the answer) and scores every answer with a **suite**'s scorers. This skill designs an eval for one operation, builds its dataset, proves the eval can see a worse candidate, runs and reads it, and gates CI on it.

You work through the `bobr` CLI, or the same commands as MCP tools. Every command takes `--json`: read its answer from the JSON, never from the text form. Below, `<op>` is the operation, `<ds>` its dataset, `<suite>` the suite, `<run>` a run id and `<case>` a case id.

## Rules

1. **Check the key first.** Run `bobr whoami --json` and read `role`. With `change`, go on. A `read` key only reads: it can read runs, but stop before the first write and say so. An `admin` key is refused: stop, and ask the person for a `change` key.
2. **Every write is traceable.** It carries a note that says why (`--note`; bobr does not require one, but always give it) and who it is for (`--on-behalf-of`, an issue or a person), and runs with `--dry-run` first. After it runs, write down its change id with the command that reverts it: `bobr audit revert <change-id>` for a rubric, judge or suite, `bobr dataset revert <ds>` for a dataset's cases.
3. **Read failures from the JSON.** On a non-zero exit, read `error.code` in the `--json` output.
   - Exits 4 and 6 may be retried later. Exits 1, 2, 3 and 5 may not: fix the cause first. `bobr schema` lists every exit code.
   - A 403 (`forbidden`) means the server keeps that change for an admin, the object is locked, or, from `bobr eval explain`, the case is held out. Stop and report it. Never look for another way to the same change or the same case.
   - `budget_exceeded` means a spend cap was reached. Stop and report it.
   - Never retry a write blind: read the object again first, then decide.
   - `bobr eval gate` answers with exits of its own: 0 decided and passing, 7 decided and failing (a regression), 8 not decided yet. Read its answer and its numbers from its JSON all the same.
4. **The server decides what a key may change; you still ask before you raise production traffic.** A `change` key cannot touch vendors, keys, secrets, project settings, capture or sensitive settings, cannot raise a test cap and cannot label: labels come from people. A locked object stays with admins. Ask the person for a written yes before you delete anything you did not create. An eval moves no production traffic: its calls carry the run's tag and leave production spend untouched. This skill never changes the operation itself; moving it is the work of the `bobr` and `bobr-model-upgrade` skills.
5. **Spend is capped by the server.** Every eval run counts against the project's test spend caps, `tests.run_cap_usd` and `tests.daily_cap_usd` in `bobr get settings --json` (unset means the defaults, 5 USD per run and 50 USD a day). A run that reaches the daily cap pauses (`stop_reason` `daily_cap`) and goes on by itself the next UTC day. A run that reaches its own cap stops (`stop_reason` `budget`). You may pass a lower `--cap`, never a higher one: a higher one is for admins and answers 403.
6. **Captured text never leaves bobr.** A sensitive operation (`spec.sensitive`) or a zero-retention one (`spec.settings.privacy.zdr`) has no captured text: bobr stores none, and `bobr dataset add --from-calls` refuses it. Never ask for its text; build its dataset from a file the person gives you. Never copy a case's text or an answer's text into a report: cite case ids and run ids.
7. **Receipts.** Every number in your report is copied from a command output you saved to a file, and the report names that file.
8. **MCP tools are the same commands.** Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_` (`bobr eval start` is `eval_start`, `bobr dataset add` is `dataset_add`, `bobr dataset rm-case` is `dataset_rm_case`), with the same arguments. A command `bobr schema` marks `"mcp": false` has no tool: `bobr eval run`, `bobr eval gate`, `bobr skills install` and `bobr label import` among them. With MCP only, start a run with `eval_start`, read it with `eval_show` until its `status` is no longer `running`, and ask the person to run the gate.
9. **Follow the operation's eval gate.** See "The eval gate" below.

## Before you start

Make a folder for receipts and save every answer you will quote:

```sh
mkdir -p bobr-receipts
bobr whoami --json > bobr-receipts/whoami.json
```

## Designing the eval

### The scorer follows the answer

What the operation answers decides how to score it:

| The answer is | Score it with |
| -- | -- |
| a label, one of a fixed set | `exact`, comparing with the case's `expected` (leave `value` empty); add a `regex` that accepts exactly one label, as `required` |
| a structure (JSON) | `json_valid`, then `json_schema` (`schema`) or `json_fields` (`fields`) |
| a number, or text of a set size | `numeric` or `length` (`min`, `max`) |
| text that must hold or avoid a phrase | `contains` (`value`) or `regex` (`pattern`) |
| free text | a `judge`: a rubric of 1 to 5 binary criteria, each with the choices `yes` and `no` |

Code scorers are free and never wrong about what they check. Use a judge only for what no code check can see.

### Order and decisions

Scorers run in suite order, cheapest first, and stop at the first decisive one. A `required` scorer that fails ends the item at 0. A `sufficient` scorer that passes ends it at 1. Each result records the scorer that settled it in `decided_by`. An item passes at the suite's `item_pass` (0.5 by default).

### Judges

A judge answers from a fixed menu, each choice with a score, inside a nonce fence: bobr's built-in template does both, so leave `template` empty. A judge's error is a `grader_error`, never a fail. A `pairwise` judge runs each pair twice with the order swapped.

A judge's score counts in a gate only once the judge is calibrated against people's labels: `bobr judge status <judge> --json` answers `uncalibrated`, `advisory` or `gate`, and only `gate` counts. Labelling is optional. Until a rubric has labels, its judge is advisory: a gate passes or fails on the code checks and shows the judge's scores without counting them. To make them count, use the `bobr-judge-calibration` skill.

### The dataset and its split

bobr splits every dataset by a hash of each case's id: about one case in five is held out. Tune on the `dev` split only. The held-out cases are for the final check, the gate. A key below `admin` sees only their totals: `bobr eval explain` on a held-out case answers 403 "held-out case", and their results do not list.

### Prove the eval before you trust it

An eval that cannot see a worse candidate proves nothing when it passes a new one:

1. **A/A.** Run the live operation as the only candidate (`stable`), `--repeat 3`, on the dev split. The run's `noise` (the mean spread of a case's score across its repeats) is the noise floor.
2. **Red.** Run a candidate that must be worse, such as a much smaller model. Its score must fall below the A/A score by more than the noise floor.

When it does not, the eval cannot see the difference you care about: fix the dataset (more cases, harder cases, right expected answers) or the scorers, and prove it again.

### Gate on an interval

A gate decides on the 95% interval of the paired difference between candidate and baseline, never on one pass rate. `bobr eval gate` runs the suite's gate (`spec.gate`: its split, `holdout` unless set, `max_drop`, `min_n` and error limits), and exits 0 (pass), 7 (regression) or 8 (not decided yet: more cases would settle it).

## The workflow

### 1. Key

Read `role` in `bobr-receipts/whoami.json`: `change`, or stop (Rule 1). `project` names the project every command acts in.

### 2. Read the operation

```sh
bobr op show <op> --json > bobr-receipts/op.json
bobr calls list --op <op> --limit 20 --json > bobr-receipts/calls.json
bobr get settings --json > bobr-receipts/settings.json
bobr list suite --json > bobr-receipts/suites.json
bobr dataset list --json > bobr-receipts/datasets.json
```

- In `op.json`: `spec.settings` (`model`, `thinking`, `eval_gate`), `spec.sensitive`, `spec.settings.privacy`, `spec.group` and `spec.variants`.
- In `calls.json`: what the calls look like (`status`, `model`, `cost_usd`, `latency_ms`), never their text.
- In `settings.json`: `spec.tests`, the test spend caps (Rule 5).
- A suite or a dataset for `<op>` may exist already: reuse it rather than make a second one.

### 3. The dataset

Create it for the operation, then add cases. Each line of a case file is one JSON object: an `id`, the request as `input` (the chat request the operation receives, with its `messages`), and the right answer as `expected` when there is one:

```json
{"id": "t01", "input": {"messages": [{"role": "user", "content": "..."}]}, "expected": "bug"}
```

```sh
bobr dataset create <ds> --op <op> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr dataset create <ds> --op <op> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/dataset-create.json
bobr dataset add <ds> --file <cases.jsonl> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr dataset add <ds> --file <cases.jsonl> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/dataset-add.json
```

`dataset add` adds by id, replacing a case whose id exists, and answers `{"added", "changed", "unchanged"}`. `bobr dataset revert <ds>` undoes its newest write.

From production calls, when the operation is neither sensitive nor zero-retention (Rule 6):

```sh
bobr dataset add <ds> --from-calls --op <op> --since 7d --sample 200 --status ok --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
```

It takes captured calls of the gateway that carry no run tag, the same sample on every run. `--until`, `--variant`, `--tenant` and `--experiment` narrow it. `--expected recorded` makes each call's own answer the expected one: right for "the answer must not change", wrong for "the answer must be right". Calls have no gold label, so score such a dataset with a judge, or label it.

Then read the split:

```sh
bobr dataset show <ds> --json > bobr-receipts/dataset.json
```

`cases`, `dev` and `holdout` count its cases. A gate needs at least `min_n` held-out cases (20 by default): with fewer, it answers 8.

### 4. The suite, and a judge if you need one

Write the objects in a YAML file, as `bobr export` writes them, and apply it. A label suite:

```yaml
kind: suite
name: <suite>
spec:
  operation: <op>
  dataset: <ds>
  scorers:
    - {name: one-label, type: regex, pattern: '^\s*(billing|bug|account|other)\s*$', required: true}
    - {name: label, type: exact}
  gate: {split: holdout, max_drop: 0.05, min_n: 10}
```

A judge, for free text: a rubric, the judge on it, and a `judge` scorer in the suite (`{name: <name>, type: judge, judge: <judge>}`):

```yaml
kind: rubric
name: <rubric>
spec:
  instructions: <what to judge, in a line or two>
  criteria:
    - {name: <criterion>, question: <a yes or no question>, choices: [{key: "yes", score: 1}, {key: "no", score: 0}], ordinal: false}
---
kind: judge
name: <judge>
spec: {rubric: <rubric>, kind: classify, model: <a judge model>, max_tokens: 400, temperature: 0, reasoning: true, template: ""}
```

Specs decode strictly: a field bobr does not know is refused. A judge whose rubric or model is missing, and a suite whose judge scorer names a missing judge, are refused too.

```sh
bobr apply <file> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr apply <file> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/apply.json
```

Each entry of `apply.json` is one change: write down its `kind`, `name` and `id`, and its revert, `bobr audit revert <id>`. Read an object back with `bobr get suite <suite> --json`.

### 5. Prove it

```sh
bobr eval run --suite <suite> --candidate stable --split dev --repeat 3 --cap 1 --json > bobr-receipts/aa.json
bobr eval run --suite <suite> --candidate model:<smaller model> --split dev --cap 1 --json > bobr-receipts/red.json
```

In each, `id` is the run id and `summary.candidates[]` holds each candidate's `score`, its interval `low` and `high`, `noise`, `n`, `errors` and `grader_errors`. The red score must be below the A/A score by more than the A/A `noise` (see "Prove the eval before you trust it"). Pick `--cap` for what the run needs: the cost of a run is in its `spent_usd`.

### 6. Run and read

A candidate is one of: `stable` (the variant production serves outside any experiment), `variant:<name>`, `model:<model>` or `model:<model>,thinking=<level>` (settings merged on the stable variant), `settings:<file.json>`, `file:<registry.yaml>#<op>` (the operation as a registry file sets it), or `recorded` (the answers the cases hold).

```sh
bobr eval run --suite <suite> --candidate <candidate> --baseline stable --split dev --json > bobr-receipts/run.json
```

`bobr eval run` waits and prints the run. Through MCP, or for a long run, start it and read it until it is no longer `running`:

```sh
bobr eval start --suite <suite> --candidate <candidate> --baseline stable --split dev --json > bobr-receipts/run-start.json
bobr eval show <run> --json > bobr-receipts/run.json
```

`--sample N --seed S` runs N cases picked by the seed, the same ones every time. `--precision h` stops once every interval is that narrow. Answers already made for the same case and config are reused unless you pass `--fresh`: a baseline from an earlier run costs nothing.

Read the run:

```sh
bobr eval diff <run> --json > bobr-receipts/diff.json
bobr eval results <run> --split dev --json > bobr-receipts/results.json
bobr eval explain <run> <case> --json > bobr-receipts/explain-<case>.json
```

- `diff.json`: `diffs[]` pairs each candidate with the baseline: `diff`, its 95% interval `low` and `high`, `n`, and `flips`, the cases that pass on one side and fail on the other (`case_id`, `split`, `passes`). An interval that holds 0 has not shown a difference.
- `results.json`: one row per case, candidate and repeat, with `score`, `state` and `decided_by`.
- `explain-<case>.json`: the case and each result with its scores and their reasons. It holds the case's text and the answers: read it, never copy them out.

`bobr eval list --suite <suite> --json` lists the runs; `bobr eval stop <run>` stops one.

### 7. The gate

```sh
bobr eval gate --suite <suite> --candidate <candidate> --json > bobr-receipts/gate.json
```

It starts a run of the candidate against the baseline (`stable` unless `--baseline`) on the suite's gate split, waits, and exits 0, 7 or 8. `gate.json` holds `answer`, `reasons`, `n`, each side's `score` with its interval, the `diff` and `run_id`. Its exit never depends on the operation's `eval_gate`: what to do with it does.

In CI, run it with a `change` key from a secret and write the Markdown form into the job summary:

```sh
bobr eval gate --suite <suite> --candidate file:registry.yaml#<op> --format markdown >> "$GITHUB_STEP_SUMMARY"
```

Let the step fail the job only where the operation's gate is `required`. For `advisory`, let it report and pass (in GitHub Actions, `continue-on-error: true`). The recipe `docs/recipes/run-an-eval.md` in the bobr repo has the whole job.

### 8. Report

Save the report as `bobr-receipts/report.md` and give it as your answer. In plain words:

- the answer to the person's question, in one or two sentences;
- the suite, the dataset and its `cases`, `dev` and `holdout` counts;
- the proof: the A/A run id, its score and noise; the red run id and its score;
- each comparison: the run id, each candidate's `score` (and its `code_score` when the suite has a judge), the `diff` with its interval, the number of flips, and a few flipped case ids;
- the gate, when you ran it: its exit, `answer`, run id, each side's `score` with its interval and the `diff` with its interval, from `gate.json`. When its first reason is "decided on the code checks", those are code scores: also give each side's `score` from `bobr eval show <run_id> --json > bobr-receipts/gate-run.json`;
- the cost of each run, from its `spent_usd` or `bobr spend --run <run> --json`;
- every change you made, with its id and revert command;
- what is left for the person to decide.

Copy each number as the JSON gives it (rounded to 2 or 3 decimals at most), and give the receipt file next to it. Cite runs by their full id and cases by id. Never quote a case's text or an answer, not even a short one such as a label: give the case id and its scores instead.

## The eval gate

Before a change that can alter an operation's answers, read `spec.settings.eval_gate` in `bobr op show <op> --json`. When the operation sets none, read its group's: `spec.group` names it, and `bobr get group <group> --json` holds `spec.settings.eval_gate`. When neither sets it, read the project default, `spec.defaults.eval_gate` in `bobr get settings --json`. Unset there too means `off`.

- `required`: a passing `bobr eval gate` (exit 0) comes before the change. A failing (7) or undecided (8) one stops it.
- `advisory`: run the eval, report it, and let the person decide.
- `off`: offer an eval, never require one.

When bobr refuses a change with a 409 and `error.code` `check_failed` or `eval_gate`, read either as "run the eval first": run it, then retry the change once. Only code checks count in a gate: assertions, schemas, cost and latency limits. A judge's scores are shown, and count only for a judge at status `gate`.

## When bobr refuses or stops

| What you see | What it means | What to do |
| -- | -- | -- |
| 403 `forbidden`, "held-out case", from `bobr eval explain` | the case is held out from keys below `admin` | use a dev case; report the held-out totals only |
| 403 `forbidden` on a `--cap` | the cap is above the project's run cap | run with a lower cap or fewer cases (`--sample`) |
| 403 `forbidden` on a write | the change is kept for an admin, or the object is locked | stop and report it |
| `budget_exceeded` | a spend cap was reached | stop and report it; start nothing new |
| a run with `status` `paused`, `stop_reason` `daily_cap` | the project's daily test cap was reached | report the run id and its `resume_at`; it goes on by itself the next UTC day |
| a run with `status` `stopped`, `stop_reason` `budget` | the run reached its own cap | report what it scored so far; a new run needs fewer cases, not a higher cap |
| `grader_errors` above 0 | a judge failed on some items | they are not fails; report the count, and check the judge with `bobr judge status <judge> --json` |
| 409 `check_failed` or `eval_gate` on a change | the operation's gate wants an eval first | see "The eval gate" |

## Exit codes

| Exit | Meaning | What to do |
| -- | -- | -- |
| 0 | success; from `bobr eval gate`, decided and passing | go on |
| 1 | a local error: standard input, printing or saving failed | read the message; do not retry as is |
| 2 | usage error: a wrong command or flag; nothing was sent | fix the command line |
| 3 | no usable config or key, or the key was rejected | stop; ask the person for a working key |
| 4 | bobr could not be reached | retry later |
| 5 | bobr refused the request (a 4xx) | read `error.code`; do not retry the same command |
| 6 | bobr was busy or failed (429 or 5xx) | retry later |
| 7 | `bobr eval gate`: decided and failing, a regression | stop the change; report it |
| 8 | `bobr eval gate`: not decided yet | report it; more cases would settle it |

## Clean up

Runs are not config: they stay, tagged, and production's numbers never count them. What you created goes with its revert: `bobr audit revert <change-id>` for each object of `apply.json`, `bobr dataset revert <ds>` for a write of cases, `bobr dataset rm <ds>` for the whole dataset. Delete nothing you did not create without the person's written yes.

## Related skills

- `bobr-judge-calibration`: label a sample and calibrate a judge, so its scores count in a gate.
- `bobr-hill-climb`: improve an operation step by step on a suite this skill built.
- `bobr-model-upgrade` and `bobr`: move the operation once its eval passes.

The recipe `docs/recipes/run-an-eval.md` in the bobr repo runs every step above on the demo stack, on `support.triage` and its 60 invented tickets.
