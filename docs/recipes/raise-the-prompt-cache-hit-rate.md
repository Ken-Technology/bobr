---
test: demo
fakevendor: ["-cache", "auto", "-cache-block", "64", "-cache-min", "256", "-cache-ttl", "300s"]
---

# Raise the prompt cache hit rate

Measure how much of an operation's prompts the vendor reads from its prompt cache, find where the prompts part ways, have the app move what varies after what every call shares, and measure again. The page runs on the demo's fake vendor, which keeps a real prompt cache of its own, so the share before and the share after are what a vendor reported, not estimates. The `bobr-cache-tuning` skill walks a coding agent through the same steps; [Skills](../surfaces/skills.md) says how to install it.

bobr stores no prompt text. Everything below is read from prompt fingerprints (keyed hashes, offsets and lengths), from the ledger and from bobr's cache simulator.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

The fake vendor keeps a prompt cache only when it starts with the flags in this page's front matter, and the demo's starts without them. bobr runs in the fake vendor's network inside the stack, so start a second fake vendor there with the cache flags, on port 9902, and point the vendor `fake-a` at it with the admin key; [The fake vendor](../fake-vendor.md#prompt-cache) says how its cache works:

```sh test setup
docker compose -p "${COMPOSE_PROJECT_NAME:-bobr-demo}" --env-file .bobr-demo/.env \
  -f compose.yaml -f deploy/compose.demo.yaml exec -d fake-vendor \
  fakevendor -listen 127.0.0.1:9902 -key sk-demo -rules /demo/fake-rules.json \
  -cache auto -cache-block 64 -cache-min 256 -cache-ttl 300s
bobr set vendor fake-a --patch '{"base_url": "http://localhost:9902/v1"}' \
  --reason "cache recipe: a fake vendor with a prompt cache" --on-behalf-of "recipe reader" > /dev/null
```

## 1. Keys, a model and an operation

Past the setup, the demo's admin key makes two keys and nothing else: a `call` key for the app that sends calls, and a `change` key for the agent that tunes the cache. The `change` key then applies `examples/demo/cache-tuning.yaml`: a model `cache-1` whose route vendor's `prompt_cache_rules` describe the fake vendor's cache, and an operation `support.answer` on it.

```sh test
export APP_KEY=$(bobr key create answer-app --role call --reason "cache recipe" --json | jq -r .key)
export BOBR_KEY=$(bobr key create cache-agent --role change --reason "cache recipe" --json | jq -r .key)
bobr whoami --json | jq -r .role
bobr apply examples/demo/cache-tuning.yaml --reason "cache recipe" --on-behalf-of "recipe reader" --dry-run --json > /dev/null
bobr apply examples/demo/cache-tuning.yaml --reason "cache recipe" --on-behalf-of "recipe reader" --json > /dev/null
bobr get model cache-1 --json | jq -c '.spec.route[0].vendors[0].prompt_cache_rules'
```

```text output
change
{"mode":"auto","block_tokens":64,"min_tokens":256,"ttl_seconds":300,"readable_at":"end","affinity":"prompt_cache_key"}
```

`auto` caches the way OpenAI does, with no markers: blocks of 64 tokens from the prompt's start, once at least 256 tokens match, for 300 seconds. `overflow_rpm` 0 is left out of the answer: the fake never spreads a busy prefix over replicas.

Keep every answer you quote in one folder, so each number in a report has a receipt:

```sh test
export R=$(mktemp -d)
bobr whoami --json > "$R/whoami.json"
```

The app's system prompt is its support policy, about 3 KB, the same on every call:

```sh test
export POLICY=$(for n in $(seq 24); do
  printf 'Policy %02d: answer in plain words, link the help page that covers the question, and offer a person when no page does. ' "$n"
done)
echo "${#POLICY} bytes"
```

```text output
2808 bytes
```

## 2. The app as it is

The app starts its system prompt with a request number, then the policy, and puts the question in the user message. Send 60 calls the way it does. The ledger writes a call's row, and bobr its fingerprint, a moment after the answer, so the block waits until the ledger has all 60 calls and bobr has the newest call's fingerprint:

```sh test
export T0=$(date -u +%Y-%m-%dT%H:%M:%SZ)
for i in $(seq 60); do
  jq -n --arg system "Request $i. $POLICY" \
    '{messages: [{role: "system", content: $system}, {role: "user", content: "How do I export my notes?"}]}' |
    curl -sf -o /dev/null "$BOBR_URL/v1/chat/completions" \
      -H "Authorization: Bearer $APP_KEY" -H "Content-Type: application/json" \
      -H "X-Bobr-Operation: support.answer" -d @-
done
for i in $(seq 60); do
  [ "$(bobr spend --op support.answer --since "$T0" --json | jq .total.calls)" = 60 ] && break
  sleep 0.5
done
export CALL=$(bobr calls list --op support.answer --limit 1 --json | jq -r '.calls[0].call_id')
for i in $(seq 60); do
  bobr cache explain "$CALL" --json | jq -e .prompt_cache > /dev/null && break
  sleep 0.5
done
```

## 3. Measure

`bobr cache refresh` recomputes the report's rows of a window now. The report then gives, per variant and vendor, the calls, the read shares bobr predicted, modeled and achieved, and the tier:

```sh test
bobr cache refresh --op support.answer --since "$T0" --json > "$R/refresh-before.json"
bobr cache report --op support.answer --since "$T0" --json > "$R/report-before.json"
jq -c '.rows[] | {calls, achieved_read: (.achieved_read * 100 | round / 100), tier}' "$R/report-before.json"
```

```text output
{"calls":60,"achieved_read":0,"tier":"cold"}
```

The achieved share is the vendor's cache read tokens over all the prompt tokens. The ledger gives the same share for any window:

```sh test
bobr spend --op support.answer --since "$T0" --json > "$R/spend-before.json"
jq -c '.rows[0] | {read_share: ((.cache_read_tokens / (.input_tokens + .cache_read_tokens + .cache_write_tokens + .cache_write_long_tokens)) * 100 | round / 100)}' "$R/spend-before.json"
```

```text output
{"read_share":0}
```

The vendor read nothing: every call paid the full input price for its whole prompt. On a fresh stack the 7 days before `$T0` hold no calls, so refresh predicts from the window itself, and the tier is `cold`, below a predicted 0.50.

## 4. Find the break

Explain the newest call, `$CALL` from step 2. `bobr cache explain` answers with positions and counts, never with text:

```sh test
bobr cache explain "$CALL" --json > "$R/explain-before.json"
jq -c '.prompt_cache | {cause, shared_tokens, first_difference}' "$R/explain-before.json"
```

```text output
{"cause":"first_call","shared_tokens":13,"first_difference":56}
```

`previous_call_id` is the earlier successful call that shares the longest start with this one (of the calls whose cache entry this one could still have read, when there is one). The last mark the two share is at byte 56, about 13 tokens in: bobr's fingerprint puts the call's model and settings first, and those end at byte 56. Marks sit at the end of each part and every 256 bytes, so the next mark is at byte 256, and the prompts part ways somewhere in the system prompt's first 200 bytes.

The cause is `first_call`: what the calls share is under the vendor's minimum of 256 tokens, so to the vendor each call starts a new prefix. A prompt that varies at its very start shows this way. A vendor with breakpoints (`mode: breakpoints`, Anthropic's way) names `prefix_changed` when the prompts part ways before the previous call's cache point.

The position points into the app's own prompt. bobr cannot say what sits there, and should not: read the app's code that builds the system prompt. Here it writes `Request <n>.` before the policy.

## 5. The app moves what varies

The fix is the app's: it moves the request number out of the system prompt and into the user message, after everything every call shares. bobr never rewrites a caller's text or its order, because it cannot know that a reordered prompt gets the same answer. Send 60 calls the new way:

```sh test
sleep 1
export T1=$(date -u +%Y-%m-%dT%H:%M:%SZ)
for i in $(seq 60); do
  jq -n --arg system "$POLICY" --arg user "Request $i. How do I export my notes?" \
    '{messages: [{role: "system", content: $system}, {role: "user", content: $user}]}' |
    curl -sf -o /dev/null "$BOBR_URL/v1/chat/completions" \
      -H "Authorization: Bearer $APP_KEY" -H "Content-Type: application/json" \
      -H "X-Bobr-Operation: support.answer" -d @-
done
for i in $(seq 60); do
  [ "$(bobr spend --op support.answer --since "$T1" --json | jq .total.calls)" = 60 ] && break
  sleep 0.5
done
export CALL=$(bobr calls list --op support.answer --limit 1 --json | jq -r '.calls[0].call_id')
for i in $(seq 60); do
  bobr cache explain "$CALL" --json | jq -e .prompt_cache > /dev/null && break
  sleep 0.5
done
```

The `sleep 1` keeps the last call of step 2 out of the new window, since `$T1` counts whole seconds.

## 6. Measure again

The ledger's share since the change:

```sh test
bobr spend --op support.answer --since "$T1" --json > "$R/spend-after.json"
jq -c '.rows[0] | {read_share: ((.cache_read_tokens / (.input_tokens + .cache_read_tokens + .cache_write_tokens + .cache_write_long_tokens)) * 100 | round / 100)}' "$R/spend-after.json"
```

```text output
{"read_share":0.96}
```

The report of the new window:

```sh test
bobr cache refresh --op support.answer --since "$T1" --json > "$R/refresh-after.json"
bobr cache report --op support.answer --since "$T1" --json > "$R/report-after.json"
jq -c '.rows[] | {calls, predicted_read: (.predicted_read * 100 | round / 100), achieved_read: (.achieved_read * 100 | round / 100), tier}' "$R/report-after.json"
```

```text output
{"calls":60,"predicted_read":0,"achieved_read":0.96,"tier":"cold"}
```

The window started today, so its row holds only the calls since `$T1`. For a change made on a day that has ended, refresh starts the row at that day's midnight, calls before the change included: take the share from the ledger then.

`achieved_read` is the number that moved. `predicted_read` and the tier still describe the traffic before the change: refresh predicts a window from the 7 days before it, which here hold the 60 calls of step 2. They catch up as those days fill with calls of the new shape.

The newest call now reads the vendor's cache:

```sh test
bobr cache explain "$CALL" --json > "$R/explain-after.json"
jq -c '.prompt_cache | {cause, read: (.read_tokens > 0)}' "$R/explain-after.json"
```

```text output
{"cause":"hit","read":true}
```

## 7. Simulate a lever

bobr's simulator replays the recorded fingerprints of a window under the vendor's rules, once as they ran (the baseline) and once with a lever. Here, routing every call with the same system prompt to the same replica:

```sh test
bobr cache simulate --op support.answer --since "$T1" --lever affinity=signature --json > "$R/simulate-affinity.json"
jq -c '{calls, baseline: (.baseline.read_share * 100 | round / 100), plan: (.plans[0].read_share * 100 | round / 100)}' "$R/simulate-affinity.json"
```

```text output
{"calls":60,"baseline":0.87,"plan":0.87}
```

The simulator counts tokens from bytes, so its baseline sits a little below the 0.96 the vendor reported; compare a plan with the baseline, never with the ledger.

A lever helps only when the misses have its cause: affinity for `other_replica`, a longer lifetime for `expired`. With one replica and calls moments apart, this demo has neither, so the two shares match. `input_cost_usd_day` in each run says what the share is worth a day. Simulate runs one at a time per project, 10 a minute.

A longer lifetime is simulated the same way, on a vendor whose rules set `long_ttl_seconds` above 0. This page's rules set none, so it is shown and not run:

```sh
bobr cache simulate --op support.answer --since 7d --lever ttl=long --json
```

## 8. The plan bobr chose

bobr's planner picks, per operation variant, the levers that save the most, every hour. Ask for a run now and read the plan in force:

```sh test
bobr cache plan compute --op support.answer --json > "$R/plan-compute.json"
bobr cache plan show --op support.answer --json > "$R/plan-show.json"
jq -c '{plans: [.plans[] | {variant, plan, expected_read_share}]}' "$R/plan-show.json"
```

```text output
{"plans":[]}
```

No plan: no lever saves anything on this traffic. A plan replaces another only when it saves at least 5% of the input cost and $0.10 a day, so plans do not flap. A plan is bobr's derived state, with no audit row; whether an operation has plans at all is its `cache.plan` setting, `auto` or `off`, which is config and audited.

## What else the skill checks

When calls of one session spread over a vendor's replicas, explain says `other_replica`. Simulate session affinity, and have the app send the session in the `X-Bobr-Session` header:

```sh
bobr cache simulate --op support.answer --since 7d --lever affinity=session --json
```

When calls arrive while an identical one is still answering, explain says `in_flight`. Warm first holds such a call until the first one has written the cache. It trades latency for cost, so the planner never picks it: the operation's owner decides, and the skill asks for a written yes before it sets it:

```sh
bobr op set support.answer --cache-hold 500ms --reason "<why>" --on-behalf-of "<person>" --dry-run --json
```

Every plan bobr chose for the operation, and how each ended:

```sh
bobr cache plan history --op support.answer --json
```

## Report

The receipts of every number above:

```sh test
ls "$R"
```

```text output
explain-after.json
explain-before.json
plan-compute.json
plan-show.json
refresh-after.json
refresh-before.json
report-after.json
report-before.json
simulate-affinity.json
spend-after.json
spend-before.json
whoami.json
```

The report gives the share before and after with their windows (0 since `$T0`, 0.96 since `$T1`), the cause found (`first_call`, the last shared mark at byte 56, where the system prompt starts), what changed and who changed it (the app moved the request number; no bobr setting changed), and the receipt of each number. It quotes no prompt text.

## Undo

This page changed no setting of `support.answer` and made no plan. To remove the objects of step 1, delete the operation and then the model, with the `change` key that made them (`BOBR_KEY` still holds it). The model's delete answers 409 while an operation uses it, so the order matters:

```sh
bobr delete operation support.answer --reason "cache recipe: undo" --on-behalf-of "recipe reader" --dry-run --json
bobr delete operation support.answer --reason "cache recipe: undo" --on-behalf-of "recipe reader"
bobr delete model cache-1 --reason "cache recipe: undo" --on-behalf-of "recipe reader"
```

Then, with the demo's admin key, revoke the two keys with `bobr key revoke <id>` (`bobr key list` gives the ids), and point `fake-a` back at the demo's fake vendor:

```sh
export BOBR_KEY=$(cat .bobr-demo/admin.key)
bobr set vendor fake-a --patch "{\"base_url\": \"$BOBR_FAKE_URL/v1\"}" --reason "cache recipe: undo" --on-behalf-of "recipe reader"
```

`scripts/demo.sh down` removes the whole demo stack, the second fake vendor with it.

## See also

- [The fake vendor](../fake-vendor.md#prompt-cache): the cache this page measures.
- [The ledger](../concepts/the-ledger.md): what each call row holds, cache read and write tokens among it.
- [Upgrade a model](upgrade-a-model.md): the same care for a model switch.
