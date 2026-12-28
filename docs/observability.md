---
test: none
---

# Observability

bobr sends every call it makes to your trace backend as OpenTelemetry spans, takes in the model-call spans of apps that call vendors without it, answers questions about the ledger with an analytics query, watches those answers with alerts, and serves Prometheus metrics. This page covers each part: spans out, spans in, analytics, alerts, channels and `/metrics`. Every command here is in [the CLI](cli.md) and, except where it says so, is an MCP tool of the same name with `_` between the words ([MCP](mcp.md)).

## Spans out

Each call through the gateway becomes one trace in your backend: a call span, and under it one attempt span per ledger row.

### What a call's spans hold

- **The call span** is named `bobr <operation>` (kind `SERVER`). Its trace id is the caller's, from `traceparent`, and its parent is the caller's span; with no `traceparent`, the trace id is the call id without its dashes and the span has no parent. Every answer carries the trace id in `X-Bobr-Trace-Id`. The span holds `bobr.call_id`, `bobr.project`, `bobr.operation`, `bobr.group`, `bobr.variant`, `bobr.model`, `bobr.attempts`, `bobr.fell_back`, `bobr.stream`, the call's total cost in `bobr.cost.usd`, and `bobr.overhead_ms`: the time bobr itself added to the call, before the first vendor request and after the last. A stream adds `gen_ai.response.time_to_first_chunk`, in seconds.
- **An attempt span** is named after the operation type and the vendor's model, like `chat gpt-4o-mini`. It is a `CLIENT` span when bobr sent the request and an `INTERNAL` span when bobr stopped the attempt first (an open circuit, a limit, a budget). It holds the GenAI names (`gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.model`, `gen_ai.request.max_tokens`, `gen_ai.response.finish_reasons`, `gen_ai.conversation.id`) and bobr's own: `bobr.row_id`, `bobr.attempt`, `bobr.tier`, `bobr.vendor`, `bobr.http_status`, `bobr.ttft_ms`, `bobr.cost.source` and `bobr.cache.status`. A failed attempt has status `ERROR` and `error.type`, the ledger's error kind (like `rate_limit`). `gen_ai.request.max_tokens` is what the attempt sent, after its route entry's `max_tokens` capped the call's, and is absent when it sent none.
- **Usage and cost appear once per attempt:** `gen_ai.usage.input_tokens` (cache reads and writes included), `gen_ai.usage.cache_read.input_tokens`, `gen_ai.usage.cache_write.input_tokens`, `gen_ai.usage.output_tokens` (reasoning included), `gen_ai.usage.reasoning.output_tokens` and `gen_ai.usage.cost`, the row's `cost_usd`. They are never on the call span, so a backend that sums them counts each attempt once, and an attempt that failed before any usage has none.

A sensitive operation's spans hold no text, no link to text and no error message, whatever the exporter's content option says ([Capture, sensitive and zero-retention calls](concepts/capture-and-sensitive-calls.md)).

### Exporters

An exporter is an OTLP/HTTP endpoint that gets the spans. Exporters live in the project's settings, so writing one needs the `admin` role, and each change is audited and can be reverted with `bobr revert settings`.

```sh
bobr otel exporter set local --endpoint https://otel.example.com/v1/traces --note "trace backend"
bobr otel exporter list
bobr otel exporter delete local --note "moved to another backend"
```

`bobr otel exporter set` replaces the whole exporter: a flag left out goes back to its default. Its flags:

| Flag | Default | What it does |
| -- | -- | -- |
| `--endpoint` | (required) | the full OTLP traces URL, like `https://otel.example.com/v1/traces` |
| `--protocol` | `http/protobuf` | or `http/json`; bodies are gzipped either way |
| `--headers-secret` | none | a secret holding the headers to send, as `k=v,k=v` (the `OTEL_EXPORTER_OTLP_HEADERS` format, values percent-decoded) |
| `--content` | `ref` | what text the spans carry: `ref`, `none` or `full` (below) |
| `--sample` | `1` | the share of clean calls sent: more than 0 and at most 1 |
| `--groups` | all | only calls of these groups, comma-separated |
| `--operations` | all | only calls of these operations, comma-separated |
| `--service-name` | `bobr` | the spans' `service.name` |
| `--legacy` | off | also write the older names: `gen_ai.system`, `gen_ai.usage.prompt_tokens` and `gen_ai.usage.completion_tokens`, on attempt spans only |
| `--disable` | off | keep the exporter but send it nothing |

Keep a header such as an API key out of the settings: store it as a secret and name the secret. `bobr secret set` is CLI-only, so the value stays out of an agent's transcript; it reads the value from standard input with `--value -`:

```sh
printf '%s' 'x-api-key=<your backend key>' | bobr secret set otel-headers --value -
bobr otel exporter set local --endpoint https://otel.example.com/v1/traces --headers-secret otel-headers --note "backend key"
```

Every exporter URL goes through bobr's outbound URL check, the one vendor and webhook URLs pass: an http or https URL with no user info or fragment, and not a link-local or metadata address.

### Content

- **`ref`** (the default): each attempt span gets `gen_ai.input.messages_ref` and `gen_ai.output.messages_ref`, the URL of the call's capture, `<BOBR_PUBLIC_URL>/admin/v1/calls/<call id>/capture`. Someone with a `read` key opens the text there; the backend never holds it.
- **`none`**: no text and no link.
- **`full`**: the captured text itself, in the GenAI message shape: `gen_ai.input.messages`, `gen_ai.output.messages` and, when there is one, `gen_ai.system_instructions`. One attribute holds at most 256 KiB; a longer value is cut and the span gets `bobr.content.truncated`.

Text and links come only from a capture, so a call whose capture is off, and every sensitive call, sends neither. Nor does any call an eval run makes: eval text never reaches a span.

### Sampling and filters

An exporter keeps or drops each call, in this order:

1. A call outside `--groups` or `--operations` (when set) is dropped.
2. A call whose last attempt failed, or that fell back, is always kept.
3. A call whose caller sent a `traceparent` with the sampled flag off is dropped.
4. Otherwise it is kept when a hash of its trace id falls under `--sample`.

The choice depends only on the call, so every bobr process, and a replay, makes the same one.

### The queue and its limits

Exporting never slows a call: the call ends, then its spans wait in a queue. Each exporter has its own queue in each process, so a slow backend holds up no other.

- A queue holds 10,000 calls. A call that finds it full is dropped and counted.
- A batch goes out when it holds 512 spans, or one second after its first call. One POST holds at most 512 spans and 4 MiB of them (protobuf, before gzip), so a batch of large `full` spans goes out in more POSTs.
- A backend that answers 413 gets the spans again in halves, down to one span. Only a span too large to send alone is dropped, and it counts as failed.
- Each POST has 10 seconds. After a 429, 502, 503 or 504, or no answer at all, bobr tries again after 1, 4 and 16 seconds, and honors a `Retry-After` of up to 60 seconds. After the last try the batch is dropped and its spans count as failed.

### Status, test, replay and the trace link

```sh
bobr otel status
bobr otel test local
bobr otel replay local --since 2h --dry-run
bobr otel replay local --since 2h
bobr otel trace-url 'https://traces.example.com/trace/{trace_id}' --note "link calls to traces"
```

- `bobr otel status` shows each exporter's health as each bobr process sees it (spans sent, dropped and failed today, the last success, the last error), and today's ingest funnel ([Spans in](#spans-in)). Each process writes its row every minute.
- `bobr otel test NAME` sends one span named `bobr.test` and shows what the backend answered. It needs the `admin` role.
- `bobr otel replay NAME --since T` rebuilds the calls of a window from the ledger and sends their spans to one exporter again: after the backend was down, or to fill a new one. `--until` ends the window (default now; at most 31 days after `--since`), and `--dry-run` only counts the calls and spans. `--where` keeps only the calls with a row that matches the filter, in the grammar of `bobr query --where`, and sends each such call whole. A replay that sends answers at once (202) and sends in the background, at most 1,000 calls a second, until the window is done or bobr stops; it skips ingested and imported rows, and a replayed call span has no `bobr.overhead_ms`. Each bobr process sends one replay to an exporter at a time: another to the same exporter answers 409 until the first ends. It needs the `admin` role.
- `bobr otel trace-url TEMPLATE` sets the link the web app shows on each call: a URL holding `{trace_id}`.

## Spans in

`POST /otlp/v1/traces` takes OTLP/HTTP trace exports from apps that call vendors without bobr's gateway, and turns each model-call span into one ledger row. Point the app's OpenTelemetry exporter at it with two variables:

```sh
export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=https://bobr.example.com/otlp/v1/traces
export OTEL_EXPORTER_OTLP_HEADERS='Authorization=Bearer%20bobr_...'
```

The key needs the `call` role; its name becomes the rows' `caller`. The route takes `application/x-protobuf` or `application/json`, gzipped or not, and answers in the same encoding.

### What becomes a row

Each span is read by the attribute families below. A span that one of them calls a model call becomes one row, with `source` `otel`; every other span gets no row and is counted as below. A span that is not a model call is still kept in the trace store ([Traces](traces.md)):

- A span bobr's gateway already recorded is skipped (`skipped_gateway`): one that carries `bobr.call_id`, or whose `server.address` is the host of `BOBR_PUBLIC_URL` or of `observability.ingest.gateway_hosts` in the settings. An app that traces its vendor client pointed at bobr is never counted twice.
- A span that is not a model call (an agent, a tool, a chain, a retriever) is `skipped_not_model`, and the outer span around the Vercel AI SDK's model call is `skipped_outer_span`. Both are kept in the trace store, so `bobr traces show` has them ([Traces](traces.md)).
- A span sent again (same trace id and span id) adds no row: `duplicate`.

The row's operation is the first of the operation attributes that holds a value (`observability.ingest.operation_attributes` replaces the built-in list), else `service.name` and the span's operation word, like `shop-api.chat`. An operation the registry does not hold goes to the group in `bobr.group`, or to `unsorted`; a project takes 1,000 such new names a day in each bobr process (a restart starts the count again), and past that the rows go to `unsorted.overflow`. The model is bobr's model of that name, and the vendor the registered vendor whose name, `otel_provider` or adapter matches the span's provider.

Settings > Observability > Ingest lists the operation names ingest saw that the registry does not hold. Register opens the operation form on one, and its next ingested calls are filed under the group it gets. An admin edits the gateway hosts, the operation attributes and the span limit there under Ingest settings.

Ingest never writes the registry. Its rows are untrusted (`trusted` false), are priced from bobr's own price table (`cost_usd`; the span's own cost is kept as `vendor_cost_usd`), are never exported again by an exporter, and do not count toward budgets. Cache tokens a model has no cache price for are billed at its input price and the cost is marked `estimate`. A sensitive operation's text is never kept (`text_dropped_sensitive`).

### Families

| Family | Instrumentation | How a span says it is a model call |
| -- | -- | -- |
| `bobr.*` | bobr's SDK helpers | `bobr.operation` and `bobr.usage.*` |
| `gen_ai.*` | the OpenTelemetry GenAI conventions, as OpenLLMetry 0.48 and later and other current instrumentations write them | `gen_ai.operation.name` of a model call, like `chat` |
| `gen_ai.*`, older names | OpenLLMetry up to 0.47 (`gen_ai.usage.prompt_tokens`, `llm.request.type`) | `llm.request.type` |
| `langfuse.*` | the Langfuse SDKs (v3 for Python, v4 for JS) | a generation-like observation type |
| `ai.*` | the Vercel AI SDK's telemetry | the inner span, like `ai.generateText.doGenerate` |
| `llm.*` | OpenInference (Phoenix, Arize) | `openinference.span.kind` `LLM` or `EMBEDDING` |

Each family maps its own token counts to the ledger's: input without cache reads and writes, output without reasoning.

### The funnel

`bobr otel status` counts what happened to each span today: `accepted`, `duplicate`, `skipped_gateway`, `skipped_not_model`, `skipped_outer_span`, `text_dropped_sensitive`, `rejected_invalid` and `rejected_limit`. A rejected span comes back in the answer's `partialSuccess`, with the first reason.

### Limits

| Limit | Answer past it |
| -- | -- |
| 8 MiB per body as sent | 413 |
| 64 MiB per body after gunzip | 413 |
| 10,000 spans per request | 400 |
| 1,000,000 OTLP objects per request (spans, events, links, attributes and their values) | 400 |
| 60,000 spans a minute per project and process (`observability.ingest.max_spans_per_minute`) | 429 with `Retry-After` |
| 2 requests decoded at once per process | 503 with `Retry-After: 1`, which OTLP exporters retry |

### Recipes

Each recipe is the smallest config that sends one app's spans to bobr. Replace `bobr.example.com` with your bobr's host and `bobr_...` with a `call` key.

**An OpenTelemetry Collector** that sends one app's traces to its trace backend and to bobr: two `otlphttp` exporters in one pipeline.

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318

exporters:
  otlphttp/backend:
    endpoint: https://otel.example.com
  otlphttp/bobr:
    traces_endpoint: https://bobr.example.com/otlp/v1/traces
    headers:
      Authorization: "Bearer ${env:BOBR_INGEST_KEY}"

service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/backend, otlphttp/bobr]
```

**The Vercel AI SDK** (packages `ai`, `@opentelemetry/sdk-node`, `@opentelemetry/exporter-trace-otlp-proto`): start the Node SDK with an OTLP exporter, and turn telemetry on in each call.

```ts
import { NodeSDK } from "@opentelemetry/sdk-node";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-proto";
import { generateText } from "ai";

new NodeSDK({
  serviceName: "shop-api",
  traceExporter: new OTLPTraceExporter({
    url: "https://bobr.example.com/otlp/v1/traces",
    headers: { Authorization: "Bearer bobr_..." },
  }),
}).start();

const { text } = await generateText({ model, prompt, experimental_telemetry: { isEnabled: true } });
```

**OpenLLMetry** (Python packages `traceloop-sdk` and `opentelemetry-exporter-otlp-proto-http`):

```python
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from traceloop.sdk import Traceloop

Traceloop.init(
    app_name="docs-indexer",
    exporter=OTLPSpanExporter(
        endpoint="https://bobr.example.com/otlp/v1/traces",
        headers={"Authorization": "Bearer bobr_..."},
    ),
)
```

**OpenInference** (Python packages `openinference-instrumentation-openai`, `opentelemetry-sdk` and `opentelemetry-exporter-otlp-proto-http`):

```python
from openinference.instrumentation.openai import OpenAIInstrumentor
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor

provider = TracerProvider(resource=Resource.create({"service.name": "support-bot"}))
provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter(
    endpoint="https://bobr.example.com/otlp/v1/traces",
    headers={"Authorization": "Bearer bobr_..."},
)))
OpenAIInstrumentor().instrument(tracer_provider=provider)
```

**The Langfuse SDK** (JS v4: packages `@langfuse/otel`, `@opentelemetry/sdk-node`, `@opentelemetry/sdk-trace-base` and `@opentelemetry/exporter-trace-otlp-proto`): the SDK is built on OpenTelemetry, so a second span processor sends the same observations to bobr while Langfuse keeps getting them.

```ts
import { LangfuseSpanProcessor } from "@langfuse/otel";
import { NodeSDK } from "@opentelemetry/sdk-node";
import { BatchSpanProcessor } from "@opentelemetry/sdk-trace-base";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-proto";

new NodeSDK({
  serviceName: "billing-worker",
  spanProcessors: [
    new LangfuseSpanProcessor(),
    new BatchSpanProcessor(new OTLPTraceExporter({
      url: "https://bobr.example.com/otlp/v1/traces",
      headers: { Authorization: "Bearer bobr_..." },
    })),
  ],
}).start();
```

**.NET** (packages `OpenTelemetry.Extensions.Hosting` and `OpenTelemetry.Exporter.OpenTelemetryProtocol`): give `AddOtlpExporter` the HTTP protobuf protocol and the full traces URL, and add the `ActivitySource` your GenAI instrumentation writes to, such as the one `Microsoft.Extensions.AI`'s `UseOpenTelemetry` names.

```cs
builder.Services.AddOpenTelemetry()
    .ConfigureResource(r => r.AddService("billing-worker"))
    .WithTracing(t => t
        .AddSource("billing-worker")
        .AddOtlpExporter(o =>
        {
            o.Protocol = OtlpExportProtocol.HttpProtobuf;
            o.Endpoint = new Uri("https://bobr.example.com/otlp/v1/traces");
            o.Headers = "Authorization=Bearer bobr_...";
        }));
```

## Analytics

`bobr query` and `POST /admin/v1/query` answer measures over a window of the ledger, broken down by up to two dimensions. They need the `read` role and never slow the call path: each statement has 15 seconds, and a project runs at most four queries at once per process (a fifth answers 429).

```sh
bobr query --measure calls,errors,cost_usd --by vendor --since 1h
bobr query --measure cost_usd --by operation,model --where 'group:support -status:ok' --since 7d --interval day
bobr query --calls --measure fallback_rate --where 'operation:support.reply' --since 1h --json
```

`POST /admin/v1/query` takes the same query as JSON: `measures`, `by`, `where`, `since`, `until`, `interval`, `compare`, `order`, `limit`, `grain` (`attempts` or `calls`, the CLI's `--calls`), `raw` and `saved` (a saved view, which the other fields override).

### Measures

A query counts rows (one per attempt) unless `--calls` counts calls, each with the dimensions and status of its last attempt and the cost of all its attempts.

| Measure | What it is |
| -- | -- |
| `calls` | distinct call ids |
| `attempts` | rows |
| `errors` | rows whose status is not `ok` |
| `failed_calls` | calls whose last attempt is not `ok` |
| `error_rate` | failed calls over calls |
| `fallback_rate` | calls served after a failed attempt, over calls |
| `cost_usd` | the sum of cost |
| `wasted_cost_usd` | the cost of rows whose status is not `ok` |
| `cost_per_call_usd` | cost over calls |
| `input_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_write_long_tokens`, `reasoning_tokens`, `output_tokens`, `units` | sums |
| `cache_share` | cache reads over input plus cache reads plus both cache writes |
| `cache_savings_usd` | what cache reads saved against the input price, at each row's price version |
| `cache_write_premium_usd` | what cache writes cost above the input price |
| `latency_p50_ms`, `latency_p95_ms`, `latency_p99_ms` | over `ok` attempts |
| `call_latency_p95_ms` | a call's first start to its last end |
| `ttft_p50_ms`, `ttft_p95_ms` | time to the first chunk, over streamed `ok` attempts |
| `truncated_share` | `ok` attempts that stopped on length |
| `unpriced_calls` | calls with a row of cost source `none` that has usage |
| `price_drift` | computed cost over the vendor's reported cost, on rows that have both |

### Dimensions

`--by` takes up to two of: `operation`, `group`, `variant`, `model`, `vendor`, `vendor_model`, `tier`, `attempt`, `status`, `error_kind`, `cache_status`, `thinking_sent`, `prompt`, `finish_reason`, `stream`, `tenant`, `entity`, `caller`, `source`, `trusted`, `session_id`, `run`, `experiment`, `lane`, `payer` and `family`. `--interval hour|day|week` adds UTC time buckets. `--where` takes those and the filter-only keys `trace_id`, `call_id`, `model_version`, `tagged`, `cost` (USD), `latency` and `ttft` (milliseconds) and `tokens` (all six token counts).

### The filter grammar

`--where` (and an alert's `where`, and `bobr calls list --where`) is terms separated by spaces, all of which must hold:

- `key:value`; a leading `-` negates the term: `-status:ok`.
- Commas give choices, any of which matches: `vendor:fake-a,fake-b`.
- A value ending in `*` matches a prefix: `operation:support.*`.
- `cost`, `latency`, `ttft`, `tokens`, `attempt` and `tier` take `>`, `>=`, `<` and `<=` with one number: `cost:>0.01`.
- `stream`, `trusted` and `tagged` take `true` or `false`.
- Double quotes keep spaces and commas: `tenant:"acme corp"`.
- `op`, `error` and `cache` are short for `operation`, `error_kind` and `cache_status`.

For example `operation:support.* -status:ok vendor:fake-a,fake-b cost:>0.01`. An unknown key is an error that lists the keys.

### Top N and Others

A query with `--by` keeps the top keys by `--order` (default: the first measure, highest first) and folds the rest into one row whose key is `_other`, so the rows still add up to the totals. `--limit` sets how many keys are kept: 1 to 50, default 10. `--order` takes a measure for lowest first, `-measure` for highest first, or `delta:measure` with `--compare` for most grown first.

### Compare and explain

`--compare previous` adds the window of the same length just before, and `--compare week` the same window a week earlier: each row gets `previous` and `delta`.

`bobr explain cost|cache|errors` asks the usual "what changed" question in one command: the measure against the window before, ranked by its growth, by one dimension (`--by`, default `operation`), for `--since` (default `1d`).

```sh
bobr explain cost --since 1d
bobr explain errors --since 2h --by vendor
```

`explain cost` is `cost_usd` ranked by `delta:cost_usd`; `explain cache` is `cache_share` and `cache_read_tokens` ranked by the largest drop in cache share; `explain errors` is `failed_calls` and `error_rate` per call ranked by `delta:failed_calls`.

### Saved views and presets

A saved view is a named query and the page of the web app it opens (`analytics`, `calls` or `traces`). An `analytics` view opens as a chart over Monitoring > Dashboards (`#/dashboards?view=<name>`). Your own views are yours; a shared view (`--shared`) is the project's, and writing one needs the `change` role.

A view whose page is `dashboard` is a dashboard: it holds no query of its own but `charts`, a list of up to 24, each with a `title`, a `type` (`line`, `bar`, `number` or `table`), a `query` under the rules of a view's query, and a `span` of 1 or 2 columns. `PUT /admin/v1/views/NAME` with `{"page":"dashboard","charts":[...]}` saves it, and the list sent replaces the stored one, so its order is the dashboard's. `bobr view save` saves a view of one query, and `bobr query --view` does not run a dashboard. Two people who change a shared dashboard at once would undo each other that way, so a writer that read the dashboard first sends the `updated_at` it read as `expected_updated_at`: the write answers 409 `conflict` when the dashboard was written or deleted since, and the writer reads it again and sends its change again. A writer that makes a new view, or puts a deleted one back, sends `"expected_absent": true` instead: the write only creates, and answers 409 `conflict` when a view of that owner and name is stored, so it never replaces what someone else saved under the name meanwhile. A write takes one of the two, not both, and a write without either replaces whatever is stored. `bobr view save --expected-updated-at TIME` and the MCP tool `view_save` send the `updated_at` that `bobr view show NAME --json` printed.

`GET /admin/v1/views/NAME` without `shared=true` answers the project's shared view when you have none of that name. A write to that address with the shared view's `updated_at` as `expected_updated_at` answers 409 `conflict` and says the view is the project's: send it again with `shared=true` (`--shared`). With any other `updated_at`, while you have no view of that name and the project has a shared one, the server cannot tell which happened: you read a view of your own and deleted it since, or you read the project's view and someone saved it since. The 409 says both: "Your own view NAME was deleted, or the project's view NAME changed since it was read. Read it again." `bobr view save` and the MCP tool `view_save` print that sentence. When the project has no shared view of the name, the 409 says the view was deleted since it was read.

`DELETE /admin/v1/views/NAME` answers `{"name", "deleted", "view"}`, where `view` is the view as it was stored, so a client can put back exactly what it deleted. With `?expected_updated_at=TIME`, the `updated_at` the client read, it deletes only that view: one written since answers 409 `conflict` and stays. An `expected_updated_at` that is empty or no time answers 400 `invalid`, and nothing is deleted. A delete without `shared=true` of a name you have no view of, while the project has a shared one, answers 409 `conflict` as the write does, and deletes nothing: "view NAME is the project's shared view, not your own: send the delete with shared=true". `bobr view delete NAME` and the MCP tool `view_delete` print that sentence; `--shared` (`"shared": true`) deletes the project's view. A delete without `shared=true` that names an `updated_at` the project's shared view does not have, of a name you have no view of, answers the 409 the write gets ("Your own view NAME was deleted, or the project's view NAME changed since it was read. Read it again."): the view you read was your own and is gone already, or it was the project's and someone saved it since. Either way the project's view stays. A name neither you nor the project has answers 404, and so does a delete that names the `updated_at` of a view of your own that is gone already when the project has no shared view of the name, also when the name is a preset's. A preset cannot be deleted: its name answers 403 with `shared=true`, and without it when you have no view of the name and name no `updated_at`.

A dashboard and a view of one query never replace each other: saving one under the name the other has, for the same owner, answers 409 `conflict` and says which the stored one is. Pick another name, or delete the stored one first.

```sh
bobr view save errs --measure error_rate --by vendor --since 24h
bobr query --view errs
bobr view list
bobr view show errs
bobr view delete errs
```

A duration in `--since` is kept relative to now, so the view always shows the last 24 hours. `bobr query --view NAME` runs a view; flags given beside it override the view's.

Every project has eleven presets, shared views that cannot be changed or deleted: `cost-by-operation`, `errors-by-vendor`, `p95-latency-by-model`, `cache-share-by-operation`, `wasted-cost-by-vendor`, `ttft-by-operation`, `unpriced-calls-by-model`, `price-drift-by-model`, and three over the trace store ([Traces](traces.md#analytics-and-alerts-on-traces)): `cost-per-trace-by-name`, `tool-errors-by-tool` and `slowest-steps-by-name`. A preset has no `updated_at`, since nobody saved it, and its `updated_by` is `bobr`.

### Rollups

A job keeps hourly rollups of the ledger. A query over whole past hours reads them, and the edges of its window, the current hour and what the rollups do not hold read the ledger itself. The answer says which in `source`: `raw`, `rollup` or `mixed`. `approximate` is true when a percentile came from a rollup histogram. `--raw` reads only the ledger.

After an import, or to repair them, recompute the rollups of a window (`admin` role; at most 400 days):

```sh
bobr analytics rebuild --since 60d
```

## Alerts

An alert is a registry object of kind `alert`: a measure over a window, a condition, and the channels to tell. Write alerts with the generic registry commands; they need the `change` role, and each change is audited and can be reverted.

```sh
bobr set alert support-errors --spec '{"measure":"error_rate","where":"operation:support.*","window":"5m","condition":{"op":">","value":0.2},"min_calls":20,"for":"2m","notify":["ops"]}' --note "page on support errors"
bobr set alert support-errors --patch '{"severity":"critical"}' --note "it pages now"
bobr get alert support-errors
bobr list alert
bobr revert alert support-errors --note "too noisy"
bobr delete alert support-errors --note "not needed"
```

### The spec

| Field | What it is |
| -- | -- |
| `measure` | a measure of the analytics catalog or of the trace catalog ([Traces](traces.md#analytics-and-alerts-on-traces)) |
| `where` | a filter in the grammar above |
| `by` | a dimension: each of its values is a series of its own, up to the top 50 (`_other` is never one) |
| `window` | how far back each pass reads: from `1m` to `24h` |
| `condition` | `{"op": ">", "value": 0.2}`: `>`, `>=`, `<` or `<=` and a number |
| `compare` | `previous` or `week`: the value is then the percent change against that window |
| `min_calls` | the fewest calls a series needs for a decision; default 20 |
| `for` | how long the condition must hold before the alert fires; default `0s` |
| `repeat` | send a firing notification again this often while it fires; default never |
| `notify` | channel names; each must exist in the settings, or the write is refused |
| `severity` | `warning` (default) or `critical` |
| `muted_until`, `mute_reason` | set by `bobr alert mute` |
| `disabled` | `true` stops the alert's passes |

### States and notifications

A job evaluates every alert once a minute, in one bobr process at a time. Each series is `ok`, `pending` or `firing`:

- With fewer than `min_calls` calls, nothing changes.
- When the condition holds, an `ok` series becomes `pending`, then `firing` once it has held for `for` (at once with `for` `0s`). A firing notification goes out when it starts firing, and again every `repeat`.
- When the condition stops holding, a `pending` series goes back to `ok`, and a `firing` one sends a resolved notification and goes back to `ok`.

A notification is sent before the new state is stored, so a process that runs the next pass sends nothing twice. The first 100 alerts of a project, by name, are evaluated; the rest are listed as over the limit.

```sh
bobr alert status
bobr alert events support-errors --limit 20
bobr alert mute support-errors --for 2h --note "vendor incident, known"
```

`bobr alert status` shows each series' state, value and calls; `bobr alert events` lists the state changes, newest first, with what each channel answered. A muted alert keeps its states and events but sends nothing until `muted_until`; `--for` takes `1m` to `30d`. To stop an alert for good, set `disabled` with `bobr set alert NAME --patch '{"disabled":true}'`, or delete it.

## Channels

A channel is where notifications go. Channels live in the project's settings: writing one needs the `admin` role. Every notification any part of bobr sends goes through them: alerts, health, and the notifications of other features that name channels in their settings, such as budgets and the prompt cache alerts.

```sh
bobr secret set hook-secret --value -
bobr channel set ops --type webhook --url https://hooks.example.com/bobr --secret hook-secret --note "ops webhook"
bobr secret set slack-url --value -
bobr channel set team --type slack --url-secret slack-url --note "team channel"
bobr channel list
bobr channel test ops
bobr channel delete team --note "moved to ops"
```

`bobr channel set` replaces the channel: a flag left out is removed from it. A channel an alert sends to cannot be deleted. A delivery gets three tries, 1 and then 4 seconds apart, each with 10 seconds; no error, log line or metric holds a channel's URL or a secret.

### Webhook

A webhook channel posts the whole notification as JSON to `--url`, or to the URL in the secret `--url-secret` names:

```json
{
  "kind": "alert",
  "title": "support-errors firing",
  "text": "error_rate > 0.2 over 5m where operation:support.*: 0.35 (threshold 0.2)",
  "severity": "warning",
  "at": "2026-01-01T12:00:00Z",
  "link": "/#/alerts/support-errors",
  "data": {"state": "firing", "alert": "support-errors", "measure": "error_rate", "value": 0.35, "threshold": 0.2}
}
```

`kind` says what sent it (`alert`, `budget`, `cache`, `test` and others), and `data` holds that sender's own fields. The `link` of an alert, a health notification and a test starts with `BOBR_PUBLIC_URL` when it is set (`https://bobr.example.com/#/alerts/support-errors`), so a reader in Slack can open it; without it, the link is a path. With `--secret`, each post carries `X-Bobr-Signature`: `sha256=` and the hex HMAC-SHA256 of the exact body, keyed with the secret. Check it on the raw body before you parse it:

```python
import hashlib
import hmac

def signed(body: bytes, header: str, secret: bytes) -> bool:
    want = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, header)
```

### Slack

A Slack channel posts the title in bold and the text to a Slack incoming webhook. The webhook URL is a secret, so it always goes in `--url-secret`; Slack posts are not signed.

### The health channel

`observability.health_channel` in the settings names the channel that hears when a bobr process sees something wrong with itself:

```sh
bobr set settings project --patch '{"observability":{"health_channel":"ops"}}' --note "health to ops"
```

In the app, an admin picks it under Settings > Channels: the line under the channels says where health notifications go, and Change (Pick a channel when none is set) opens a list of the project's channels, with Nowhere to send none.

Each process checks its own counters every minute and reports: ledger rows spilled to its spill file or lost, an exporter that sent nothing while failing for 10 minutes, a channel whose deliveries fail, and ingest refusing spans over its limit. Each problem is sent at most once an hour per process. `bobr channel list` shows which channel it is.

The ledger counts of the whole process go only to the health channel of the [catalog admin project](catalog.md) (`BOBR_CATALOG_ADMIN_PROJECT`, else the oldest project). Every other project hears only when its own rows spilled or were lost, with its own counts, and nothing when another project's did.

## `/metrics`

`GET /metrics` answers the Prometheus text format for the key's project. It needs the `read` role: point Prometheus at it with a `read` key as its bearer token.

| Metric | Type | Labels |
| -- | -- | -- |
| `bobr_calls_total` | counter | `project`, `operation`, `status` |
| `bobr_attempts_total` | counter | `project`, `vendor`, `model`, `status`, `error_kind` |
| `bobr_cost_usd_total` | counter | `project`, `operation`, `vendor` |
| `bobr_tokens_total` | counter | `project`, `vendor`, `kind` |
| `bobr_input_left_out_total` | counter | `project`, `vendor`, `model`: each route entry a call left out because its input estimate was over the entry's [`max_input_tokens`](concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input) |
| `bobr_rate_limit_left_out_total` | counter | `project`, `vendor`, `model`, `rate_limit`: each route entry a call left out because the bucket of the [rate limit at entry](concepts/models-vendors-and-routes.md#cap-a-tenants-requests-a-minute-at-one-entry) it names was full |
| `bobr_call_duration_seconds`, `bobr_attempt_duration_seconds`, `bobr_ttft_seconds`, `bobr_gateway_overhead_seconds` | histogram | `project` |
| `bobr_ledger_recorded_total`, `bobr_ledger_written_total`, `bobr_ledger_spilled_total`, `bobr_ledger_replayed_total`, `bobr_ledger_lost_total` | counter | none for a key of the catalog admin project, `project` for any other key |
| `bobr_otel_export_spans_total` | counter | `project`, `exporter`, `outcome` (`sent`, `dropped`, `failed`) |
| `bobr_otel_export_queue` | gauge | `project`, `exporter` |
| `bobr_ingest_spans_total` | counter | `project`, `outcome` (the funnel's outcomes) |
| `bobr_trace_spans_total` | counter | `project`, `outcome` (what the trace store did with each ingested span) |
| `bobr_alerts_firing` | gauge | `project`, `alert` |
| `bobr_notify_total` | counter | `project`, `channel`, `outcome` |
| `bobr_realtime_sockets` | gauge | `project` (the realtime sockets open in this process) |
| `bobr_realtime_refused_total` | counter | `project` (the sockets refused because the process held `BOBR_REALTIME_MAX_SOCKETS`) |

The Go runtime and process basics (`go_goroutines`, `process_start_time_seconds` and the rest) come with them. A project keeps at most 200 `operation` label values, and 200 `model` values on `bobr_attempts_total`, `bobr_input_left_out_total` and `bobr_rate_limit_left_out_total`; later ones are counted under `_other`, so a caller cannot grow the series without end. Each process counts its own calls and spans, so sum the counters across processes; `bobr_alerts_firing` reads the stored states, so every process reports the same value. The runtime basics carry no `project` label: they are the whole process's, and every key sees them. The `bobr_ledger_*` counters count the ledger writer's rows. A key of the [catalog admin project](catalog.md), the project `BOBR_CATALOG_ADMIN_PROJECT` names or else the oldest one, sees them for the whole instance, with no labels, as one set of series; a key of any other project sees them only for its own project's rows, with the `project` label, so on an instance that serves several projects no key outside the admin project sees another project's ledger writes.

## The SDKs and trace context

The SDKs put their calls in your trace. A call made while a span is active sends that span's `traceparent` (and `tracestate`), so bobr's call span lands under it; a `traceparent` you pass yourself wins. Every result carries the trace id bobr answered. See the Traces section of the [TypeScript SDK](../sdk/typescript/README.md) and the [C# SDK](../sdk/csharp/README.md) READMEs; the Python SDK takes `traceparent` on each call.

## Local start

`bobr up` runs bobr on your machine: bobr in your own process, on `127.0.0.1:8080`, and Postgres 17 in a Docker container it starts, reuses and stops. It needs the `bobr` binary and Docker; with no Docker it exits 3 and points at `bobr serve` with `BOBR_DATABASE_URL` set to a Postgres you run.

```sh
bobr up --fake
```

- Its folder, `~/.bobr` unless you pass `--dir`, holds `master.key`, `postgres.password`, the lock file `up.lock` and the ledger's spill file. Docker holds the container `bobr-up-<h>` and the volume `bobr-up-<h>-data`, named after the folder's path.
- A new database gets the project `default` (`--project` picks another) and an admin key, printed once and saved in `~/.config/bobr/config.json` unless that file exists.
- `--fake` runs the `fakevendor` binary and registers vendor `fake`, model `fake-small`, group `demo` and operation `demo.hello` on it, so `demo.hello` answers with no vendor key.
- One `bobr up` runs per folder: a second one on the same folder exits 1 with "already running (pid N)".
- A port another process holds on `127.0.0.1` or `::1` fails at once (exit 1) with its address, before Docker pulls or starts anything: the URL `bobr up` prints and saves names `localhost`, which resolves to either. From then on `bobr up` holds the port on both and serves on both, so no other process can take it while Postgres starts. A machine with no IPv6 loopback gets `127.0.0.1` alone.
- The first start pulls the Postgres image. A pull that fails, as one a registry times out does, runs again, up to three times. One that another try cannot fix fails at once with the line `docker pull` printed: the registry has no such image, refuses the login or the access, or rate-limits the machine. Docker publishes Postgres on a port it picks on `127.0.0.1`; a start that fails because another process holds that port runs again on the next one, up to five starts in all.
- A folder whose `master.key` or `postgres.password` is gone is refused (exit 3) while Docker still holds its container or volume, because new keys could not read the old data. The message names the two `docker` commands that remove them.
- Ctrl-C stops bobr, then the container. The volume keeps the data for the next `bobr up`.

The [README](../README.md#local-start) has the flags and how to remove a local start.

## Moving to a server

A local start's registry and calls move to any other bobr. Against the local start:

```sh
bobr export > registry.yaml
bobr calls export --since 30d > calls.ndjson
```

Then against the server, with `BOBR_URL` and an admin key of the server in `BOBR_KEY`:

```sh
bobr apply registry.yaml
bobr ledger import calls.ndjson
```

The server then has the same calls, with the same cost to the nano-dollar. Drop `--since` to take every row. What does not move:

- **Vendor keys** are secrets and do not export: set each one again on the server, with `bobr vendor key set <vendor> --value -` and the key on standard input.
- **The change history** stays behind: the server records the apply as its own changes.
- **The rows' source:** imported rows get `source: import`, so `bobr calls list --source import` tells them from the server's own calls.
