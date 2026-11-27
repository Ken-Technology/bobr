---
test: none
---

# Traces

bobr keeps the whole trace of an agent's run, not only its model calls. Every span an app sends to `/otlp/v1/traces` is stored in the trace store, and the gateway calls made inside the trace are joined under the span that made them. You can then list and filter traces and open one as a tree with its failing steps first. You can group traces by session and by user, chart them, alert on them, score and comment on them, turn their calls into eval cases, export them and delete them.

Each command on this page is in [the CLI](cli.md). Except for `bobr traces export`, each is also an MCP tool of the same name with `_` between the words ([MCP](mcp.md)). [Observability](observability.md) covers the rest: spans out to your own trace backend, model-call spans in as ledger rows, analytics, alerts and channels.

## Concepts

- **Trace:** the spans that share one trace id, 32 lowercase hex characters. Its summary holds:
  - its name, user, session, tenant, environment, release, tags and metadata;
  - its status: `error` when a step failed;
  - its cost: every attempt of every call in it;
  - its duration: from the first start to the last end;
  - its step, call and token counts.

  A job builds the summaries every 5 seconds, so a trace reaches the list a few seconds after its spans.
- **Span, or step:** one unit of the work. Its type is one of `span`, `generation`, `embedding`, `agent`, `tool`, `retriever`, `chain`, `evaluator`, `guardrail` and `event`. bobr decides the type in this order:
  1. an explicit `bobr.span.type` or `langfuse.observation.type`;
  2. the span's family (the `gen_ai.operation.name`, `openinference.span.kind`, `traceloop.span.kind` and Vercel `ai.*` span names);
  3. `generation` when the span names a model;
  4. otherwise `span`.
- **Call node:** a gateway call of the trace that no span names: one that carried the trace's `traceparent`, shown under the span it was made from, with each attempt. A model-call span that became a ledger row (see [What becomes a row](observability.md#what-becomes-a-row)) names its row, so its cost and tokens count once.
- **Session:** the traces that share a session id, plus the calls outside any trace that sent the same `X-Bobr-Session`.
- **User:** a user id that traces carry, with their traces, sessions, cost and errors.

A span's fields come from these attributes, the families' first and the general ones (`user.id`, `session.id`, `deployment.environment.name` and the like) after them:

| Field | Attributes |
| -- | -- |
| trace name | `bobr.trace.name`, `langfuse.trace.name` |
| user | `bobr.user`, `langfuse.user.id`, `user.id`, `enduser.id` |
| session | `bobr.session`, `langfuse.session.id`, `gen_ai.conversation.id`, `session.id` |
| tenant | `bobr.tenant`, `traceloop.association.properties.customer_id` |
| environment | `bobr.environment`, `langfuse.environment`, `deployment.environment.name`, `deployment.environment` |
| release | `bobr.release`, `langfuse.release`, and `service.version` on the resource |
| version | `bobr.version`, `langfuse.version`, `gen_ai.agent.version` |
| tags | `bobr.tags`, `langfuse.trace.tags`, `tag.tags` |
| metadata | `bobr.metadata.<key>`, `langfuse.trace.metadata.<key>`, `traceloop.association.properties.<key>`, OpenInference's `metadata` JSON |
| level | `bobr.level`, `langfuse.observation.level` |
| operation | `bobr.operation`, `ai.telemetry.functionId`; a span that became a ledger row takes its row's operation |
| tool | `gen_ai.tool.name`, `ai.toolCall.name`, `tool.name`, `traceloop.entity.name` |
| agent | `gen_ai.agent.name`, `traceloop.entity.name` |

A span's text is its input and output: `bobr.input` and `bobr.output`, the `gen_ai.*` message, tool-call, retrieval and system-instruction attributes, `langfuse.observation.input` and `output`, `input.value` and `output.value`, the Vercel `ai.prompt*` attributes, `llm.input_messages.*`, `mlflow.spanInputs`, and the like. The output also holds the status message and any exception events. [Privacy](#privacy) says when text is kept.

## Sending traces

Send the spans to `POST /otlp/v1/traces` with a `call` key, as for [Spans in](observability.md#spans-in): the same route, the same limits, and the same [recipes](observability.md#recipes) for a Collector, the Vercel AI SDK, OpenLLMetry, OpenInference, the Langfuse SDK and .NET. Each span is stored in the trace store. A model-call span also becomes a ledger row, as before. Spans that are not model calls (agents, tools, chains, retrievers) are counted `skipped_not_model` in the row funnel, but are still stored. A span of a call to bobr's own host is stored with `via_gateway` true. A span that carries `bobr.call_id` is never stored, because it is bobr's own call span sent back.

The SDKs open the spans for you, through your app's own OpenTelemetry setup. In TypeScript these are `trace`, `span`, `tool`, `retrieval` and `otlpConfig(client)`. Python has `bobr.trace` (a context manager), `span`, `tool`, `retrieval`, the `@bobr.observe(type=..., name=..., sensitive=...)` decorator and `otlp_config(client)`. C# has `BobrTracing.Trace` (which returns a disposable `BobrTrace`), `Span`, `Tool`, `Retrieval` and `BobrTracing.Otlp(client)`.

```python
with bobr.trace("support-bot", session="sess-42", user="user-7", input=question) as t:
    order = bobr.tool("lookup_order", {"order_id": "1234"}, lambda: lookup_order("1234"))
    answer = client.call("support.reply", messages)  # a call node of this trace, with its session
    t.output(answer.text)
```

`trace` opens an `agent` span by default. A call through the client inside it sends the active span as its `traceparent` and the trace's session as `X-Bobr-Session`, unless the call sets its own. The `otlp` helper gives the endpoint and the `Authorization` header for your OTLP exporter, and the SDK sends nothing on its own. The Tracing sections of the [Python](../sdk/python/README.md), [TypeScript](../sdk/typescript/README.md) and [C#](../sdk/csharp/README.md) SDK READMEs show the rest.

An app on a Langfuse SDK can send its traces to bobr instead. Set `LANGFUSE_HOST` to bobr, `LANGFUSE_PUBLIC_KEY` to anything and `LANGFUSE_SECRET_KEY` to a `call` key, as [Prompts from a Langfuse SDK](prompts-langfuse.md) does. These routes take the key as the Basic auth password:

| Route | What it does |
| -- | -- |
| `POST /api/public/otel/v1/traces` | the same as `/otlp/v1/traces` |
| `GET /api/public/projects` | the project, for the SDK's auth check |
| `POST /api/public/ingestion` | a batch of events: each score-create event becomes a score, and every other event is refused on its own, since traces come over OTLP. It always answers 207. |
| `POST /api/public/scores` | a score, stored with source `feedback` |
| `POST /api/public/media`, `PUT /api/public/media/{id}/upload`, `PATCH /api/public/media/{id}` | a media upload. The first answers `{mediaId, uploadUrl}`, with `uploadUrl` null when bobr already holds the bytes. The upload link is signed, so the `PUT` takes no key. |

## Privacy

- **Text follows capture.** A span's text is kept only when capture is on for the span's operation, resolved as for a call. It is stored encrypted, as a capture under the span's id, for the project's `capture_days` (0 means 30). See [Capture, sensitive and zero-retention calls](concepts/capture-and-sensitive-calls.md). Text never goes to a column or a log line. A model-call span's text is its ledger row's capture.
- **Sensitive spans keep no text.** A span is sensitive when any of these holds:
  - its ledger row is sensitive;
  - its operation is sensitive;
  - the settings require `zdr` for it, or a privacy override for its tenant does;
  - it carries `bobr.sensitive` true;
  - a span above it is sensitive.

  A sensitive span keeps its name, ids, type, status and times. Its text, attributes, trace metadata and event attributes are dropped, and each span whose text is dropped counts `span_text_dropped_sensitive`. The SDKs' `sensitive` option sets `bobr.sensitive` and records no input or output on that span or any span under it. `sensitive:true` in the trace filter finds such traces.
- **Secrets are masked.** Attribute values pass bobr's secret redactor: a bobr key, an `sk-` vendor key, a Bearer token, or the value after an Authorization or api-key name is masked.
- **Media.** A base64 data URI in a span's text that is longer than 1 KiB becomes a media item. The text keeps a token in its place, `@@@bobrMedia:type=…|id=…|source=base64_data_uri@@@`. Each item is at most 10 MiB, with at most 20 per span. Items are encrypted, and a project keeps one copy per SHA-256. A URI that is not kept becomes `[media not kept]`. Media lasts the project's `capture_days` (0 means 30). `GET /admin/v1/media/{id}` reads an item with a `read` key.
- **Search keeps words in the clear.** With `search_text` on, the words of indexed text sit unsealed in the database, and so in its WAL, replicas and backups. They stay in backups after the text expires, and a secret the redactor missed is kept as a plain word. Sensitive text and the calls outside a trace are never indexed. It is off by default.
- **Comments and scores.** A comment on a sensitive trace or session is refused. A score's comment is dropped when the target may be sensitive. Comments are encrypted at rest.

## Limits and retention

The trace store has its own settings, `observability.traces`, and `bobr traces settings` changes them (an admin write):

| Setting | Flag | Default | What it does |
| -- | -- | -- | -- |
| `keep_days` | `--keep-days` | 90 | days spans, summaries, comments and media are kept, 1 to 3650 |
| `sample` | `--sample` | 1 | the share of traces kept, 0 to 1. It is decided from a hash of the trace id, so a trace is kept whole or not at all. |
| `max_spans_per_trace` | `--max-spans` | 10000 | spans kept per trace, 1 to 100000 |
| `disabled` | `--disable`, `--enable` | false | keep no spans. Ingest of ledger rows works as before. |
| `search_text` | `--search-text on`, `--search-text off` | off | full-text search over span and call text ([Search the text](#search-the-text)) |

```sh
bobr traces settings --keep-days 30 --sample 0.5 --reason "smaller store"
```

A span the store does not keep is counted, in this order:
1. `span_dropped_sampled`: dropped by sampling.
2. `span_dropped_time`: dropped by the time window. The span ended more than `keep_days` ago, or starts more than an hour from now.
3. `span_dropped_limit`: dropped by the trace's span limit. Two requests at once can pass the limit by at most one request's spans.

A span sent again is `span_duplicate`, and a stored one is `span_stored`. Sampling, the window and the limit never drop a ledger row, because rows are written first.

Per span, bobr reads at most 512 attributes and cuts names and field values to 256 bytes. Each side of the text is cut to 1 MiB. The request limits are those of [Spans in](observability.md#limits). Every hour a job deletes the traces older than `keep_days`, with their spans, summaries, comments and media.

## Reading

| Command | What it answers |
| -- | -- |
| `bobr traces list` | traces, newest first, filtered with `--where`, `--since` and `--until`. `--order` takes `-started_at` (default), `started_at`, `-cost_usd`, `-duration_ms` or `-errors`. Pages of up to 200, with `--cursor`. |
| `bobr traces show <trace-id>` | one trace: its failing steps first, each with its error type and message, then the tree of spans and call nodes, each with its status, latency, cost and tokens. `--text` adds each step's input and output, cut to 2,000 characters a side. `--span <id>` prints one span in full, with its text and media ids. |
| `bobr traces graph <trace-id>` | one trace as a graph: its steps, with their runs, errors, total and p95 time, cost and tokens, and an edge for each step that called another. `--mode aggregated` (the default) draws one node per step, as `type:name`. `--mode expanded` draws one node per run. A step that ran more than 9 times under one run of its parent, or more than 4 times in a row, is marked a loop. The graph keeps 200 nodes, folding the rest into `other <type>` nodes, 200 runs and 2,000 edges. |
| `bobr sessions list`, `bobr sessions show <session-id>` | sessions with their traces, cost and errors, and one session's traces in start order with their input and output, and its calls outside traces. `--where` takes `user`, `env`, `tag` and `cost`. |
| `bobr users list`, `bobr users show <user-id>` | the user ids traces carry, with traces, sessions, cost and errors, and one user's sessions |

```sh
bobr traces list --where 'status:error tool:refund env:production' --since 24h
bobr traces show 4bf92f3577b34da6a3ce929d0e0e4736 --text
bobr sessions list --where 'user:user-7 cost:>0.5' --since 7d
```

The trace filter has the grammar of [the filter grammar](observability.md#the-filter-grammar), with these keys:

| Key | Matches |
| -- | -- |
| `name`, `user`, `session`, `tenant`, `environment` (or `env`), `release`, `status`, `trace_id` | the trace's field |
| `tag`, `operation`, `model`, `tool`, `agent`, `type` | any of the trace's tags, or any of its spans' operations, models, tools, agents or types |
| `step` | any span name of the trace |
| `failed` | any failed step's name |
| `cost`, `duration`, `steps`, `calls`, `tokens` | a number, with `>`, `>=`, `<` or `<=` |
| `sensitive` | `true` or `false` |
| `meta.<key>` | a top-level metadata key |
| `text`, `input`, `output` | words in the text of the trace's spans and calls: either side, the input or the output. `bobr traces list` only, with `search_text` on. |

These read routes need a `read` key:
- `GET /admin/v1/traces` and `GET /admin/v1/traces/{trace_id}`;
- `GET /admin/v1/traces/{trace_id}/spans/{span_id}`, one span with its text;
- `GET /admin/v1/traces/{trace_id}/graph?mode=aggregated|expanded`, the steps as a graph;
- `GET /admin/v1/sessions` and `GET /admin/v1/users`, and the single-item route of each.

The Langfuse read routes answer in Langfuse's shapes with the same key: `GET /api/public/traces`, `observations`, `sessions` and `scores`, with their single-item routes, plus `v2/observations`, `v2/scores` and `v3/scores`.

### Search the text

`bobr traces settings --search-text on --reason <why>` turns on full-text search for the project. It is an admin write. A job then indexes the words of each span's and each call's text, the first 256 KiB of each side, and backfills the text already stored. `--search-text off` empties the index again. Read the warning under [Privacy](#privacy) before turning it on.

```sh
bobr traces list --where 'input:"refund policy" -output:sorry' --since 7d
bobr traces list --where 'text:refun*' --since 24h
```

- `text` searches both sides, `input` only the input and `output` only the output.
- Words are runs of letters and digits, lowercased, and the media tokens are skipped.
- A value of several words is a phrase. A `*` at its end makes the last word a prefix of at least 3 characters.
- A value is 1 to 200 characters, and a filter takes at most 5 text values. A `-` excludes the traces that match.
- Each trace in the answer lists its matches: the step and the side that matched.
- While search is off, a text key is refused with 400. A search that takes too long answers 503: narrow the time range.

## Analytics and alerts on traces

`bobr query` has two more grains: `traces`, one row per trace summary, and `spans`, one row per span. A query reads one grain, the grain of its measures. Mixing `traces` and `tool_calls` is refused with 400. Trace-grain queries read the raw tables, never the rollups. At the `traces` grain, `--where` takes the trace filter. At the `spans` grain, it takes the spans grain's dimensions.

| Grain | Measures | Dimensions |
| -- | -- | -- |
| `traces` | `traces`, `failed_traces`, `trace_error_rate`, `trace_cost_usd`, `cost_per_trace_usd`, `sessions`, `users`, `cost_per_session_usd`, `cost_per_user_usd`, `trace_duration_p50_ms`, `trace_duration_p95_ms`, `steps_per_trace`, `trace_input_tokens`, `trace_output_tokens` | `trace_name`, `user`, `session`, `tenant`, `environment`, `release` |
| `spans` | `spans`, `failed_spans`, `span_error_rate`, `tool_calls`, `failed_tool_calls`, `tool_error_rate`, `retrievals`, `step_latency_p50_ms`, `step_latency_p95_ms`, `step_latency_p99_ms` | `span_name`, `span_type`, `tool`, `agent`, `service`, `environment`, `status`, `level`, `operation`, `model`; filter only: `trace_id`, `user`, `session`, `via_gateway` |

A span carries no price, so no spans-grain measure is money.

```sh
bobr query --measure traces,trace_cost_usd,cost_per_trace_usd --by user --since 7d
bobr query --measure tool_calls,tool_error_rate --by tool --since 1h
```

Three presets read the trace store: `cost-per-trace-by-name`, `tool-errors-by-tool` and `slowest-steps-by-name` (see [Saved views and presets](observability.md#saved-views-and-presets)).

An alert can watch a trace measure, with the [spec](observability.md#the-spec) of any alert. Its `where` is the grain's filter. Its `min_calls` counts traces at the `traces` grain and spans at the `spans` grain.

```sh
bobr set alert refund-errors --spec '{"measure":"tool_error_rate","where":"tool:refund","window":"5m","condition":{"op":">","value":0.5},"min_calls":5,"notify":["ops"]}' --reason "refund tool"
```

## Scores, comments and datasets

**Scores.** `bobr score add` scores a trace (`--trace`), a span of it (`--trace` and `--span`) or a session (`--session`), as it scores a call (`--call`). The score is stored with source `feedback`, through `POST /v1/scores` with a `call` key. `bobr score list --trace` lists a trace's scores together with its spans' and calls' scores.

The SDKs take the same targets:
- TypeScript: `ScoreTarget{callId, traceId, spanId, sessionId}`;
- Python: `score(..., trace_id=, span_id=, session_id=)`;
- C#: `ScoreTarget(CallId, TraceId, SpanId, SessionId)`.

A stored span's `gen_ai.evaluation.result` events become scores with source `imported`, counted `score_imported`, at most 1,000 per request. The score goes on that span, and also on its call when the span is a model call. Each takes its name, value, label and explanation from `gen_ai.evaluation.name`, `gen_ai.evaluation.score.value`, `gen_ai.evaluation.score.label` and `gen_ai.evaluation.explanation`.

```sh
bobr score add --trace 4bf92f3577b34da6a3ce929d0e0e4736 --name user_rating --choice good
```

**Comments.** `bobr comment add` comments on a trace, a span of it or a session, with `--text` of 1 to 4,000 characters (`-` reads standard input). It needs the `change` role. `bobr comment list` answers the comments oldest first, at most 500, with a `read` key. `bobr comment delete <id>` deletes your own comment, and an admin key deletes any comment.

```sh
bobr comment add --trace 4bf92f3577b34da6a3ce929d0e0e4736 --span 00f067aa0ba902b7 --text "wrong refund amount"
```

**Datasets.** `bobr dataset add <name> --from-calls` with `--trace <id>` makes eval cases from that trace's calls. With `--trace-where <filter>` it uses the calls of the traces the filter matches, which needs `--since`. Only calls that kept a capture are used, never sensitive or zero-retention ones. `--trace` refuses a sensitive trace, and `--trace-where` skips sensitive traces and reads at most 1,000 traces. It is a `change` write, and [Evals](evals.md) covers datasets.

```sh
bobr dataset add refunds --from-calls --trace-where 'name:support-bot failed:refund' --since 7d
```

## Export and deletion

`GET /admin/v1/traces/{trace_id}/otlp` answers one trace as an OTLP JSON export request. The request holds the app's spans with their fields written back as attributes, its gateway calls as [replay](observability.md#status-test-replay-and-the-trace-link) builds them, and its scores as `gen_ai.evaluation.result` events. `?content=` picks the text:
- `none` sends no text.
- `ref` (the default) sets `bobr.input_ref` and `bobr.output_ref` on each span that has text: a link to that span's text route under `BOBR_PUBLIC_URL`.
- `full` puts the text on the spans.

A sensitive span never carries text.

`bobr traces export` writes the traces of a window as NDJSON, one OTLP JSON export request per line. Without `--since` it covers the last 24 hours. `--where` filters, and `--content` defaults to `ref`. It is a local command that writes a file, so it is not an MCP tool.

```sh
bobr traces export --since 7d --where 'name:support-bot' --content none > traces.ndjson
```

`bobr traces send <exporter> --since <time>` sends stored traces again to one exporter, at most 100 a second. Use it after a trace backend was down, or to fill a new one. The window is at most 31 days, and `--where` filters it. bobr answers 202 and sends in the background. `--dry-run` counts the traces and spans and sends nothing. It is an admin command.

`bobr traces delete <trace-id> --reason <why>` deletes one trace. `--where` with `--since` and `--until` deletes the traces a filter selects, at most 100,000. Deletion removes:
- the spans and the summary;
- the comments and scores;
- the text, including the captures of the trace's calls;
- the media.

The ledger rows and their costs stay. Each deletion writes an audit change of kind `trace_deletion`. It is an admin command, and `--dry-run` shows what it would delete.

```sh
bobr traces delete --where 'user:user-7' --since 90d --reason "user asked for deletion"
```

## The app

The web app's **Traces** page lists traces with a filter box that takes the trace filter. A text search shows each trace's matches as chips that open the trace at that step. It has tabs for Traces (`#/traces`), Sessions (`#/traces/sessions`) and Users (`#/traces/users`).
- A session (`#/traces/sessions/<id>`) shows its traces in order, with their input and output, then its calls outside traces.
- A user (`#/traces/users/<id>`) shows their totals and sessions.
- A trace (`#/traces/t/<trace_id>`) has its failed steps marked, and four tabs:
  - **Tree**: the spans and call nodes;
  - **Timeline**: each step on a time axis;
  - **Steps**: each step name's count, errors, p95, total time and cost;
  - **Graph**: the steps as a graph, aggregated or expanded, shown when the trace has two or more steps.

  A side panel shows the selected span's input and output, media, attributes and events, and its scores and comments with forms to add them.
