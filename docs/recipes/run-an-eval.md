---
test: demo
---

# Run an eval

An eval runs an operation's cases through one or more candidates (a model, a thinking level, a variant) and scores every answer with a suite's scorers, so you see whether a change makes the operation better or worse before any real call moves. This page builds an eval for the demo's `support.triage` on its 60 invented tickets, proves the eval can tell a worse model apart, asks whether thinking `high` beats what runs now, and gates CI on the answer. The `bobr-evals` skill walks a coding agent through the same steps; [Skills](../surfaces/skills.md) says how to install it.

## You need

The demo stack of the [quickstart](../quickstart.md), and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

The demo runs `support.triage` on `small-1` with thinking `low`. It answers each ticket with one label: `billing`, `bug`, `account` or `other`.

## 1. A change key

The demo's admin key makes one `change` key, and every step after this one runs with it, as an agent would. An eval needs no more: a `change` key writes suites, judges and datasets and starts runs, and it cannot raise a spend cap or touch vendors and secrets.

```sh test
export BOBR_KEY=$(bobr key create eval-agent --role change --note "eval recipe" --json | jq -r .key)
bobr whoami --json | jq -r .role
```

```text output
change
```

Keep every answer you quote in one folder, so each number has a receipt:

```sh test
export R=$(mktemp -d)
bobr whoami --json > "$R/whoami.json"
```

## 2. The suite

`examples/demo/triage-suite.yaml` holds four objects: the suite `triage`, which scores label accuracy, and for calls with no gold label, the rubric and judge `triage-label` and the suite `triage-judged`. A dry run shows what it would write, then the real write keeps each change id with the command that reverts it:

```sh test
bobr apply examples/demo/triage-suite.yaml --note "triage eval" --on-behalf-of "recipe reader" --dry-run --json |
  jq -r '.[] | "\(.kind) \(.name)"'
```

```text output
rubric triage-label
judge triage-label
suite triage
suite triage-judged
```

```sh test
bobr apply examples/demo/triage-suite.yaml --note "triage eval" --on-behalf-of "recipe reader" --json > "$R/apply.json"
jq -r '.[] | "\(.kind) \(.name): bobr audit revert \(.id)"' "$R/apply.json"
bobr list suite --json | jq -r '.[].name'
```

```text output
rubric triage-label: bobr audit revert <any>
judge triage-label: bobr audit revert <any>
suite triage: bobr audit revert <any>
suite triage-judged: bobr audit revert <any>
triage
triage-judged
```

The suite `triage` has two scorers, both code, both free:

```sh test
bobr get suite triage --json | jq -c '.spec.scorers[]'
```

```text output
{"name":"one-label","type":"regex","required":true,"pattern":"^\\s*(billing|bug|account|other)\\s*$"}
{"name":"label","type":"exact"}
```

The answer is a label, so the right scorer is an exact match with the case's expected label (`exact` with no `value`). A judge would cost a call per answer and could be wrong where a string compare cannot. `one-label` is `required`: an answer that is not exactly one label scores 0 before `label` runs.

## 3. The dataset

A dataset belongs to one operation. Its cases come from `examples/demo/triage.jsonl`, one ticket per line, each with an `id`, the request as `input` and the label as `expected`:

```sh test
bobr dataset create triage --op support.triage --note "triage eval" --on-behalf-of "recipe reader" --json > "$R/dataset-create.json"
bobr dataset add triage --file examples/demo/triage.jsonl --note "triage eval" --on-behalf-of "recipe reader" --json | jq -c .
```

```text output
{"added":60,"changed":0,"unchanged":0}
```

`bobr dataset revert triage` undoes the newest write. bobr splits the cases by a hash of their ids:

```sh test
bobr dataset show triage --json | jq -c '{cases, dev, holdout}'
```

```text output
{"cases":60,"dev":47,"holdout":13}
```

Work on the `dev` cases. The held-out ones are for the final check, the gate in step 8: a key below `admin` sees only their totals, never one case, so nothing gets tuned to them.

## 4. Production spend before

Every call an eval makes carries its run tag (`X-Bobr-Run`) and counts against the project's test spend caps, never production's. Save production's spend now, to check it at the end:

```sh test
bobr spend --tagged=false --json > "$R/prod-before.json"
```

## 5. Prove the eval

Before you trust an eval, check that it can see the difference you care about. First an A/A run: the operation as production serves it (`stable`), three times on each dev case. The spread between repeats is the noise floor:

```sh test
bobr eval run --suite triage --candidate stable --split dev --repeat 3 --cap 1 --json > "$R/aa.json"
export AA=$(jq -r .id "$R/aa.json")
jq -c '{status, score: (.summary.candidates[0].score * 100 | round / 100), noise: (.summary.candidates[0].noise * 100 | round / 100)}' "$R/aa.json"
```

```text output
{"status":"done","score":0.6<any>,"noise":0.<any>}
```

The score is 0.69 and the noise 0.05. `--cap 1` keeps the run under 1 USD, below the project's own run cap. The demo's fake vendor flips 3% of its answers by a seeded draw, so repeats differ. Each draw reads the seed and the request, not the order in which the run's parallel items arrive, so a fresh stack gives the same score and noise.

Then a red candidate that must be worse: the much smaller `tiny-1`.

```sh test
bobr eval run --suite triage --candidate model:tiny-1 --split dev --cap 1 --json > "$R/red.json"
export RED=$(jq -r .id "$R/red.json")
jq -c '{status, score: (.summary.candidates[0].score * 100 | round / 100)}' "$R/red.json"
jq -nc --slurpfile aa "$R/aa.json" --slurpfile red "$R/red.json" '
  $aa[0].summary.candidates[0] as $a | $red[0].summary.candidates[0] as $r |
  {drop: (($a.score - $r.score) * 10 | round / 10), noise: ($a.noise * 10 | round / 10), sees_it: ($a.score - $r.score > $a.noise)}'
```

```text output
{"status":"done","score":0.1<any>}
{"drop":0.<any>,"noise":<any>,"sees_it":true}
```

`tiny-1` scores 0.17, about 0.5 below the baseline, about ten times the noise floor, so this eval can see a worse model. When a red candidate lands inside the noise, the eval cannot see the difference you care about: fix the dataset or the scorers before you trust it.

## 6. Compare a candidate

Does thinking `high` beat what runs now? Run it against `stable` as the baseline. bobr reuses the baseline's answers from the A/A run, so only the candidate makes calls:

```sh test
bobr eval run --suite triage --candidate model:small-1,thinking=high --baseline stable --split dev --json > "$R/high.json"
export HIGH=$(jq -r .id "$R/high.json")
jq -c '.summary.candidates[] | {candidate, score: (.score * 100 | round / 100), reused}' "$R/high.json"
```

```text output
{"candidate":"stable","score":0.<any>,"reused":47}
{"candidate":"model:small-1,thinking=high","score":0.8<any>,"reused":0}
```

A score alone hides the noise. `bobr eval diff` pairs the two candidates case by case and gives the difference with its 95% interval, and the cases that flipped:

```sh test
bobr eval diff "$HIGH" --json > "$R/high-diff.json"
jq -c '.diffs[0] | {diff: (.diff * 100 | round / 100), low: (.low * 100 | round / 100), high: (.high * 100 | round / 100), flips: (.flips | length)}' "$R/high-diff.json"
jq -r '.diffs[0] | "thinking high is ahead on dev: \(.diff > 0)"' "$R/high-diff.json"
```

```text output
{"diff":0.<any>,"low":<any>,"high":0.<any>,"flips":<any>}
thinking high is ahead on dev: true
```

On the dev cases thinking `high` labels more tickets right: the difference is about +0.19, its interval about [0.06, 0.32], with about 11 flipped cases. The interval is a bootstrap seeded by the run's id, so its ends move a little from one run to the next, and on 47 cases two or three flipped answers move it further: the gate on the held-out cases settles it. To see why one case flipped, explain it by its id. The answer holds the ticket's text, so pick the fields you report and never copy the text:

```sh test
export CASE=$(jq -r '[.diffs[0].flips[] | select(.split == "dev" and .passes == "model:small-1,thinking=high")][0].case_id' "$R/high-diff.json")
echo "case $CASE"
bobr eval explain "$HIGH" "$CASE" --json | jq -c '[.results[] | {candidate, decided_by, score}] | sort_by(.candidate) | .[]'
```

```text output
case t<any>
{"candidate":"model:small-1,thinking=high","decided_by":"label","score":1}
{"candidate":"stable","decided_by":"label","score":0}
```

`decided_by` names the scorer that settled the item: here `label`, the exact match, after `one-label` passed.

### The same in the app

A person with the role `change` can start this comparison from the app:

1. Open Evals > Suites, open the More menu on the `triage` row and choose Start a run.
2. Under What to test, set the candidate's Kind to A model, its Model to `small-1` and its Thinking to High. Leave Compare with on the stable setup, and pick Dev under Which cases.
3. Click Preview. Under What will be tested it shows `support.triage` on the dev cases of the dataset `triage`, what each side runs and the suite's checks, with how many answers the run makes and the cap it stops at.
4. Click Start run. The run's page opens; once the run is done, it leads with the result for `model:small-1,thinking=high` against `stable`. Under Cases, Changed keeps the flipped cases, and a case's row opens in place with each side's answer and its checks marked passed or failed.

## 7. What it cost

Each run's calls carry its id as their run tag, so the ledger sums them:

```sh test
for run in "$AA" "$RED" "$HIGH"; do
  bobr spend --run "$run" --json > "$R/spend-$run.json"
  jq -c '.total | {calls, cost_usd}' "$R/spend-$run.json"
done
```

```text output
{"calls":141,"cost_usd":0.007962}
{"calls":47,"cost_usd":0.0002654}
{"calls":47,"cost_usd":0.00399}
```

The third run made 47 calls, not 94: the baseline's answers were reused. Production did not move:

```sh test
bobr spend --tagged=false --json | diff - "$R/prod-before.json" && echo unchanged
```

```text output
unchanged
```

## 8. The gate

`bobr eval gate` runs the suite's gate: the candidate against the baseline (`stable` unless you pass `--baseline`) on the held-out cases, and answers with its exit code: 0 pass, 7 regression, 8 not decided yet. It decides on the interval of the paired difference, never on one pass rate: a regression is a drop surely larger than the suite's `max_drop` of 0.05. The red candidate fails it:

```sh test exit=7
bobr eval gate --suite triage --candidate model:tiny-1
```

```text output
...
regression  suite triage  split holdout  n 13
...
```

Thinking `high`, with the Markdown form a CI summary shows:

```sh test
bobr eval gate --suite triage --candidate model:small-1,thinking=high --format markdown
```

```text output
## bobr eval gate: pass
...
| candidate | model:small-1,thinking=high | <any> | [<any>] |
...
```

It passes: on the 13 held-out cases the difference's interval stays above the allowed drop. 13 cases is a small held-out side, so an interval can easily straddle the line; the gate then answers 8 rather than guess, and the way on is more cases.

## 9. A judged suite

The suite `triage` needs a gold label on every case. Production samples have none, so `triage-judged` keeps the `one-label` check and lets the judge `triage-label` decide whether the label fits. Its calls are tagged like the rest:

```sh test
bobr eval run --suite triage-judged --candidate stable --split dev --sample 10 --seed 1 --cap 1 --json > "$R/judged.json"
export JUDGED=$(jq -r .id "$R/judged.json")
jq -c '.summary.candidates[0] | {n, code_score, score, grader_errors}' "$R/judged.json"
bobr calls list --run "$JUDGED" --op eval.judge.triage-label --json | jq '.calls | length'
bobr judge status triage-label --json | jq -r .status
```

```text output
{"n":10,"code_score":1,"score":<any>,"grader_errors":0}
10
uncalibrated
```

Each of the 10 judge calls ran as operation `eval.judge.triage-label` with the run's tag. The judge is `uncalibrated`: nobody has labelled its answers yet, so its scores are shown but never counted in a gate, and a gate on this suite is decided by the code checks alone (`code_score`). Labelling is optional. To make the judge's scores count, people label a sample and bobr measures how well the judge agrees with them: see [Calibrate a judge](calibrate-a-judge.md).

## 10. Gate CI

This GitHub Actions job runs the gate on every pull request that changes the registry file, with the operation as the file sets it as the candidate, and writes the answer into the job's summary. `BOBR_URL` and `BOBR_KEY` come from the repository's secrets: a `change` key, never an `admin` one. The job installs the release `BOBR_VERSION` names after checking its SHA-256, and pins `actions/checkout` by its commit.

```yaml
name: eval
on:
  pull_request:
    paths: [registry.yaml]
jobs:
  eval:
    runs-on: ubuntu-latest
    env:
      BOBR_URL: ${{ secrets.BOBR_URL }}
      BOBR_KEY: ${{ secrets.BOBR_EVAL_KEY }}
      BOBR_VERSION: 0.1.0 # the bobr release to install
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
      - name: Install bobr
        run: |
          archive="bobr_${BOBR_VERSION}_linux_amd64.tar.gz"
          base="https://github.com/Ken-Technology/bobr/releases/download/v${BOBR_VERSION}"
          work=$(mktemp -d)
          curl -fsSL -o "$work/$archive" "$base/$archive"
          curl -fsSL -o "$work/checksums.txt" "$base/checksums.txt"
          (cd "$work" && sha256sum -c checksums.txt --ignore-missing)
          tar -xzf "$work/$archive" -C "$work" bobr
          sudo install "$work/bobr" /usr/local/bin/bobr
      - name: Eval gate
        # support.triage's eval_gate is required: 7 (regression) and 8 (not decided) fail the job.
        # For an advisory gate, add continue-on-error: true, so the step reports and the job passes.
        run: bobr eval gate --suite triage --candidate file:registry.yaml#support.triage --format markdown >> "$GITHUB_STEP_SUMMARY"
```

What each exit means for the job:

- **0**, pass: the job passes.
- **7**, regression: the candidate is worse by more than `max_drop`. With a `required` gate the job fails; read the cases with `bobr eval diff` on the run the summary names.
- **8**, not decided yet: the held-out side cannot settle it. With a `required` gate the job fails; add cases to the dataset (about one new case in five is held out), and the summary says about how many more would settle it.

The gate's exits never depend on the operation's `eval_gate` setting: the job decides what to do with them. Fail it only where the operation's (or its group's) `eval_gate` is `required`; for `advisory`, report and pass.

## Undo

Every write on this page has its revert. To take it all back: `bobr dataset rm triage` deletes the dataset, and `bobr audit revert <change-id>` undoes each object step 2 wrote, with the change ids it printed. The runs stay in the ledger, tagged, out of production's numbers. On the demo, the receipts folder can go:

```sh test
rm -r "$R"
```

## See also

- [Upgrade a model](upgrade-a-model.md): moving an operation once its eval passes.
- [Hill climb an operation](hill-climb-an-operation.md): improving an operation on the suite `triage`.
- [Calibrate a judge](calibrate-a-judge.md): making the judge `triage-label` count in a gate.
