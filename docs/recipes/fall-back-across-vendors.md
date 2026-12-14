---
test: demo
---

# Fall back across vendors

Give a model a second vendor, so that when the first one fails, bobr sends the call to the second and your app still gets its answer. Each try leaves its own row in the ledger, so you can see what failed and what it cost.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Add a second vendor

In real life the second vendor is another company that serves the same model. On the demo it is the same fake vendor under a second name, `fake-b`, so you need no second account. The vendor key goes in through standard input, so it stays out of your shell history:

```sh test
bobr vendor add fake-b --adapter openai --base-url "$BOBR_FAKE_URL/v1" --reason "a second vendor for small-1"
printf '%s' sk-demo | bobr vendor key set fake-b --value - --reason "fake-b key"
```

```text output
vendor fake-b is now version <any> (change <any>)
key stored
```

## 2. Give the model a route of two tiers

A model's route is a list of tiers, and each tier is a list of vendors. bobr tries the first tier, and moves to the next one when every vendor of a tier has failed. Here is the route of `small-1` now, one tier with `fake-a`:

```sh test
bobr get model small-1 --json | jq -c .spec.route
```

```text output
[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]
```

Add `fake-b` as a second tier. A patch replaces the whole `route` list, so it names `fake-a` again. `vendor_model` is the vendor's own name for the model:

```sh test
bobr set model small-1 --reason "fall back to fake-b when fake-a fails" \
  --patch '{"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1"}]}, {"vendors": [{"vendor": "fake-b", "vendor_model": "small-1"}]}]}'
```

```text output
model small-1 is now version <any> (change <any>)
```

## 3. Make the first vendor fail once

The fake vendor answers the next request it gets with a 500 when you queue that in its script. The call tries `fake-a` first, so `fake-a` gets the 500, and the try at `fake-b` gets a normal answer:

```sh test
curl -sS -X POST "$BOBR_FAKE_URL/_fake/script" -d '[{"status": 500}]'
```

```text output
{"queued":1}
```

## 4. Make a call

The app sees one answer. The headers say `fake-b` served it, and `X-Bobr-Fell-Back: true` says an earlier try failed:

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"model": "small-1", "messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  grep -i -E '^x-bobr-(vendor|fell-back)'
```

```text output
X-Bobr-Fell-Back: true
X-Bobr-Vendor: fake-b
```

## 5. Read both tries in the ledger

The call left two rows with one `call_id`: the failed try at `fake-a` in tier 0 and the answered one at `fake-b` in tier 1. The ledger writes rows a moment after the answer, so this waits for both:

```sh test
for i in 1 2 3 4 5 6 7 8 9 10; do
  rows=$(bobr calls list --op support.triage --limit 2 --json)
  [ "$(echo "$rows" | jq '.calls | length')" = 2 ] && break
  sleep 0.5
done
echo "$rows" | jq -r '.calls | sort_by(.attempt)[] |
  "attempt=\(.attempt) vendor=\(.vendor) tier=\(.tier) status=\(.status) error_kind=\(.error_kind // "-") fell_back=\(.fell_back // false)"'
echo "$rows" | jq '[.calls[].call_id] | unique | length'
```

```text output
attempt=1 vendor=fake-a tier=0 status=error error_kind=server_error fell_back=false
attempt=2 vendor=fake-b tier=1 status=ok error_kind=- fell_back=true
1
```

A field that is empty or false is left out of the JSON, so `//` fills it in.

## Which errors fall back

bobr sorts each failed try into an error kind, and the kind decides what happens next. By default:

- These move the call on to another vendor of the tier, and to the next tier when the tier has none left: a server error (5xx), a rate limit (429), a timeout, an empty or broken answer, a vendor that refuses the key or wants payment, a vendor that does not serve the model, and an input longer than the vendor takes. So do bobr's own refusals before it sends: an open circuit breaker, its own rate limit, a spent budget, and a vendor that does not meet the call's privacy need.
- These stop the call and return the error: a bad request (a 400 or another 4xx the other kinds do not cover), a refusal by the vendor's content filter, and a call the app canceled. Another vendor would answer them the same way, so trying again only costs more.

No error retries the same vendor by default. A route vendor's `on` field changes what happens for one error kind, with the actions `retry`, `next_vendor`, `next_tier` or `stop`.

A vendor that is slow to start a stream has not failed until the route says so. A route vendor's `first_token_ms` makes it a timeout for streamed calls: when that vendor sends no output within that many milliseconds, no text and no reasoning, bobr cancels its request and runs the next one, and the app gets the next vendor's stream as if it were the first, only later:

```yaml
route:
  - vendors:
      - {vendor: fake-a, vendor_model: small-1, first_token_ms: 3000}
  - vendors:
      - {vendor: fake-b, vendor_model: small-1}
```

The try at `fake-a` is a row with error kind `timeout`. Calls that are not streamed ignore it. [Bound a slow stream](../concepts/models-vendors-and-routes.md#bound-a-slow-stream) has the details, `idle_ms`, which ends an attempt that stalls after the vendor started sending, and `first_answer_ms`, which waits for the answer itself, so a reasoning model that is still thinking when it passes loses the call too.

## Undo

Put the route of `small-1` back, then delete `fake-b` and its key. The model goes first, because a route that names a vendor keeps it in use:

```sh test
bobr revert model small-1 --reason "back to one vendor"
bobr delete vendor fake-b --reason "done with the fall-back recipe"
bobr secret delete fake-b --reason "done with the fall-back recipe"
```

```text output
model small-1 is now version <any> (change <any>)
vendor fake-b was deleted (change <any>)
secret fake-b deleted (change <any>)
```

## See also

- [Models, vendors and routes](../concepts/models-vendors-and-routes.md): tiers, weights and what a route entry holds.
- [The ledger](../concepts/the-ledger.md): what a row holds, failed tries included.
- [The fake vendor](../fake-vendor.md): its script and its other controls.
