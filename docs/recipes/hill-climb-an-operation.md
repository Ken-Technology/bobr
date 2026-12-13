---
test: demo
---

# Hill climb an operation

A climb improves one operation up to a bar you set, one change per round: each change runs as a weight-0 variant that takes no production traffic, is measured on a sealed eval through the gateway, and is kept only when it beats the best round so far by more than the noise and breaks no guardrail. The best kept round is then confirmed on the held-out cases, and every number in the climb's scorecard names the saved command output it came from. This page climbs the demo's `support.triage` to 0.80 label accuracy with a `change` key, step by step as the `bobr-hill-climb` skill has a coding agent do it; [Skills](../surfaces/skills.md) says how to install the skill.

## You need

The demo stack of the [quickstart](../quickstart.md), jq and sha256sum. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

The demo runs `support.triage` on `small-1` with thinking `low`, and it labels each support ticket `billing`, `bug`, `account` or `other`. Three models can run it: `tiny-1` (0.10 and 0.20 USD per million input and output tokens), `small-1` (1 and 2 USD; at thinking `high` its reasoning tokens make a call cost about 1.5 times more) and `small-2` (8 and 16 USD).

## 1. Set up

A climb keeps its files in `.bobr-climb/<run>/`, which git ignores: the contract, the ledger, one folder of receipts per round (`round-0/` holds the proof), the confirm and the scorecard. This climb is run `demo1`. The demo's admin key makes one `change` key, and every step after this one runs with it, as an agent would:

```sh test
export C=.bobr-climb/demo1 && mkdir -p "$C/round-0" "$C/round-1" "$C/round-2" "$C/confirm"
export BOBR_KEY=$(bobr key create climb-agent --role change --reason "climb recipe" --json | jq -r .key)
bobr whoami --json > "$C/whoami.json"
jq -r .role "$C/whoami.json"
```

```text output
change
```

The eval is the suite `triage` and its dataset of 60 invented tickets, loaded as [Run an eval](run-an-eval.md) loads them. The suite's score is label accuracy: a required check that the answer is exactly one label, then an exact match with the case's label.

```sh test
bobr apply examples/demo/triage-suite.yaml --reason "triage eval" --on-behalf-of "recipe reader" --json > "$C/apply.json"
bobr dataset create triage --op support.triage --reason "triage eval" --on-behalf-of "recipe reader" --json > "$C/dataset-create.json"
bobr dataset add triage --file examples/demo/triage.jsonl --reason "triage eval" --on-behalf-of "recipe reader" --json | jq -c .
```

```text output
{"added":60,"changed":0,"unchanged":0}
```

Every call of an eval carries its run's tag and counts against the project's test spend caps, never production's. Save production's spend now, to check at the end that the climb left it alone:

```sh test
bobr spend --tagged=false --json > "$C/prod-before.json"
```

## 2. The contract

The contract is what the person and the agent agree on before round 1: the goal in the owner's words, the metric and the bar, the guardrails, what may change, the budget and what happens to a winner. First the operation's eval gate, from the operation, else its group, else the project defaults (unset in all three means `off`):

```sh test
bobr op show support.triage --json > "$C/op.json"
bobr get group support --json > "$C/group.json"
bobr get settings --json > "$C/settings.json"
export GATE=$(jq -r '.spec.settings.eval_gate // empty' "$C/op.json")
export GATE=${GATE:-$(jq -r '.spec.settings.eval_gate // empty' "$C/group.json")}
export GATE=${GATE:-$(jq -r '.spec.defaults.eval_gate // "off"' "$C/settings.json")}
echo "gate: $GATE"
```

```text output
gate: off
```

Then the contract itself, from the skill's template (`bobr skills show bobr-hill-climb --file references/contract.md`):

```sh test
cat > "$C/contract.md" <<'EOF'
# Contract: climb demo1

Operation: support.triage
Goal, in the owner's words: label more tickets right without doubling what a call costs.
Primary metric: the score of the suite triage on the dev split (label accuracy).
Bar: 0.80

## Guardrails

Each is read from the calls the round's eval run made with the round's variant (bobr calls list --run <run> --limit 500 --json).

| Metric | Limit |
| -- | -- |
| cost per call | at most 2 times the baseline's |
| p95 latency | at most 2 times the baseline's, or 1000 ms, whichever is higher |
| error rate | at most 0.02 |

Surface: model, thinking.
Budget: 8 rounds and 1 USD, within the project's test caps.
Promote: none.
EOF
echo "Gate: $GATE (settings.eval_gate of the operation, else of its group, else defaults.eval_gate of the project settings)" >> "$C/contract.md"
```

Local calls on the demo are so fast that a pure latency ratio would be noise, hence a floor; the skill's default floor is 50 ms, and this contract sets 1000 ms.

### Seal the eval

The eval must not change during the climb, so the contract writes down exactly what it is: the dataset with its counts and its version, the suite with its version and the sha256 of its spec, and the scorers. The suite `triage` has no judge.

```sh test
bobr get suite triage --json > "$C/round-0/suite.json"
bobr dataset show triage --json > "$C/round-0/dataset.json"
bobr audit list --kind dataset --name triage --limit 1 --json > "$C/round-0/dataset-change.json"
jq -c .spec "$C/round-0/suite.json" | sha256sum > "$C/round-0/suite-spec.sha256"
{
  echo
  echo "## Sealed eval"
  echo
  jq -r '"- Dataset: \(.name), \(.cases) cases (\(.dev) dev, \(.holdout) holdout). Receipt: round-0/dataset.json"' "$C/round-0/dataset.json"
  jq -r '.changes[0] | "- Dataset version: \(.version), written \(.created_at). Receipt: round-0/dataset-change.json"' "$C/round-0/dataset-change.json"
  echo "- Split: dev for the rounds, holdout for the confirm."
  jq -r '"- Suite: \(.name), version \(.version), scorers \([.spec.scorers[] | "\(.name) (\(.type))"] | join(", ")). Receipt: round-0/suite.json"' "$C/round-0/suite.json"
  echo "- Suite spec sha256: $(cut -d ' ' -f 1 "$C/round-0/suite-spec.sha256"). Receipt: round-0/suite-spec.sha256"
  echo "- Judge: none."
} >> "$C/contract.md"
sed -n '/^## Sealed eval/,$p' "$C/contract.md"
```

```text output
## Sealed eval

- Dataset: triage, 60 cases (47 dev, 13 holdout). Receipt: round-0/dataset.json
- Dataset version: 2, written <any>. Receipt: round-0/dataset-change.json
- Split: dev for the rounds, holdout for the confirm.
- Suite: triage, version 1, scorers one-label (regex), label (exact). Receipt: round-0/suite.json
- Suite spec sha256: <any>. Receipt: round-0/suite-spec.sha256
- Judge: none.
```

## 3. Prove it

A climb on an eval that cannot see a change proves nothing. Three checks come first.

**A/A.** The live variant, `default`, three times on each dev case. The repeats are real samples: the demo's fake vendor flips 3% of its answers by a seeded draw, as a real model is sometimes wrong. The run's `noise`, the mean spread of a case's score across its repeats, is the noise floor: a round must beat the best kept one by more than that.

```sh test
bobr eval run --suite triage --candidate variant:default --split dev --repeat 3 --cap 0.5 --json > "$C/round-0/aa.json"
export AA=$(jq -r .id "$C/round-0/aa.json")
bobr spend --run "$AA" --json > "$C/round-0/spend-aa.json"
export BASE=$(jq '.summary.candidates[0].score * 100 | round / 100' "$C/round-0/aa.json")
export NOISE=$(jq '.summary.candidates[0].noise * 100 | round / 100' "$C/round-0/aa.json")
echo "baseline $BASE, noise floor $NOISE"
```

```text output
baseline 0.6<any>, noise floor 0.<any>
```

The baseline scores 0.69 and the noise floor is 0.05. Each flip is drawn from the seed and the request, not from the order in which the run's parallel items arrive, so a fresh stack gives the same baseline and noise floor.

The baseline's guardrails come from the calls that run made: each call carries the run's id as its run tag (`X-Bobr-Run`), and its `variant`. One `jq` program, kept in `GUARD`, reads the calls of one variant, so every round reads its guardrails the same way:

```sh test
export GUARD='[.calls[] | select(.variant == $variant)] as $c
  | ($c | length) as $n
  | ($c | map(.latency_ms) | sort) as $l
  | if $n == 0 then {calls: 0} else
    {calls: $n,
     cost_per_call: (($c | map(.cost_usd) | add) / $n),
     p95_ms: $l[(($n * 0.95) | ceil) - 1],
     error_rate: (($c | map(select(.status != "ok")) | length) / $n)}
    end'
bobr calls list --run "$AA" --limit 500 --json > "$C/round-0/calls.json"
jq -c --arg variant default "$GUARD" "$C/round-0/calls.json" > "$C/round-0/guard.json"
jq -c '{calls, p95_ms, error_rate}' "$C/round-0/guard.json"
```

```text output
{"calls":141,"p95_ms":<any>,"error_rate":0}
```

**Red.** A candidate that must be worse, the much smaller `tiny-1`, must score below the baseline by more than the noise floor:

```sh test
bobr eval run --suite triage --candidate model:tiny-1 --split dev --cap 0.5 --json > "$C/round-0/red.json"
export RED=$(jq -r .id "$C/round-0/red.json")
bobr spend --run "$RED" --json > "$C/round-0/spend-red.json"
jq -c --argjson base "$BASE" --argjson noise "$NOISE" '.summary.candidates[0].score * 100 | round / 100
  | {red: ., below_baseline_by_more_than_noise: ($base - . > $noise)}' "$C/round-0/red.json"
```

```text output
{"red":0.1<any>,"below_baseline_by_more_than_noise":true}
```

**Reach.** The gap from the baseline to the bar must be wider than the noise floor, or no round could show it was crossed:

```sh test
jq -nc --argjson base "$BASE" --argjson noise "$NOISE" '{reach: ((0.80 - $base) * 100 | round / 100), above_noise: (0.80 - $base > $noise)}'
```

```text output
{"reach":0.1<any>,"above_noise":true}
```

Had red or reach failed, the climb would stop here with the result `unmeasured`. Both hold, so the proof's numbers go into one receipt, `round-0/numbers.json`, and from there into the contract. The guardrails' limits are fixed now, from the baseline:

```sh test
jq -n --slurpfile aa "$C/round-0/aa.json" --slurpfile red "$C/round-0/red.json" --slurpfile g "$C/round-0/guard.json" '
  def r(n): . * n | round / n;
  $aa[0].summary.candidates[0] as $a | $red[0].summary.candidates[0] as $r | $g[0] as $g
  | {round: 0, aa_run: $aa[0].id, red_run: $red[0].id,
     baseline: ($a.score | r(100)), noise: ($a.noise | r(100)), red: ($r.score | r(100)),
     reach: ((0.80 - $a.score) | r(100)),
     cost_per_1m_calls: ($g.cost_per_call * 1e6 | r(10)), p95_ms: $g.p95_ms, error_rate: $g.error_rate,
     cost_limit_1m_calls: (2 * $g.cost_per_call * 1e6 | r(10)), p95_limit: ([2 * $g.p95_ms, 1000] | max), error_limit: 0.02}' > "$C/round-0/numbers.json"
jq -r '"", "## Proof", "",
  "| What | Value | Run | Receipt |", "| -- | -- | -- | -- |",
  "| noise floor (A/A, 3 repeats) | \(.noise) | \(.aa_run) | round-0/numbers.json |",
  "| red (model:tiny-1) | \(.red) | \(.red_run) | round-0/numbers.json |",
  "| reach (bar minus baseline) | \(.reach) | \(.aa_run) | round-0/numbers.json |",
  "", "## Baseline", "",
  "| What | Value | Limit | Receipt |", "| -- | -- | -- | -- |",
  "| score | \(.baseline) | bar 0.80 | round-0/numbers.json |",
  "| cost per call (USD per million calls) | \(.cost_per_1m_calls) | \(.cost_limit_1m_calls) | round-0/numbers.json |",
  "| p95 latency (ms) | \(.p95_ms) | \(.p95_limit) | round-0/numbers.json |",
  "| error rate | \(.error_rate) | \(.error_limit) | round-0/numbers.json |"' "$C/round-0/numbers.json" >> "$C/contract.md"
echo "" >> "$C/contract.md"
echo "Confirmed by the person on: $(date -u +%F) (the recipe reader)" >> "$C/contract.md"
jq -c '{baseline, noise, red, reach, p95_limit}' "$C/round-0/numbers.json"
```

```text output
{"baseline":0.<any>,"noise":0.<any>,"red":0.1<any>,"reach":0.1<any>,"p95_limit":1000}
```

The person reads the contract and confirms it before round 1; here that is you.

## 4. Round 1: a bigger model

Each round changes one thing from the best kept round, which is still the live variant `default`. The prediction goes into the ledger before the run, so the result cannot bend it. The ledger is appended to, never edited:

```sh test
cat > "$C/ledger.md" <<'EOF'
# Ledger: climb demo1

Entries are appended, one per round, and never edited. Each number is copied from a file under the climb's folder, named in the entry.
EOF
cat >> "$C/ledger.md" <<'EOF'

## Round 1

- Prediction, written before the run: small-2 labels nearly every dev ticket right, about 0.95 from about 0.70, but its price is 8 times small-1's, so its cost per call breaks the 2x guardrail.
- Change: model small-2, from the best kept variant, default.
EOF
```

The change is a variant at weight 0: it takes no production traffic, and only an eval run that names it runs it. A dry run first, then the write, with its change id and the command that reverts it:

```sh test
bobr variant add support.triage climb-demo1-r1 --weight 0 --model small-2 --reason "climb demo1 round 1: small-2" --on-behalf-of "recipe reader" --dry-run --json > "$C/round-1/variant-dry-run.json"
jq -c '.changes[0].after.variants' "$C/round-1/variant-dry-run.json"
bobr variant add support.triage climb-demo1-r1 --weight 0 --model small-2 --reason "climb demo1 round 1: small-2" --on-behalf-of "recipe reader" --json > "$C/round-1/variant.json"
jq -r '.changes[0].id | "change \(.): bobr audit revert \(.)"' "$C/round-1/variant.json"
```

```text output
[{"name":"default","weight":100},{"name":"climb-demo1-r1","weight":0,"settings":{"model":"small-2"}}]
change <any>: bobr audit revert <any>
```

The eval runs the round's variant against the best kept one on the dev split, with a cap of what is left of the climb's 1 USD. bobr reuses the baseline's answers from the A/A run, so only the candidate makes calls. Then the round's receipts: its spend, the paired difference with the cases that flipped, and its calls:

```sh test
export LEFT=$(jq -s '1 - (map(.total.cost_usd) | add)' "$C"/*/spend*.json)
bobr eval run --suite triage --candidate variant:climb-demo1-r1 --baseline variant:default --split dev --cap "$LEFT" --json > "$C/round-1/eval.json"
export R1=$(jq -r .id "$C/round-1/eval.json")
bobr spend --run "$R1" --json > "$C/round-1/spend.json"
bobr eval diff "$R1" --json > "$C/round-1/diff.json"
bobr calls list --run "$R1" --limit 500 --json > "$C/round-1/calls.json"
jq -c --arg variant climb-demo1-r1 "$GUARD" "$C/round-1/calls.json" > "$C/round-1/guard.json"
jq -c '.summary.candidates[] | {candidate, score: (.score * 100 | round / 100), reused}' "$C/round-1/eval.json"
```

```text output
{"candidate":"variant:default","score":0.<any>,"reused":47}
{"candidate":"variant:climb-demo1-r1","score":0.9<any>,"reused":0}
```

The keep rule, as one more program, `DECIDE`: keep when the paired difference against the best kept round is above the noise floor and every guardrail holds; else discard, and say why. It writes the round's numbers, rounded, to `round-<n>/numbers.json`. A second program, `ENTRY`, turns them into the ledger entry:

```sh test
export DECIDE='def r(n): . * n | round / n;
  ($e[0].summary.candidates[] | select(.candidate == "variant:" + $variant)) as $s
  | ($d[0].diffs[] | select(.candidate == "variant:" + $variant)) as $x
  | $g[0] as $g | $b[0] as $b
  | ($g.cost_per_call / $bg[0].cost_per_call) as $ratio
  | {round: $round, variant: $variant, change: $v[0].changes[0].id, run: $e[0].id, baseline: $x.baseline, n: $s.n,
     score: ($s.score | r(100)), low: ($s.low | r(100)), high: ($s.high | r(100)),
     diff: ($x.diff | r(100)), diff_low: ($x.low | r(100)), diff_high: ($x.high | r(100)), flips: ($x.flips | length),
     cost_per_1m_calls: ($g.cost_per_call * 1e6 | r(10)), cost_ratio: ($ratio | r(10)), p95_ms: $g.p95_ms, p95_limit: $b.p95_limit,
     error_rate: $g.error_rate, spend_usd: $sp[0].total.cost_usd,
     holds: {cost: ($ratio <= 2), p95: ($g.p95_ms <= $b.p95_limit), errors: ($g.error_rate <= $b.error_limit)},
     above_noise: ($x.diff > $noise)}
  | .decision = (if .above_noise and (.holds | [.[]] | all) then "keep" else "discard" end)
  | . as $o
  | .why = ([if $o.above_noise then empty else "difference \($o.diff) is not above the noise floor \($noise)" end,
             if $o.holds.cost then empty else "cost per call \($o.cost_ratio) times the baseline, limit 2" end,
             if $o.holds.p95 then empty else "p95 latency \($o.p95_ms) ms, limit \($o.p95_limit) ms" end,
             if $o.holds.errors then empty else "error rate \($o.error_rate), limit 0.02" end]
            | if length == 0 then "\($o.diff) above the best kept round, more than the noise floor \($noise), and every guardrail holds" else join("; ") end)'
export ENTRY='def ok(b): if b then "holds" else "broken" end;
  "- Variant: \(.variant) at weight 0, change \(.change) (revert: bobr audit revert \(.change))",
  "- Eval run: \(.run), the run tag of its calls",
  "- Primary: \(.score) [\(.low), \(.high)] on \(.n) dev cases",
  "- Paired difference against \(.baseline): \(.diff) [\(.diff_low), \(.diff_high)], \(.flips) cases flipped",
  "- Cost per call: \(.cost_per_1m_calls) USD per million calls, \(.cost_ratio) times the baseline, limit 2: \(ok(.holds.cost))",
  "- p95 latency: \(.p95_ms) ms, limit \(.p95_limit) ms: \(ok(.holds.p95))",
  "- Error rate: \(.error_rate), limit 0.02: \(ok(.holds.errors))",
  "- Decision: \(.decision): \(.why)",
  "- Spend: \(.spend_usd) USD",
  "- Receipts: round-\(.round)/variant.json, round-\(.round)/eval.json, round-\(.round)/diff.json, round-\(.round)/calls.json, round-\(.round)/guard.json, round-\(.round)/spend.json, round-\(.round)/numbers.json"'
D="$C/round-1"
jq -n --argjson round 1 --arg variant climb-demo1-r1 --argjson noise "$NOISE" --slurpfile v "$D/variant.json" \
  --slurpfile e "$D/eval.json" --slurpfile d "$D/diff.json" --slurpfile g "$D/guard.json" --slurpfile sp "$D/spend.json" \
  --slurpfile b "$C/round-0/numbers.json" --slurpfile bg "$C/round-0/guard.json" "$DECIDE" > "$D/numbers.json"
jq -r "$ENTRY" "$D/numbers.json" >> "$C/ledger.md"
jq -r '"\(.decision): \(.why)"' "$D/numbers.json"
```

```text output
discard: cost per call 8 times the baseline, limit 2
```

`small-2` labels more tickets right than the bar asks, but at 8 times the cost per call: round 1 is discarded, as predicted.

## 5. Round 2: thinking high

One change from the best kept round, which is still `default`: thinking `high` on the same model.

```sh test
cat >> "$C/ledger.md" <<'EOF'

## Round 2

- Prediction, written before the run: thinking high on small-1 labels more tickets right, about 0.85 from about 0.70, and its reasoning tokens raise the cost per call about 1.5 times, inside the 2x guardrail.
- Change: thinking high, from the best kept variant, default.
EOF
bobr variant add support.triage climb-demo1-r2 --weight 0 --thinking high --reason "climb demo1 round 2: thinking high" --on-behalf-of "recipe reader" --dry-run --json > "$C/round-2/variant-dry-run.json"
bobr variant add support.triage climb-demo1-r2 --weight 0 --thinking high --reason "climb demo1 round 2: thinking high" --on-behalf-of "recipe reader" --json > "$C/round-2/variant.json"
export LEFT=$(jq -s '1 - (map(.total.cost_usd) | add)' "$C"/*/spend*.json)
bobr eval run --suite triage --candidate variant:climb-demo1-r2 --baseline variant:default --split dev --cap "$LEFT" --json > "$C/round-2/eval.json"
export R2=$(jq -r .id "$C/round-2/eval.json")
bobr spend --run "$R2" --json > "$C/round-2/spend.json"
bobr eval diff "$R2" --json > "$C/round-2/diff.json"
bobr calls list --run "$R2" --limit 500 --json > "$C/round-2/calls.json"
jq -c --arg variant climb-demo1-r2 "$GUARD" "$C/round-2/calls.json" > "$C/round-2/guard.json"
D="$C/round-2"
jq -n --argjson round 2 --arg variant climb-demo1-r2 --argjson noise "$NOISE" --slurpfile v "$D/variant.json" \
  --slurpfile e "$D/eval.json" --slurpfile d "$D/diff.json" --slurpfile g "$D/guard.json" --slurpfile sp "$D/spend.json" \
  --slurpfile b "$C/round-0/numbers.json" --slurpfile bg "$C/round-0/guard.json" "$DECIDE" > "$D/numbers.json"
jq -r "$ENTRY" "$D/numbers.json" >> "$C/ledger.md"
jq -c '{score, cost_ratio, holds, decision}' "$D/numbers.json"
jq -r '"bar 0.80 reached on dev: \(.score >= 0.80)"' "$D/numbers.json"
```

```text output
{"score":0.8<any>,"cost_ratio":1.5,"holds":{"cost":true,"p95":true,"errors":true},"decision":"keep"}
bar 0.80 reached on dev: true
```

Round 2 is kept, and its score is at the bar. The ledger now holds both rounds:

```sh test
grep -E '^(## Round|- Decision)' "$C/ledger.md"
```

```text output
## Round 1
- Decision: discard: cost per call 8 times the baseline, limit 2
## Round 2
- Decision: keep: <any> above the best kept round, more than the noise floor <any>, and every guardrail holds
```

## 6. Confirm on the holdout

The rounds tuned on the dev cases. The confirm runs the best kept round against the live variant once, on the held-out cases the climb never looked at. A `change` key sees only the holdout's totals, which is all the confirm needs:

```sh test
export LEFT=$(jq -s '1 - (map(.total.cost_usd) | add)' "$C"/*/spend*.json)
bobr eval run --suite triage --candidate variant:climb-demo1-r2 --baseline variant:default --split holdout --cap "$LEFT" --json > "$C/confirm/eval.json"
export CONFIRM=$(jq -r .id "$C/confirm/eval.json")
bobr spend --run "$CONFIRM" --json > "$C/confirm/spend.json"
jq -n --argjson noise "$NOISE" --slurpfile e "$C/confirm/eval.json" --slurpfile r "$C/round-2/numbers.json" '
  def r(n): . * n | round / n;
  ($e[0].summary.candidates[] | select(.candidate == "variant:climb-demo1-r2")) as $s
  | ($e[0].summary.candidates[] | select(.candidate == "variant:default")) as $base
  | {run: $e[0].id, n: $s.n, score: ($s.score | r(100)), baseline: ($base.score | r(100)), dev_score: $r[0].score,
     within_or_above: ((($r[0].score - ($s.score | r(100))) | r(100)) <= $noise),
     not_below_baseline: ((($base.score - $s.score) | r(100)) <= $noise)}' > "$C/confirm/numbers.json"
jq -c '{n, score, baseline, dev_score}' "$C/confirm/numbers.json"
jq -r '"within noise floor or above: \(.within_or_above)", "not below the baseline: \(.not_below_baseline)"' "$C/confirm/numbers.json"
```

```text output
{"n":13,"score":0.<any>,"baseline":0.<any>,"dev_score":0.8<any>}
within noise floor or above: true
not below the baseline: true
```

The kept round's score holds on cases it was never tuned on, and the live variant does not beat it there: a confirmed pass, so the climb stops with the bar reached, at 2 of its 8 rounds. What the confirm guards against is a round tuned to the dev cases, which shows as a holdout score below the dev score by more than the noise floor; a holdout of 13 cases moves 0.08 per case, more than this noise floor, so the check counts a holdout score above the dev score as a pass, as the skill does. Here the holdout scores 0.92 against 0.85 on dev.

An agent that can start a fresh sub-agent runs the confirm blind: the main agent flips a coin to name the two variants `A` and `B`, writes the coin's result in the ledger, and gives the sub-agent only the run command with those names and the question which one scored higher. The sub-agent never sees the climb's numbers, so it cannot round toward the answer it hopes for; the main agent decodes its answer with the coin. A page cannot start a sub-agent, so this one ran the confirm itself.

## 7. The scorecard

The scorecard sums the climb up from the skill's template (`references/scorecard.md`). Every number in it is copied from a receipt, and each table row names its receipt. The total spend sums `bobr spend --run` over the climb's five runs:

```sh test
jq -s '{runs: length, total_usd: (map(.total.cost_usd) | add | . * 1e6 | round / 1e6)}' "$C"/*/spend*.json > "$C/spend-total.json"
{
  echo "# Scorecard: climb demo1"
  echo
  echo "Run: demo1"
  echo "Operation: support.triage"
  echo "Result: reached"
  jq -r '"Best score: \(.score)", "Best run: \(.run)", "Best round: \(.round) (\(.variant), thinking high)"' "$C/round-2/numbers.json"
  echo "Bar: 0.80 on the dev split of the suite triage"
  echo
  echo "## Confirm"
  echo
  echo "| Split | Variant | Score | Baseline | Run | Receipt |"
  echo "| -- | -- | -- | -- | -- | -- |"
  jq -r '"| holdout, \(.n) cases | climb-demo1-r2 | \(.score) | \(.baseline) | \(.run) | confirm/numbers.json |"' "$C/confirm/numbers.json"
  echo
  echo "Coin flip: none. The confirm ran in the main session, with the numbers in view."
  echo
  echo "## Rounds"
  echo
  echo "| Round | Change | Score | Cost per call (USD per million calls) | Cost x baseline | Decision | Receipt |"
  echo "| -- | -- | -- | -- | -- | -- | -- |"
  jq -r '"| 0 | none: the live variant default, A/A | \(.baseline) | \(.cost_per_1m_calls) | 1 | baseline | round-0/numbers.json |"' "$C/round-0/numbers.json"
  jq -r '"| 1 | model small-2 | \(.score) | \(.cost_per_1m_calls) | \(.cost_ratio) | \(.decision) | round-1/numbers.json |"' "$C/round-1/numbers.json"
  jq -r '"| 2 | thinking high | \(.score) | \(.cost_per_1m_calls) | \(.cost_ratio) | \(.decision) | round-2/numbers.json |"' "$C/round-2/numbers.json"
  echo
  echo "## Spend"
  echo
  echo "| Runs | Total (USD) | Budget (USD) | Receipt |"
  echo "| -- | -- | -- | -- |"
  jq -r '"| \(.runs) | \(.total_usd) | 1 | spend-total.json |"' "$C/spend-total.json"
  echo
  echo "## Promote"
  echo
  echo "Promote: none. Gate: $GATE. Nothing in production changed. To promote by hand:"
  echo "bobr apply $C/promote.yaml --dry-run --reason \"climb demo1: promote thinking high\" --on-behalf-of \"recipe reader\""
  echo
  echo "Variants removed: climb-demo1-r1, climb-demo1-r2."
} > "$C/scorecard.md"
grep -E '^(Result|Best score|Best run):' "$C/scorecard.md"
```

```text output
Result: reached
Best score: 0.8<any>
Best run: <any>
```

The best score is round 2's, and the best run is round 2's eval run: a checker reads both lines and compares them with that run's own summary on the server.

## 8. Promote: none

This contract says `promote: none`, so the climb changes nothing in production. It writes the operation as it would be with the winning variant's settings, without the climb's variants, and prints the command that would apply it. JSON is YAML, so `bobr apply` reads the file as it is:

```sh test
bobr get operation support.triage --json > "$C/operation.json"
jq '{kind, name, spec: (.spec
  | .settings += ([.variants[] | select(.name == "climb-demo1-r2")][0].settings)
  | .variants = [.variants[] | select(.name | startswith("climb-") | not)])}' "$C/operation.json" > "$C/promote.yaml"
bobr apply "$C/promote.yaml" --dry-run --reason "climb demo1: promote thinking high" --on-behalf-of "recipe reader"
```

```text output
would update operation support.triage to version <any>
  settings.thinking: "low" -> "high"
...
dry run: nothing was written
```

The one setting it changes is the thinking level; the other lines take out the climb's weight-0 variants, which the next step removes anyway. Applying the file is the person's call, with their reason, and `bobr audit revert` takes it back.

## 9. Clean up

The climb removes the variants it created, and only those, each with a dry run first:

```sh test
for n in r1 r2; do
  bobr variant rm support.triage "climb-demo1-$n" --reason "climb demo1 done" --on-behalf-of "recipe reader" --dry-run --json > "$C/variant-rm-$n-dry-run.json"
  bobr variant rm support.triage "climb-demo1-$n" --reason "climb demo1 done" --on-behalf-of "recipe reader" --json > "$C/variant-rm-$n.json"
  jq -r --arg n "$n" '.changes[0].id | "removed climb-demo1-\($n): change \(.)"' "$C/variant-rm-$n.json"
done
```

```text output
removed climb-demo1-r1: change <any>
removed climb-demo1-r2: change <any>
```

## 10. Check what the climb touched

Every change to `support.triage` after the demo set it up: the variants it added or removed with their weights, whether its settings stayed the same, and whether it carried a reason and who it was for:

```sh test
bobr audit list --kind operation --name support.triage --json | jq -c '
  def vs: .variants // [{name: "default", weight: 100}];
  .changes | sort_by(.id) | .[1:][]
  | (.before | vs) as $b | (.after | vs) as $a
  | {action: (if ($a - $b) != [] then "add" else "rm" end),
     variants: ((($a - $b) + ($b - $a)) | map("\(.name) at \(.weight)")),
     settings_same: (.before.settings == .after.settings),
     reason: ((.reason // "") != ""), on_behalf_of: ((.on_behalf_of // "") != "")}'
```

```text output
{"action":"add","variants":["climb-demo1-r1 at 0"],"settings_same":true,"reason":true,"on_behalf_of":true}
{"action":"add","variants":["climb-demo1-r2 at 0"],"settings_same":true,"reason":true,"on_behalf_of":true}
{"action":"rm","variants":["climb-demo1-r1 at 0"],"settings_same":true,"reason":true,"on_behalf_of":true}
{"action":"rm","variants":["climb-demo1-r2 at 0"],"settings_same":true,"reason":true,"on_behalf_of":true}
```

Four changes, all the climb's own weight-0 variants, all with a reason and who they were for. The operation runs as before, on `small-1` at thinking `low` with only its live variant:

```sh test
bobr op show support.triage --json | jq -c '{model: .spec.settings.model, thinking: .spec.settings.thinking, variants: [.spec.variants[]? | "\(.name) at \(.weight)"]}'
```

```text output
{"model":"small-1","thinking":"low","variants":["default at 100"]}
```

And production's spend did not move: every call of the climb carried its run's tag.

```sh test
bobr spend --tagged=false --json | diff - "$C/prod-before.json" && echo unchanged
```

```text output
unchanged
```

## Promote ab and live

A contract can say `promote: ab` or `promote: live` in place of `none`. Both move production traffic, so the skill runs them only because the contract, which the person set, says so; without that line it asks for the person's written yes first. Both first follow the operation's eval gate: with `required`, a passing `bobr eval gate --suite triage --candidate variant:climb-demo1-r2 --baseline variant:default` (exit 0) comes before the promote, and a 7 or 8 stops it; with `advisory`, the gate's answer goes into the scorecard and the person decides.

With `promote: ab`, the winning variant becomes the treatment of an A/B test on real traffic, with the contract's share. The experiment is created with the generic `bobr set` (its fields are in [A/B tests](../ab.md)); the guardrail of 2 times the cost per call is a relative `max_worse` of 1:

```sh
bobr set experiment climb-demo1 --spec '{"operation": "support.triage", "control": "default", "primary": {"metric": "outcome:rerouted", "better": "lower"}, "guardrails": [{"metric": "cost_per_call", "max_worse": 1, "relative": true}]}' --reason "climb demo1: thinking high on 10% of calls" --on-behalf-of "recipe reader" --dry-run --json
bobr ab start climb-demo1 --weights default=90,climb-demo1-r2=10 --reason "climb demo1: thinking high on 10% of calls" --on-behalf-of "recipe reader" --dry-run --json
bobr ab verdict climb-demo1 --json
```

`bobr ab verdict` exits 0 when a treatment wins, 7 when the test decided with no winner and 8 while it has not decided; its JSON holds the numbers. The scorecard's result stays `pending` until the verdict decides. The winning variant is an arm of the running experiment, and `bobr variant rm` refuses it (a 409 `conflict` whose message starts `in_experiment:`), so the climb leaves it and says so in the scorecard.

With `promote: live`, the operation takes the winning settings, and the change id goes into the scorecard with its revert:

```sh
bobr op set support.triage --thinking high --reason "climb demo1: promote thinking high" --on-behalf-of "recipe reader" --dry-run --json
bobr op set support.triage --thinking high --reason "climb demo1: promote thinking high" --on-behalf-of "recipe reader" --json
bobr audit revert <change-id> --reason "undo the climb's promote" --on-behalf-of "recipe reader" --dry-run --json
```

## See also

- [Run an eval](run-an-eval.md): building and proving the suite `triage` this climb ran on.
- [A/B tests](../ab.md): the experiment a `promote: ab` climb starts.
