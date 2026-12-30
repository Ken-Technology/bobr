---
test: none
---
# Evals

An eval runs one operation on a set of saved cases, scores every answer, and tells you whether a change makes the answers better or worse, before any real call sees it. This page explains the parts of an eval in bobr, how to run one from the CLI or the app, how to make an AI judge trustworthy enough to count, and how to gate a pull request on the result. Every name here is invented: the operation `support.reply`, the dataset `support-gold`, the rubric and judge `helpful`.

## What evals are and when to use them

An eval answers "is it still good" with numbers you can repeat. Use one when you are about to change something that can change the answers:

- a new model, vendor or thinking level for an operation;
- a new prompt or a new variant;
- a change to the settings in a config repo, checked in CI before it merges.

The parts:

| Part | What it is |
| -- | -- |
| **Dataset** | the saved cases of one operation: inputs, and optionally the answer you expect |
| **Suite** | how to score one operation: its dataset, its scorers, and the rule the gate applies |
| **Run** | one pass of a suite over its cases with one or more candidates, each case's answer scored |
| **Rubric** | the questions a judge and people answer about an answer, each with closed choices |
| **Judge** | a rubric answered by a model, so answers that code cannot check still get a score |
| **Gate** | the pass, regression or undecided answer for a candidate against a baseline |

Every call an eval makes goes through the gateway like any other call, under the operation's own settings, and is recorded in the ledger with the run's id as its tag. Those are test calls: they count toward the test spend caps (below), and production spend reports leave them out.

An eval is not an A/B test. An eval answers on saved cases, in minutes, with no user seeing the change. An [A/B test](ab.md) answers on live traffic, over days, on the business results your app reports.

## Datasets

A dataset holds the cases of one operation. It is data, not a registry object: it has no versions, but every write is audited and can be undone.

```sh
bobr dataset create support-gold --op support.reply
bobr dataset add support-gold --file support-gold.jsonl
bobr dataset show support-gold
```

### The file format

A `.jsonl` file holds one case per line: an `id`, the `input` (the request the operation gets, in the same form as a call's `request`), and optionally `expected` (the answer you expect: a string or any JSON), `recorded` (an answer the operation already gave) and `meta` (where the case came from):

```json
{"id": "c01", "input": {"messages": [{"role": "user", "content": [{"type": "text", "text": "How do I reset my password?"}]}]}, "expected": "Open Settings, then Security, then Reset password."}
```

Adding a file again is safe: a case whose id exists is replaced only when it differs, and `bobr dataset add` answers how many cases were added, changed and unchanged. An add that changes nothing writes no change row.

Cases moved from another tool can keep their date. With an `admin` key, `bobr dataset add <name> --file cases.jsonl --at 2025-03-01T10:00:00Z` dates the write at that time: the cases are valid from it, as-of reads and reverts see them from then, and a dataset that holds no case yet (or was created after it) is dated then too. A dataset that holds a case valid after that time answers 409 `conflict`, so add older history first. Several adds dated the same time are fine, but replacing a case whose live version starts at that very time is a `conflict` too: two versions of a case cannot start at once.

### The split

Each case is on one of two sides: **dev** or **held out**. bobr decides the side from the case's id: a case is held out when the sha256 of its id is 0 modulo 5, so about one case in five. Nobody chooses it, on purpose:

- You tune prompts and settings on the dev cases, and look at their answers as much as you like.
- The gate decides on the held-out cases, which only signed-in people and `admin` keys can read (see [Privacy and held-out hygiene](#privacy-and-held-out-hygiene)). A change cannot be tuned to cases its author never sees.
- The same id lands on the same side in every dataset and on every server, so nobody can move a case from one side to the other.

`bobr dataset show` counts the cases on each side.

### Cases from production calls

A dataset can take cases from calls the operation already made, with the request as the input and the answer as the recorded output. Only calls that kept a capture count: never a call of a sensitive operation, and never a zero-retention call.

```sh
bobr dataset create from-prod --op support.reply
bobr dataset add from-prod --from-calls --op support.reply --since 7d --sample 200
```

`--sample` takes the same calls every time you run it, so the command is safe to repeat. `--expected recorded` makes each call's answer the case's expected answer too, for a regression set of answers you already trust.

### Export and revert

```sh
bobr dataset export support-gold > cases.jsonl
bobr dataset export support-gold --include-holdout > all-cases.jsonl
bobr dataset revert support-gold --to 24h --note "undo the bad import"
```

`bobr dataset export` prints the dev cases as JSON lines, in the format `bobr dataset add` reads; `--include-holdout` adds the held-out ones and needs an `admin` key or a signed-in person. `bobr dataset revert` puts the cases back as they were at a time; with no `--to`, it undoes the newest write.

### Rename

```sh
bobr dataset rename support-gold support-gold-v2 --note "split by product"
```

`bobr dataset rename <name> <to>` renames a dataset. Its cases, the runs and A/B replays that read it, and its history move to the new name, and every suite that names it follows, in one change set titled `Rename dataset support-gold to support-gold-v2`. The old name answers nothing afterwards, as any unknown dataset does; eval results keep the name they were written with. A new name that a dataset holds, live or deleted, is refused. A labels dataset keeps its name, `labels.<rubric>`, which is how its rubric finds it. To undo a dataset rename, rename it back: undoing its change set is refused, as for every set that holds a dataset change.

Suites and judges rename with `bobr rename suite <name> <to>` and `bobr rename judge <name> <to>`. A suite keeps its runs, its online runs and its gate's baseline. A judge keeps its scores, its calibrations and its status, so a calibrated judge stays calibrated and its stored verdicts are still reused, and every suite scorer that names it follows. A run made before a judge rename keeps the judge's old name in its copy of the suite. Once it has finished, it still reads the calibration it ran with, under the judge's new name, so its result does not change; a run still going when its judge is renamed reads that judge as uncalibrated until it ends.

### Delete or describe many

On Evals > Datasets, tick datasets and choose Delete or Edit description. Each is one write: every dataset changes or none does, and two or more changes share one change set in History. No dataset change is undone from History, so the drawer says how to go back before you apply.

- **Delete** closes each dataset's cases for good, as `bobr dataset rm` does: a new dataset of one of those names starts empty. A suite that names a deleted dataset has its runs refused until it names another one. A labels dataset needs an `admin` key.
- **Edit description** gives every ticked dataset one description; an empty one clears it, and a dataset that already has it is left as is. A labels dataset's description is the label queue's, so it is refused. To put a description back, edit it again. Once a description changes, `bobr dataset create` with the old one answers `conflict`.

The API routes are `POST /admin/v1/eval/datasets/delete`, which takes `{"names": [...]}`, and `POST /admin/v1/eval/datasets/update`, which takes `{"names": [...], "description": "..."}`; both take a dry run. The CLI deletes one dataset at a time, with `bobr dataset rm`.

## Suites and scorers

A suite is a registry object of kind `suite`: one operation's dataset, the scorers that score each answer, and the gate's rule. Like every registry object it is written with `bobr apply`, `bobr set suite`, read with `bobr get suite` and `bobr list suite`, undone with `bobr revert suite`, and included in `bobr export`.

```yaml
kind: suite
name: support-quality
spec:
  operation: support.reply
  dataset: support-gold
  scorers:
    - {name: non-empty, type: regex, pattern: '\S', required: true}
    - {name: mentions-order, type: contains, value: order}
    - {name: short, type: length, max: 600}
    - {name: helpful, type: judge, judge: helpful}
  item_pass: 0.5
  repeats: 1
  cap_usd: 2
  gate:
    split: holdout
    max_drop: 0.02
    min: 0.8
    min_n: 20
    max_grader_errors: 0.1
    max_errors: 0.1
    max_cost_usd: 0.002
    max_latency_ms: 4000
  online: {share: 0.05, every: 1h, label_per_day: 20}
```

```sh
bobr apply suite.yaml --note "a quality suite for support replies"
```

### Scorers

| Type | Passes when the answer |
| -- | -- |
| `regex` | matches `pattern` |
| `exact` | equals `value`, or the case's expected answer when `value` is empty |
| `contains` | contains `value`, or the case's expected answer |
| `json_valid` | is valid JSON |
| `json_schema` | is JSON that follows `schema` |
| `json_fields` | is JSON whose `fields` (all fields when empty) equal those of the expected answer |
| `numeric` | is a number between `min` and `max` |
| `length` | has a length between `min` and `max` characters |
| `judge` | gets a good score from the judge named in `judge` (see [Judges and calibration](#judges-and-calibration)) |
| `pairwise` | wins when a pairwise judge compares it with the baseline's answer to the same case |

Every type but `judge` and `pairwise` is a **code scorer**: plain code with no model call, which costs nothing and gives the same answer every time.

### The cascade

Scorers run in the order the suite lists them, and each one can end an answer's scoring early:

- **`required: true`**: when this scorer fails, the answer fails and no later scorer runs. Put cheap code checks first, so a broken answer never pays for a judge.
- **`sufficient: true`**: when this scorer passes, the answer passes and no later scorer runs.
- **`weight`**: how much the scorer counts in the answer's score, which is the weighted mean of the scores that ran (default 1).

The scorer that settled an answer is its `decided_by`. Its score is between 0 and 1, and it **passes** when the score is at least `item_pass` (default 0.5).

Alongside the score, every answer gets a **code score**: the same mean over the code scorers alone. The gate falls back to it while a judge is not trusted yet (see [The gate and its exits](#the-gate-and-its-exits)).

### Repeats and the other fields

`repeats` (1 to 10, default 1) runs each case that many times per candidate; a case's score is the mean of its repeats, and the summary reports the spread across them as `noise`. Use more than one repeat when the operation samples with a temperature above 0.

`cap_usd` is the most one run of the suite may spend (default the project's `tests.run_cap_usd`). `online` scores a share of live calls (see [Scores on real traffic](#scores-on-real-traffic)). `default: true` marks the operation's main suite, which bobr runs by itself when the catalog moves a model; `promotes` and `floor` serve prompt promotion and a budget's cheaper model.

## Runs

A run plans every case of the split, times every candidate, times the repeats, generates each answer through the gateway with the run's id as its tag, scores the answers in cascade order, and writes a summary.

`bobr eval list` lists the project's 50 newest runs, newest first, with each run's operation, its **result** (the first candidate's against the baseline, else the baseline's own; see [The result](#the-result)) and its cost (`spent_usd`). It filters by `--suite`, `--operation`, `--kind`, `--status` and `--tenant`, and pages past the newest 50 with `--limit` (1 to 200) and `--cursor`: when there are older runs it prints `more: --cursor <c>`, the cursor to pass for the next page. The route is `GET /admin/v1/eval/runs`: it takes the same filters, pages with `cursor` and `limit` (default 50, at most 200), and each row carries `operation` and `verdict`. A calibration run has no result.

### Candidates

A candidate is one way to produce an answer:

| Candidate | The answer comes from |
| -- | -- |
| `stable` | the operation as production serves it now; the default baseline |
| `variant:<v>` | one variant of the operation, such as `variant:concise` |
| `model:<m>` | the stable settings with another model; `model:small-2,thinking=high` sets the thinking level too |
| `settings:<file.json>` | the stable settings with the settings in a JSON file merged in (or `settings:<json>` inline) |
| `file:<registry.yaml>#<operation>` | the operation as a registry file writes it, such as a config repo's file in a pull request |
| `runner:<tool>/<model>` | your own subscription CLI on your machine (see [Runners](#runners)) |
| `recorded` | the answer each case already holds in `recorded`, calling nothing |
| `recorded:<run>/<candidate>` | the answers a candidate gave in an earlier run |

The CLI reads the file of a `settings:` or `file:` candidate and sends its text, so the file only has to exist where you run the command.

A candidate's own `thinking` or `max_tokens` wins over a route entry's `reasoning` and `max_tokens` ([Cap max tokens and reasoning per entry](concepts/models-vendors-and-routes.md#cap-max-tokens-and-reasoning-per-entry)), so `model:small-1,thinking=low` and `model:small-1,thinking=high` run at different levels even on a route whose entries set their own. A candidate that sets neither runs with the entries' caps, as production does. Each attempt's row shows the level it sent in `thinking_sent`.

A `settings:` candidate can pin any saved version of a prompt, labelled or not, such as `{"prompt": {"name": "support/reply-system", "version": 3}}`. The server reads that version once per run and fills it into the run's own calls, never into a judge's. A run the CLI executes (one with a `runner:` candidate) sends the settings with each call instead, and a call fills only a version that a label or a binding holds, or the newest, so each item on an older version fails with `not_found`.

A `file:` candidate runs the stored prompts. A file whose `prompt` or `prompt_labels` documents differ from the stored ones is refused with 400 `invalid`; to measure a new prompt version, save it and pin it in a `settings:` candidate. Documents equal to the stored ones, as `bobr export` writes them, pass.

### start and run

```sh
bobr eval start --suite support-quality --candidate variant:concise --baseline stable --split dev
bobr eval run --suite support-quality --candidate variant:concise --candidate model:small-2 --split dev
```

`bobr eval start` starts the run in the server and answers at once; `bobr eval show <run>` follows it and `bobr eval stop <run>` stops it, skipping the items it has not run. `bobr eval run` starts it, waits for its end and prints it. A run with a `runner:` candidate runs on your machine and only with `bobr eval run`; `bobr eval run --resume <run>` continues one that was cut off.

`--split` picks the cases: `dev`, `holdout` or `all`. Without it, a run is on the split the suite's gate reads (`gate.split`, default `holdout`), so its result can be decided; when the dataset has no case on that split, the run is on `all` instead, and its result reads undecided. `--repeat` overrides the suite's repeats and `--cap` its spending cap. `--dataset <name>` runs on another cases dataset of the suite's operation in place of the suite's own; only a run of kind `run` takes it, and the split it opens on is read from that dataset.

**What each side ran.** When a run starts, bobr resolves each candidate once, as the first call of a case would, and keeps what it found on the run, in `candidates[].ran` of `GET /admin/v1/eval/runs/{id}`: the model and its version, the vendor order, the thinking level asked (`thinking`) and the level the route's first entry sends (`thinking_sent`, before an attempt steps it down to fit its max tokens), max tokens, temperature, the prompt with its version and label, and the config hash its results carry. A `recorded` candidate keeps `source: recorded` (and `recorded_run` for `recorded:<run>/<candidate>`), and a `runner:` candidate its runner and model. It is resolved for a case with no tenant, so a case whose tenant has its own settings may run differently; that result's `config_hash` then differs from `ran.config_hash`. A candidate that does not resolve, such as an unknown variant, still starts, and `ran.error` says why. A rescore generates nothing, so each of its candidates keeps the `ran` of the same candidate in the run it re-scores, whatever the settings say now; when that run kept none, it says `source: recorded` with `recorded_run` that run. A run started before bobr kept this has no `ran`.

**Preview a run.** `bobr eval start --dry-run` (`POST /admin/v1/eval/runs?dry_run=true`, the MCP tool `eval_start` with `dry-run`) answers what the run would be and starts nothing: how many cases, candidates, repeats and items, the cap, whether the day's test cap would pause it, what each side would run and every check with its bar. It refuses what a start refuses, with the same errors, and writes no run and no spend. A backfill or online run reads calls, so its preview counts no cases. Its `notes` (`note:` lines in the CLI) say when the run's split is not the one the gate reads (`this run is on the all split, and the result reads the holdout split: the run will read undecided`), and when a run that names no split is on `all` because the dataset has no case on the gate's split, when it scores fewer cases than the gate's `min_n` (`this run scores 6 cases, fewer than the 20 its gate needs (min_n): the run will read undecided`), and when no check counts, with no code check and no judge at status `gate`.

```sh
bobr eval start --suite support-quality --candidate variant:concise --baseline stable --split dev --dry-run
```

### Reuse and --fresh

A run reuses what earlier runs already paid for: when a candidate's answer to a case was generated with the same settings, it is taken again at cost 0, and when a judge already gave its verdict on the same answer with the same judge version, the verdict is taken again too. The summary counts these as `reused`. `--fresh` turns reuse off and generates everything again, which is what you want to measure cost and latency, or a model that changed behind the same name.

`bobr eval rescore <run>` scores a run's kept answers again with the suite's current scorers, in a new run that calls no candidate: use it after you change a judge or add a scorer. `--dry-run` (`POST /admin/v1/eval/runs/{id}/rescore?dry_run=true`, the MCP tool `eval_rescore` with `dry-run`) answers the rescore's preview, as `bobr eval start --dry-run` does, and starts nothing; its item count is the most it scores, since an answer whose output has expired is skipped.

### Sample, seed and precision

`--sample 50` runs only 50 cases of the split, picked by `--seed`: the same seed picks the same cases, so two runs with the same seed compare like with like. `--precision 0.05` stops the run early, with stop reason `precision`, once every candidate's score interval has a half-width of at most that (the score plus or minus 0.05): a quick answer on a large dataset.

### The result

`GET /admin/v1/eval/runs/{id}` answers `verdicts`, one per candidate in the run's order; a calibration run has none. Each says whether the candidate **passed**, **failed** or is **undecided** (`result`) and against what (`against`):

- A candidate that is not the baseline is held to the gate's bar against the baseline (`against: baseline`). The same checks decide [the gate](#the-gate-and-its-exits), so the two never disagree.
- The baseline, and a run with one candidate, is held to the suite's `gate.min` when it sets one (`against: min`): passed when its interval's low is at least `min`, failed when its high is below, else undecided, and `min_n` applies to its cases. With no `min` it has no bar (`against: none`) and stays undecided.

Each verdict carries the numbers it read: `score`, `low` and `high` on the score that counts (`measure`), the baseline's score, `diff` with `diff_low` and `diff_high`, `max_drop`, `min`, `min_n`, `need_more`, and the cost per item and p95 latency of both sides. `n` is the cases the reading is over: against the baseline, the cases both sides scored; otherwise the side's scored items over the run's `repeats`. Its `reasons` are the gate's lines, each with a stable `code`, its `effect` (`blocks`, `fails` or `info`) and the gate's own `text`. What holds the gate back holds the verdicts back too: a run that is still running or on another split is undecided for every candidate, and a side with errors above `max_errors` holds back every verdict that reads it. `need_more` is left out when there is nothing to estimate: no case yet, or more than 1,000,000 cases, which a reading that close to its line would need.

Each verdict also says itself in one `sentence`. `bobr eval show <run>` prints the sentences first, one `result:` line per candidate, each followed by the `why:` lines that kept it from passing:

```text
result: stable is the baseline the other candidates are compared with.
result: variant:concise passed: as good as stable (0.970 vs 0.939, +0.031; a drop of at most 0.020 is allowed). It costs 8% less per item.
```

A run that is still running, on another split than the gate's, or with too few scored cases says which:

```text
result: variant:concise is undecided: only 12 cases were scored by both sides; the gate needs 20.
  why: 12 cases scored by both sides, fewer than min_n 20
```

When both sides generated answers in the run, a sentence against the baseline ends with how their cost per item compares; a difference under 1% is left out.

### Reading the summary

`bobr eval show <run>` prints, for each candidate:

- **score**, the mean of its case scores, with a 95% interval: Wilson when every case scores 0 or 1, else a bootstrap over the cases;
- **code score**, the same over the code scorers alone;
- the counts: results, scored, passed, **grader errors** (a judge that gave no usable answer), unscored, errors (the generation failed), skipped and reused;
- **cost**, and the cost per generated item and the p50 and p95 latency, over the answers generated in this run (reused and recorded ones excluded).

With a baseline, `bobr eval diff <run>` prints the **paired diff**: the candidate's score minus the baseline's over the cases both scored, with its interval, and the **flips**, the cases that pass on one side and fail on the other. A pairwise scorer adds its wins, losses and ties, and its flip rate. When the suite has a code scorer, each pair's block ends with a `code score` line: the same diff and flips over the code score alone, which is what the gate counts while a judge is not at `gate` (see [Which score counts](#which-score-counts)). With `--json` it is the answer's `code_diffs`.

### What was tested

`bobr eval show <run>` says what the run tested, right after its `result:` lines:

```text
tested: operation support.reply, dataset support-gold, 33 of 120 cases, split dev, as of 2026-12-10, 1 repeat
sides:
  baseline stable: variant default, small-1 v3, thinking low, prompt support/reply-system v4, max tokens 400
  candidate variant:concise: variant concise, small-1 v3, thinking low, prompt support/reply-system v5, max tokens 200
checks:
  non-empty (code, required): the answer matches "\S"
  helpful (judge helpful v2 on large-1, advisory: shown, not counted): judge helpful asks: Does the reply answer the question?
bar: a case passes at 0.500; the gate reads split holdout, at least 20 cases, a drop of at most 0.020, at most 10% grader errors and 10% errors
```

- **tested** names the operation, the dataset with the cases that have a result in this run out of the dataset's cases at the run's start (every split), the split, the sample and the repeats.
- **sides** say what each candidate ran, resolved when the run started: the variant, the model and its version, the thinking level asked (and the level sent, when the model maps it to another, or `not sent` when the model has no thinking control and the level is not `none`), the prompt and its version, max tokens, temperature and the vendor order. A rescore keeps what its parent run recorded. A run started before bobr kept this says `not recorded`.
- **checks** are the suite's scorers in order, each in words, with its kind and whether its scores count: a code check always counts; a judge counts only while every judge of the suite is at status `gate` (see [Which score counts](#which-score-counts)); a pairwise judge never does.
- **bar** is what a case needs to pass (`item_pass`) and what the gate reads, its defaults filled. A gate with `max_drop` 0 reads `no drop allowed`.

`GET /admin/v1/eval/runs/{id}` answers the same as `tested`, with `cases` and `dataset_cases`, and `operation_now`, the operation's name now when it was renamed since the run (`operation` stays the name the run ran under).

### Explain

```sh
bobr eval cases <run> --show changed
bobr eval results <run>
bobr eval explain <run> c12
```

`bobr eval cases <run>` lists the run's cases, a block each: the first line of the case's question and of its expected answer, then each candidate's result - pass or fail, its score, the first line of its answer, the checks it failed and the checks that could not grade it (`could not grade`); while the code score counts, a judge's checks are listed in neither - and under it each judge's reason, labelled as the judge's. A case's score on a candidate is the mean of its scored repeats, and it passes at the suite's `item_pass`. It is the score the run's result reads: while a judge does not count, the code score, and the first line ends `on the code checks` (`measure: code_score` in the answer; the run page's Cases heading says "Pass and fail on the code checks"). `--show changed` keeps the cases whose pass or fail differs from the baseline's, `--show failed` the cases a candidate failed, and `--show errors` those with a generation error or a grader error; the first line counts each kind over every case. A caller that may not see held-out detail sees no held-out case, only how many are hidden. A run over calls, traces or sessions has no dataset, so its cases show no question or expected answer. The route is `GET /admin/v1/eval/runs/{id}/cases`, a page of 50 cases at a time by default. On a calibration run, a case's expected answer is the people's labels in words, such as `correct: no (reviewer-a)`; several people's are joined by `; `.

While the code score counts, a judge that could not grade a case is shown on it but not counted, so `--show errors` and the Errors count keep the cases with a generation error or a code check that could not grade.

`bobr eval explain` shows one case: its input, each candidate's answer, every scorer's score and reason, and which scorer decided it. Start here when a number surprises you.

### Results by check

```sh
bobr eval checks <run>
```

```text
CHECK            KIND    stable              variant:concise
non-empty        code    33/33 (mean 1.000)  33/33 (mean 1.000)
mentions-order   code    21/33 (mean 0.636)  24/33 (mean 0.727)
short            code    33/33 (mean 1.000)  30/33 (mean 0.909)
helpful/helpful  judge   30/33 (mean 0.909)  31/32 (mean 0.969, 1 grader error)
helpful/helpful  people  4/5 (mean 0.800)    -
```

`bobr eval checks` says, for each check and each candidate, how many cases it scored, how many passed, how many had a grader error, and the mean. A case's value on a check is the mean over its scored repeats, and it passes at the suite's `item_pass`. The suite's checks come first in suite order, a judge's criteria in its rubric's order, then every other score the run's results carry: people's labels (`people`), an app's scores (`feedback`) and imported ones (`imported`). A check the cascade did not reach on a case (an earlier required or sufficient check settled it) has no score there, so it can count fewer cases than the run has. Held-out cases count like the others; no case is named. `GET /admin/v1/eval/runs/{id}/checks` answers the same as JSON.

## Judges and calibration

Code scorers cannot tell whether a reply is helpful. A judge can: a model that answers a rubric's questions about each answer. A judge is only as good as its agreement with people, so bobr measures that agreement before a judge's score counts.

### Read a judge

```sh
bobr judge show helpful
```

`bobr judge show` (`GET /admin/v1/eval/judges/{name}`, role `read`) leads with what you ask first: do this judge's scores count, and if not, why and how many held-out labels are still needed. Then what it judges (each question of its rubric with its choices, and the model, panel or runner that answers them) and the suites that use it.

```text
judge helpful v2: does not count yet (advisory: criterion helpful: 19 of 30 held-out labels)
labels: 19 of 30 held-out labels, 19 agreed, 11 to go (34 labelled in all)
agreement: kappa 1.00, lower bound 1.00, needs 0.60
judges: rubric helpful v3, model judge-1, thinking low
  helpful: Does the reply answer what the customer asked? (yes, no)
used by: judged
numbers: bobr judge status helpful
```

`labels` is the held-out count of the criterion with the fewest, since every criterion needs `min_labels`; `agreed` counts where the judge chose what people chose on it. `agreement` is the kappa of the criterion with the lowest lower bound, then that lower bound, the number held to `min_kappa`, as `bobr judge status` prints each criterion (`kappa 1.00 [1.00, 1.00]`). Once a criterion has `min_labels` or more, `labels` reads `34 held-out labels (30 needed)`. The numbers come from the judge version's newest calibration, even when a model change has made it `uncalibrated` since or demoted it to `advisory`; the time and run of the calibration are those of the run that measured it. Before a judge version's first calibration, `labels` counts the held-out labels people gave so far, as a calibration would count them, with no `agreed`; once they reach `min_labels`, `to_go` is 0 and the next line is `next: it has enough labels to calibrate: bobr judge calibrate helpful`. `bobr judge status` has the full numbers.

### Rubrics and judges

A rubric (kind `rubric`) holds criteria with closed choices and a score per choice, optional codes (tags a judge or a person may add, such as `invented_fact`), instructions, and the calibration bar. A judge (kind `judge`) answers a rubric with one model (`model`), a panel of 2 to 5 models whose majority counts (`panel`), or a subscription CLI (`runner`, from `bobr eval run` only). It is of kind `classify`, which grades one answer, or `pairwise`, which compares two. Every write of a judge is a new version, and scores record the judge version they came from. A rubric is written with `bobr apply` or in the app's rubric form ([Rubrics in the app](#rubrics-in-the-app)).

```yaml
kind: rubric
name: helpful
spec:
  instructions: Judge only the reply to the customer's last message.
  criteria:
    - name: helpful
      question: Does the reply answer what the customer asked?
      choices: [{key: "yes", score: 1}, {key: "no", score: 0}]
      ordinal: false
  codes:
    - {key: invented_fact, description: the reply states something the input does not support}
  calibration: {min_labels: 30, min_kappa: 0.6, double_label_share: 0.1}
---
kind: judge
name: helpful
spec: {rubric: helpful, kind: classify, model: judge-1, max_tokens: 400, temperature: 0, reasoning: true}
```

The judge sees the case's input, the expected answer and the answer to grade, each fenced with fresh markers so text inside them cannot pose as instructions. With `reasoning: true` it gives a short reason before each choice, which `bobr eval explain` shows.

### Labelling

People label answers in the app, under Evals > **Label queues**. Queue answers for them first:

```sh
bobr label enqueue --rubric helpful --from-run <run>
bobr label enqueue --rubric helpful --from-run <run> --case c03 --case c11
bobr label enqueue --rubric helpful --from-calls --op support.reply --since 7d --n 50
bobr label queues
```

`--case` (the MCP tool `label_enqueue`'s `case`, the route's `cases`) queues only those cases' answers of the run, up to 1,000 case ids. A case id the run has no answer for adds nothing.

`bobr label queues` (`GET /admin/v1/eval/labels`, role `read`) prints each rubric's counts and, under it, each classify judge of the rubric that still needs held-out labels, with the `to_go` its page and `bobr judge show` give: `  judge helpful needs 11 more held-out labels`. About half of what people label is held out, so that takes about twice as many labels. Evals > Label queues shows the same line in each queue's row and above the answer to label.

The screen shows one answer at a time with its input and the rubric's questions, and hides the judge's choice until the person has answered, so it cannot sway them; after the answer, it shows the judge's choice and the agreement so far. Labels come only from people: a signed-in person with the role `change`, or an `admin` key on a server with no sign-in provider. A `change` key cannot take an item. Each label also becomes a labelled example in the dataset `labels.<rubric>`, which `bobr dataset show labels.helpful` counts.

### The label split and the bar

Labels are split in half, by a hash of the case or call the labelled answer came from. The judge's prompt and settings may be tuned against the dev half; calibration measures it on the held-out half only.

The rubric's `calibration` block is the bar a judge must clear:

| Field | Default | Meaning |
| -- | -- | -- |
| `min_labels` | 30 | held-out labels each criterion needs |
| `min_kappa` | 0.6 | the lowest kappa lower bound that counts as agreement |
| `double_label_share` | 0 | the share of items a second person labels, so people's own agreement is measured |

### Calibrate

```sh
bobr judge calibrate helpful
bobr judge status helpful
```

`bobr judge calibrate` has the judge answer every labelled example, then measures, for each criterion on the held-out labels: Cohen's kappa with a bootstrap interval, accuracy, the confusion matrix, precision and recall per choice, and the codes. It also reports the people's own agreement (Krippendorff's alpha over the examples two people labelled), and on the dev labels, the disagreements and grader errors.

While a calibration of the judge's current version is running or paused, `bobr judge calibrate` and Calibrate start no second one: they answer that run, and the page follows it. A calibration of an older version does not stop a new one.

### Where it disagreed with people

```sh
bobr judge disagreements helpful
```

`bobr judge disagreements` (`GET /admin/v1/eval/judges/{name}/disagreements`, role `read`) lists the labelled examples where the judge chose differently from people on its newest calibration: what was asked, the answer, people's choice, the judge's choice and its reason. A judge demoted after its model or its rubric's choices changed keeps the list: the demotion writes a copy of the calibration with no run, and the list is that of the calibration run it copied. When the judge itself has changed since its last calibration, the list comes from that older version's calibration: its first line names the version it measured, and the next line says the current version has not been calibrated yet. It says `no calibration yet` only for a judge never calibrated. Read them before you tune a judge's prompt or relabel: a pattern in them is usually the rubric's question being read two ways. It compares the examples the calibration counted, dev and held-out labels together: for a one-criterion rubric, the held-out labels plus the dev pairs that `bobr judge status` shows. A judge's page ties the two together: for a one-question rubric its line reads, for example, On the 34 answers people labelled (19 held out, 15 dev), it agreed on 33. The one it missed is a dev answer, so it does not count against trust. The trust line above counts held-out answers only. With several questions the line reads Compared on 34 labelled answers, dev and held out, it agreed on 33. A `read` or `change` key sees no held-out example, only how many there are.

### The three statuses

| Status | Meaning |
| -- | -- |
| `uncalibrated` | no calibration yet on this judge version: its scores are shown, never counted |
| `advisory` | calibrated, but below the bar, or demoted since: its scores are shown, never counted |
| `gate` | every criterion has `min_labels` held-out labels and a kappa lower bound of at least `min_kappa`: its scores count in the gate |

Nobody has to label. Until a rubric has labels, its judges stay `uncalibrated`, and the gate counts the code score alone.

### Demotion and drift

A judge at `gate` loses it by itself when the evidence behind it no longer holds:

- its model (or a panel model) changes what it answers, or the rubric's choices change: within a minute it drops to `advisory`, with the reason, such as `model judge-1 changed: the vendor model at fake-a is now judge-1-v2`. A model changes what it answers when its types or capabilities change (but its context window), a vendor is added to its route or taken out, the order of its entries changes, or what an entry is sent changes: its vendor model id, thinking level, max tokens, temperature rule, capabilities, speed, service tier, lane, dialect, body fields, privacy claim or prompt cache rules;
- any other write of its model keeps the judge where it is: its limits, prices and where they come from, weights, timeouts, retries and error rules, rate limits, input caps, pools, reserve, family, catalog link, aliases and context window, a rename of one of its vendors, and the undo of any of these. Its calibration moves to the model's new version, so a run started after the write counts the judge's scores as before;
- a week after the judge was last measured, by a calibration or a drift check, a drift check scores the held-out labels again, and sets the status from the new numbers.

Run `bobr judge calibrate` to win `gate` back. Every status change is a change row of kind `judge_status`, so `bobr audit list --kind judge_status` lists them and the project's change webhook receives them like any change.

### Bias checks

A calibration also reports three bias checks: `length_corr_diff`, how much more the judge's scores follow the answer's length than the people's do; `same_family`, whether the judge's model is of the same family as a model whose answers it graded, which can favour its own kind; and `flip_rate`, for a pairwise judge, how often its choice changes when the two answers swap places. Read them before you trust a judge with a close decision.

### Recent verdicts

```sh
bobr judge verdicts helpful --limit 20
bobr judge verdicts helpful --version 2
```

`bobr judge verdicts` (`GET /admin/v1/eval/judges/{name}/verdicts`, role `read`) lists one judge version's newest scores across every run, newest first: when, the run, the case, the criterion (a column only when a verdict names one), its choice (or its value, or `grader_error`), its reason and the first line of the answer it judged. Once a result's output expires, its verdict shows neither the answer nor the reason, as a run's cases show none, even before the hourly expire loop deletes them. It reads the judge's current version; a change to the judge makes a new version, so pass `--version` to read an older one. It prints `more: --cursor <c>` when there are older scores; pass that cursor for the next page. A `read` or `change` key sees a held-out case as `held out`, without its case, reason or answer.

### Grader errors

A judge that fails, times out or answers outside the rubric's choices gives a **grader error** for that answer, never a fail and never a pass. Grader errors are counted on their own, and the gate refuses to decide when there are too many of them.

## In the app

The app's Evals section has the tabs Runs, Suites, Judges, Label queues and Datasets. Every screen reads with the role `read`. Starting and stopping a run, creating and editing a suite, a judge or a rubric and calibrating a judge need `change`, as the same commands do, and the app draws none of those buttons for a lower role. Each action calls the same admin API as the CLI, with the same checks.

### The runs list

Evals > Runs (`#/evals`) lists the runs of every kind, newest first, 50 at a time: each run's id, suite, operation, kind, result, cost, how long it took, when it started and its status. The result of a run that ended is Passed or Failed with the score its verdict read, then how many of its cases failed where the run counts them (Failed 0.412 · 3 cases failed), or Undecided with its score where nothing decided it, such as a suite with no bar. A run still running says how many of the cases it reads have a result (9 of 34), and a run that stopped says why. A run's suite and operation are links by name, and an imported run's id in the tool it came from is a chip. Load more adds the next 50, and the Runs tab counts the runs the list has loaded: the API gives no total for runs, so the count grows with Load more, and reads "50+" while older runs are not loaded; from the section's other tabs, and while a filter narrows the list, it is the runs of the first 50, whatever the filter. Add filter, in the toolbar above the list, narrows it by Suite, Operation, Kind and Status (a kind is picked as the Kind column says it, such as Trace backfill, and Eval or Pairwise keeps the evals of every suite, pairwise or not, since both are kind `run`) and keeps what it picked in the address, such as `#/evals?suite=support-quality&status=done`, so a link opens the same list. A run's id opens its page. Start a run and Verdict drift are in the tab's header.

### A run's page

A run's page (`#/evals/runs/<id>`) is titled by the run's suite and when it started (support-quality, Dec 27, 17:26 UTC), or by its kind when it has no suite. Its header has the run's id, its status and its actions, and the page reads from the answer down:

1. The result for every candidate, with no heading of its own: passed, failed or undecided. The lead candidate's result is one sentence, with what else kept it from passing and its numbers beside the baseline's; every other candidate gets a line ([The result](#the-result)). Under the two scores the difference reads as sentences: Difference 0.000 (range 0.000 to 0.000). The bar allows a drop of 0.020. A judge whose scores do not count is named by its tag, a link to its page, with a link to where it disagreed with people there.
2. **What was tested**: the operation, the dataset and its cases, who started the run and what it cost, what each side ran, the checks on every case and the bar to pass ([What was tested](#what-was-tested)). Sides next to each other that the run did not record share one cell, which says Not recorded once.
3. **Results by check**: how many cases each candidate passed on each check, side by side, with the difference when the run has two ([Results by check](#results-by-check)). A judge whose scores do not count is drawn in grey, with not counted, a link to its page, in place of the difference.
4. **Cases**: one row per case with its input, the expected answer and the first line of each answer with its score, 50 at a time. The choices beside its heading, All, Changed, Failed and Errors, each with its count, pick which cases it shows. While a judge does not count, a case passes or fails on the code checks, as the result does, and the heading says Pass and fail on the code checks. A row opens in place with the case's input, the expected answer, each candidate's answer with its checks marked passed or failed, and why the judge scored it the way it did. `?case=<case id>` in the address opens that case's row, so a link to a flipped case keeps working.
5. **The numbers**, a heading over two cards: each candidate's score with its interval, and the paired diff with its flips ([Reading the summary](#reading-the-summary)). While the result reads the code checks, the diff on the code checks comes first, marked as what the result reads, and the diff on every check follows, marked not counted. While the run is running or paused, the page leaves this section out until it has a summary or a diff to show.

While the run is running, the page reads it again every 3 seconds, with its results by check and its cases, so a run started from the app fills in as it goes; the status in the header says how many of the cases it reads have a result (Running · 9 of 34), What was tested counts them, and a bar under the result shows how far it is. A read that fails keeps the page as it read it last and says so above the result, and the next one reads again; the cases a person loaded with Load more stay loaded. On a phone, Results by check shows one card per check, each side and the difference on a labelled line.

### Ticked cases

With the `change` role, on a run of a suite of calls, each row of **Cases** has a checkbox, and the header's ticks every case shown. A new choice of All, Changed, Failed or Errors clears the ticks. With cases ticked, the bar at the foot of the card offers:

- **Ask people to label**: pick a call rubric, then Queue for labels puts every candidate's answer to the ticked cases into its queue, as `bobr label enqueue --from-run <run> --case <id>` does. An answer already queued, or with no stored output, is left out, and a toast says how many were queued.
- **Add to a dataset**: pick another cases dataset of the run's operation, under its name now when it was renamed since the run, or of none. Review reads the ticked cases as the run read them and shows what the dataset's own dry run says: how many it adds, how many it replaces because it holds a case with the same id, and how many are already there. Each copy keeps its id and its split, so a held-out case stays held out. The write is audited like `bobr dataset add`, with an optional note.

Add to a dataset stays off on a run that read no dataset, such as an import, and Ask people to label on more than 1,000 ticked cases.

### Start, stop and run again

To start a run from the app:

1. Open Evals > Suites, open the More menu on the suite's row and choose Start a run. Start a run in the header of Evals > Runs opens the same form with the suite to pick first, and Run again, on the page of a finished run of a suite, opens it on that run's suite.
2. Under What to test, pick a candidate: a variant of the suite's operation, a model with a thinking level, and if you need them its longest reply (max tokens) and temperature, or the stable setup. Add a candidate adds another. A trace or session suite runs `recorded`, the recorded traces of its dataset.
3. Under Compare with, pick the baseline: the stable setup unless you change it, or Nothing. Cases from, under the suite, runs on another cases dataset of the suite's operation in place of the suite's own. Under Which cases, pick Dev, Held out or All: the form opens on the split the suite's result reads (`gate.split`, Held out unless the gate sets one, or All when the dataset has no case on it), and another split says the run will read undecided. Set Only some cases (with a Seed, which picks the same cases again), Runs each case and Spend cap if you need them.
4. Click Preview. bobr checks the run as `bobr eval start --dry-run` does, writes and spends nothing, and shows what will be tested, how many answers the run makes, the cap it stops at and its notes, such as that the run's split is not the one its result reads. When today's test spend has reached the project's daily cap, the preview says the run would start paused.
5. Click Start run. It starts the run the preview showed and opens the run's page. A change to the form after a preview clears it: preview again before you start.

Stop, on the page of a running or paused run, asks first, then stops the run as `bobr eval stop` does: it skips the items it has not run and keeps the answers and scores it has.

Rescore, on the page of a done or stopped run of a suite, scores the run's kept answers again with the suite's checks as they are now, as `bobr eval rescore` does. Set a spend cap or Ask every judge again if you need them, click Preview to see what it will score, then Rescore. It opens the new run's page.

A `settings:`, `file:` or `runner:` candidate, `--precision` and `--fresh` stay in the CLI ([start and run](#start-and-run)).

### Make it the default

When a run says a candidate passed, Make it the default, under the result's sentence (and at the end of every other passed candidate's line), makes that candidate what every call of the suite's operation runs, under the operation's name now when it was renamed since the run. It needs the `change` role, a run of kind `run` or `rescore` of a suite of calls, and a `variant:` or `settings` candidate (`model:`, `settings:{...}` or `settings:<file>`):

- A variant gets every call: its weight becomes 100 and every other variant's 0.
- A settings candidate's settings are laid over the operation's, a field at a time, as a narrower level replaces a wider one; another model with no vendors of its own drops the operation's vendors. Its `eval_gate` is left out: a call never uses it, so the run did not test it.

It refuses while an experiment runs on the operation (its split is the variants' weights: conclude or stop it first; the drawer links that experiment), and for a settings candidate when a variant that serves calls sets the same field (or its own `vendors`, under another model), since the variant's would win. It also refuses a `privacy` other than the operation's own: privacy only narrows, so the run tested both together. Review changes shows the server's dry run, with any check it runs, such as the operation's eval gate; the write is one entry in the operation's history, and Revert on its Changes tab undoes it.

### Suites in the app

Evals > Suites (`#/suites`) lists every suite with the operation it tests, its dataset, its checks, its last result (passed, failed or undecided, with its score), the trend of its runs on the same score as the last result (the code checks' while no judge counts, and both say so) and its judges with their status. A suite's name opens the runs list filtered to it.

New suite, in the tab's header, and Edit, in the More menu on a suite's row, open the suite form. New suite asks What should it check? first: a template fills the checks and the gate, and Empty suite opens the form empty. The form has:

- **What it tests**: what it scores (calls, agent traces or sessions), the operation or which traces, the dataset, the cases the gate counts and how many times each case runs.
- **Checks**: one card per check, in the order they run. Add a check adds one of any type; on a suite of calls, the types that need agent traces or sessions are off. Run earlier and Run later move a card, and Remove drops it. A schema check takes its JSON Schema in a code field labelled JSON Schema, the one value of a suite written as JSON; a judge check names its judge.
- **Passing**, **Gate**, **What it guards** (on a suite of calls) and **Scoring live traffic**: the bar. Each section starts with its bar in sentences, which follow the numbers as you change them.

Review changes (Review and create for a new one) says in sentences what will change, then Save suite (Create suite for a new one) writes it with an optional note. The write is audited like `bobr apply`, and `bobr revert suite` undoes it. Delete suite is in the form's More menu ([Suites and scorers](#suites-and-scorers)).

### Rubrics in the app

New rubric, in the Label queues tab's header, and Edit rubric, on a label queue's page and in the What it judges card of a judge's page, open the rubric form. Both need `change`.

- **What it grades**: calls, agent traces or sessions, and the instructions the judge and the people who label read.
- **Questions**: one card per question, with its name, its text, its choices and the score of each from 0 to 1, whether the choices are in order (worst to best), and its weight. A question needs at least two choices.
- **Failure codes**: tags people and the judge attach to say why an answer is bad, each with what it means.
- **Before it may gate**: the labels needed per question, the agreement needed (kappa at its lower bound) and the share labelled twice.

Review changes (Review and create for a new one) says in sentences what will change and names the judges that use the rubric; a change to a question's choices drops a judge at `gate` to `advisory` until it is calibrated again. Create rubric or Save rubric writes it with an optional note, audited like `bobr apply`; `bobr revert rubric` undoes it. A new rubric opens its label queue. Delete rubric, in the form's More menu on a label queue's page, is refused for a rubric a judge uses.

### A judge's page

Evals > Judges lists the judges with their kind, rubric and status, and, against the bar, the bar its page leads with: its held-out labels of the labels the rubric asks for, with the number beside it (19 of 30 labels; a judge past the bar has a full one), then, once and in grey, why its scores do not count. Its agreement (Cohen's kappa) with its lowest likely value and the bar (Agreement 0.71, lowest likely 0.42, needs 0.60) is the number's tooltip, and on its page. A judge that was never calibrated has no bar, only the reason. A judge's page (`#/judges/<name>`) reads from whether to trust it down; [Read a judge](#read-a-judge) has the same facts from the CLI:

1. Whether its scores count, with no heading of its own: one sentence, such as Trusted: its scores count, or Not trusted yet: it has not been calibrated, then why and the next step, over a bar of its held-out labels against the rubric's bar, with the agreement, its lowest likely value (the low end of its interval, which the bar checks) and the bar beside it, as `bobr judge show` gives them. Label answers (Label N more after a calibration that had too few) opens the rubric's label queue (`#/labels/<rubric>`), and is the next step while the judge has fewer held-out labels than the bar, before its first calibration too. Once the rubric has labelled answers, Calibrate does what `bobr judge calibrate` does: it first says how many labelled answers the judge runs on and about how many judge calls that makes, then the page follows the calibration until it ends. A pairwise judge has neither button: the server does not calibrate it yet. A runner judge has neither either: this version runs no runner judge, and a run or calibration that uses it is refused.
2. **What it judges**: its rubric's questions and choices with each choice's score, the model or panel it runs on, the suites that use it and its version. Edit rubric, in its header, opens its rubric's form ([Rubrics in the app](#rubrics-in-the-app)).
3. **Where it disagreed with people**: up to 10 answers of its newest calibration where its choice and people's differ, with what was asked, both choices, its reason and a link to the case. A held-out answer is listed for a person signed in with single sign-on and for an `admin` key; a `read` or `change` key sees it only counted as left out ([Where it disagreed with people](#where-it-disagreed-with-people)).
4. **Recent verdicts**: its current version's newest verdicts across every run, 10 at a time, each led by its case, with the candidate it judged and the run's tag on one line under it, and when it was given. The switch over the table picks one choice (for a one-question rubric) or Could not score, among those read so far; while older verdicts can be read, a line says how many of those read so far it shows ([Recent verdicts](#recent-verdicts)).
5. **The numbers**: its versions (each trusted, not trusted yet or not calibrated, with when it was measured), its agreement by criterion in two lines, the agreement against the bar (Agreement 0.71, lowest likely 0.42, needs 0.60) over the range it likely lies in, and the held-out labels against the bar (Held-out labels 12 of 30, 18 to go), the confusion matrix beside each choice's precision and recall, the bias checks, people's agreement, the dev labels and drift.

### Create and edit a judge

New judge, in the Judges tab's header, and Edit, in a judge's page header, open the judge form. Both need `change`.

- **Rubric**: the rubric the judge answers. The rubric must exist; the list says how many questions and codes each rubric has.
- **Grades with**: whether it classifies one answer or compares two, and one model or a panel of 2 to 5 models whose majority counts. Only chat models are offered. A runner judge shows its runner and keeps it until you pick Use a model instead: the form never writes a runner.
- **How it is asked**: thinking, temperature, the longest reply, whether it explains each choice, and the built-in or a custom prompt template, with a button per variable the template can use. Thinking offers the levels of the model it runs on, each in its first vendor's word when that vendor sends the level as it is (`max` reads Xhigh on an OpenAI-compatible vendor), else in bobr's word, with a line under it that says what each vendor gets; with a panel it offers the levels every model of the panel has. A level a model lacks is not refused: each model is sent its nearest level.

Review changes (Review and create for a new one) says in sentences what will change, then Create judge or Save judge writes it with an optional note. Every save is a new version, and a new version starts uncalibrated: its scores count in a gate again only after it is calibrated. The write is audited like `bobr apply`, and `bobr revert judge` undoes it. Delete judge, in the form's More menu, is refused for a judge a suite uses.

## Whole traces and sessions

An agent's answer is the end of a run of steps: model calls, tool calls, retrieval and sub-agents. An eval can score the whole run, not only one call.

### Subjects

A dataset, a rubric and a suite each have a `subject`:

| Subject | One item is |
| -- | -- |
| `call` (the default) | one call: its input, and the answer it got or a candidate gives |
| `trace` | one trace: its input, its final output and its steps |
| `session` | one session: its traces as turns, and the steps of its last traces |

A trace or session suite names no `operation`. It takes a `where`, a [trace filter](traces.md#reading) of at most 2,048 bytes that picks its traces, and scorers that read a trace. Its judges' rubrics must have the same subject.

### The transcript

A trace or session item is read as a transcript, built from the trace store and the captures when a case is made or an item is scored, never on the call path:
- the input and the final output, from the root span's text, each cut to 32 KiB;
- the steps below the root in the order they started, each with its type, name, tool, status, error type, latency and cost, and its input and output cut to 4 KiB a side. A span that went through bobr and its gateway call are one step;
- at most 200 steps: past that, the first 150, the last 50 and every failed step between them, followed by a line that counts the steps left out. The step text is at most 64 KiB in all;
- for a session: its last 50 traces as turns (each trace's input and output) and the steps of its last 5 traces.

A sensitive trace has no transcript, and neither has a session that holds one.

### Trace datasets

```sh
bobr dataset create agent-gold --subject trace
bobr dataset add agent-gold --from-traces --where 'tag:vip,loop' --since 24h
bobr dataset add agent-gold --from-traces --trace 0af7651916cd43dd8448eb211c80319c
```

`bobr dataset create --subject trace` (or `session`) makes a dataset that needs no `--op`. `bobr dataset add --from-traces` makes one case of each trace, or of each session on a session dataset:
- `--trace` names traces, up to 100; or `--where` with `--since` (and `--until`) picks them, reading at most 1,000;
- `--sample N` takes N of them, the same ones on every run, at most 500;
- `--expected recorded` makes each final output the case's expected answer too.

A trace case's id is `t-<trace id>`, a session case's `s-<session id>`. The case holds the transcript, sealed, with the input as one user message, the final output as the recorded answer, and `meta.trace_id` or `meta.session_id`. The answer counts `added`, `changed` and `unchanged`, and `skipped` by reason:
- `trace_sensitive`: a span or row of it is sensitive;
- `no_text`: no capture of its text is kept;
- `not_found`: no such trace or session.

The same add again changes nothing. A trace dataset takes no call cases from a file, and a call dataset takes no cases from traces.

### Trajectory checks

Three code scorers read a transcript's steps, never its text. Each scores 1 or 0, and its reason names steps and tools only.

- `trace_tools` compares the tools that ran (the tool steps, in order) with `tools`, by `match`:
  - `superset`, the default: every listed tool ran;
  - `subset`: no tool outside the list ran;
  - `unordered`: the tools that ran are the list, as a multiset;
  - `strict`: the tools that ran, in order, are the list;
  - `in_order`: the list appears in order, with other tools allowed between;
  - `none`: no listed tool ran.
- `trace_loops` fails a step that ran more than `max_in_parent` times under one run of its parent (default 9), or more than `max_in_a_row` times in a row (default 4), as [the agent graph](traces.md#the-agent-graph) marks loops.
- `trace_limits` fails a trace past any of its `limits`: `max_steps`, `max_calls`, `max_errors`, `max_cost_usd` and `max_duration_ms`. It needs at least one.

```yaml
kind: suite
name: agent-checks
spec:
  subject: trace
  dataset: agent-gold
  scorers:
    - {name: trace_tools, type: trace_tools, tools: [lookup_order, refund], match: superset}
    - {name: order, type: trace_tools, tools: [lookup_order, refund], match: in_order}
    - {name: trace_loops, type: trace_loops}
    - {name: trace_limits, type: trace_limits, limits: {max_errors: 0}}
```

`bobr eval run --suite agent-checks --candidate recorded` scores the recorded runs. Each result carries its `trace_id` (or `session_id`), and its scores go on the trace, so `bobr score list --trace <id>` shows them.

### Trace and session judges

A judge whose rubric has subject `trace` or `session`, and an empty `template`, uses the built-in trace template. It asks the judge to grade the whole run from the steps and the final answer. The template's variables are `{{input}}`, `{{steps}}`, `{{turns}}`, `{{output}}`, `{{expected}}`, `{{criteria}}`, `{{instructions}}` and `{{nonce}}`.
- `{{steps}}` is one numbered line per step, `<n>. <type> <name> <status> <latency>ms` with the error type of a failed step, indented by depth, then an `in:` and an `out:` line for each side with text.
- `{{turns}}` is one line per turn of a session, `Turn <n> - user: <input> / agent: <output>`, with `(no text)` for an empty side.

Each block sits between markers that carry a fresh nonce, such as `[BEGIN STEPS <nonce>]` and `[END STEPS <nonce>]`, so text inside a step cannot pose as instructions.

### Backfill and online

`bobr eval backfill --suite <suite> --since <time>` on a trace or session suite starts a `trace_backfill` run. It scores the traces (or sessions) that its `where` picks and that ended in the window, each with its own final output (the candidate `recorded`). It reads at most 1,000 and scores at most 500 a run. `--sample` takes a share, the same ones on every run.

A suite with an `online` block is scored as traces end, in `trace_online` runs that a loop starts:

```yaml
online: {share: 1, every: 1m, settle: 10s}
```

- `settle` is how long after its end a trace (or a session's last trace) waits before it is scored: 10 seconds to 24 hours, by default 2 minutes for a trace and 10 minutes for a session.
- The watermark is the later of the newest `trace_online` run's end of window and the last edit that set the `online` block or changed the suite's `subject` or `where`, and at most 24 hours old: backfill covers what is older. Another edit, such as a new scorer, leaves it where it is, so the traces since the last window are still scored. A run is due when `every` has passed since the watermark, and its window runs from the watermark to now minus `settle`. A window with no settled trace starts no run.
- `share` is the share of traces (or sessions) scored, picked by a hash of the suite and the id, so a trace is in or out for good.
- A run scores at most 200 items.
- A trace or session gets one item per suite: one that another run of the suite scored is skipped, so each is scored once.

A run counts what it read in `summary.funnel`, and why it skipped in `context.skipped`: `trace_sensitive`, `no_text`, `not_found`, `already_scored` (another run of the suite scored it) and `over_cap` (past the run's items). The first three also count as `skipped_no_capture` in the funnel.

### Labels on whole traces

```sh
bobr label enqueue --rubric agent-quality --from-traces --where 'tag:vip' --since 24h --n 50
```

`bobr label enqueue --from-traces` puts traces in a trace rubric's queue, or their sessions in a session rubric's. `--trace` names traces, or `--where` with `--since` picks them, and `--n` takes up to 1,000 (default 50, or every `--trace` given). The answer is `{"added", "duplicates", "skipped"}`: a sensitive trace, a trace with a zero-retention call, a trace not stored, and on a session rubric a trace with no session or a session with such a trace, are skipped, each once. Candidates are checked in sample order until `--n` are kept, so those past them are not counted.

On a label queue's page (Evals > **Label queues**) a person sees the transcript: the input, the steps and the final output. The judge's choice is hidden until they submit, as for a call. A label becomes a `human` score on the trace (or session), and a labelled example in `labels.<rubric>`, a dataset of the rubric's subject, whose `meta.source_case` is `trace:<id>` or `session:<id>`. `bobr judge calibrate` counts these labels as it counts any.

### Rules that hold unchanged

- There is no second store. Items are read from the trace store and the captures, and a backfill or online run stores no case.
- Every cap holds: a trace or session run has a run cap like any run, and its judge calls are ledger rows under the [test spend caps](#test-spend-caps).
- The gate and calibration work as for calls: only a judge at `gate` decides a gate.
- Sensitive means no text: a sensitive trace or session never becomes a case, an eval item or a label item.

### Roles for traces

| Command | Role |
| -- | -- |
| `bobr dataset create --subject`, `bobr dataset add --from-traces` | `change` |
| `bobr eval run`, `bobr eval backfill` on a trace or session suite | `change` |
| `bobr label enqueue --from-traces` | `change` |
| `bobr score list --trace`, `--session` | `read` |

### An example

`examples/traces/agent-evals.yaml` holds a trace rubric and judge, the suites above, and a session suite:

```yaml
kind: rubric
name: agent-quality
spec:
  subject: trace
  criteria:
    - name: right_tools
      question: Did the agent call the tools the request needed, and no needless ones?
      choices: [{key: "yes", score: 1}, {key: "no", score: 0}]
    - name: no_loops
      question: Did it avoid repeating a step without progress?
      choices: [{key: "yes", score: 1}, {key: "no", score: 0}]
    - name: grounded
      question: Is the final answer supported by what its tools and retrieval returned?
      choices: [{key: "yes", score: 1}, {key: "no", score: 0}]
---
kind: judge
name: agent-judge
spec: {rubric: agent-quality, kind: classify, model: judge-1, max_tokens: 400, temperature: 0, reasoning: true, template: ""}
---
kind: suite
name: agent-online
spec:
  subject: trace
  where: "tag:vip"
  scorers:
    - {name: agent-judge, type: judge, judge: agent-judge}
  online: {share: 1, every: 1m, settle: 10s}
```

## The gate and its exits

```sh
bobr eval gate --suite support-quality --candidate variant:concise
bobr eval gate --suite support-quality --candidate model:small-2 --baseline variant:default --format markdown
```

`bobr eval gate` runs the suite on the gate's split (`gate.split`, default `holdout`), with the gate's `sample` and `seed`, compares the candidate with the baseline (default `stable`, what production serves now), and exits with the answer:

| Exit | Answer | When |
| -- | -- | -- |
| 0 | pass | the candidate is not worse than the baseline by more than `max_drop`, it scores at least `min`, and it is within the cost and latency limits |
| 7 | regression | the candidate scores worse than the baseline by more than `max_drop`, below `min`, or over `max_cost_usd` (cost per generated item) or `max_latency_ms` (p95 latency) |
| 8 | undecided | more grader errors than `max_grader_errors` or generation errors than `max_errors` (shares, default 0.1); fewer than `min_n` scored cases (default 20); the run's cap reached first, or a daily-cap pause; an imported baseline; or no score that counts |

`max_drop` is 0 when the gate sets none, and a gate with `max_drop` 0 allows no drop: a candidate that scores the same as its baseline passes only when it scores the same on every case, since otherwise its interval reaches below 0. Its sentence says "this suite's gate allows no drop", and a tie that more cases cannot settle says so and asks for a small drop: set `max_drop`, such as 0.02, in the suite's gate.

Exits 1 to 6 keep their meaning for every command: 1 a local error, 2 a usage error, 3 no config or a rejected key, 4 bobr could not be reached, 5 a 4xx answer other than 401 and 429, 6 a 429 or 5xx answer.

### Which score counts

The gate counts the full score only when every judge the suite names is at status `gate`. Otherwise it counts the **code score** and says so, with one reason per judge, like:

```text
decided on the code checks
judge helpful v2 is uncalibrated: its scores are shown, not counted
```

So a suite with a judge nobody has calibrated still gates on its code checks, and the judge's scores are there to read. A pairwise scorer never decides the gate.

A run reads each judge at the version it copied. While it runs, that version's newest calibration counts only if it was taken on the same rubric version and model version as the run's copy. Once it has finished, it reads the newest calibration taken on exactly what it ran, so a later rewording of the rubric, a change of the judge's model, or a rename leaves its result as it was. Calibrating the same judge version again on the same rubric and model does update it.

The output never names a case, so a CI log shows no held-out case.

### In CI

`--format markdown` writes the answer as a Markdown table, for `$GITHUB_STEP_SUMMARY`. With the settings in a config repo (see [The registry in git](recipes/the-registry-in-git.md)), a `file:` candidate gates the pull request's version of the operation against production:

```sh
bobr eval gate --suite support-quality --candidate 'file:registry.yaml#support.reply' --format markdown >> "$GITHUB_STEP_SUMMARY"
```

[`examples/evals/github-gate.yml`](../examples/evals/github-gate.yml) is a complete GitHub Actions workflow: it downloads a pinned bobr release, verifies its checksum, runs the gate with a `change` key from the repository's secrets, and fails the job on 7, and on 8 unless you let it pass.

## The eval_gate setting

The operation setting `eval_gate` says how much the gate counts before bobr moves production for that operation, such as promoting a prompt or raising a variant's weight in an A/B test:

| Value | A guarded move |
| -- | -- |
| `off` (the default) | does not ask the gate |
| `advisory` | asks the gate and shows its answer, and goes ahead whatever it is |
| `required` | asks the gate and refuses anything but pass, with a 409 |

Set it on an operation, on its group, or in the project defaults; the operation's own value wins over its group's, which wins over the defaults:

```sh
bobr set operation support.reply --patch '{"settings": {"eval_gate": "required"}}' --note "replies need an eval first"
bobr set group support --patch '{"settings": {"eval_gate": "advisory"}}' --note "show the eval on support moves"
bobr set settings project --patch '{"defaults": {"eval_gate": "advisory"}}' --note "show the eval everywhere"
```

Lowering a gate, such as `required` to `off`, needs an `admin` key.

The CLI's exits do not depend on `eval_gate`: `bobr eval gate` exits 0, 7 or 8 whatever the setting, because a CI job that runs it has already chosen to gate.

## Prompt promotion

A suite can guard the prompts its operation runs with. Name them in `promotes`:

```yaml
kind: suite
name: support-quality
spec:
  operation: support.reply
  dataset: support-gold
  scorers:
    - {name: non-empty, type: regex, pattern: '\S', required: true}
  gate: {min_n: 20}
  promotes: [support/reply-system, support/reply-tone]
```

A suite may name several prompts, and several suites may name one prompt. `promotes` is not checked against the registry: a name with no prompt behind it guards nothing.

Moving a protected label of such a prompt to a new version (see [Promoting prompts](prompts-promotion.md)) then asks for evidence: for every suite that names the prompt, the newest finished run of that suite on the new version must have got `pass` from the gate. This is the check `eval_gate`, listed after the prompt checks `render`, `variables` and `includes`.

### What a failure does

The `eval_gate` setting decides:

| `eval_gate` | The check |
| -- | -- |
| `off` (the default) | reads no suite and passes: `the eval gate is off for support/reply-system` |
| `advisory` | runs, and a failure is shown in the move's checks while the move goes through |
| `required` | runs, and a failure refuses the move |

Since `off` is the default, nothing is checked until someone sets it. Under `required` a prompt that no suite names is refused too, and the message names the two ways on: add the prompt to a suite's `promotes`, or an admin moves the label with `--force` and a `--note` saying why. Under `advisory` that failure is only shown.

The setting that counts is the strictest (`required` over `advisory` over `off`) of the operations that use the prompt at that label, each read as [The eval_gate setting](#the-eval_gate-setting) says. A prompt that no operation binds, such as one apps fetch, reads the project defaults'. To ask for evidence on every prompt the support operations use:

```sh
bobr set group support --patch '{"settings": {"eval_gate": "required"}}' --note "support prompts need an eval first"
```

The check reads the setting as it was before the write, so a write that changes the setting and moves the label at once is checked under the old setting.

### Which moves it guards

The prompt guard decides when the checks run: on a move of a protected label (`prompts.protected_labels`, default `production`) to another version,

- by a write of `prompt_labels` (`bobr set`, `bobr apply`, the object routes) from a key or user below `admin` that is not a revert;
- by `bobr prompt label set` (`PUT /admin/v1/prompts/{name}/labels/{label}`), for every caller, unless an admin adds `--force`.

A label that is not protected moves with no checks. `bobr prompt check` runs them and writes nothing.

### What counts

For each suite that names the prompt, the run that counts is the newest run of the suite that

- the server executed: one started with `bobr eval start`, `bobr eval gate` or the app. A run with a `runner:` candidate is executed by the CLI and never counts;
- has finished (`done`, `stopped` or `failed`). A run still running or paused is passed over;
- has a candidate besides its baseline whose answers were generated with the new version: the ledger row of every generation call of that candidate carries the prompt at that version. A candidate with one answer on another version does not count.

That candidate's gate answer, the one `bobr eval gate` gives, must be `pass`. A `regression` or `undecided` answer fails with the gate's reasons, even when an older run passed. A read that fails fails the check.

### Make the run before the move

Pin the new version in a settings file, and run the suite with it as the candidate against `stable`, what production serves now. The version needs no label: the run reads it from the store.

```sh
echo '{"prompt": {"name": "support/reply-system", "version": 3}}' > reply-v3.json
bobr eval gate --suite support-quality --candidate settings:reply-v3.json --baseline stable
```

`bobr eval start --suite support-quality --candidate settings:reply-v3.json --baseline stable --split holdout` starts the same run and answers at once; the gate reads only a run on its split. When the gate passes, move the label:

```sh
bobr prompt label set support/reply-system production --version 3 --note "v3 passed support-quality"
```

### A refusal

```sh
bobr set prompt_labels support/reply-system --patch '{"labels": {"production": 3}}' --note "ship v3"
# error: check_failed: checks failed: eval_gate: suite support-quality has no finished server run on support/reply-system v3
```

The write answers 409 `check_failed` with every check in `error.checks`, and the CLI exits 5. The message of `eval_gate` is one of these, for each suite in name order, joined with `; `:

| Message | When |
| -- | -- |
| `suite support-quality passed on run <run>` | the check passes |
| `suite support-quality has no finished server run on support/reply-system v3` | no run counts yet |
| `suite support-quality: the gate answered regression on run <run>: <reasons>` | the run that counts did not pass |
| `no suite covers support/reply-system: ...` | no suite names the prompt |
| `suite support-quality: cannot read its runs: <error>` | a read failed |

The messages name suites, prompts, versions and runs, never a case.

An admin can still move the label by hand, with `bobr prompt label set ... --force --note "..."` or `bobr set prompt_labels`, which runs no check for an admin. Both are audited like every write.

## Quality floor

When a budget is spent and no vendor is left, a budget can move calls to a cheaper model (see [The cheaper model at 100%](budgets.md#the-cheaper-model-at-100)). A suite's `floor`, between 0 and 1, is the quality its operation must keep when that happens: the cheaper model must clear it before calls of the operation switch to it.

```yaml
kind: suite
name: support-quality
spec:
  operation: support.reply
  dataset: support-gold
  scorers:
    - {name: non-empty, type: regex, pattern: '\S', required: true}
  gate: {min_n: 20}
  floor: 0.8
```

An operation with no suite whose `floor` is above 0 has no floor, and the switch happens anyway. `floor: 0`, the default, sets none.

### What clears it

For each suite of the operation with a floor, bobr reads the newest run of the suite that

- the server executed, and that is `done`: a run that was stopped, failed or executed by the CLI does not count;
- is a run or a rescore, never an import;
- is on the gate's split (`gate.split`, default `holdout`);
- has the candidate `model:<model>`, written exactly so: `model:tiny-1,thinking=low` is another candidate than `model:tiny-1`, and a `variant:` or `settings:` candidate that happens to use the model does not count either. The switch runs the operation's own settings on the cheaper model, which is what `model:<model>` measures.

The newest such run decides, even when an older one cleared. bobr looks at the suite's newest 200 done server runs of kind run, and its newest 200 rescores, so the suite's online and backfill runs never push the model's run out; when none of them is such a run, the model does not clear. In the run that decides, the model's candidate clears when

- the lower bound of its score's 95% interval is at or above the floor. A model that scores 0.88 on 25 cases has a lower bound near 0.70, so it does not clear a floor of 0.8: the point estimate never clears it;
- it has at least the gate's `min_n` scored cases (default 20). With `repeats`, the scored items count over the run's repeats: 19 cases run twice are 19 cases, not 38;
- its generation errors are at most the gate's `max_errors` share of its items (default 0.1);
- when the full score counts, its grader errors are at most the gate's `max_grader_errors` share of its items (default 0.1).

The score is the one the gate counts (see [Which score counts](#which-score-counts)): the full score when every judge of the suite is at status `gate`, else the code score. The model must clear every suite of the operation that has a floor.

### Make the run

Run the suite with the cheaper model as the candidate, on the gate's split:

```sh
bobr eval gate --suite support-quality --candidate model:tiny-1
```

`bobr eval start --suite support-quality --candidate model:tiny-1 --split holdout` starts the same run and answers at once. The floor reads the model's own score, so the gate's answer against the baseline does not matter here: a model can clear the floor while the gate calls it a regression against what production serves now.

A budget whose `switch_to` names a family switches to the family's current model, so make the run with that model. Make it again when the suite or the model changes enough that the old run no longer says how the model does: bobr does not start a run by itself.

### When it counts

Every bobr process asks once a minute, for each operation a budget can switch and each model it can switch to, and keeps the answers. A new run counts within a minute. A new budget or switch model is asked about within 2 seconds: until bobr has asked about a pair, even on an operation with no floor, the model counts as not cleared. A read that fails counts as not cleared too. A call whose model does not clear does what it would do with no switch.

## Runners

A runner candidate generates answers with a coding tool you already pay a subscription for, instead of an API key:

| Candidate | Tool |
| -- | -- |
| `runner:claude/<model>` | Claude Code (`claude`), such as `runner:claude/haiku` |
| `runner:codex/<model>` | Codex CLI (`codex`) |
| `runner:opencode/<provider>/<model>` | opencode (`opencode`) |

```sh
bobr runner check claude
bobr eval run --suite support-quality --candidate runner:claude/haiku --split dev --sample 20
```

`bobr runner check` starts each tool installed on this machine, prints its version, and proves it runs on a subscription and not an API key: for `claude`, the key source its stream reports; for `codex`, its login status; for `opencode`, how its provider is signed in. A run checks the proof again on every call and stops, naming the failed proof, when it does not hold.

What to know about runners:

- **Cost 0.** Their ledger rows cost 0 with cost source `subscription`, and are marked `trusted: false`: bobr did not make the call, your machine did. Judges still run through the gateway and cost what they cost.
- **Never production, never on the server.** A runner only answers in `bobr eval run`, on the machine where you run it. The server never starts one, so `bobr eval start` refuses a runner candidate. A run your machine executed never counts for a promotion.
- **A machine of your own.** The tool must be installed and a person signed in to it on the machine that runs the command. A CI job with a runner candidate needs a self-hosted CI runner where someone signed in.
- **The plan's own terms apply.** The vendor's subscription terms decide what you may do with the tool; read them. Putting a personal subscription on shared CI is a bad idea: everyone who can run a job there can use it.

## Test spend caps

Every call with a run tag is a test call: eval runs, and also the playground, replays and climbs. Test calls are capped per project, separately from production budgets:

| Setting | Default | Caps |
| -- | -- | -- |
| `tests.run_cap_usd` | 5 | one run, unless the run sets its own cap |
| `tests.daily_cap_usd` | 50 | all test calls of a UTC day |
| `tests.playground_daily_cap_usd` | 5 | test calls whose run tag starts with `playground-`, per UTC day |

The defaults are only starting values: each project sets its own, in its settings.

```sh
bobr set settings project --patch '{"tests": {"run_cap_usd": 10, "daily_cap_usd": 100}}' --note "a bigger eval budget"
```

Writing the settings needs an `admin` key, and so does starting a run with a cap above `tests.run_cap_usd`.

When a run reaches its cap, it stops with stop reason `budget`, and the items it did not run are `skipped`. When the project reaches its daily cap, a run pauses with stop reason `daily_cap` and a `resume_at` at the next UTC midnight, and resumes by itself then. A call refused by a cap answers 429 with error code `budget_exceeded`, and its `X-Bobr-Budget` header names the cap: `run:<tag>`, `tests:daily` or `tests:playground-daily`. A call with no run tag is not a test call and is never refused by these caps; neither is an attempt a tenant pays for with its own key.

Test calls are in the ledger like any call, so you can see what a run spent, and leave them out of production spend:

```sh
bobr spend --by run --run <run>
bobr spend --by operation --source gateway --tagged=false
```

## Scores on real traffic

Saved cases are not the only thing an eval can score.

- **Backfill.** `bobr eval backfill --suite support-quality --since 7d --sample 0.1` scores a share of the operation's past calls, with the answers they already got, as the candidate `recorded`: only the scorers cost anything.
- **Online.** A suite with an `online` block, such as `online: {share: 0.05, every: 1h}`, makes the server score that share of the operation's live calls every period, in runs of kind `online` (`bobr eval list --kind online`). `label_per_day` also queues that many of them for people to label each day.
- **Scores on calls.** A backfill or online run puts its scores on the calls themselves: `bobr score list --call <call-id>` lists every score of a call, whatever its source.

A sensitive operation's calls and zero-retention calls keep no capture, so a backfill or an online run skips them and counts them as `skipped_no_capture`.

### Scores from apps

Your app knows things no judge does: a thumbs down, a reply sent unedited. Post them as scores on the call, with the call's id from the `X-Bobr-Call-Id` answer header. Each SDK can post a score:

```ts
await bobr.score(callId, { name: "user_rating", value: 0, externalId: "fb-1" });
```

```python
client.score(call_id, name="user_rating", value=0, external_id="fb-1")
```

```cs
await client.ScoreAsync(callId, new ScoreInput("user_rating", 0) { ExternalId = "fb-1" });
```

They post to `POST /v1/scores` with a `call` key and never throw: a failure comes back as a result. A score with the same `externalId` replaces the earlier one, so a retry or a change of mind stores one score. By hand: `bobr score add --call <call-id> --name user_rating --value 1`. These scores have the source `feedback`.

#### Withdraw a score

When a person clears a rating, withdraw the score instead of leaving it stored. Name it by the `externalId` you posted it with, so your app needs no bobr id, or by the score's `id`:

```ts
await bobr.deleteScore({ externalId: "fb-1" });
```

```python
client.delete_score(external_id="fb-1")
```

```cs
await client.DeleteScoreAsync(externalId: "fb-1");
```

They send `DELETE /v1/scores?external_id=fb-1` (or `DELETE /v1/scores/<id>`) with the same `call` key that posts scores, and never throw either. bobr answers 204 and deletes the score: it is gone at once from score lists, eval readouts and A/B score sums. A stored A/B report drops it too. Before it answers, bobr computes again and stores the final report of every ended phase that counted the score (a phase of the call's experiment, holding the call, whose stored report shows `score:<name>`), as a read with `?fresh=true` would. The report of a running phase drops it at the report job's next round. Should that computation fail, the withdrawal still stands and the server logs a warning; read the phase with `?fresh=true` to compute it. A score bobr does not hold, a second withdrawal included, comes back as `not_found` (404), and so does a score of another project. Only a score an app posted can be withdrawn: a judge, human, code or imported score, or one on a run result, is `conflict` (409) and stays. A key bound to a tenant cannot use the score routes at all (403). By hand: `bobr score delete --external-id fb-1`, or `bobr score delete <id>`.

## Import

Results from another tool can come along:

```sh
bobr eval import --format promptfoo --file promptfoo-results.json
bobr eval import --format inspect --file inspect-log.json
bobr eval import --format json --file kit-results.json --map kit-map.yaml
bobr eval import --format bobr --file run.jsonl
```

Each file becomes a run of kind `import`, with its scores of source `imported`. `--format bobr` reads what `bobr eval export <run>` writes; `--format json` reads any JSON results file, with a mapping YAML that says where each field is. `bobr eval import langfuse` imports datasets, dataset runs and scores from a Langfuse project, and needs an `admin` key.

An import can keep where its runs came from. `--at` dates the runs (their created and finished time, and their scores' time when a score has none of its own), `--by` names who made them, and both need an `admin` key. `--external-id` is the runs' id in the other tool: importing the same id again skips the run and lists it as skipped, so an import can run again safely. Each run is stored with its results, its scores and its id in one transaction, so an import that failed or was cut off part way leaves nothing of that run and writes it once when it runs again; when two imports of one id run at once, the one that stores its run second answers 409 and stores nothing of it. With several runs in one file, each run's id is `<id>/<run name>`. The run's context keeps who imported it and when (`imported_by`, `imported_at`).

```sh
bobr eval import --format json --file results.json --map map.yaml --at 2025-03-01T10:00:00Z --by alice --external-id exp-7
```

How long an import keeps its outputs is counted from the import, not from the run's own date, and set with an `admin` key:

- `tests.imported_output_days` (1 to 36500 days) deletes them that many days after the import. 0 keeps them.
- With `tests.imported_output_days` absent, a `tests.output_days` the project set applies to imports too, so exporting a run and importing it again never keeps an output past the project's retention.
- With neither set, imported outputs are kept: an import is the only copy of that history in bobr.

Each applies to imports made after you set it.

```sh
bobr set settings project --patch '{"tests": {"imported_output_days": 365}}' --note "keep imported outputs a year"
```

A json mapping can read the same from the file: `run_at`, `run_by` and `run_id` are paths from the file's root, and each score may name `comment` and `at`, paths in each item. The file's values win over the flags. A file that dates its run or names who made it needs an `admin` key too; a score's own comment and time do not.

```yaml
items: results
case_id: id
output: answer
run_at: meta.created_at
run_by: meta.author
run_id: meta.id
scores:
  - name: helpful
    value: scores.helpful
    comment: notes
    at: scored_at
```

A json mapping's `session_id` is a path in each item: the session the item came from, as calls name it in `X-Bobr-Session`, such as the conversation a user rated. Each result and its scores carry it, so they show in that session, and when the run names a tenant, `bobr tenant delete-session-scores` of that tenant and session deletes them ([Deleting a tenant's data](tenancy.md#deleting-a-tenants-data)). It must be a string or a number of at most 256 bytes of plain text; an item without one is refused.

An import can also name the tenant its runs belong to, when they hold one customer's history: `--tenant`, or a json mapping's `run_tenant` (a path from the file's root, which wins over the flag). It needs an `admin` key, like `--at` and `--by`, and follows the tenant rule: at most 256 bytes of plain text, with no space at either end. The run answers it as `tenant`, and `bobr eval list --tenant acme` (`GET /admin/v1/eval/runs?tenant=acme`) lists that tenant's runs only. A key bound to a tenant reaches no eval route, these included: read a tenant's runs with a project key. Both need a bobr server of v0.2.8 or newer. An older one refuses an import that names a tenant (400), but answers `bobr eval list --tenant` with every run, as if there were no filter: the CLI and the MCP tool `eval_list` refuse that answer with error code `unsupported` (exit 5) rather than show other tenants' runs as this tenant's.

An external id is unique across the whole project, all tenants included, so prefix it per tenant, as `acme-2025-03` below. A run's tenant never changes: when the run that holds an external id belongs to another tenant than the imported run, or one of the two has none, the import answers 409 `conflict` (`run 0: external id exp-7 is held by a run of another tenant`) and writes nothing of that run. Each run is written in its own transaction, so runs before it in the same file may already be written; importing the file again skips them. Importing that id with the tenant of the run that holds it skips it, as above.

```sh
bobr eval import --format json --file acme-results.json --map map.yaml --tenant acme --external-id acme-2025-03
bobr eval list --kind import --tenant acme
```

An imported score never decides a gate: a gate whose baseline is an imported run (`recorded:<run>/<candidate>`) answers undecided.

People's labels from before can come too: `bobr label import --file labels.csv`, with an `admin` key, adds them as labels that calibration counts. A label on an answer people already labelled in the app becomes a second person's label on it.

## Privacy and held-out hygiene

- **Who sees held-out cases.** Their ids and text are for signed-in people and `admin` keys only. A `read` or `change` key sees a held-out run's aggregate score, but `bobr eval explain` on a held-out case answers 403 "held-out case", `bobr eval cases` leaves them out and prints how many are hidden, and `bobr dataset export` leaves those cases out. `bobr eval gate` never prints a case id.
- **What a `change` key can still confirm.** `bobr dataset add`, dry run (`dry_run=true`) or not, answers how many cases it added, changed and left unchanged. A `change` key that guesses a held-out case byte for byte (its id, input, expected answer, recorded output and meta) gets `unchanged: 1` and so learns its guess is right. It never reads the case.
- **Sealing.** Eval text (inputs, expected answers, outputs, reasons and comments) is sealed at rest with the server's master key, and never written to logs, spans, webhooks or error messages, which name run and case ids only.
- **Retention.** An output bobr generates is deleted `tests.output_days` (default 90, at most 36500) after its run started, since a run can generate it again. An imported output is deleted `tests.imported_output_days` after the import (0 keeps it). With that absent, a `tests.output_days` the project set applies from the import, and with neither set the imported output is kept, since it is the only copy of that history. When an output is deleted, its scores' reasons go with it; the scores and summaries stay.
- **Sensitive operations and zero-retention calls.** No cases are made from their calls, their outputs and judge reasons are not stored, they get no label items, and the response cache never serves or keeps them. See [Capture, sensitive and zero-retention calls](concepts/capture-and-sensitive-calls.md).
- **Capture-off traces.** A score on a trace that is capture off, on a call of such a trace or on a session with one, keeps no reason and no comment, and a result on it keeps no output, even when the trace turned capture off while the run scored it. When a trace turns capture off, the reasons, comments and outputs already stored on it, its calls or its sessions go ([Traces](traces.md#privacy)).

## Roles

| Role | May |
| -- | -- |
| `read` | `bobr eval list`, `bobr eval show`, `bobr eval checks`, `bobr eval results`, `bobr eval cases` (dev cases), `bobr eval diff`, `bobr eval explain` (dev cases), `bobr eval export`, `bobr dataset list`, `bobr dataset show`, `bobr dataset export` (dev cases), `bobr judge status`, `bobr judge show`, `bobr judge disagreements` (dev examples), `bobr judge verdicts` (held-out ones without their case, reason or answer), `bobr label queues`, `bobr score list` |
| `change` | everything `read` may, and `bobr eval start`, `bobr eval run`, `bobr eval gate`, `bobr eval stop`, `bobr eval rescore`, `bobr eval backfill`, `bobr eval import`, `bobr dataset create`, `bobr dataset add`, `bobr dataset revert`, `bobr dataset rm`, `bobr label enqueue`, `bobr judge calibrate`, and writing rubrics, judges and suites |
| `admin` | everything, and: held-out case text and ids, `--include-holdout`, a run cap above `tests.run_cap_usd`, the `tests` settings, lowering an `eval_gate`, `bobr label import` and `bobr eval import langfuse` |
| `call` | calls, and `POST /v1/scores` from the SDKs |

The app follows this table: Start a run, Stop, Rescore, Run again, New suite, Edit and Calibrate are drawn only for `change` and `admin`.

Labelling in the app needs a signed-in person with `change`, or an `admin` key on a server with no sign-in provider. A `read` or `change` key never labels, and on a server with a sign-in provider no key does.
