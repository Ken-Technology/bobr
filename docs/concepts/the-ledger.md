---
test: demo
---

# The ledger

The ledger holds one row per call attempt, with what it cost: refused and failed attempts get a row too. bobr writes the row after the answer, so the ledger never delays a call or fails it, and the same rows answer "what did this cost" and "what happened to this call".

## A row

A call that needed two vendors leaves two rows with one `call_id`. A row holds:

- ids: `id` (one per attempt), `call_id` (shared by the attempts of one call, and the value of `X-Bobr-Call-Id`), `attempt`;
- what ran: `operation`, `group`, `variant` and `variant_forced` (true when the caller named the variant), `model`, `model_version`, `vendor`, `vendor_model`, `tier`;
- how it went: `status` (`ok`, `error` or `refused`), `error_kind`, `http_status`, `finish_reason`. `refused` is a row bobr wrote without sending anything to a vendor: a call refused before any attempt, such as a bad request, a rate limit, a privacy requirement no entry meets or a prompt that cannot be served, or an attempt an adapter cannot serve as asked, with error kind `unavailable` and the vendor it was meant for;
- `left_out`: the route entries the call left out, before routing because its input was over their [`max_input_tokens`](models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input), with the estimate and each limit, on every row of the call, or because the bucket of the [rate limit at entry](models-vendors-and-routes.md#cap-a-tenants-requests-a-minute-at-one-entry) they name was full, as the call started or at the entry's try, with the limit, the bucket and its rate, on the rows written from then on, a failed attempt's row being written when the call's next attempt starts or the call ends; empty when it left out none;
- `schema_mode`: how a JSON output request was sent to the vendor, `json_schema` (the vendor's own JSON schema), `json_object` or `tool` (a forced tool). Every attempt has it, a failed or streamed one too; it is empty when no JSON output was asked;
- `usage` in six disjoint counts, so a token is in exactly one: `input_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_write_long_tokens`, `reasoning_tokens` and `output_tokens`;
- `cost_usd` and `cost_source`: `price_table` (bobr's price), `vendor_reported` (the vendor sent its cost), `estimate` (a token class had no price of its own, or bobr counted tokens the vendor did not report), `none` (nothing to price) or `subscription` (billed to a flat plan or an allowance, recorded at 0: an eval subscription runner, or a price marked `included`). A stream that breaks after the vendor's first output (text, a tool call or reasoning, so also one a route's bound cut while the model reasoned, before its answer began) was billed, but an OpenAI-format vendor reports usage only in its last chunk: bobr then counts the request's text and what was streamed, 4 bytes to a token, and the cost is an `estimate`. The request's count is held against the prompt tokens the vendor reported, input, cache reads and cache writes together, and only what none of them covers is added to `input_tokens`: Anthropic reports a prompt's cached part apart, at the stream's start, and it is not billed again at the input rate;
- `latency_ms`;
- who it was for: `tenant`, `entity`, `unit_key`, and `run` for test and eval calls;
- `trace_id`, from the caller's `traceparent` or else the call id;
- `config_hash`, the [resolved config](how-a-call-is-resolved.md) it ran with;
- `source`: `gateway` for calls bobr made, `ingest` for rows apps report, `import` for rows an admin imported, and `playground` and `eval` for bobr's own trial and eval calls;
- `trusted`: false for rows apps post.

Make a call and read its row. The ledger writes the row a moment after the answer, so this waits up to 5 seconds for it:

```sh test
curl -sS -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}'
for i in 1 2 3 4 5 6 7 8 9 10; do
  id=$(bobr calls list --op support.triage --limit 1 --json | jq -r '.calls[0].call_id // empty')
  [ -n "$id" ] && break
  sleep 0.5
done
bobr calls list --op support.triage
```

```text output
STARTED<any>OPERATION<any>MODEL<any>VENDOR<any>STATUS<any>
<any>support.triage<any>small-1<any>fake-a<any>ok<any>
```

`bobr calls show` gives every attempt of one call, field by field:

```sh test
bobr calls show "$id"
```

```text output
...
operation: support.triage
group: support
variant: default
type: chat
model: small-1
...
vendor: fake-a
...
status: ok
...
cost_usd: <any>
cost_source: price_table
...
trusted: true
source: gateway
...
```

`bobr spend` sums the rows, by group, operation, model, vendor, day, run, tenant and more. It counts each call once, however many attempts it took:

```sh test
bobr spend --by operation
```

```text output
KEY<any>CALLS<any>COST_USD<any>
support.triage<any>1<any>
TOTAL<any>1<any>
```

## Rows from apps

A call your app makes without bobr can still land in the ledger. Apps post rows to `POST /v1/ledger/calls`: the SDKs' `report` does it (see the [Call API](../surfaces/call-api.md) for the row format), and so do the direct calls an SDK made while bobr was down ([When the gateway is down](when-the-gateway-is-down.md)). A `call` key may post them. bobr marks them `source` `ingest` and `trusted` false, fills the group and type from the registry, and prices them from its own price table, whatever cost the row claims. The key still chooses the token counts that price comes from, so a posted row can show spend that never happened: that is why it is marked `trusted` false. A row sent twice with one `external_id` is stored once:

```sh test
row='{"external_id": "app-row-1", "started_at": "'$(date -u +%Y-%m-%dT%H:%M:%SZ)'", "operation": "support.triage",
  "model": "small-1", "vendor": "fake-a", "status": "ok",
  "usage": {"input_tokens": 1000, "output_tokens": 500}, "cost_usd": 5, "cost_source": "vendor_reported"}'
for i in 1 2; do
  curl -sS "$BOBR_URL/v1/ledger/calls" -H "Authorization: Bearer $BOBR_KEY" \
    -H "Content-Type: application/json" -d "{\"calls\": [$row]}"
done
bobr calls list --source ingest --json | jq -c '.calls[0] | {source, trusted, cost_source, repriced: (.cost_usd < 5)}'
```

```text output
{"inserted":1,"skipped":0}
{"inserted":0,"skipped":1}
{"source":"ingest","trusted":false,"cost_source":"price_table","repriced":true}
```

`bobr ledger import <file>` loads rows from an NDJSON file, safe to run again. It needs the `admin` role, and its rows are `source` `import` and trusted: they keep the cost they carry. `bobr spend --trusted false` sums only the rows apps posted. The recipe [Report calls from other apps](../recipes/report-calls-from-other-apps.md) walks through both.

## Run tags

A test or eval call carries a run tag in `X-Bobr-Run`. Its rows record the tag in `run`, so `--run` on `bobr calls list` and `bobr spend` reads one run back, and `--tagged` keeps tagged or untagged calls apart. A tagged call never registers a new operation.

```sh test
curl -sS -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Run: docs-1" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}'
for i in 1 2 3 4 5 6 7 8 9 10; do
  [ -n "$(bobr calls list --run docs-1 --json | jq -r '.calls[0].call_id // empty')" ] && break
  sleep 0.5
done
bobr calls list --run docs-1
```

```text output
STARTED<any>OPERATION<any>
<any>support.triage<any>small-1<any>fake-a<any>ok<any>
```

```sh test
bobr spend --by operation --tagged=false
```

```text output
KEY<any>CALLS<any>
support.triage<any>2<any>
TOTAL<any>2<any>
```

The two untagged calls are the gateway call and the app's row; the run's call is left out.

Agent traces, trees of spans, belong to the observability workstream, which specifies them in its `traces-spec.md`.

## Next

- [How a call is resolved](how-a-call-is-resolved.md): the config hash each row records.
- [Capture, sensitive and zero-retention calls](capture-and-sensitive-calls.md): the text bobr keeps next to a row, and when it keeps none.
