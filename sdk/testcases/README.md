# SDK test cases

These are the shared test cases every bobr SDK must pass. Each case in `cases/` is a JSON file: messages to an SDK with the answer expected back, and steps that stop, start or break the gateway, restart the SDK client, script a fake vendor, or check what the vendor, the gateway and the ledger saw.

The Go runner in `runner/` runs them. For each case it boots bobr on a fresh test database, a fake vendor `fake-a`, the registry of acceptance step 2 (vendors `fake-a` and `fake-b`, model `small-1`, group `support`, operation `support.reply`) and two operations for the variant cases: `support.ab` on `small-1` with max tokens 512 and variants `default` 50, `b` 50 (max tokens 64) and `cand` 0 (max tokens 32), and `support.locked` on `small-1`, whose resolved config the runner marks `no_direct_fallback`. In front of bobr it runs a gateway proxy whose stop and start it controls. It drives the SDK through a small line protocol (below), and fails a case at the first mismatch, naming the case, the step and the JSON path that differs.

A reference driver written in Go (`runner/refdriver_test.go`) passes every case on every CI run, so the cases are proven before any SDK exists.

## Running the cases

You need Docker for the test Postgres. Go is fetched by `make`.

```bash
make test-db                                   # the shared test Postgres
make test PKG=./sdk/testcases/...              # the cases with the reference driver, and the runner's own tests
make sdk-cases DRIVER="<command>"              # the cases with your SDK's driver
```

`DRIVER` is a shell command run with `sh -c` from the repo root, once per case. For example `make sdk-cases DRIVER="node path/to/driver.js"`.

## The SDK rules

An SDK is a thin client for one bobr gateway. It has five methods: call, stream, resolve, report and flush. These rules are what the shared cases check.

- **R1. Connection.** The client takes a URL (default: the `BOBR_URL` environment variable, else `http://localhost:8080`), a key (default: `BOBR_KEY`), a map of vendor keys the app holds (vendor name to key, default empty), a timeout (default 60 seconds), a resolve time-to-live (default 300 seconds) and a config file path (default none, R12). Every request to bobr sends `Authorization: Bearer <key>`.
- **R2. Call.** `POST <url>/v1/chat/completions` with `Content-Type: application/json` and `Accept: application/json`, the header `X-Bobr-Operation: <operation>`, and `X-Bobr-Tenant`, `X-Bobr-Entity`, `X-Bobr-Unit` and `X-Bobr-Session` for each of tenant, entity, unit and session that is set. `X-Bobr-Run` and `traceparent` are sent, as given, when the call sets `run` or `traceparent` (and `tracestate` with it when set; both may come from the active span, R15), and `X-Bobr-Variant` when the call names a variant: bobr then runs that variant instead of drawing one. The body is `{"messages": [{"role", "content"}]}` plus, when set, `"model"`, `"max_tokens"`, `"temperature"` and `"reasoning_effort"` (the thinking level, with `max` written `xhigh`). Messages are text: role `system`, `user` or `assistant`, content a string. A 200 answer gives the result: `text` is `choices[0].message.content` (a string, or the text parts of an array joined); `finish_reason`; `usage` normalized by R10; `call_id`, `vendor`, `model` and `variant` from `X-Bobr-Call-Id`, `X-Bobr-Vendor`, `X-Bobr-Model` and `X-Bobr-Variant`; `cost_usd` from `X-Bobr-Cost` (null when absent); `fell_back` true when `X-Bobr-Fell-Back` is `true`; `via` `gateway`.
- **R3. Stream.** `stream` sends the request of R2 with `Accept: text/event-stream` and, in the body, `"stream": true` and `"stream_options": {"include_usage": true}`. A 200 answer whose `Content-Type` starts with `text/event-stream` is read line by line: a `data:` line (one space after the colon is dropped, as the SSE format says) holding JSON is one chunk, `data: [DONE]` ends the stream, and any other line (blank, a comment starting with `:`, `event:`, `id:`, `retry:`) is skipped. A chunk's `choices[0].delta.content`, when it is a non-empty string, is delivered at once as one text event; `choices[0].finish_reason`, when set, is the finish reason; a chunk with a `usage` object sets the usage (R10); a chunk with an empty `choices` array has no text; a chunk with an `error` object ends the stream with an error (`code` its `code`, else `stream_error`; `message` its `message`; `status` 200). After `[DONE]`, one last event carries the result, read as R2 reads it from the stream's headers, with `text` the joined text and `cost_usd` null (bobr sends no cost on a stream). A body that ends before `[DONE]` is an error with `code` `stream_error` and `status` 200. Any other answer is read by R4, and R5 decides whether it falls back.
- **R4. Errors.** Any answer from bobr that is not a success is an error with `code` = the body's `error.code` (else `http_<status>`), `message` = `error.message` (else the status line), `status` = the HTTP status, `retry_after_ms` = the `Retry-After` header in whole seconds times 1000 (0 when absent or not a whole number), `call_id` = `X-Bobr-Call-Id` ("" when absent), and `retryable` = true only when the answer carries `x-should-retry: true`. On a call route `code` is the error kind (`rate_limit`, `server_error`, `context_length`, ...). Every SDK error has these six fields; with no HTTP answer, `status` and `retry_after_ms` are 0, `call_id` is "" and `retryable` is false.
- **R5. The gateway is down** when a request to bobr gets no HTTP answer (the connection is refused or reset, the name does not resolve, TLS fails), or gets a 502, 503 or 504 answer without an `X-Bobr-Call-Id` header: a proxy in front of bobr answered, or bobr could not check the key because its database is down (503 `unavailable`). Nothing else counts: a bobr error answer (which carries `X-Bobr-Call-Id`), a 401, and a timeout are errors, never a reason to fall back. A timeout is never a fallback, because the gateway may still be calling the vendor.
- **R6. Timeout.** The timeout bounds the wait for the response headers, on every request to bobr or to a vendor. When it passes, the error is `code` `timeout`, `status` 0. A stream's body has no timeout once its headers have arrived.
- **R7. Resolve and the config cache.** `resolve` sends `GET <url>/admin/v1/resolve` with the query `operation`, `type=chat`, and `model`, `tenant` and `entity` when set; then `variant=<name>` when the query names a variant, else `fallback=true`. It never sends a unit, so the answer is the config an outage runs: the named variant, or the operation's stable one, never the arm one unit drew. It returns the `Resolved` JSON as bobr sent it. The client keeps the last resolved config in memory, keyed by the exact operation, tenant, entity and variant (`""` when none): the key joins the four whole values with `\u0000`, so a config cached for `support.reply` never serves `support.rep`, and one for tenant `t1` never serves tenant `t12`. Every successful `resolve` stores its answer under that key with the time. After every successful call or stream through the gateway, when the client holds no config for the call's key or the one it holds is older than the resolve time-to-live, it starts a resolve for that call's operation, tenant, entity and variant, with the call's model when it set one, and returns without waiting for it. At most one such resolve per key runs at a time. A failed one is ignored (the old config stays) and never fails a call. `flush()` waits for every resolve in flight before it posts.
- **R8. Fallback.** When the gateway is down (R5) on a call or a stream, the client calls the operation's first vendor directly, if it can:
  1. The config is the cached one for the call's operation, tenant, entity and variant. None cached: error `gateway_unreachable`. A config with `no_direct_fallback` true: error `gateway_unreachable`, with a message that names `no_direct_fallback`; nothing is sent and no row is queued.
  2. The first vendor is `model.route[0].vendors[0]` of that config (bobr sends the effective route: an operation's vendor order is already applied), its endpoint is `vendors[<that vendor's name>]`. No route or no endpoint: error `gateway_unreachable`. Its `base_url` must be an `https` URL, or an `http` URL whose host is a loopback address (`localhost`, `127.0.0.0/8` or `::1`): the SDK sends a vendor key nowhere else. Any other: error `gateway_unreachable`, with a message that says the SDK sends a vendor key only over https or to a loopback address.
  3. The endpoint's `adapter` must be `openai`. Any other adapter: error `gateway_unreachable`, with a message that says the SDK cannot call that adapter directly.
  4. The key is the app's vendor key for that vendor's name. None: error `gateway_unreachable`, with a message that names the vendor and says the app holds no key for it.
  5. Send `POST <base_url without a trailing slash>/chat/completions` with `Content-Type: application/json`, `Accept: application/json`, and the key: `<key_header>: <key>` when `key_header` is set, else `Authorization: Bearer <key>`. The body: `model` is the route vendor's `vendor_model`, or `model_name` when that is empty; `messages` as the caller gave them; the max tokens are `settings.max_tokens` when above 0, else the caller's, written under `max_tokens_field` (or `max_tokens` when that is empty); `temperature` is `settings.temperature` when set, else the caller's; `reasoning_effort` is `settings.thinking` when set, else the caller's (`max` written `xhigh`). Never a `stream` key. The registry wins over the caller, as it does in the gateway.
  6. A 200 answer gives the result as R2 reads it, with `via` `direct`, `call_id` a new UUIDv7, `vendor` the first vendor's name, `model` `model_name`, `variant` the config's `variant`, `cost_usd` by R9, and `fell_back` false. Any other answer, or none, is an error with `code` `vendor_error` and `status` the vendor's HTTP status (0 when there was no answer).
  7. Either way the client queues one ledger row for the attempt (R11).
  A stream that falls back makes the same direct call, not streamed, and delivers the whole text as one text event, then the result.
- **R9. Cost of a direct call.** The price is the route vendor's `price` when it has one (it replaces the model's whole price), else the model's `price`, in USD per million tokens. When every usage count is 0, or every price field is 0, the cost is 0 with source `none`. When the price has no token price (only `per_unit`), the cost is 0 with source `estimate`. Otherwise each class is billed at its rate: input at `input`; cache reads at `cache_read`, or at `input` when that is 0; cache writes at `cache_write`, or at `input` when that is 0; long cache writes at `cache_write_long`, or at the cache-write rate just found when that is 0; reasoning at `reasoning`, or at `output` when that is 0; output at `output`. The cost is the sum of tokens times rate, divided by 1,000,000 and rounded to 9 decimal places. The source is `estimate` when a cache class with tokens took a fallback rate or a class with tokens has a rate of 0, else `price_table`. These are the gateway's own pricing rules; `testdata/cost-cases.json` at the repo root, when it exists, holds shared cases as `{"tolerance_usd": 1e-12, "cases": [{"name", "price", "vendor_price", "usage", "cost_usd", "cost_source"}, ...]}` (`price` and `vendor_price` are bobr's `Price` JSON, `vendor_price` absent when the route vendor has no price; `usage` is bobr's `Usage` JSON), and an SDK's tests run every case whose usage has no `units` and no `vendor_cost_usd` through its cost function, with `cost_usd` matched within `tolerance_usd`.
- **R10. Usage.** From an OpenAI usage object: `cache_read_tokens = prompt_tokens_details.cached_tokens`, `cache_write_tokens = prompt_tokens_details.cache_write_tokens`, `input_tokens = prompt_tokens - cache_read_tokens - cache_write_tokens`, `reasoning_tokens = completion_tokens_details.reasoning_tokens`, `output_tokens = completion_tokens - reasoning_tokens`, none below 0, a missing field read as 0. The OpenAI shape has no field for long cache writes (the gateway counts them in `cache_write_tokens`), so `cache_write_long_tokens` read from it is 0; the field exists for rows (R11) and the gateway's own JSON. The six counts are disjoint: a token is in exactly one of them.
- **R11. Report, the queue and flush.** `report(rows)` posts `{"calls": rows}` to `<url>/v1/ledger/calls` and returns `{"inserted", "skipped"}`, or fails by R4; before sending, it gives every row with no `id` a new UUIDv7, every row with no `call_id` its `id`, and every row with no `external_id` its `id`, so sending a row twice stores it once. A direct call (R8) queues one row: `id` and `call_id` the call id, `attempt` 1, `started_at` (RFC 3339, UTC), `operation`, `group`, `variant`, `type` `chat`, `model` (`model_name`), `model_version`, `vendor`, `vendor_model` (as sent), `status` `ok` or `error`, `finish_reason` on `ok`, `error_kind` and `http_status` on an error (`rate_limit` for 429, `auth` for 401 and 403, `unavailable` for 404, `context_length` for a 400 whose `error.code` is `context_length_exceeded`, `bad_request` for another 4xx, `server_error` for a 5xx or no answer), `usage` (all six counts), `cost_usd` and `cost_source` (`none` and 0 on an error), `latency_ms`, `cache_status` `off`, `tenant`, `entity`, `unit_key`, `config_hash`, `external_id` the call id, `trusted` false, `source` `ingest`, `run` when the call set one, `variant_forced` true when the call named a variant, and `trace_id`: the trace id of the call's `traceparent` when it is a valid version `00` (`00-<32 lowercase hex>-<16 lowercase hex>-<2 lowercase hex>`, neither id all zeros), else the call id without dashes; `parent_span_id`, the span id of a valid `traceparent` by the same rule, and `session_id` when the call set `session`; each left out otherwise. After every successful answer from bobr (a call, the end of a stream, a resolve), when rows are queued, the client posts them, up to 100 per request, oldest first: a 200 answer removes that request's rows. A 400 answer whose message starts with `calls[N]:` drops row N of that request and posts the rest again; any other 400 drops that request's rows, since sending them again cannot succeed. Any other answer (a 5xx, a 429), or none, stops the posting and keeps the rest queued, and never fails the call. The queue holds at most 1000 rows; a row past that drops the oldest. `flush()` posts the queue the same way (nothing when it is empty) and returns how many rows are still queued.
- **R12. Config file.** When the client has a config file path, it writes its config cache (each key with its `Resolved` JSON and the time it was resolved) to that file after every change, through a temporary file in the same folder renamed over it, with mode 0600, and it loads the file when the client is built. So a client that starts while bobr is down still has the configs R8 needs. The time-to-live of R7 counts from the stored time. A missing, unreadable or invalid file is ignored, and a failed write is ignored: neither ever fails a call. The file holds no key: a resolved config carries neither bobr's key nor a vendor key. With a config file path, the client also keeps its ledger queue (R11) in `<config path>.queue`, written the same way after every change to the queue, before a direct call returns, and loaded when the client is built. A missing, unreadable or invalid file is ignored. The rows hold no key. On Unix, a config file or queue file that group or other users may read, write or run is ignored too: another local user could plant a `base_url` there that receives a vendor key, or rows the client would post under its key. Give each process its own config path: processes that share one overwrite each other's files, and after a restart only the last writer's queue comes back.
- **R13. No retries.** The client sends every request once and never retries an error. An answer with `X-Bobr-Call-Id` is final: the gateway already walked the route, and a retry would bill the call again. The app decides, from `retryable` and `retry_after_ms` (R4).
- **R14. Unknown values.** Every value bobr sends as a string (an adapter, a unit kind, an error code, a cache status, a source) is read as a plain string, and a field the SDK does not know is ignored: a value added to bobr after the SDK was built never fails a read.
- **R15. Trace context.** A call or stream whose caller set no `traceparent` takes it from the span active when it starts: TypeScript from `@opentelemetry/api` when the app has it (`trace.getSpanContext(context.active())`), C# from `Activity.Current` when its id format is W3C. A valid span gives `traceparent` = `00-<trace id>-<span id>-<flags as 2 lowercase hex>`, and `tracestate` = the span's trace state when it is not empty, printable ASCII and at most 512 bytes. No active span, an invalid one (an all-zero id) or no OpenTelemetry API: no `traceparent`, and the call goes on. A caller's `traceparent` always wins and is sent as given, with the caller's `tracestate` when set; a `tracestate` without a `traceparent` is never sent. Every step of the call uses the same pair: the headers of R2 and R3, the direct call of R8 and the row of R11. The result's `trace_id` is bobr's `X-Bobr-Trace-Id` (`""` when absent), or on a direct call the row's `trace_id`.
- **R16. Outcomes.** `outcome()` posts one outcome to `POST /v1/outcomes` as `{"outcomes": [...]}` with `name`, one subject (`unit`, `tenant`, `entity` or `call_id`), and optionally `value`, `at` (RFC 3339) and `external_id`, leaving out empty fields. It never throws into the app: any failure, including no answer, is returned with `inserted` and `duplicates` at 0 and logged as one warning line that names the error code and status and nothing of the outcome. It sends once and never retries (R13); `external_id` is what makes the app's own retry safe.

## The driver protocol

An SDK ships a small driver program that speaks this protocol and turns each message into one SDK call.

The runner starts the driver once per case, from the repo root, with `sh -c "<BOBR_SDK_DRIVER>"`. It writes one JSON object per line to the driver's stdin and reads one JSON object per line from its stdout, one answer per message, in order. The driver writes nothing else on stdout (logs go to stderr). It exits 0 when stdin closes.

The first message configures a fresh client (`config_path` only when the case sets one, R12):

```json
{"op": "config", "url": "http://127.0.0.1:41234", "key": "bobr_...", "vendor_keys": {"fake-a": "sk-fake-a"}, "timeout_ms": 5000, "resolve_ttl_ms": 300000, "config_path": "/tmp/.../bobr-config.json"}
```

The other messages, each mapped to one SDK method:

| `op` | Fields | SDK method | Answer when it succeeds |
| -- | -- | -- | -- |
| `call` | `operation`, `messages` (`[{"role", "content"}]`), and optionally `model`, `max_tokens`, `temperature`, `thinking`, `tenant`, `entity`, `unit`, `session`, `run`, `variant`, `traceparent`, `tracestate`, `active_span` (`{"traceparent", "tracestate"}`: the driver runs the operation inside a child of that span) | call | `{"ok": true, "text", "finish_reason", "usage": {"input_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_long_tokens", "reasoning_tokens", "output_tokens"}, "call_id", "vendor", "model", "variant", "cost_usd", "fell_back", "via", "trace_id"}`, and `"active_span_id"` with `active_span` |
| `stream` | as `call` | stream | `{"ok": true, "events": <number of text events>, "text": <the text events joined>, "result": <the call answer without "ok" and "active_span_id">}`, and `"active_span_id"` with `active_span` |
| `resolve` | `operation`, and optionally `model`, `tenant`, `entity`, `variant` | resolve | `{"ok": true, "resolved": <the Resolved JSON>}` |
| `report` | `rows`: an array of ledger rows, bobr's `CallRow` JSON | report | `{"ok": true, "inserted", "skipped"}` |
| `flush` | none | flush | `{"ok": true, "pending": <rows still queued>}` |
| `outcome` | `name`, and optionally `unit`, `tenant`, `entity`, `call_id`, `value`, `at`, `external_id` | outcome | `{"ok": true, "inserted", "duplicates"}` |

When `outcome` returns an error, the driver answers it as a failed method: `{"ok": false, "error": {...}}`.

With `active_span`, the driver runs the operation (a stream: its whole loop, until the stream ends) inside a new span that is a child of `active_span.traceparent`: the same trace id and flags, `active_span.tracestate` (optional) as its trace state, and a new random span id, which it answers as `active_span_id` (16 lowercase hex). A .NET `Activity` cannot be given its own span id, which is why the driver makes a child and reports its id.

`config` answers `{"ok": true}`. A method that fails answers `{"ok": false, "error": {"code", "message", "status", "retry_after_ms", "call_id", "retryable"}}` with the SDK error's fields (R4). An unknown `op`, or a failure of the driver itself, answers `{"ok": false, "error": {"code": "driver", "message": "...", "status": 0}}`. `cost_usd` is a number or `null`. Every field of a call answer is present, with "" and 0 for what is unknown.

## The case files

A case is one JSON object in `cases/`, one per file; the runner reads them in file name order.

| Field | What it is |
| -- | -- |
| `name` | unique, `[a-z0-9_]+`; the subtest name |
| `description` | one sentence |
| `key` | optional: the key the driver gets instead of the project's admin key |
| `vendor_keys` | optional: the app's vendor keys; absent means `{"fake-a": "sk-fake-a"}` |
| `config_path` | optional: sent as `config_path` in the `config` message |
| `steps` | the steps, run in order |

A step is one of:

| Step | What the runner does |
| -- | -- |
| `{"sdk": {...}, "expect": <pattern>}` | sends the `sdk` object to the driver and matches its answer against `expect` (no `expect`: any answer) |
| `{"gateway": "stop"}` | closes the gateway's listener: connections are refused |
| `{"gateway": "start"}` | listens again on the same address and proxies to bobr |
| `{"gateway": "unavailable"}` | the gateway answers every request 503 `gateway unavailable` (text/plain) with no `X-Bobr-*` header, as a proxy in front of a stopped bobr would |
| `{"sdk_restart": true}` | closes the driver, starts a new one and sends it the same `config` message: a new client, as after the app restarts |
| `{"vendor_script": [{"status", "retry_after", "body", "text", "delay_ms"}]}` | queues those replies on `fake-a` (each field optional) |
| `{"expect_vendor": {"count", "last_header", "last_body"}}` | `fake-a` received exactly `count` requests; the last one's headers hold each `last_header` value (names compared without case) and its JSON body matches `last_body` |
| `{"expect_gateway": {"route", "count", "last_header", "last_query"}}` | the gateway received exactly `count` requests with that method and path (`"POST /v1/chat/completions"`); the last one's headers hold each `last_header` value and its query each `last_query` value |
| `{"expect_ledger": {"count", "rows"}}` | project `demo` holds exactly `count` ledger rows, and row `i` (newest first) matches `rows[i]`; the runner retries for up to 5 seconds, since a later ledger writer may write rows after the answer |

Three placeholders are replaced in every string of a case before it runs: `{{fake_a_url}}` (the fake vendor's root URL), `{{gateway_url}}` and `{{temp_dir}}` (an empty folder of the case's own). A step's strings may also hold `{{answer.<key>}}` (`<key>` matching `[a-z_]+`): just before the step runs, each is replaced by the string value at the top-level key `<key>` of the newest SDK answer of this case run that has that key as a non-empty string. When none has it, the step fails with the problem `no earlier answer has <key>`.

The gateway counts only the requests it received while it was listening: a request the SDK sent while it was stopped is not counted.

### Patterns

`expect`, `last_body` and the ledger `rows` are patterns, matched against the JSON the runner got:

- An object matches when every key of the pattern matches the same key of the answer; other keys of the answer are ignored.
- The string `"<any>"` matches any value but a missing key or `null`.
- The string `"<absent>"` matches only a missing key (or `null`).
- An array matches an array of the same length, element by element.
- Numbers match when they differ by at most 1e-9.
- Anything else must be equal.

A failed case names the case, the step number and the JSON path that differs, for example `case call, step 1 (sdk): $.usage.input_tokens: want 12, got 11`, then the driver's whole answer. The `config` message is step 0.

### The fake vendor

`fake-a` is an OpenAI-compatible vendor at `{{fake_a_url}}/v1` that demands the key `sk-fake-a`. Its default answer is a chat completion with the text `Hello from the fake vendor.`, finish reason `stop`, 12 prompt and 5 completion tokens. `small-1` costs 1 USD per million input tokens and 2 per million output tokens, so a default call costs 0.000022 USD. `fake-b` is an Anthropic vendor at `http://127.0.0.1:9`, where nothing listens: the cases never depend on what happens after `fake-a` fails in a way the gateway would retry on `fake-b`.

## Adding a case

Add a file `NN-short-name.json` to `cases/`, run `make test PKG=./sdk/testcases/...`, and make the reference driver pass it.
