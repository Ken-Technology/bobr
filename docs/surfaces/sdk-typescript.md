---
test: none
---

# TypeScript SDK

`@bobr-ai/sdk` is a thin TypeScript client for one bobr gateway: it makes chat calls, streams them, resolves configs and reports ledger rows, and when the gateway is down it calls the operation's first vendor directly with your app's own key and reports the call later. This page covers its options, its five methods, batch jobs, the fallback and its errors.

The package needs Node 22 or later and has no runtime dependencies. It follows the rules R1 to R15 that every bobr SDK follows, written in `sdk/testcases/README.md` in the repo, and passes the shared test cases there.

## Install

The package is not on npm yet. Build it from a checkout of the repo:

```sh
cd sdk/typescript
npm ci
npm run build    # writes dist/
```

Then depend on the folder from your app, for example `npm install ../path/to/bobr/sdk/typescript`, and import it as `@bobr-ai/sdk`.

## The client

```ts
import { Bobr } from "@bobr-ai/sdk";

// Reads BOBR_URL and BOBR_KEY from the environment.
const bobr = new Bobr();
```

`new Bobr(options)` takes these options, each optional:

| Option | Default | What it is |
| -- | -- | -- |
| `url` | `BOBR_URL`, else `http://localhost:8080` | bobr's root URL. It must be an http or https URL with no user name or password; the constructor throws a `TypeError` for anything else. |
| `key` | `BOBR_KEY` | Your bobr key, sent as `Authorization: Bearer <key>`. Give the app a `call` key. |
| `timeoutMs` | 60000 | How long to wait for the response headers of each request. A stream's body has no timeout once its headers have arrived. |
| `resolveTtlMs` | 300000 | How long a resolved config counts as fresh. |
| `vendorKeys` | `{}` | The vendor keys your app holds, by vendor name. Used only for the direct call while the gateway is down. |
| `configPath` | none | A file that keeps the resolved configs, and the queue of rows, across restarts. Without it they live in memory only. |
| `fetch` | `globalThis.fetch` | The fetch function to send requests with; tests pass a fake. |

## call

`call` sends one chat call through the gateway (`POST /v1/chat/completions`) and returns the result.

```ts
const res = await bobr.call({
  operation: "support.triage",
  messages: [{ role: "user", content: "I was charged twice this month." }],
  tenant: "acme",
});
console.log(res.text, res.vendor, res.model, res.costUsd);
```

The request fields:

| Field | What it is |
| -- | -- |
| `operation` | The operation, sent as `X-Bobr-Operation`. Required. |
| `messages` | Text messages, each `{ role, content }` with role `system`, `user` or `assistant` and a string content. Required. |
| `model` | The model in the request. It runs when the registry sets no model, and over the project defaults' and the group's model for a new operation or one still in group `unsorted`; a model set on the operation, a variant or an override beats it. |
| `maxTokens`, `temperature` | Sent as `max_tokens` and `temperature`. The registry's settings win over them. |
| `thinking` | The thinking level: `none`, `minimal`, `low`, `medium`, `high` or `max` (sent as `reasoning_effort`, `max` as `xhigh`). |
| `tenant`, `entity`, `unit`, `session` | Sent as `X-Bobr-Tenant`, `X-Bobr-Entity`, `X-Bobr-Unit` and `X-Bobr-Session`. |
| `run` | The eval run or climb the call belongs to, sent as `X-Bobr-Run`. |
| `variant` | Run this variant of the operation instead of drawing one, sent as `X-Bobr-Variant`. |
| `traceparent`, `tracestate` | The W3C trace context of your span. `tracestate` is sent only with a `traceparent`. |
| `signal` | An `AbortSignal`. Aborting rejects the call with the signal's reason, and never falls back. |

bobr's registry decides the model, the vendor, the max tokens and the thinking level of the operation; the request only fills what the registry leaves open.

The result has every field set, `""` and 0 for what is unknown:

| Field | What it is |
| -- | -- |
| `text` | The answer's text. |
| `finishReason` | Why the answer ended, such as `stop` or `length`. |
| `usage` | Six token counts that do not overlap: `inputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `cacheWriteLongTokens`, `reasoningTokens`, `outputTokens`. |
| `callId` | The call's id in the ledger (`X-Bobr-Call-Id`). |
| `vendor`, `model`, `variant` | The vendor that answered, bobr's model name and the variant the call ran. |
| `costUsd` | The cost in USD from `X-Bobr-Cost`, or `null` when bobr sent none (a stream). |
| `fellBack` | True when the gateway moved to another vendor after an earlier attempt failed. |
| `via` | `gateway`, or `direct` when the client called the vendor itself. |
| `traceId` | bobr's `X-Bobr-Trace-Id`, or on a direct call the trace id of its ledger row. |

## stream

`stream` takes the same request and returns an async iterator. It yields each piece of text as it arrives, as `{ text }`, then one last event `{ result }` with the call's result. A stream through the gateway has `costUsd` `null`: bobr sends no cost on a stream, and the cost is on the call's ledger row. A stream that fell back to a direct call has the cost the client computed.

```ts
for await (const ev of bobr.stream({ operation: "support.triage", messages: [{ role: "user", content: "I was charged twice this month." }] })) {
  if (ev.text) process.stdout.write(ev.text);
  if (ev.result) console.log("\n", ev.result.callId, ev.result.usage.outputTokens);
}
```

When the gateway is down, the stream makes the direct call, not streamed, and yields its whole text as one event, then the result.

## resolve

`resolve({ operation, model?, tenant?, entity?, variant? })` returns the config a direct call would run with, as bobr sends it (`GET /admin/v1/resolve`): the named variant, or, when none is named, the operation's stable variant, never the A/B arm one unit drew. It takes no unit. The client keeps every config it resolves for the fallback.

```ts
const config = await bobr.resolve({ operation: "support.triage", tenant: "acme" });
console.log(config.model_name, config.settings.thinking, config.no_direct_fallback);
```

You rarely need to call it yourself. After every successful call or stream, when the client holds no config for that operation, tenant, entity and variant, or holds one older than `resolveTtlMs`, it resolves one in the background. The call does not wait for it, and a failed resolve keeps the old config.

## report and flush

`report(rows)` posts ledger rows your app made elsewhere, in bobr's call row JSON, to `POST /v1/ledger/calls`, and returns `{ inserted, skipped }`. A row with no `id` gets a new UUIDv7, and a row with no `call_id` or `external_id` gets its `id`. The rows are changed in place, so sending the same row again stores it once.

```ts
const { inserted, skipped } = await bobr.report([
  { external_id: "billing-app-1001", operation: "support.triage", status: "ok", started_at: new Date().toISOString() },
]);
```

`flush()` waits for every background resolve, posts the rows of direct calls that are still queued, and returns how many are left. Call it before your process exits.

```ts
const left = await bobr.flush();
```

## When the gateway is down

The gateway is down when a request to bobr gets no HTTP answer (the connection is refused or reset, the name does not resolve, TLS fails), or gets a 502, 503 or 504 without an `X-Bobr-Call-Id` header: a proxy in front of bobr answered, or bobr could not check the key. Nothing else counts. An error bobr answers, a 401 and a timeout are errors, never a reason to fall back: after a timeout the gateway may still be calling the vendor, and a direct call would run the call twice.

When the gateway is down, the client calls the operation's first vendor directly, with the last config it resolved for the call's operation, tenant, entity and variant, and your key for that vendor:

```ts
const bobr = new Bobr({
  vendorKeys: { "fake-a": process.env.FAKE_A_KEY! },
  configPath: "/var/lib/support-app/bobr-config.json",
});
```

The direct call fails with `gateway_unreachable` instead when:

- no config is cached for the call;
- bobr marked the config `no_direct_fallback`, a rule that must hold even while the gateway is down;
- the first vendor's base URL is not https and not a loopback address (`localhost`, `127.0.0.0/8` or `::1`): the client sends a vendor key nowhere else;
- the vendor does not speak the OpenAI format (adapter `openai`), the only one the client can call directly for now;
- your app holds no key for that vendor.

A call that names a variant falls back only on that variant's own config. The direct call sends the registry's model, max tokens, temperature and thinking level, as the gateway would, and its result has `via` `direct`, a new `callId` and the cost computed from the config's price. Whether it succeeds or fails, the client queues one ledger row for it, with `source` `ingest`, and posts the queue after the next successful answer from bobr, up to 100 rows per request. The queue holds at most 1000 rows; past that, the oldest is dropped. A failed post keeps the rows and never fails a call.

With `configPath`, the client writes its resolved configs to that file after every change, with mode 0600, and loads them when it starts, so an app that starts while bobr is down can still fall back. The queue of rows is kept next to it in `<configPath>.queue`, written before a direct call returns. Neither file holds a key. On Unix the client ignores either file when its group or other users may read, write or run it: another local user could plant a `base_url` there that receives your vendor key. Give each process its own `configPath`: processes that share one overwrite each other's files.

## Batch jobs

`bobr.batch` runs [batch jobs](../batch.md): many rows of one operation by a deadline, each on the cheapest lane that meets it.

```ts
bobr.batch.submit({ operation, rows, within?, deadline?, lanes?, escalate?, maxCostUsd?, confidence?, maxConcurrency?, pageRows? }): Promise<BatchJobHandle>
bobr.batch.open({ operation, within?, deadline?, lanes?, escalate?, maxCostUsd?, confidence?, maxConcurrency?, minChunkRows?, maxWaitS? }): Promise<BatchJobHandle>
bobr.batch.plan({ operation, rows, within?, deadline?, lanes?, escalate?, maxCostUsd?, confidence?, maxConcurrency? }): Promise<Record<string, unknown>>
bobr.batch.get(id): Promise<BatchJobHandle>
```

- `submit` creates a job, adds the rows in pages of at most `pageRows` (10,000, the most bobr takes) and 32 MiB, and starts it. When an add or the start fails, it cancels the job with the reason `submit failed` and throws the first error.
- `open` creates and starts an open job, which takes rows with `add` until `close`.
- `plan` answers which lane and vendor would run each row, at what estimated cost, and stores nothing.
- `get` reads a job you already have the id of.

A row is bobr's row object as sent: `custom_id`, and `request` (a chat row, in bobr's request shape) or `embed`, with optional `tenant`, `entity` and `unit`. `within` is a duration such as `"4h"`, `deadline` an RFC 3339 time, `lanes` a list of `sync`, `flex` and `batch`. `escalate: "auto"` needs `maxCostUsd`.

A `BatchJobHandle` has `id`, `job` (the last job bobr answered, as its JSON), `added` and `skipped` (what `submit` added and skipped, 0 otherwise), and these methods:

| Method | What it does |
| -- | -- |
| `add(rows)` | adds rows to an open job, in pages as `submit` does; returns `{ added, skipped }` |
| `close()` | stops an open job from taking rows; it runs the ones it has |
| `cancel(reason?)` | cancels the job |
| `refresh()` | reads the job again |
| `wait({ signal?, firstDelayMs?, maxDelayMs? })` | reads the job after 1 second, then after each delay doubled up to 30 seconds, until it is `completed` or `canceled`, and returns it |
| `results({ state?, limit? })` | an async iterator over every finished row's result, page by page (up to 1,000 a page) |

```ts
const rows = tickets.map((text, i) => ({
  custom_id: `ticket-${i}`,
  request: { messages: [{ role: "user", content: [{ type: "text", text }] }] },
}));
const job = await bobr.batch.submit({ operation: "support.triage", rows, within: "4h" });
const done = await job.wait();
console.log(done.state, done.counts);
for await (const r of job.results()) console.log(r.custom_id, r.state, r.lane, r.cost_usd);
```

A result is bobr's JSON as sent: `custom_id`, `state`, `lane`, `response` (chat) or `embedding`, `error`, `cost_usd` and `attempts`. A state or lane the SDK does not know stays a string. Jobs have no fallback: a job needs bobr to track its vendor batches, so with bobr down every batch method throws `gateway_unreachable` with `status` 0, sends nothing to a vendor and queues no ledger row. No method retries a request.

## Traces

When your app traces with OpenTelemetry, a call made inside a span joins that span's trace. When you set no `traceparent`, the client sends the active span's `traceparent`, and its `tracestate` when that is printable ASCII of at most 512 bytes. This needs `@opentelemetry/api` 1.1 or later, an optional peer dependency the client loads on its first call, and a registered context manager. Without them a call carries no trace context and works as before. A `traceparent` you set wins over the active span.

## Errors

Every error is a `BobrError` with six fields:

| Field | What it is |
| -- | -- |
| `code` | The error kind on a call (`rate_limit`, `server_error`, `context_length`, ...), bobr's error code (`unauthorized`, ...), `http_<status>` when bobr's answer has no code, or one of the SDK's own codes below. |
| `message` | bobr's message, or the SDK's. |
| `status` | The HTTP status; 0 when there was no HTTP answer. |
| `retryAfterMs` | The `Retry-After` header in milliseconds; 0 when absent. |
| `callId` | bobr's call id; `""` when absent. |
| `retryable` | True only when bobr says a retry may succeed (`x-should-retry: true`). |

The SDK's own codes:

| Code | When |
| -- | -- |
| `gateway_unreachable` | The gateway is down and the client cannot call the vendor directly; or `resolve` or `report` got no answer. |
| `vendor_error` | The direct call to the vendor failed; `status` is the vendor's. |
| `timeout` | No response headers within `timeoutMs`. |
| `stream_error` | A stream broke before its end. Its message says which: `the stream ended before data: [DONE]` when the body ended, `the stream broke before data: [DONE]: <type>: <text>` when the connection broke, with the error's cause in parentheses. |
| `bad_response` | A 200 answer that is not a JSON object. |

The client never retries. An answer with a call id is final: bobr already walked the operation's route, and a retry would bill the call again. Your app decides from `retryable` and `retryAfterMs`:

```ts
import { Bobr, BobrError } from "@bobr-ai/sdk";

try {
  await bobr.call({ operation: "support.triage", messages: [{ role: "user", content: "I was charged twice this month." }] });
} catch (e) {
  if (e instanceof BobrError && e.retryable) {
    await new Promise((r) => setTimeout(r, e.retryAfterMs));
    // try once more, or queue the ticket for later
  }
}
```

## Next

- [Call API](call-api.md): the HTTP routes the client calls, for apps that call bobr without an SDK.
- [When the gateway is down](../concepts/when-the-gateway-is-down.md): the fallback, from bobr's side.
- [C# SDK](sdk-csharp.md): the same client for .NET.
