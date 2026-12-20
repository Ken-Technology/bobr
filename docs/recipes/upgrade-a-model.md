---
test: demo
---

# Upgrade a model

Move an operation to a newer model in small steps, each one checked before the next. You read the operation, compare the two models, send one tenant's calls to the new model as a canary, compare both models in the ledger, switch every call, watch, and revert when a guardrail breaks. The `bobr-model-upgrade` skill walks a coding agent through the same steps; [Skills](../surfaces/skills.md) says how to install it.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

The demo runs `support.triage` on `small-1` with thinking `low`. This page moves it to `small-2`.

## 1. Two keys

The demo's admin key makes two keys and does nothing else on this page: a `call` key for the app that sends calls, and a `change` key for the upgrade. Every step after this one runs with the `change` key, as an agent would. The skill refuses an `admin` key, because an admin key can change vendors, keys, secrets and locked objects, which an upgrade never needs.

```sh test
export APP_KEY=$(bobr key create triage-app --role call --note "upgrade recipe" --json | jq -r .key)
export BOBR_KEY=$(bobr key create upgrade-agent --role change --note "upgrade recipe" --json | jq -r .key)
bobr whoami --json | jq -r .role
```

```text output
change
```

Keep every answer you quote in one folder, so each number in your report has a receipt:

```sh test
export RECEIPTS=$(mktemp -d)
bobr whoami --json > "$RECEIPTS/whoami.json"
```

## 2. Read the operation

```sh test
bobr op show support.triage --json > "$RECEIPTS/op-before.json"
jq -c '{model: .spec.settings.model, thinking: .spec.settings.thinking, variants: .spec.variants}' "$RECEIPTS/op-before.json"
```

```text output
{"model":"small-1","thinking":"low","variants":null}
```

No variants means one variant, `default`, takes every call. When two variants both have a weight above 0, an experiment is running: stop, because an upgrade in the middle of an experiment mixes two changes.

## 3. Compare the two models

Read each model's thinking levels and its price in USD per million input and output tokens:

```sh test
for m in small-1 small-2; do
  bobr get model "$m" --json > "$RECEIPTS/model-$m.json"
  jq -c '{model: .name, thinking: .spec.capabilities.thinking_levels, input: .spec.price.input, output: .spec.price.output}' "$RECEIPTS/model-$m.json"
done
```

```text output
{"model":"small-1","thinking":["low","high"],"input":1,"output":2}
{"model":"small-2","thinking":null,"input":8,"output":16}
```

Check the route a call of `small-2` would take:

```sh test
bobr resolve --model small-2 --json > "$RECEIPTS/resolve-small-2.json"
jq -c '{model: .model_name, route: [.model.route[].vendors[].vendor]}' "$RECEIPTS/resolve-small-2.json"
```

```text output
{"model":"small-2","route":["fake-a"]}
```

Two things to say before any call moves:

- `small-2` declares no thinking level, so bobr refuses to keep the operation's `low` on it: the switch below clears it with `--thinking ''`. The canary override names only the model, so its calls keep asking `low` and `small-2` gets no level; its write answers a `thinking_level` warning that says so.
- It costs 8 times as much per token, for input and output alike. Expect about 8 times the cost per call.

To check quality before any real call moves, run an offline eval of `small-2` first: see [Run an eval](run-an-eval.md) and the `bobr-evals` skill. When the operation's `eval_gate` is `required`, that eval comes first and has to pass.

## 4. Canary

The canary is a scope override: calls of `support.triage` for tenant `t-canary` run on `small-2`, every other call stays on `small-1`. It moves real calls, so the skill asks the person for a written yes before it adds one. The dry run shows the one change it would make, with change id 0 because nothing was stored:

```sh test
bobr override add triage-canary --tenant t-canary --op support.triage --model small-2 \
  --note "canary small-2 for one tenant" --on-behalf-of "recipe reader" --dry-run --json |
  jq -c '{change: .change.id, tenant: .change.after.tenant, op: .change.after.operation, settings: .change.after.settings}'
```

```text output
{"change":0,"tenant":"t-canary","op":"support.triage","settings":{"model":"small-2"}}
```

Then for real. Check that the write answered with a change id, and keep it with the command that reverts it, and the time of the change: the comparison counts calls from then on.

```sh test
bobr override add triage-canary --tenant t-canary --op support.triage --model small-2 \
  --note "canary small-2 for one tenant" --on-behalf-of "recipe reader" --json > "$RECEIPTS/canary.json"
jq -e '.change.id > 0' "$RECEIPTS/canary.json"
export CANARY_CHANGE=$(jq -r .change.id "$RECEIPTS/canary.json")
export CANARY_AT=$(jq -r .change.created_at "$RECEIPTS/canary.json")
echo "canary change $CANARY_CHANGE, revert: bobr audit revert $CANARY_CHANGE"
```

```text output
true
canary change <any>, revert: bobr audit revert <any>
```

## 5. Traffic

On your own bobr, the app's traffic does this part. On the demo, send 10 calls as `t-canary` and 10 as `t-other`. The ledger writes a call's row a moment after the answer, so the block waits until all 20 rows are in:

```sh test
for i in $(seq 10); do
  for tenant in t-canary t-other; do
    curl -sf -o /dev/null "$BOBR_URL/v1/chat/completions" \
      -H "Authorization: Bearer $APP_KEY" -H "Content-Type: application/json" \
      -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Tenant: $tenant" \
      -d '{"messages": [{"role": "user", "content": "The export button in my dashboard does nothing."}]}'
  done
done
for i in $(seq 40); do
  [ "$(bobr spend --op support.triage --since "$CANARY_AT" --json | jq .total.calls)" = 20 ] && break
  sleep 0.5
done
```

## 6. Compare in the ledger

Calls, errors and cost per call for each model since the canary began:

```sh test
bobr spend --by model --op support.triage --since "$CANARY_AT" --json > "$RECEIPTS/spend-canary.json"
jq -c '[.rows[] | {model: .key, calls, errors, cost_per_call: (.cost_usd / .calls)}] | sort_by(.model) | .[]' "$RECEIPTS/spend-canary.json"
jq -r '[.rows[] | {(.key): (.cost_usd / .calls)}] | add | "cost per call, small-2 / small-1: \(.["small-2"] / .["small-1"] * 10 | round / 10)"' "$RECEIPTS/spend-canary.json"
```

```text output
{"model":"small-1","calls":10,"errors":0,"cost_per_call":<any>}
{"model":"small-2","calls":10,"errors":0,"cost_per_call":<any>}
cost per call, small-2 / small-1: 8
```

The ratio is the 8 the prices said. Now each tenant's calls, with their statuses and slowest latency: the canary's ran on `small-2` with no thinking level sent, the others stayed on `small-1` with `low`:

```sh test
for t in t-canary t-other; do
  bobr calls list --op support.triage --tenant "$t" --since "$CANARY_AT" --json > "$RECEIPTS/calls-$t.json"
  jq -c --arg t "$t" '{tenant: $t, rows: ([.calls[] | {model, status, thinking_sent: (.thinking_sent // "none")}] | unique), max_latency_ms: ([.calls[].latency_ms] | max)}' "$RECEIPTS/calls-$t.json"
done
```

```text output
{"tenant":"t-canary","rows":[{"model":"small-2","status":"ok","thinking_sent":"none"}],"max_latency_ms":<any>}
{"tenant":"t-other","rows":[{"model":"small-1","status":"ok","thinking_sent":"low"}],"max_latency_ms":<any>}
```

The person decides how many calls are enough. A few dozen calls is a smoke test that the route works and costs what the prices said, not proof that the answers are as good.

## 7. Switch

With the person's written yes, switch the operation. The dry run first:

```sh test
bobr op set support.triage --model small-2 --thinking '' --note "upgrade to small-2" --on-behalf-of "recipe reader" --dry-run --json |
  jq -c '{change: .change.id, before: .change.before.settings.model, after: .change.after.settings.model}'
```

```text output
{"change":0,"before":"small-1","after":"small-2"}
```

Then for real, checking each write's change id and keeping the switch's id and time. The canary has done its job, so delete the override this page created:

```sh test
bobr op set support.triage --model small-2 --thinking '' --note "upgrade to small-2" --on-behalf-of "recipe reader" --json > "$RECEIPTS/switch.json"
export SWITCH_CHANGE=$(jq -r .change.id "$RECEIPTS/switch.json")
export SWITCH_AT=$(jq -r .change.created_at "$RECEIPTS/switch.json")
echo "switch change $SWITCH_CHANGE, revert: bobr audit revert $SWITCH_CHANGE"
bobr override delete triage-canary --note "canary done" --on-behalf-of "recipe reader" --json > "$RECEIPTS/canary-delete.json"
jq -r '"deleted \(.object.name) in change \(.change.id)"' "$RECEIPTS/canary-delete.json"
jq -e -s 'all(.[]; .change.id > 0)' "$RECEIPTS/switch.json" "$RECEIPTS/canary-delete.json"
```

```text output
switch change <any>, revert: bobr audit revert <any>
deleted triage-canary in change <any>
true
```

## 8. Watch

Every call from the switch on runs on `small-2`. Send 10 more calls with no tenant, as the app would:

```sh test
for i in $(seq 10); do
  curl -sf -o /dev/null "$BOBR_URL/v1/chat/completions" \
    -H "Authorization: Bearer $APP_KEY" -H "Content-Type: application/json" \
    -H "X-Bobr-Operation: support.triage" \
    -d '{"messages": [{"role": "user", "content": "Can I change the email on my account?"}]}'
done
for i in $(seq 40); do
  [ "$(bobr spend --op support.triage --since "$SWITCH_AT" --json | jq .total.calls)" = 10 ] && break
  sleep 0.5
done
```

Then read the ledger since the switch: every call on the new model, and no errors:

```sh test
bobr spend --by model --op support.triage --since "$SWITCH_AT" --json > "$RECEIPTS/spend-after.json"
jq -c '.rows[] | {model: .key, calls}' "$RECEIPTS/spend-after.json"
bobr calls list --op support.triage --status error --since "$SWITCH_AT" --json > "$RECEIPTS/errors-after.json"
jq '.calls | length' "$RECEIPTS/errors-after.json"
```

```text output
{"model":"small-2","calls":10}
0
```

## 9. Revert

When a guardrail the person set breaks (errors, cost per call, latency), revert the switch by its change id. This page reverts anyway, to leave the demo as it found it:

```sh test
bobr audit revert "$SWITCH_CHANGE" --note "back to small-1" --on-behalf-of "recipe reader" --dry-run --json |
  jq -r '"change \(.change.id): \(.change.before.settings.model) -> \(.change.after.settings.model)"'
bobr audit revert "$SWITCH_CHANGE" --note "back to small-1" --on-behalf-of "recipe reader" --json > "$RECEIPTS/revert.json"
bobr op show support.triage --json | jq -r .spec.settings.model
```

```text output
change 0: small-2 -> small-1
small-1
```

## Report

The report names what changed, each change id with its revert command, and every number with the receipt it came from:

```sh test
echo "canary: change $CANARY_CHANGE (override deleted after the switch)"
echo "switch: change $SWITCH_CHANGE, revert: bobr audit revert $SWITCH_CHANGE"
echo "revert: change $(jq -r .change.id "$RECEIPTS/revert.json")"
ls "$RECEIPTS"
```

```text output
canary: change <any> (override deleted after the switch)
switch: change <any>, revert: bobr audit revert <any>
revert: change <any>
calls-t-canary.json
calls-t-other.json
canary-delete.json
canary.json
errors-after.json
model-small-1.json
model-small-2.json
op-before.json
resolve-small-2.json
revert.json
spend-after.json
spend-canary.json
switch.json
whoami.json
```

## When the model is a family

An operation's model can name a family instead of a model: then `bobr get model <name> --json` answers `not_found`, and the family answers:

```sh
bobr get family <name> --json
bobr resolve --op <op> --json
```

The family's `spec.current` is the model its operations run now, and `resolve` shows it as `model_name`. The catalog moves a family to a new release, so there is no switch to make: watch the ledger as in step 8, from the time the family moved, and revert the family's change when a guardrail breaks.

## Undo

Step 9 put `support.triage` back on `small-1`, and step 7 deleted the canary override. The two keys of step 1 stay. `BOBR_KEY` holds the `change` key now, and only the admin key lists and revokes keys, so name it on each command: find the keys' ids, then revoke each one:

```sh
BOBR_KEY=$(cat .bobr-demo/admin.key) bobr key list
BOBR_KEY=$(cat .bobr-demo/admin.key) bobr key revoke <id> --note "upgrade recipe done"
```

## See also

- [Switch a model safely](switch-a-model-safely.md): the switch alone, without a canary.
- [Replace a model everywhere](replace-a-model-everywhere.md): move every place that names a model at once, from the app or `bobr model replace`.
- [Pin a tenant](pin-a-tenant.md): an override for one tenant that stays.
- [Run an eval](run-an-eval.md): an offline check of the new model before any real call.
- [The ledger](../concepts/the-ledger.md): what each call row holds.
