---
test: demo
---

# Calibrate a judge

A judge is a model that scores what no code check can see, and like any model it can be wrong. Calibration measures how often a judge agrees with people who labelled the same outputs, on labels nobody tuned the judge on, and only a judge whose agreement clears its rubric's bar counts in an eval gate. This page takes the demo's judge `triage-label` from `uncalibrated` to `gate` and shows the gate start counting its scores; the `bobr-judge-calibration` skill walks a coding agent through the same steps, and [Skills](../surfaces/skills.md) says how to install it.

## You need

The demo stack of the [quickstart](../quickstart.md), and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Keys and the eval

The demo's admin key plays two parts on this page. It makes a `change` key for the agent, which runs every step but one, and in step 4 it stands for the person who labels. A `change` key can calibrate a judge, but it cannot label or import labels: labels come only from people.

```sh test
export ADMIN_KEY=$BOBR_KEY
export BOBR_KEY=$(BOBR_KEY=$ADMIN_KEY bobr key create calibration-agent --role change --note "calibration recipe" --json | jq -r .key)
bobr whoami --json | jq -r .role
```

```text output
change
```

The eval objects and the dataset, loaded as [Run an eval](run-an-eval.md) loads them. Every output goes into one folder, so each number has a receipt:

```sh test
export R=$(mktemp -d)
bobr apply examples/demo/triage-suite.yaml --note "calibration recipe" --on-behalf-of "recipe reader" --json > "$R/apply.json"
jq -r '.[] | "\(.kind) \(.name): bobr audit revert \(.id)"' "$R/apply.json"
bobr dataset create triage --op support.triage --note "calibration recipe" --on-behalf-of "recipe reader" --json > "$R/dataset-create.json"
bobr dataset add triage --file examples/demo/triage.jsonl --note "calibration recipe" --on-behalf-of "recipe reader" --json | jq -c .
```

```text output
rubric triage-label: bobr audit revert <any>
judge triage-label: bobr audit revert <any>
suite triage: bobr audit revert <any>
suite triage-judged: bobr audit revert <any>
{"added":60,"changed":0,"unchanged":0}
```

## 2. The judge and its bar

```sh test
bobr get judge triage-label --json > "$R/judge.json"
bobr get rubric triage-label --json > "$R/rubric.json"
jq -c '.spec | {rubric, kind, model}' "$R/judge.json"
jq -c '.spec.criteria[] | {name, question, choices: [.choices[].key]}' "$R/rubric.json"
jq -c '.spec.calibration' "$R/rubric.json"
bobr judge status triage-label --json > "$R/status-before.json"
jq -r .status "$R/status-before.json"
```

```text output
{"rubric":"triage-label","kind":"classify","model":"judge-1"}
{"name":"correct","question":"Is this label the right one for the ticket?","choices":["yes","no"]}
{"min_labels":20,"min_kappa":0.6}
uncalibrated
```

The judge `triage-label` asks `judge-1` one question about each answer: is this label the right one for the ticket? Its rubric sets the bar: for status `gate`, the criterion `correct` needs at least 20 held-out labels and a kappa lower bound of at least 0.6. bobr holds out about half of a rubric's labels, by a hash of the case or call each one came from, so the bar needs about 40 labels in all. The judge is `uncalibrated`: nobody has measured it yet.

## 3. The gate before

The suite `triage-judged` checks that an answer is one label (a code check), then lets the judge say whether that label fits. Does thinking `high` hold up on it?

```sh test
bobr eval gate --suite triage-judged --candidate model:small-1,thinking=high --json > "$R/gate-before.json"
```

```sh test
jq -r '"\(.answer) on \(.n) held-out cases", .reasons[]' "$R/gate-before.json"
```

```text output
pass on 13 held-out cases
decided on the code checks
judge triage-label v1 is uncalibrated: its scores are shown, not counted
diff 0.000 [0.000, 0.000] on 13 cases, max_drop 0.050
```

The gate exits 0, but only the code check decided it: every answer on both sides is one label. The judge scored every answer too, and the gate shows those scores without counting them.

## 4. The labels: a person's step

This step is a person's, never an agent's. In real use, an agent puts outputs in the rubric's label queue (`bobr label enqueue`, step 8), and people label them in the app under Evals > Label queues, blind: the judge's choice shows only after they submit. Or an admin imports the labels a team already has, with `bobr label import`. Labelling is optional: with no labels the judge stays advisory, and the gate goes on without its scores.

`examples/demo/triage-labels.csv` stands for a person's labels. For each of the 60 tickets it holds the label `small-1` at thinking `low` gave (`output`) and whether that label is right (`correct`: `yes` or `no`). It was made once from a demo run of the suite `triage` with candidate `stable`: `yes` where the exact match passed. Its columns are the ones label import reads: `subject` (a case id), `dataset` (the dataset that holds that case, whose input the label copies), `rubric`, `labeler`, one column per criterion, and `output`.

The agent's `change` key cannot import it:

```sh test exit=5
bobr label import --file examples/demo/triage-labels.csv --json > "$R/import-agent.json"
```

```sh test
jq -r .error.code "$R/import-agent.json"
```

```text output
forbidden
```

The admin key, standing in for the person, imports it, for this one block:

```sh test
BOBR_KEY=$ADMIN_KEY bobr label import --file examples/demo/triage-labels.csv --json > "$R/import.json"
jq -c '{labels, examples}' "$R/import.json"
```

```text output
{"labels":60,"examples":60}
```

Each label copies the ticket and the labelled answer, sealed, into the rubric's dataset `labels.triage-label`. Back on the agent's key:

```sh test
bobr label queues --json > "$R/queues.json"
jq -c .queues "$R/queues.json"
bobr dataset show labels.triage-label --json > "$R/labels.json"
jq -c '{cases, dev, holdout}' "$R/labels.json"
```

```text output
[]
{"cases":60,"dev":28,"holdout":32}
```

No queue waits: the import brought its outputs with it. 32 of the 60 labels are held out, more than the bar's 20.

## 5. Calibrate

`bobr judge calibrate` runs the judge over every labelled example and compares its choices with the people's, on the held-out labels only:

```sh test
bobr judge calibrate triage-label --json > "$R/calibration.json"
jq -c '.calibration.metrics.criteria[] | {criterion, held_out, kappa: (.kappa * 100 | round / 100), accuracy: (.accuracy * 100 | round / 100)}' "$R/calibration.json"
jq -c '.calibration.metrics.criteria[] | {low: (.kappa_lower * 100 | round / 100), high: (.kappa_upper * 100 | round / 100), clears_the_bar: (.kappa_lower >= 0.6)}' "$R/calibration.json"
jq -c '.calibration.metrics.criteria[] | {choices, confusion}' "$R/calibration.json"
jq -c '.calibration.metrics.criteria[] | {precision: (.precision | map_values(. * 100 | round / 100)), recall: (.recall | map_values(. * 100 | round / 100))}' "$R/calibration.json"
jq -c '.calibration.metrics.bias | {length_corr_diff: (.length_corr_diff * 100 | round / 100), same_family, flip_rate}' "$R/calibration.json"
jq -c '.calibration.metrics.dev' "$R/calibration.json"
jq -r .status "$R/calibration.json"
```

```text output
{"criterion":"correct","held_out":32,"kappa":0.93,"accuracy":0.97}
{"low":<any>,"high":1,"clears_the_bar":true}
{"choices":["yes","no"],"confusion":[[21,0],[1,10]]}
{"precision":{"no":1,"yes":0.95},"recall":{"no":0.91,"yes":1}}
{"length_corr_diff":0.05,"same_family":null,"flip_rate":null}
{"pairs":28,"disagreements":0,"grader_errors":0}
gate
```

Line by line:

- **Held-out labels and kappa.** 32 held-out labels on the criterion `correct`. Cohen's kappa is the agreement beyond what chance gives: 1 is full agreement, 0 is no better than chance. Accuracy is the plain share of agreement, which looks high whenever one choice is common.
- **The interval.** A 95% bootstrap interval around kappa, here about [0.75, 1]. Its lower bound, not the point, decides the status: with 32 labels, one more disagreement would move the point a little and the lower bound a lot. The resamples are drawn from the calibration's own id, so the lower bound moves by a few hundredths from one calibration to the next.
- **The confusion matrix.** Rows are the people's choice, columns the judge's, both in the order of `choices`: 21 answers both call right, 10 both call wrong, and 1 the person marked wrong while the judge called it right. Precision and recall per choice read the same matrix: every answer the judge called wrong was wrong (precision of `no` is 1), and it caught 10 of the 11 wrong ones (recall of `no` is 0.91).
- **The bias checks.** `length_corr_diff` is how much more the judge's score follows the answer's length than the people's does; 0.05 is small, and above 0.2 the app flags it. `same_family` compares the judge model's family with the model that wrote the answers; it is `null` here because the imported labels name cases, not calls. `flip_rate` is for pairwise judges only.
- **Dev labels.** On the 28 dev labels the judge and the person never disagree. Dev labels are for tuning the rubric's question; only held-out labels count.
- **The status.** `gate`: every criterion has at least 20 held-out labels and a kappa lower bound of at least 0.6.

## 6. The status

```sh test
bobr judge status triage-label --json > "$R/status-after.json"
jq -r .status "$R/status-after.json"
bobr audit list --kind judge_status --json > "$R/judge-status-changes.json"
jq -c '.changes[] | {name, version, before: .before.status, after: .after.status, actor, actor_kind}' "$R/judge-status-changes.json"
```

```text output
gate
{"name":"triage-label","version":1,"before":"uncalibrated","after":"gate","actor":"evals","actor_kind":"system"}
```

The status belongs to version 1 of the judge, on the current version of `judge-1` and the rubric's current choices. bobr wrote the change row itself, with actor kind `system`: no key set the status.

### The same in the app

Steps 5 and 6 work from the app too, for a person with the role `change`:

1. Open Evals > Judges and click `triage-label`. Before step 5 its page leads with Not trusted yet: it has not been calibrated.
2. The import brought 32 held-out labels, more than the bar's 20, so the page says it has the held-out labels it needs, and the next step it offers is Calibrate. With fewer than 20, Label answers would come first: it opens the rubric's label queue, where people label answers without seeing the judge's choice.
3. Click Calibrate. It asks first, with the 60 labelled answers the judge runs on and about 60 judge calls; confirm, and the page follows the calibration until it ends.
4. The page now leads with Trusted: its scores count. Where it disagreed with people has the one held-out answer where the person and the judge differ: listed for a person signed in with single sign-on or with an `admin` key, and only counted as left out for a `read` or `change` key. The numbers shows the kappa with its interval against the bar, and the confusion matrix of step 5.

## 7. The gate again

The same gate as in step 3:

```sh test
bobr eval gate --suite triage-judged --candidate model:small-1,thinking=high --json > "$R/gate-after.json"
```

```sh test
jq -r '"\(.answer) on \(.n) held-out cases", .reasons[]' "$R/gate-after.json"
jq -c '{candidate: (.candidate.score * 100 | round / 100), baseline: (.baseline.score * 100 | round / 100)}' "$R/gate-after.json"
```

```text output
pass on 13 held-out cases
diff 0.000 [0.000, 0.000] on 13 cases, max_drop 0.050
{"candidate":0.69,"baseline":0.69}
```

It exits 0 again, and this time the judge's scores decided it: "decided on the code checks" is gone. Both sides score the same because the demo's `judge-1` was built to match `small-1` at `low`, and it answers by the ticket alone. That is the limit of any calibration: it measures the judge on the outputs people labelled. Before a judge decides for another candidate, label a sample of that candidate's outputs too.

## 8. When the status is advisory

A calibration that leaves the judge `advisory` says why in its `reason`: too few held-out labels, or a criterion whose kappa lower bound is under the bar. Until that changes, a gate goes on without the judge's scores.

Too few labels: queue more outputs for people to label, from a recent eval run or from captured calls, and tell them the queue is there. Whether they label is their choice:

```sh
bobr label enqueue --rubric triage-label --from-run <run> --json
bobr label enqueue --rubric triage-label --from-calls --op support.triage --since 7d --n 50 --json
bobr label queues --json
```

A lower bound under the bar: read where the judge and the people disagree on the dev labels, never the held-out ones. The calibration's run id is `.calibration.run_id` in its answer:

```sh
bobr eval results <run> --split dev --json
bobr eval explain <run> <case> --json
```

When the rubric's question or choices are unclear, write a clearer version and apply it. A new rubric or judge version changes what every suite using the judge measures, so it waits for the person's yes, and it starts `uncalibrated`. Then calibrate again:

```sh
bobr apply <file> --note "<why>" --on-behalf-of "<issue or person>" --dry-run --json
bobr apply <file> --note "<why>" --on-behalf-of "<issue or person>" --json
bobr judge calibrate triage-label --json
```

A judge at `gate` also drops back to `advisory` by itself: when its model changes what it answers (such as a new vendor model id or thinking level for `judge-1`, but not new limits or a new price), when the rubric's choice keys change, or when the weekly drift check fails. Each drop is a `judge_status` change row of actor kind `system`, in `bobr audit list --kind judge_status`.

## Undo

The labels stay: they are the person's work, and the next calibration of any judge on this rubric reuses them. Every other write on this page has its revert: `bobr audit revert <change-id>` for each object step 1 wrote, and `bobr dataset rm triage`. On the demo, the receipts folder can go:

```sh test
rm -r "$R"
```

## See also

- [Run an eval](run-an-eval.md): the suites, the dataset and the gate this page uses.
- [Evals](../evals.md#judges-and-calibration): rubrics, judges, labelling, the bar, demotion and drift, and which score a gate counts.
- [Skills](../surfaces/skills.md): installing `bobr-judge-calibration` and the other skills.
