---
name: bobr-judge-calibration
description: Measure a bobr LLM judge against people's labels, check it for bias, and decide whether its scores may count in an eval gate. Use it when someone asks whether a judge can gate CI, why a gate ignores a judge's scores, or how well a judge agrees with people. It reads the judge and its rubric's bar, counts the labels, queues outputs for people to label when labels are short, runs bobr judge calibrate, reads kappa and its interval, the confusion matrix and the bias checks, and reports the judge's status with the files every number came from. It works with a change key and never an admin key, never labels and never imports labels (labels come only from people), never copies captured text out of bobr, and changes no gate setting.
---

# Calibrate a judge against people's labels

bobr is a self-hosted control plane for the AI calls an app makes. An eval scores an operation's answers with a **suite**, and a suite may hold a **judge**: a model that answers a **rubric**'s questions about each answer. A judge can be wrong, so bobr counts its scores in a gate only once it has been measured against people. This skill measures a judge against people's labels, checks it for bias, and tells the person whether its scores now count.

You work through the `bobr` CLI, or the same commands as MCP tools. Every command takes `--json`: read its answer from the JSON, never from the text form. Below, `<judge>` is the judge, `<rubric>` its rubric, `<run>` a run id, `<case>` a case id, `<op>` an operation and `<suite>` a suite. To build a suite, a rubric or a judge in the first place, use the `bobr-evals` skill.

## Rules

1. **Check the key first.** Run `bobr whoami --json` and read `role`. With `change`, go on. A `read` key only reads: you can read the status and the labels, but stop before you queue or calibrate and say so. An `admin` key is refused: stop, and ask the person for a `change` key.
2. **Every write is traceable.** A write that takes them carries a note that says why (`--note`; bobr does not require one, but always give it) and who it is for (`--on-behalf-of`, an issue or a person), and runs with `--dry-run` first. After it runs, write down its change id with the command that reverts it: `bobr audit revert <change-id>`. `bobr label enqueue` and `bobr judge calibrate` take no note: the server records the key that ran them.
3. **Read failures from the JSON.** On a non-zero exit, read `error.code` in the `--json` output.
   - Exits 4 and 6 may be retried later. Exits 1, 2, 3 and 5 may not: fix the cause first. `bobr schema` lists every exit code.
   - A 403 (`forbidden`) means the server keeps that action for an admin or for people (labelling, label import), the object is locked, or the case is held out. Stop and report it. Never look for another way to the same action or the same case.
   - `budget_exceeded` means a spend cap was reached. Stop and report it.
   - Never retry a write blind: read the object again first, then decide.
   - `bobr eval gate` answers with exits of its own: 0 decided and passing, 7 decided and failing, 8 not decided yet. Read its answer and its numbers from the JSON all the same.
4. **The server decides what a key may change; you still ask first.** A `change` key cannot touch vendors, keys, secrets, project settings, capture or sensitive settings, and it cannot label or import labels: labels come only from people. Ask the person for a written yes before you delete anything you did not create, and before you apply a new rubric or judge version (see step 6). Calibration moves no production traffic.
5. **Spend is capped by the server.** A calibration's judge calls count against the project's test spend caps, `tests.run_cap_usd` and `tests.daily_cap_usd` in `bobr get settings --json` (absent or 0 means the defaults: 5 USD per run and 50 USD a day). You may lower a cap, never raise it.
6. **Captured text never leaves bobr.** Labelled examples are kept sealed in the dataset `labels.<rubric>`. A sensitive or zero-retention operation's calls are never queued for labels. Cite item, case and run ids in your report, never their text, not even a short label.
7. **Receipts.** Every number in your report is copied from a command output you saved to a file, and the report names that file.
8. **MCP tools are the same commands.** Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_` (`bobr judge calibrate` is `judge_calibrate`, `bobr label queues` is `label_queues`, `bobr dataset rm-case` is `dataset_rm_case`), with the same arguments. A command `bobr schema` marks `"mcp": false` has no tool: `bobr label import`, `bobr eval run`, `bobr eval gate` and `bobr skills install`. With MCP only, ask the person to run those.
9. **Follow the operation's eval gate.** See "The eval gate" below. Calibration changes no gate setting: that is the person's call.

## How calibration works

**Labels come from people, and labelling is optional.** Nobody has to label. With no labels a judge stays advisory, and its queue waits until a person chooses to work it. An item is one output with its input, to be labelled on one rubric: an eval run's result, a captured call, or a case with a recorded output. `bobr label enqueue` puts items in a rubric's queue, and `bobr label queues` shows each rubric's `pending` and `done` counts.

**People label in the app,** on its Labels screen, blind: the judge's choice shows only after they submit. Only a signed-in person with role `change` or above can label; on a server with no sign-in provider, an `admin` key counts as the person at the keyboard. An admin can also import the labels a team already has, with `bobr label import --file <file>` (CLI only; a CSV or NDJSON file). Each label copies the input and the output, sealed, into the rubric's dataset `labels.<rubric>`. You never label and never import: you queue, and you tell the person.

**Half of the labels are held out.** bobr puts a labelled example on the held-out side by a hash of the case or call it came from, about one in two. Tune a rubric's question or choices on the dev labels only; only held-out labels count.

**`bobr judge calibrate <judge>`** runs the judge over every example in `labels.<rubric>` and compares its choices with the people's, per criterion, on the held-out labels:

- Cohen's kappa (linear-weighted when the criterion is ordinal), with a 95% bootstrap interval;
- accuracy, the confusion matrix, and precision and recall per choice;
- agreement on codes, when the rubric has codes;
- Krippendorff's alpha among people, on items two or more people labelled: the ceiling a judge cannot be expected to beat;
- bias checks: how much more the judge's score follows the output's length than the people's does; whether the judge model's family is the family of the model that wrote the outputs; and the flip rate of a pairwise judge.

When a criterion is short of held-out labels, bobr queues the outputs of the newest run that used the judge, by itself.

**The status** belongs to one judge version, on what its model answers and the rubric's current choice keys (`bobr judge status <judge>`):

| Status | Meaning |
| -- | -- |
| `uncalibrated` | no calibration of this judge version and these choice keys, or its model answers differently since |
| `advisory` | calibrated, but some criterion has fewer held-out labels than the rubric's `min_labels`, or a kappa lower bound under its `min_kappa`; or demoted |
| `gate` | every criterion has at least `min_labels` held-out labels and a kappa lower bound of at least `min_kappa` |

A judge at `gate` drops to `advisory` by itself when its model changes what it answers (a vendor added to its route or taken out, their order, or what an entry is sent, such as its vendor model id or thinking level; new limits, a new price or a vendor's rename keep it at `gate`), when the rubric's choice keys change, or when the weekly drift check fails. Every status change is a change row of kind `judge_status` with actor kind `system`: `bobr audit list --kind judge_status --json`.

**Only a judge at `gate` counts in a gate.** While a judge scorer of a suite is below `gate`, `bobr eval gate` shows the judge's scores and decides on the code checks (assertions, schemas, cost and latency limits). Its JSON then lists, in `reasons`, first `decided on the code checks`, then one line per judge below `gate`, such as `judge <judge> v<n> is uncalibrated: its scores are shown, not counted` or `judge <judge> v<n> is advisory (<why>): its scores are shown, not counted`. Its exit is 0, 7 or 8 on the code score as usual. A suite whose only scorers are judges below `gate` has nothing to decide on: the gate exits 8 with `no score counts: the judges are not at status gate and the suite has no code scorer`. Once the judge is at `gate`, those lines are gone and the judge's scores decide.

## Before you start

Make a folder for receipts and save every answer you will quote:

```sh
mkdir -p bobr-receipts
bobr whoami --json > bobr-receipts/whoami.json
```

## The workflow

### 1. Key

Read `role` in `bobr-receipts/whoami.json`: `change`, or stop (Rule 1). `project` names the project every command acts in.

### 2. Read the judge and its rubric

```sh
bobr get judge <judge> --json > bobr-receipts/judge.json
bobr get rubric <rubric> --json > bobr-receipts/rubric.json
bobr judge status <judge> --json > bobr-receipts/status-before.json
```

- `judge.json`: `version`, and in `spec`: `rubric` (the rubric's name), `kind` (`classify`, or `pairwise`, which stays advisory: it is not calibrated yet) and `model` (or `panel`, or `runner`, a subscription runner).
- `rubric.json`: `spec.criteria[]`, each with `name`, `question`, `choices[]` (`key`, `score`) and `ordinal`; `spec.codes` when it has codes; and `spec.calibration`, the bar: `min_labels` and `min_kappa`.
- `status-before.json`: `status`, `reason`, `version`, `min_labels` and `min_kappa` (with the defaults filled in), and `calibration`, the newest calibration of this version (`null` when there is none).

### 3. Count the labels

```sh
bobr label queues --json > bobr-receipts/queues.json
bobr dataset show labels.<rubric> --json > bobr-receipts/labels.json
```

- `queues.json`: per rubric, `pending` (waiting for a person), `done`, `skipped` and `locked`.
- `labels.json`: `cases` (labelled examples), `dev` and `holdout`. A 404 means no label exists yet.

The bar needs `min_labels` held-out labels on every criterion. Half of the labels are held out, so it needs about twice `min_labels` in all. When `holdout` is at or above `min_labels`, go to step 5. When it is below, step 4.

### 4. When labels are short

Queue outputs for people to label: the outputs of a recent eval run of a suite that uses the judge, or a sample of the operation's captured calls (never a sensitive or zero-retention operation's: those are never queued):

```sh
bobr eval list --suite <suite> --json > bobr-receipts/runs.json
bobr label enqueue --rubric <rubric> --from-run <run> --json > bobr-receipts/enqueue.json
bobr label enqueue --rubric <rubric> --from-calls --op <op> --since 7d --n <n> --json > bobr-receipts/enqueue-calls.json
```

`<run>` is a run from that list, never a calibration run: a calibration run's items are labelled already, and queuing it adds each of them again. Pick `<n>` so the queue holds about twice the held-out labels still missing. Each answer counts `added`, `duplicates` and `skipped`. Then tell the person, in plain words:

- the judge stays advisory until people label, and a gate goes on without its scores meanwhile;
- the items wait in the app's Labels screen for anyone with role `change` or above, and the judge's choices stay hidden until each label is in;
- an admin can instead import labels the team already has, with `bobr label import --file <file>`;
- labelling is their choice.

Stop here and report (step 7). Never label, never call a label route yourself, and never import: a 403 there is the server keeping that step for people.

### 5. Calibrate

```sh
bobr judge calibrate <judge> --json > bobr-receipts/calibration.json
```

It answers when the calibration finishes, within about 50 seconds. A longer one answers with the run instead: an `id` and `status` `running`. While a calibration of the judge's current version is already running or paused, it starts no second one and answers that run, whose `status` may be `paused`. Read it with `bobr eval show <run> --json` until its `status` is no longer `running`, then read `bobr judge status <judge> --json > bobr-receipts/calibration.json`. `bobr eval list --kind calibration --json` lists the calibration runs.

In `calibration.json`, `status` and `reason` are the judge's status now, and `calibration` the measurement:

- `calibration.id`, `run_id`, `judge_version`, `rubric_version` and `judge_model_version`;
- `calibration.metrics.criteria[]`, per criterion: `held_out`, `kappa`, `kappa_lower`, `kappa_upper`, `weighted`, `accuracy`, `choices`, `confusion`, `precision`, `recall` and `codes`;
- `calibration.metrics.people_alpha` and `people_items`;
- `calibration.metrics.bias`: `length_corr_diff`, `same_family` and `flip_rate`;
- `calibration.metrics.dev`: `pairs`, `disagreements` and `grader_errors` on the dev labels.

"Reading the numbers" below says what each means.

### 6. Decide

- **`gate`:** the judge's scores now count in `bobr eval gate` for every suite that uses this judge version. A length-bias flag or a same-family warning still goes into the report.
- **`advisory`:** `reason` says why: `criterion <c>: <n> of <m> held-out labels` (too few labels: go back to step 4), or `criterion <c>: kappa lower bound <x> under <y>`. Say that the gate goes on without the judge's scores until that changes.

When the lower bound is under the bar, look at where the judge and the people disagree on the dev labels, never the held-out ones:

```sh
bobr eval results <run> --split dev --json > bobr-receipts/calibration-dev.json
bobr eval explain <run> <case> --json > bobr-receipts/explain-<case>.json
```

`<run>` is `calibration.run_id`, and `calibration.metrics.dev.disagreements` says how many dev disagreements to look for. In `calibration-dev.json`, each result's `score` is the judge's and its `case_id` names the labelled example. `bobr eval explain` on that case gives the people's labels in `case.expected` (each with `labeler` and `choices`) and the judge's `choice` per criterion in `results[].scores`. It shows the text too: read it, never copy it out. A 403 "held-out case" means you picked a held-out case: pick a dev one.

When the disagreements show the rubric's question or its choices are unclear, propose a clearer rubric or judge version to the person. It changes what every suite using the judge measures, so dry-run it, show the person the dry run, and apply it only with their written yes:

```sh
bobr apply <file> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr apply <file> --note "<why>" --on-behalf-of "<issue or person>" --json > bobr-receipts/apply.json
```

Write down each change id with `bobr audit revert <change-id>`. The new version starts `uncalibrated`; calibrate it again (step 5).

### 7. Report

Save the report as `bobr-receipts/report.md` and give it as your answer. In plain words:

- the answer to the person's question, in one or two sentences: can the judge's scores count in a gate now;
- the judge, its `judge_version`, its rubric and `rubric_version`, and the bar (`min_labels`, `min_kappa`);
- the labels: `cases`, `dev` and `holdout` from `labels.json`;
- per criterion: `held_out`, `kappa` and its interval (`kappa_lower`, `kappa_upper`), `accuracy` and the `confusion` matrix with its `choices`;
- the bias checks: `length_corr_diff` (flag it above 0.2), `same_family` (warn when `true`) and `flip_rate`; `people_alpha` when there is one;
- the status and its `reason`, the calibration `id` and its `run_id`;
- what you queued, with `enqueue.json`'s counts, and what the person may do next: label, import, or nothing;
- every change you made, with its id and revert command.

Copy each number as the JSON gives it, rounded to 2 decimals at most, and name its receipt file. Cite ids, never text.

## Reading the numbers

- **Kappa** is agreement beyond chance: 1 is full agreement, 0 no better than chance, below 0 worse. Accuracy alone flatters a judge whenever one choice is common.
- **The interval decides, not the point.** The status reads `kappa_lower`. Kappa 0.93 with a lower bound of 0.75 on 32 labels passes a bar of 0.6; kappa 0.74 with a lower bound of 0.47 does not, though the point is above 0.6. More held-out labels narrow the interval. The bootstrap draws from the calibration's id, so the bounds move by a few hundredths between calibrations.
- **The confusion matrix**: rows are the people's choice, columns the judge's, both in `choices` order; the diagonal is agreement. Precision of a choice is the share of the judge's picks of it that people agree with; recall is the share of the people's picks of it the judge found. A judge that rarely says `no` has high precision and low recall on `no`.
- **`people_alpha`** is how well people agree with each other on double-labelled items. A judge cannot be expected to agree with people better than they agree among themselves. `null` means no item has two labels.
- **`length_corr_diff`**: the correlation of the judge's score with the output's length, minus the same for the people's. Above 0.2 the judge favours long (or, below -0.2, short) answers more than people do: report it.
- **`same_family`**: `true` when the judge's model family is the family of a model whose calls it judged: a judge may favour its own family. Report it. `null` means no labelled example names a call.
- **`flip_rate`**: for a pairwise judge, how often swapping the order flips its pick.
- **`dev`**: `disagreements` among `pairs` on the dev labels, and `grader_errors`. A grader error is not a disagreement; many of them point at the judge's model or prompt.

## The eval gate

When the person asks whether a judge can gate an operation, read `spec.settings.eval_gate` in `bobr op show <op> --json`. When the operation sets none, read its group's: `spec.group` names it, and `bobr get group <group> --json` holds `spec.settings.eval_gate`. When neither sets it, read the project default, `spec.defaults.eval_gate` in `bobr get settings --json`. Unset there too means `off`.

- `required`: a passing `bobr eval gate` (exit 0) comes before a change of the operation. The judge's scores count in it only at status `gate`; below `gate` the gate passes or fails on the code checks and shows the judge's scores.
- `advisory` or `off`: the gate never fails on a judge.

To show the effect, run the gate before and after a calibration, with a candidate the person names:

```sh
bobr eval gate --suite <suite> --candidate <candidate> --json > bobr-receipts/gate.json
```

Read `answer`, `reasons`, `n`, each side's `score` with its interval, the `diff` and `run_id`. Calibration never changes `eval_gate`: whether a judge's suite should gate the operation is the person's call.

## When bobr refuses or stops

| What you see | What it means | What to do |
| -- | -- | -- |
| 403 `forbidden` from `bobr label import` | import is for an admin | tell the person an admin may import; never retry with another key |
| 403 `forbidden` from a label route | labelling is for signed-in people | tell the person the items are in the app's Labels screen |
| 403 `forbidden`, "held-out case", from `bobr eval explain` | the case is held out from keys below `admin` | use a dev case |
| 403 `forbidden` on `bobr apply` | the object is locked, or kept for an admin | stop and report it |
| 400 "no labels for rubric ... yet" from `bobr judge calibrate` | `labels.<rubric>` is empty | step 4 |
| 400 "pairwise judges stay advisory" | pairwise judges are not calibrated yet | report it; the judge stays advisory |
| `budget_exceeded` | a spend cap was reached | stop and report it; start nothing new |
| a calibration run with `status` `paused` or `stopped` | the daily test cap, or its run cap, was reached | report the run id; do not raise a cap |
| `grader_errors` above 0 | the judge failed on some examples | they are not disagreements; report the count |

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
| 7 | `bobr eval gate`: decided and failing | report it |
| 8 | `bobr eval gate`: not decided yet | report it; more cases or a judge at `gate` would settle it |

## Clean up

Calibrations and their runs stay: they are the judge's history. Labels stay too: they are people's work, and every later calibration on the rubric reuses them. Revert what you applied with `bobr audit revert <change-id>`. Delete nothing you did not create without the person's written yes.

## Related skills

- `bobr-evals`: build the suite, the rubric and the judge, run evals and gate CI on them.
- `bobr`: operate the operation itself once its eval passes.

The recipe `docs/recipes/calibrate-a-judge.md` in the bobr repo runs every step above on the demo stack, on the judge `triage-label` and 60 invented tickets.

The page `docs/evals.md` in the bobr repo explains judges, labelling, the bar, demotion and drift, and which score a gate counts.
