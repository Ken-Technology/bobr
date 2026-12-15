# @bobr-ai/sdk

A TypeScript client for bobr, the self-hosted control plane for AI calls. Every call goes through your bobr gateway, which picks the model and vendor, makes the call and records what it cost. The client is thin: `call`, `stream`, `resolve`, `report`, `flush`, `outcome` and `checkBudgets`, plus a fallback that calls the operation's first vendor directly when the gateway is down.

It needs Node 22 or later and has no runtime dependencies.

## Install

The package is not published to npm yet. Build it from the repo:

```bash
cd sdk/typescript
npm ci
npm run build    # writes dist/
```

Then depend on the folder, for example `npm install ../path/to/bobr/sdk/typescript`.

## Use

```ts
import { Bobr } from "@bobr-ai/sdk";

// Reads BOBR_URL (default http://127.0.0.1:8080) and BOBR_KEY.
const bobr = new Bobr();

const res = await bobr.call({
  operation: "support.reply",
  messages: [{ role: "user", content: "Where is my order?" }],
  tenant: "acme",
});
console.log(res.text, res.vendor, res.model, res.costUsd);

for await (const ev of bobr.stream({ operation: "support.reply", messages: [{ role: "user", content: "Hi" }] })) {
  if (ev.text) process.stdout.write(ev.text);
  if (ev.result) console.log("\n", ev.result.usage);
}
```

bobr's registry decides the model, the vendor, the max tokens and the thinking level for `support.reply`. A request can also pass `model`, `maxTokens`, `temperature`, `thinking`, `entity`, `unit`, `session`, `run` (the eval run the call belongs to, sent as `X-Bobr-Run`), `variant` (run this variant of the operation instead of drawing one, sent as `X-Bobr-Variant`), `traceparent` (the W3C trace context of your span) and an `AbortSignal` as `signal`.

`resolve({ operation, model?, tenant?, entity?, variant? })` returns the config a direct call would run with: the named variant, or, when none is named, the operation's stable variant (bobr's `fallback=true`), never an A/B arm. It takes no unit.

The URL must be an http or https URL with no user name or password; the constructor throws a `TypeError` for anything else. Other options: `timeoutMs` (default 60000; it bounds the wait for the response headers), `resolveTtlMs` (default 300000), `vendorKeys`, `configPath` and `fetch`.

## Response cache

When the operation's settings turn the gateway's response cache on, a call may be answered from a stored answer. A call can steer it with `cache`, sent as `X-Bobr-Cache-Control`:

- `noCache: true` - skip the stored answer, call the vendor and store the fresh one.
- `noStore: true` - do not store this answer.
- `maxAgeSeconds` - accept only a stored answer younger than this many seconds, a whole number from 0 to 31536000 (any other is not sent).

```ts
const res = await bobr.call({
  operation: "support.reply",
  messages: [{ role: "user", content: "Where is my order?" }],
  tenant: "acme",
  cache: { noStore: true },
});
console.log(res.cache.status, res.cache.reason, res.cache.ageSeconds);
```

Every call and stream result has `cache`: `status` (`off`, `hit`, `miss`, `partial`, `bypass`, `refresh`, or a value added later), `reason` (why, such as `not_found`, `too_old`, `no_cache` or `no_tenant`; `""` when there is none) and `ageSeconds` (on a hit, how old the stored answer is; else 0). A hit costs 0 and has no vendor. A direct call while the gateway is down has no response cache: its status is `off`.

## Budgets

When a budget acted on a call, every call and stream result has `budget`, read from bobr's `X-Bobr-Budget` header; it is `null` when no budget acted on the call, on a direct call, and when the header does not parse:

```ts
const res = await bobr.call({ operation: "support.reply", messages: [{ role: "user", content: "Hi" }], tenant: "acme" });
if (res.budget) {
  // { name: "support-tenants", bucket: "tenant=acme", used: 0.83, remaining: 51.2, resets: 1764547200, action: "over" }
  console.log(`${res.budget.name}: ${Math.round(res.budget.used * 100)}% used, ${res.budget.action}`);
}
```

`used` is the share of the limit used, `remaining` what is left in the budget's metric (dollars, tokens or calls), `resets` when the window resets in Unix seconds (`null` for a total window), and `action` one of `rerouted`, `switched`, `over` and `blocked`, read as a plain string.

`checkBudgets({ operation, tenant?, entity? })` asks bobr how its budgets would treat one call now, so the app can ask how much a tenant has left before it queues work. A `call` key may use it, as it may `resolve`. It returns bobr's answer as sent:

```ts
const check = await bobr.checkBudgets({ operation: "support.reply", tenant: "acme" });
if (!check.would_admit) console.log("over budget until", check.budgets[0]?.resets_at);
for (const b of check.budgets) console.log(b.budget, b.bucket, `${b.remaining} ${b.metric} left of ${b.limit}`, b.hard ? "hard" : "soft");
```

A call a hard budget blocks fails with `code` `budget_exceeded` (status 429). It is final: do not retry it; wait `retryAfterMs`, when the window resets, or ask a person to raise the budget.

## When the gateway is down

The client keeps the last config bobr resolved for each operation, tenant, entity and variant: the stable variant for a call that names none, never the A/B arm one unit drew. When the gateway does not answer, or the answer is a 502, 503 or 504 without `X-Bobr-Call-Id` (from a proxy in front of bobr, or from bobr when it cannot check the key), and the app holds a key for the operation's first vendor, the client calls that vendor directly and posts the call to bobr's ledger once the gateway is back:

```ts
const bobr = new Bobr({
  vendorKeys: { "fake-a": process.env.FAKE_A_KEY! },
  configPath: "/var/lib/my-app/bobr-config.json", // keeps the configs across restarts
});
```

With no cached config, or no key for that vendor, the call fails with `gateway_unreachable`. So does a call whose config bobr marked `no_direct_fallback` (a rule that must hold even while the gateway is down): it never goes to the vendor directly. A call that names a variant falls back only on that variant's own config. Only vendors with an OpenAI-compatible API (`openai` adapter) can be called directly for now. The direct call goes only to an https endpoint or one on this machine: the app's vendor key never travels over plain http. The config file holds no keys. On Unix the client ignores a config file that its group or other users may read, write or run: another local user could plant a `base_url` there that receives your vendor key. With a config file, the queue of ledger rows for direct calls is kept next to it in `<configPath>.queue`, written before a direct call returns and ignored on the same terms, so the rows survive a restart while the gateway is down. Give each process its own `configPath`: processes that share one overwrite each other's queue.

## Traces

When your app traces with OpenTelemetry, a call or stream made inside a span joins that span's trace with no code change. When you set no `traceparent`, the client sends the active span's `traceparent`, and its `tracestate` when that is printable ASCII of at most 512 bytes, so bobr's spans for the call land in your trace. This needs `@opentelemetry/api` 1.1 or later, an optional peer dependency the client loads on its first call, and a registered context manager, which any OpenTelemetry SDK sets up. Without them a call carries no trace context and works as before. A `traceparent` you set yourself, with your `tracestate` when you set one, overrides the active span; a `tracestate` without a `traceparent` is never sent. Every result carries `traceId`: bobr's `X-Bobr-Trace-Id` (`""` when absent), or on a direct call the trace id of its ledger row.

If you bundle your app with esbuild, Rollup or Vite, mark `@opentelemetry/api` as external (esbuild: `--external:@opentelemetry/api`), so the client loads it from `node_modules` at run time and the build passes with or without it. webpack needs nothing: the client's import tells it to leave the package to run time.

## Tracing

Four helpers trace your agent: `trace`, `span`, `tool` and `retrieval`. Each opens an OpenTelemetry span through your own OpenTelemetry setup, with the `bobr.*` and `gen_ai.*` attributes bobr reads, so your OTLP exporter sends a trace bobr stores and shows. Point the exporter at bobr with `otlpConfig`:

```ts
import { context, trace as otelTrace } from "@opentelemetry/api";
import { AsyncLocalStorageContextManager } from "@opentelemetry/context-async-hooks";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http";
import { BatchSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace";
import { Bobr, otlpConfig, retrieval, tool, trace } from "@bobr-ai/sdk";

const client = new Bobr();
// Or your OpenTelemetry Node SDK: what matters is a tracer provider and a context manager.
context.setGlobalContextManager(new AsyncLocalStorageContextManager().enable());
otelTrace.setGlobalTracerProvider(new TracerProvider({ spanProcessors: [new BatchSpanProcessor({ exporter: new OTLPTraceExporter(otlpConfig(client)) })] }));

const answer = await trace("support-bot", { session: "sess-1", user: "user-1", input: question }, async (t) => {
  const order = await tool("lookup_order", { order_id: "1234" }, () => orders.get("1234"));
  const docs = await retrieval(question, () => search(question), { source: "kb" });
  const result = await client.call({ operation: "support.reply", messages: [{ role: "user", content: question }] });
  t.output(result.text);
  return result.text;
});
```

| Helper | Span name | What it records |
| -- | -- | -- |
| `trace(name, options, fn)` | `name` | `bobr.span.type` (`options.type`, default `agent`), `bobr.trace.name`, `bobr.session`, `bobr.user`, `bobr.tags`, `bobr.metadata.<key>`, `bobr.environment`, `bobr.release`, `bobr.input`, and `bobr.output` from `t.output(value)`. A root, or a child of the active span |
| `span(name, options, fn)` | `name` | `bobr.span.type` (default `span`), `bobr.input`, `bobr.output` |
| `tool(name, args, fn)` | `execute_tool <name>` | `bobr.span.type` `tool`, `gen_ai.tool.name`, the arguments and the return value |
| `retrieval(query, fn, { source })` | `retrieval` or `retrieval <source>` | `bobr.span.type` `retriever`, the query, `gen_ai.data_source.id`, and the documents (`[{id, score}]`) when `fn` returns a list whose every item has a string `id` and a numeric `score`, else its result as output |

A string is written as it is and any other value as its compact JSON, cut at 1 MiB. An error `fn` throws is recorded on the span (status ERROR and an `exception` event) and thrown again, unchanged. `sensitive: true` on any helper records no input, output, arguments, result, query or documents on that span or on any span the helpers open under it, and an error there keeps its type only; names, types, tags and metadata are still written. A call or stream through the client inside a trace joins it (its `traceparent`, as above) and sends the trace's `session` as `X-Bobr-Session` when it sets none. The helpers need `@opentelemetry/api`, a registered OpenTelemetry SDK and a context manager; without them they run `fn` and record nothing, and the handle's `traceId` and `spanId` are `""`. Tracing never throws into your app. The client's own calls get no span of their own: bobr builds them from its ledger. `otlpConfig(client)` is `{ url: "<bobr URL>/otlp/v1/traces", headers: { Authorization: "Bearer <key>" } }`; the key goes in the exporter's header, never in a span.

## Picks, privacy and tenant keys

A call may pick a model from its operation's allow-list (`pick`, sent as `X-Bobr-Pick`) and require a privacy level of the vendor that serves it (`privacy`, sent as `X-Bobr-Privacy`). When no vendor meets the requirement, bobr refuses the call with `privacy_unmet` and sends the prompt nowhere. A region is 1 to 64 characters of `a-z`, `0-9` and `-`; the client refuses any other with `invalid` before sending. The result says who paid for the call (`payer`, `operator` or `tenant`, `""` on a stream and a direct call) and which requirement it met (`privacy`).

```ts
const res = await bobr.call({
  operation: "support.reply",
  messages: [{ role: "user", content: "Where is my order?" }],
  tenant: "acme",
  pick: "small-2",
  privacy: { zdr: true, noTraining: true, regions: ["eu"] },
});
console.log(res.payer, res.privacy); // "tenant", "zdr, no-training, region=eu"
```

While the gateway is down, a call with a pick or a privacy requirement falls back only on the config resolved for exactly that pick and requirement. bobr marks a config resolved with a requirement, or for a tenant with its own key, `no_direct_fallback`, so such a call fails with `gateway_unreachable` rather than go to a vendor on your key.

`bobr.tenantKeys` and `bobr.picks` manage tenants' own vendor keys and stored picks through bobr's admin API. Each sends one request with the client's key, never retries and never falls back. Every write takes an optional `reason`, the change's note (sent as `X-Bobr-Reason`; with none the change has no note), and `onBehalfOf` and `dryRun`. A tenant key goes only in the body of the request that sets it: read it from your secret store, never write it in code.

```ts
await bobr.tenantKeys.set("acme", "fake-a", {
  key: process.env.ACME_FAKE_A_KEY!,
  privacy: { zdr: "account", evidence: "acme's signed DPA" },
  reason: "acme brings its own key",
});
await bobr.tenantKeys.setMode("acme", "fake-a", "exclusive", { reason: "acme's calls never use our key" });
const { keys } = await bobr.tenantKeys.list("acme"); // each with hint, mode and health; never the key
await bobr.picks.set({ operation: "support.reply", tenant: "acme", model: "small-2", reason: "acme asked for small-2" });
```

## Prompts

A prompt is a versioned template in bobr's registry, with labels such as `production` and `staging` that point at its versions. `bobr.prompts` fetches one, caches it, and renders it locally with the template language every bobr SDK shares:

```ts
const bobr = new Bobr({ cacheDir: "/var/lib/my-app/bobr-prompts", promptTtlMs: 60_000 });

const p = await bobr.prompts.get("support/reply-system", { label: "production", fallback: "You answer support questions for {{product}}." });
p.version; p.hash; p.isFallback;
const system = p.render({ product: "Widget", seats: 3 }); // a string for a text prompt, the messages for a chat prompt

await bobr.prompts.preload({ label: "production" }); // every production prompt, in one request
```

- `get(name, { label?, version?, fallback? })` asks for a label (default `production`) or a version, never both. The answer is a `Prompt`: `name`, `version`, `label`, `type` (`text` or `chat`), `text`, `messages`, `variables`, `hash`, `isFallback` and `raw` (bobr's JSON). An unknown prompt or label is an error (`not_found`), fallback or not.
- `render(values)` fills each `{{ name }}` once, left to right: a value is inserted as it is and never read as a template again. Values are strings, numbers or booleans (numbers and booleans written as JSON writes them). A variable takes the value given, else its default; one error names every missing required variable (`missing variables: plan, product`), and a missing optional one is empty. Errors name variables, never their values. There is no logic: no conditions, loops or filters.
- `preload({ label? })` fetches every prompt at the label (default `production`) and returns how many it stored.

Caching: each prompt is kept in memory under its exact name and label or version. Within `promptTtlMs` (default 60000) a get sends nothing. After that, a get returns the cached copy at once and refreshes it in the background with `If-None-Match`, one refresh per prompt at a time; `flush()` waits for the refreshes in flight. With `cacheDir`, the last good copy of each prompt is also written there (mode 0600, the folder 0700), so a restart while bobr is down still has every prompt it fetched before. On Unix a file in it that group or other users may read, write or run is ignored.

While bobr is down (no answer, or a 502, 503 or 504 without `X-Bobr-Call-Id`), a get returns the cached copy of any age. With nothing cached it returns the `fallback` (a text, or chat messages) with `isFallback` true, `version` 0 and every variable it uses required; with no fallback it throws `gateway_unreachable`. A fallback is never cached. A timeout is an error, never a reason to use the fallback.

A prompt reaches a call in two ways:

```ts
// Bound: the operation names a prompt, and the gateway renders it with the call's variables (sent as bobr_variables).
await bobr.call({ operation: "support.reply", variables: { product: "Widget" }, messages });

// Fetched: the app renders the prompt itself and passes it, so the call's ledger row names its version (X-Bobr-Prompt).
await bobr.call({ operation: "support.triage", messages: [{ role: "system", content: system as string }, ...messages], prompt: p });
```

While the gateway is down, a call on an operation with a bound prompt renders the prompt from the cached config, as the gateway would have, and sends the result to the vendor directly; the variables themselves never reach the vendor. A missing variable fails the call before anything is sent. The ledger row names the prompt version.

Prompt text is configuration that bobr stores, serves and caches on disk: keep secrets out of it, and pass anything private as a variable.

## Errors

Every error is a `BobrError` with these fields:

| Field | What it is |
| -- | -- |
| `code` | the error kind on a call (`rate_limit`, `server_error`, `context_length`, ...), bobr's error code (`unauthorized`, ...), `http_<status>` when bobr's answer has no code, or one of the SDK's own codes below |
| `message` | bobr's message, or the SDK's |
| `status` | the HTTP status; 0 when there was no HTTP answer |
| `retryAfterMs` | the `Retry-After` header in milliseconds; 0 when absent |
| `callId` | bobr's call id, `""` when absent |
| `retryable` | true only when bobr says a retry may succeed (`x-should-retry: true`); never for the final codes below |

The SDK's own codes: `gateway_unreachable` (the gateway is down and the client cannot call the vendor directly), `vendor_error` (the direct call to the vendor failed; `status` is the vendor's), `timeout` (no response headers within `timeoutMs`), `stream_error` (a stream broke before its end), `bad_response` (a 200 answer that is not a JSON object) and `invalid` (a value refused before anything is sent: a bad privacy region, an admin write with a `reason` or `onBehalfOf` that is not printable ASCII, a bad key mode or pick scope, or a tenant or vendor that is empty, `.` or `..`).

Four codes of bobr's are final: `privacy_unmet`, `pick_not_allowed`, `tenant_key_required` and `tenant_key_rejected` (the tenant's own key was refused by its vendor). They are never retryable and never a reason to call the vendor directly, even in an answer without `X-Bobr-Call-Id`: that would send the prompt to a vendor that does not meet the requirement, or on your key instead of the tenant's.

The SDK never retries. bobr already walked the operation's route, and a retry could bill the call twice. Your app decides from `retryable` and `retryAfterMs`.

## Ledger rows

`report(rows)` posts ledger rows made elsewhere (bobr's call row JSON). A row with no `id` gets a new UUIDv7, which is written onto the row, so sending the same row again stores it once. `flush()` posts the rows of direct calls that are still queued and returns how many are left.

## Outcomes

`outcome()` reports a business result for a unit after its calls, such as a reply or a booking, for bobr's A/B reports:

```ts
const result = await client.outcome({ name: "reply", unit: "u0042", externalId: "reply-8812" });
```

Name exactly one subject: `unit`, `tenant`, `entity` or `callId` (a call's `X-Bobr-Call-Id`: bobr copies that call's unit, tenant and entity). `value` defaults to 1, and `at` to when bobr receives the outcome. `outcome()` never throws: a failure, no answer from bobr included, comes back in `error` with `inserted` and `duplicates` at 0, and as one `console.warn` line that names the error code and status and nothing of the outcome. A failure of the client itself, such as a `value` that is not a finite number, has the code `client_error`. It is sent once. To retry, send it again with the same `externalId`: bobr stores it once. A unit key must never be an email address or a name: hash it in your app if you need to.

## Scores

`score()` attaches a score to one of your calls, such as a thumbs up, a thumbs down or "sent unedited":

```ts
const result = await client.score(callId, { name: "user_rating", value: 1, externalId: "fb-1" });
if (result.ok) console.log(result.score.id);
```

`callId` is the call's `X-Bobr-Call-Id`. A score can also target a trace, one of its spans or a session: `client.score({ traceId: t.traceId }, ...)`, `{ traceId, spanId }` or `{ sessionId }` (`{ callId }` is the same as a call id). Set `value` or `choice`, not both. bobr stores the score with source `feedback`, and `result.score` is the score as bobr stored it. A `comment` is sealed at rest, and bobr drops it when the call may be sensitive: its operation is sensitive, it was a zero-retention call, or bobr holds no row for it yet. `score()` never throws: a failure, no answer from bobr included, comes back as `{ ok: false, error }` and as one `console.warn` line that names the error code and status and never the comment. A failure of the client itself has the code `local`. It is sent once. A repeat with the same `externalId` replaces the score, so a retry is safe. `client.deleteScore({ externalId: "fb-1" })`, or `deleteScore(scoreId)`, withdraws a score, such as when a person clears a rating: `{ ok: true }`, or `{ ok: false, error }` (`not_found` for a score bobr does not hold), and it never throws either.

## Tests

```bash
npm ci && npm run build && npm test     # the unit tests, from sdk/typescript
```

The shared SDK cases in `sdk/testcases` run against this SDK through `test/driver.ts`. From the repo root, with Docker for the test Postgres:

```bash
(cd sdk/typescript && npm run build)
make test-db
make sdk-cases DRIVER="node sdk/typescript/dist/test/driver.js"
```
