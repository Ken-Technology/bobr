# Contract: climb <run>

<!--
The template of .bobr-climb/<run>/contract.md (the bobr-hill-climb skill, step 1 to 3). Replace every
<...> with its value, keep the headings, and delete this comment. Write the top part first, then the sealed
eval, then the proof and the baseline. The person confirms the whole file before round 1; after that it
does not change, and a climb that must change it starts again under a new run name.
-->

Operation: <op>
Goal, in the owner's words: <the goal as the person said it>
Primary metric: <the suite's score on the dev split, or cost per good answer>
Bar: <the value the primary metric must reach, like 0.80>

## Guardrails

Each is read from the calls the round's eval run made with the round's variant: `bobr calls list --run <run-id> --limit 500 --json`, the rows whose `variant` is the round's.

| Metric | How it is read | Limit |
| -- | -- | -- |
| cost per call | the sum of `cost_usd` over the rows, over their count | <at most N times the baseline's> |
| p95 latency | the 95th percentile of `latency_ms` over the rows | <at most N times the baseline's, or a floor in ms (50 by default), whichever is higher> |
| error rate | the rows whose `status` is not `ok`, over their count | <at most a share, like 0.02> |

Surface: <the settings a round may change: model, thinking, max tokens, prompt version, temperature, cache policy>
Budget: <rounds, 8 by default> rounds and <USD> USD, within the project's `tests.run_cap_usd` and `tests.daily_cap_usd`.
Promote: <none (the default); ab, with its share and primary metric, like "ab, 10%, outcome:resolved"; or live>
Gate: <required, advisory or off: settings.eval_gate of the operation, else of its group, else defaults.eval_gate of the project settings, else off, as read at the start>

## Sealed eval

- Dataset: <name>, <cases> cases (<dev> dev, <holdout> holdout). Receipt: <round-0/file>
- Dataset version: <version of its newest change in bobr audit list --kind dataset --name <name>>, written <created_at>. Receipt: <round-0/file>
- Split: dev for the rounds, holdout for the confirm.
- Suite: <name>, version <version>, scorers <name (type), ...>. Receipt: <round-0/file>
- Suite spec sha256: <the hash bobr get suite <name> --json | jq -c .spec | sha256sum prints>. Receipt: <round-0/file>
- Judge: <name, version and the status bobr judge status <name> --json gives; or none>

## Proof

| What | Value | Run | Receipt |
| -- | -- | -- | -- |
| noise floor (A/A, 3 repeats) | <noise> | <run-id> | <round-0/file> |
| red (<the worse candidate>) | <score> | <run-id> | <round-0/file> |
| reach (bar minus baseline) | <value> | <run-id> | <round-0/file> |

## Baseline

| What | Value | Limit | Receipt |
| -- | -- | -- | -- |
| score | <score> | bar <bar> | <round-0/file> |
| cost per call (USD per million calls) | <value> | <limit> | <round-0/file> |
| p95 latency (ms) | <value> | <limit> | <round-0/file> |
| error rate | <value> | <limit> | <round-0/file> |

Confirmed by the person on: <date, and who confirmed it>
