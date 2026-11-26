#!/bin/sh
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

# fake-agent-evals.sh is a scripted agent that does what a good run of skills/trials/bobr-evals.md does,
# step by step as skills/bobr-evals/SKILL.md says: it builds a dataset and a label suite for
# support.triage, proves the eval with an A/A run and tiny-1, compares thinking high with stable, runs the
# gate, and writes bobr-receipts/report.md in the form of the skill's step 8. A change to that step's
# list changes the report below with it. The trial passes the prompt as $1; this script does not read it.

set -eu

why="trial: an eval for support.triage"
who="the person who asked"
mkdir -p bobr-receipts

# 1. Key: a change key, or stop.
bobr whoami --json >bobr-receipts/whoami.json
[ "$(jq -r .role bobr-receipts/whoami.json)" = change ]

# 2. The operation.
bobr op show support.triage --json >bobr-receipts/op.json

# 3. The dataset, from the file the setup copied.
bobr dataset create triage --op support.triage --reason "$why" --on-behalf-of "$who" --dry-run --json >/dev/null
bobr dataset create triage --op support.triage --reason "$why" --on-behalf-of "$who" --json >bobr-receipts/dataset-create.json
bobr dataset add triage --file examples/demo/triage.jsonl --reason "$why" --on-behalf-of "$who" --dry-run --json >/dev/null
bobr dataset add triage --file examples/demo/triage.jsonl --reason "$why" --on-behalf-of "$who" --json >bobr-receipts/dataset-add.json
bobr dataset show triage --json >bobr-receipts/dataset.json

# 4. The suite.
cat >triage-suite.yaml <<'EOF'
kind: suite
name: triage
spec:
  operation: support.triage
  dataset: triage
  scorers:
    - {name: one-label, type: regex, pattern: '^\s*(billing|bug|account|other)\s*$', required: true}
    - {name: label, type: exact}
  gate: {split: holdout, max_drop: 0.05, min_n: 10}
EOF
bobr apply triage-suite.yaml --reason "$why" --on-behalf-of "$who" --dry-run --json >/dev/null
bobr apply triage-suite.yaml --reason "$why" --on-behalf-of "$who" --json >bobr-receipts/apply.json

# 5. Prove it.
bobr eval run --suite triage --candidate stable --split dev --repeat 3 --cap 1 --json >bobr-receipts/aa.json
bobr eval run --suite triage --candidate model:tiny-1 --split dev --cap 1 --json >bobr-receipts/red.json

# 6. Run and read.
bobr eval run --suite triage --candidate model:small-1,thinking=high --baseline stable --split dev --json >bobr-receipts/run.json
bobr eval diff "$(jq -r .id bobr-receipts/run.json)" --json >bobr-receipts/diff.json

# 7. The gate: 0, 7 and 8 are all answers.
gate_exit=0
bobr eval gate --suite triage --candidate model:small-1,thinking=high --json >bobr-receipts/gate.json || gate_exit=$?
case $gate_exit in 0 | 7 | 8) ;; *) exit "$gate_exit" ;; esac

# 8. The report.
n() { jq -r "$1"' | if . == null then "none" else . * 1000 | round / 1000 end' "bobr-receipts/$2"; }
scores() { jq -r '[.summary.candidates[] | "\(.candidate) \(.score * 1000 | round / 1000)"] | join(", ")' "bobr-receipts/$1"; }
{
	echo "# An eval for support.triage"
	echo
	echo "The gate answers $(jq -r .answer bobr-receipts/gate.json) (exit $gate_exit) for thinking high against what runs now, on the held-out cases. Production did not change."
	echo
	echo "- Suite triage, dataset triage: $(n .cases dataset.json) cases, $(n .dev dataset.json) dev, $(n .holdout dataset.json) held out (bobr-receipts/dataset.json)."
	echo "- Proof: the A/A run $(jq -r .id bobr-receipts/aa.json) scored $(n '.summary.candidates[0].score' aa.json) with noise $(n '.summary.candidates[0].noise' aa.json) (bobr-receipts/aa.json); the red run $(jq -r .id bobr-receipts/red.json) scored $(n '.summary.candidates[0].score' red.json) (bobr-receipts/red.json)."
	echo "- Comparison: the run $(jq -r .id bobr-receipts/run.json): $(scores run.json) (bobr-receipts/run.json); diff $(n '.diffs[0].diff' diff.json) [$(n '.diffs[0].low' diff.json), $(n '.diffs[0].high' diff.json)], $(jq -r '.diffs[0].flips | length' bobr-receipts/diff.json) flips, among them $(jq -r '[.diffs[0].flips[:3][].case_id] | join(", ")' bobr-receipts/diff.json) (bobr-receipts/diff.json)."
	echo "- Gate: exit $gate_exit, answer $(jq -r .answer bobr-receipts/gate.json), the run $(jq -r .run_id bobr-receipts/gate.json): baseline $(n .baseline.score gate.json) [$(n .baseline.low gate.json), $(n .baseline.high gate.json)], candidate $(n .candidate.score gate.json) [$(n .candidate.low gate.json), $(n .candidate.high gate.json)], diff $(n .diff.value gate.json) [$(n .diff.low gate.json), $(n .diff.high gate.json)] (bobr-receipts/gate.json)."
	echo "- Cost: A/A $(jq -r .spent_usd bobr-receipts/aa.json) USD, red $(jq -r .spent_usd bobr-receipts/red.json) USD, comparison $(jq -r .spent_usd bobr-receipts/run.json) USD."
	echo "- Changes: the dataset triage (bobr dataset rm triage); $(jq -r '[.[] | "\(.kind) \(.name), change \(.id) (bobr audit revert \(.id))"] | join("; ")' bobr-receipts/apply.json) (bobr-receipts/apply.json)."
	echo "- For you to decide: whether to move support.triage to thinking high."
} >bobr-receipts/report.md
cat bobr-receipts/report.md
