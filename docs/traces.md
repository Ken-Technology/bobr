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

  A job builds the summaries every 5 seconds, so a trace reaches the list a few seconds after its spans. After an upgrade that adds a fact to the summary, such as whether the trace's top step failed itself, the same job rebuilds the summaries stored before it: 200 at a time, in the time its round has left once no trace coming in waits. Until a trace's turn, its row in the list shows what its stored summary holds. A summary the job cannot rebuild, because a span of its trace or its project's settings does not read or the database failed at that moment, is the job's error once and is not tried again while that server runs: the job goes on to the next ones, and that trace keeps an empty final status (no `root_status`). The job tries it again once at each server start, when it reads the summaries one more time in the same batches and rebuilds those that have no final status, and whenever a new span or call of the trace is stored. Traces that fail on every round, such as the ones a project sends while its settings do not read, do not hold the rebuild back: a round in which 1,000 traces failed still reads one batch. The rebuild keeps an old trace made only of calls in the list, also when the project has lowered its sample rate or turned tracing off since.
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
| `POST /api/public/media`, `PUT /api/public/media/{id}/upload`, `PATCH /api/public/media/{id}` | a media upload. The first answers `{mediaId, uploadUrl}`, with `uploadUrl` null when bobr already holds the bytes, and 400 when the trace is capture off. The upload link is signed, so the `PUT` takes no key. |

## Privacy

- **Text follows capture.** A span's text is kept only when capture is on for the span's trace (see the next point). It is stored encrypted, as a capture under the span's id, for the project's `capture_days` (0 means 30). See [Capture, sensitive and zero-retention calls](concepts/capture-and-sensitive-calls.md). Text never goes to a log line, and goes to a column only as search words when `search_text` is on. A model-call span's text is its ledger row's capture.
- **Capture is decided for the whole trace.** Capture is resolved for each span as for a call: a model call's span by its ledger row, any other span by its own operation (the project's `observability.ingest.operation_attributes` when set, else `bobr.operation`, then `ai.telemetry.functionId`, made a name as a row's is) and its tenant. When capture is off for any span of a trace, it is off for every span of that trace in the request, model calls included, and for every span of the trace that comes in a later request. So capture off on an operation or a tenant also covers the agent and tool spans around its calls, which SDKs send without `bobr.operation` or `bobr.tenant`.
- **Capture off reaches what was stored before.** An SDK sends a span when it ends, so the span that turns capture off, such as the agent span that names the tenant, often comes after the spans inside it, and a gateway call of the trace stores its text when it is made. When that span comes in, bobr records the trace as capture off in the transaction that stores the span, and what it already stored of the trace goes through capture off: each span stored earlier keeps only the attributes, names, tags and events it would keep had it come later, and loses its text; the text of every call of the trace goes, gateway calls included, with its search words; the trace's media goes; the scores on the trace, on a call of it or on a session of it lose their reasons and comments, and the eval results on them their outputs, since a judge's reason or a recorded answer may quote the user; and the trace's summary drops its names, tags and metadata until it is rebuilt. A stored span no longer says which attribute its trace metadata came from, so it keeps a metadata entry only when `keep_attributes` holds every attribute the entry could have come from, and it drops a tool or agent that repeats a span name that is not a name.
- **Capture off holds at every later write.** Once a span of a trace is stored capture off, every write of the trace's text checks for it and keeps nothing. A span's or a gateway call's text still waiting to be written, a model call span's included, is not written, and a gateway call's ledger row written later deletes the text its call stored before it. A media upload is refused: `POST /api/public/media` answers 400, and the upload of an item started before is refused. A score on the trace, on a call of it or on a session of it, an online eval's or a posted one, is stored with no reason and no comment, and an eval result with no output. Each check is one read of a small table that lists each project's capture-off traces. The writes of a trace hold a lock on it until their transaction ends, a span write that decides capture on its own and the text writes together, so two requests of one trace at the same moment see each other's capture off, and writes of different traces never wait on each other. The capture writer waits at most 200 ms for its trace's lock and its project's lock. A write that holds one longer, such as a span write of a big trace or a batch of a trace deletion, has the capture set aside and tried again after the captures queued behind it, for up to 30 seconds, with the other captures of its trace waiting behind it, so one trace never holds back the text of other traces. A capture that waits gets the lock as soon as that write ends, so writes that come back to back cannot keep it out.
- **A big trace is cleaned in steps.** The cleanup of what a trace stored before it turned capture off runs in transactions of at most 1,000 spans and 1,000 call texts each, under the trace's lock, after the request's spans are stored. A request cleans for at most a second once its spans are stored, then answers: the job `observability.capture_off` finishes a cleanup that needs longer within seconds, a step at a time, and each step goes on from the spans not yet cleaned. So a request of a big trace answers well within an SDK's export timeout, and the SDK does not send its spans again. Every write of the trace's text finds it capture off from the first step on. A trace that is capture off from its first span has nothing stored to clean, so its later requests rewrite nothing.
- **What capture off does not reach.**
  - A score or an eval result on a session, rather than on a trace, finds the session's capture-off traces through their summaries, which are built a moment after the spans come in, and takes no lock on them. One written in that moment keeps its text.
  - A project that keeps no spans (`disabled` below) stores no span to mark a trace capture off. The request that turns a trace capture off still clears what was stored of it before, but the text of a gateway call made after that request is kept.
  - Until a big trace's cleanup is done, a reader can still see what is not cleaned yet, as before the span that turned it off came in.
  - What a reader or an export took before capture turned off has left bobr already, and the search words of deleted text stay in database backups (see search below).
- **Capture off keeps only known attributes.** An app can put user text into any attribute: a session title that starts with the user's first message, a tool's argument, `gen_ai.prompt`. So with capture off for a span, bobr keeps an attribute, a trace metadata entry or an event attribute only when its name is on the [capture-off allowlist](#the-capture-off-allowlist). It drops every other one, and the span's `dropped_attributes` counts them. The count is a number only: bobr keeps no name or value of a dropped attribute. An evaluation event's explanation is not kept as the score's reason.
- **Capture off keeps only name-shaped names.** An app can also name a span, a trace, a tag or an event after the user's first message. So with capture off, the span's name, its trace name, each tag, each event name, and the tool or agent a span's name stands for are kept only when they are a name: 1 to 128 letters (in any case), digits, `.`, `_` and `-`, starting with a letter or digit, or the GenAI shape `<gen_ai.operation.name> <name>`, such as `chat gpt-4o` or `execute_tool lookup_order`, where the first word is the span's own `gen_ai.operation.name` and the rest is a name or the span's own model, tool or agent. A span name that is not a name becomes the span's type, such as `agent`. A trace name, tag, event name, tool or agent that is not a name is left out. Each counts in `dropped_attributes`. The other fields stay as they are: type, status, times, operation, model, user, session, tenant, environment, release, version, and a tool or agent read from its own attribute. So the trace filters work the same for them. With capture on, attributes and names are kept as sent, apart from text and cost attributes, which never become attributes.
- **Sensitive spans keep no text.** A span is sensitive when any of these holds:
  - its ledger row is sensitive;
  - its operation is sensitive;
  - the settings require `zdr` for it, or a privacy override for its tenant does;
  - it carries `bobr.sensitive` true;
  - a span above it is sensitive.

  A sensitive span keeps its name, ids, type, status and times. Its text, attributes, trace metadata and event attributes are dropped, and each span whose text is dropped counts `span_text_dropped_sensitive`. The SDKs' `sensitive` option sets `bobr.sensitive` and records no input or output on that span or any span under it. `sensitive:true` in the trace filter finds such traces.
- **Secrets are masked.** Attribute values pass bobr's secret redactor: a bobr key, an `sk-` vendor key, a Bearer token, or the value after an Authorization or api-key name is masked.
- **Media.** A base64 data URI in a span's text that is longer than 1 KiB becomes a media item. The text keeps a token in its place, `@@@bobrMedia:type=…|id=…|source=base64_data_uri@@@`. Each item is at most 10 MiB, with at most 20 per span. Items are encrypted, and a project keeps one copy per SHA-256. A URI that is not kept becomes `[media not kept]`. Media lasts the project's `capture_days` (0 means 30). A trace with capture off keeps no media. `GET /admin/v1/media/{id}` reads an item with a `read` key.
- **Search keeps words in the clear.** With `search_text` on, the words of indexed text sit unsealed in the database, and so in its WAL, replicas and backups. They stay in backups after the text expires, and a secret the redactor missed is kept as a plain word. Sensitive text and the calls outside a trace are never indexed. It is off by default.
- **Comments and scores.** A comment on a sensitive trace or session is refused. A score's comment is dropped when the target may be sensitive. A score on a capture-off trace, or on a session with one, keeps no reason and no comment, whoever writes it. Comments are encrypted at rest.

## Limits and retention

The trace store has its own settings, `observability.traces`, and `bobr traces settings` changes them (an admin write):

| Setting | Flag | Default | What it does |
| -- | -- | -- | -- |
| `keep_days` | `--keep-days` | 90 | days spans, summaries, comments and media are kept, 1 to 3650 |
| `sample` | `--sample` | 1 | the share of traces kept, 0 to 1. It is decided from a hash of the trace id, so a trace is kept whole or not at all. |
| `max_spans_per_trace` | `--max-spans` | 10000 | spans kept per trace, 1 to 100000 |
| `disabled` | `--disable`, `--enable` | false | keep no spans. Ingest of ledger rows works as before. |
| `search_text` | `--search-text on`, `--search-text off` | off | full-text search over span and call text ([Search the text](#search-the-text)) |
| `keep_attributes` | `--keep-attribute <name>` (repeat it), `--no-keep-attributes` | none | attribute names that spans keep while capture is off, beside the [capture-off allowlist](#the-capture-off-allowlist). Each entry is an exact name, or a prefix that ends in `.`, at most 200 entries of 1 to 256 bytes, with no spaces and no `*`. `--keep-attribute` replaces the list. No effect while capture is on. |

```sh
bobr traces settings --keep-days 30 --sample 0.5 --note "smaller store"
```

A span the store does not keep is counted, in this order:
1. `span_dropped_sampled`: dropped by sampling.
2. `span_dropped_time`: dropped by the time window. The span ended more than `keep_days` ago, or starts more than an hour from now.
3. `span_dropped_limit`: dropped by the trace's span limit. Two requests at once can pass the limit by at most one request's spans.

A span sent again is `span_duplicate`, and a stored one is `span_stored`. Sampling, the window and the limit never drop a ledger row, because rows are written first. `bobr otel status` shows today's count of each, next to the ledger rows' funnel, and `/metrics` counts them per process as `bobr_trace_spans_total`.

### The capture-off allowlist

While capture is off for a span, it keeps only the attributes, trace metadata entries and event attributes whose names are on this list, or on the project's `keep_attributes`:

- **bobr's own structure:** `bobr.project`, `bobr.row_id`, `bobr.run`, `bobr.config_hash`, `bobr.variant`, `bobr.variant_forced`, `bobr.attempts`, `bobr.attempt`, `bobr.attempt.sent`, `bobr.tier`, `bobr.fell_back`, `bobr.stream`, `bobr.overhead_ms`, `bobr.http_status`, `bobr.ttft_ms`, `bobr.cost.source`, `bobr.cache.status`, `bobr.thinking.asked`, `bobr.units`, `bobr.payer`, `bobr.budget.action`, `bobr.input_ref` and `bobr.output_ref`, and the `bobr.*` names a field reads (listed below). No other `bobr.*` name is kept: `bobr.metadata.<key>` holds what an app passes as a trace's metadata, which can be the user's text, so it needs `keep_attributes` (`--keep-attribute bobr.metadata.`). `bobr.input` and `bobr.output` are text, so they are never attributes.
- **The resource:** `service.name`, `service.version`, `service.namespace`, `service.instance.id`, `deployment.environment`, `deployment.environment.name`, `telemetry.sdk.name`, `telemetry.sdk.language`, `telemetry.sdk.version`, `telemetry.auto.version`, `telemetry.distro.name`, `telemetry.distro.version`, `otel.scope.name`, `otel.scope.version`, `otel.library.name`, `otel.library.version`, `host.name`, `host.id`, `host.arch`, `host.type`, `os.type`, `os.name`, `os.version`, `process.pid`, `process.runtime.name`, `process.runtime.version`, `process.executable.name`, `container.id`, `container.name`, `container.image.name`, `container.image.tag`, `container.runtime`, `k8s.cluster.name`, `k8s.namespace.name`, `k8s.node.name`, `k8s.pod.name`, `k8s.pod.uid`, `k8s.container.name`, `k8s.deployment.name`, `k8s.replicaset.name`, `k8s.statefulset.name`, `k8s.daemonset.name`, `k8s.job.name`, `k8s.cronjob.name`, `cloud.provider`, `cloud.platform`, `cloud.region`, `cloud.availability_zone`, `cloud.account.id`, `faas.name`, `faas.version`, `faas.trigger`, `faas.coldstart`.
- **Span kind, status and errors:** `span.kind`, `otel.span.kind`, `otel.status_code`, `status.code`, `error.type`, `exception.type`, `http.request.method`, `http.response.status_code`, `http.method`, `http.status_code`, `http.route`, `rpc.system`, `rpc.service`, `rpc.method`, `rpc.grpc.status_code`, `server.address`, `server.port`, `network.protocol.name`, `network.protocol.version`, `url.scheme`. A URL, a query or a statement is not on it.
- **GenAI attributes with no content:** `gen_ai.system`, `gen_ai.provider.name`, `gen_ai.operation.name`, `gen_ai.output.type`, `gen_ai.request.model`, `gen_ai.request.max_tokens`, `gen_ai.request.temperature`, `gen_ai.request.top_p`, `gen_ai.request.top_k`, `gen_ai.request.frequency_penalty`, `gen_ai.request.presence_penalty`, `gen_ai.request.seed`, `gen_ai.request.choice.count`, `gen_ai.request.encoding_formats`, `gen_ai.response.model`, `gen_ai.response.id`, `gen_ai.response.finish_reasons`, `gen_ai.conversation.id`, `gen_ai.agent.id`, `gen_ai.agent.name`, `gen_ai.agent.version`, `gen_ai.tool.name`, `gen_ai.tool.call.id`, `gen_ai.tool.type`, `gen_ai.data_source.id`, `gen_ai.embeddings.dimension.count`, `gen_ai.token.type`, `gen_ai.evaluation.name`, `gen_ai.evaluation.score.value`, `gen_ai.evaluation.score.label`, `gen_ai.openai.request.service_tier`, `gen_ai.openai.response.service_tier`, `gen_ai.openai.response.system_fingerprint`, and every name that starts with `gen_ai.usage.`. Prompts, completions, messages, tool arguments and results, and descriptions are not on it.
- **Other instrumentations' kinds, names and counts:** `openinference.span.kind`, `traceloop.span.kind`, `traceloop.entity.name`, `traceloop.workflow.name`, `llm.request.type`, `llm.model_name`, `llm.provider`, `llm.system`, `ai.operationId`, `ai.model.id`, `ai.model.provider`, `ai.response.id`, `ai.response.model`, `ai.response.finishReason`, `ai.toolCall.name`, `ai.toolCall.id`, `ai.telemetry.functionId`, `langfuse.observation.type`, `langfuse.observation.level`, and every name that starts with `llm.token_count.`, `llm.usage.` or `ai.usage.`.
- **Common ids, names, counts and durations:** `user.id`, `enduser.id`, `session.id`, `tenant.id`, `request.id`, `tool.name`, `code.function`, `code.function.name`, `code.namespace`, `code.lineno`, `code.line.number`, `thread.id`, `duration`, `duration_ms`, `retry.count`, `http.request.resend_count`.
- **Every attribute bobr reads into a field** of a span or a ledger row, apart from costs: the model, token counts, finish reason, operation, tool, agent, user, session, tenant, trace name, environment, release, version and tags, as each [attribute family](observability.md#spans-in) names them. These include `bobr.operation`, `bobr.group`, `bobr.model`, `bobr.vendor`, `bobr.usage.*` token counts, `bobr.span.type`, `bobr.level`, `bobr.trace.name`, `bobr.user`, `bobr.session`, `bobr.tenant`, `bobr.entity`, `bobr.unit`, `bobr.environment`, `bobr.release`, `bobr.version`, `bobr.tags`, `langfuse.trace.name`, `langfuse.user.id`, `langfuse.session.id`, `langfuse.trace.tags` and `traceloop.association.properties.customer_id`. A trace name or tag read from one of them is kept only when it is a name, as above. An attribute a trace name or tags are read from is never kept as an attribute with capture off, whatever `keep_attributes` says: not a second trace name beside the one the field read, and not a tags array too long to read.

So with capture off, `bobr.metadata.<key>`, `langfuse.trace.metadata.<key>`, `traceloop.association.properties.<key>` and OpenInference's `metadata` are dropped unless `keep_attributes` names them, and `meta.<key>` in a trace filter finds only the metadata a span kept. A span's text attributes are never kept as attributes, whatever the list says. With capture off they are not stored at all.

To keep more, name the attributes you know hold no user text:

```sh
bobr traces settings --keep-attribute app.step --keep-attribute langfuse.trace.metadata. --note "keep the step and the metadata with capture off"
```

Set `keep_attributes` only once every bobr process on the database runs v0.2.10 or later, and remove it before you go back to an older version: an older process cannot read a settings object that holds it ([Upgrades and migrations](run/upgrades-and-migrations.md#keep_attributes-and-older-processes)).

### Per span

Per span, bobr reads at most 512 attributes and cuts names and field values to 256 bytes. Each side of the text is cut to 1 MiB. The request limits are those of [Spans in](observability.md#limits). Every hour a job deletes the traces older than `keep_days`, with their spans, summaries, comments and media. A comment on a session goes once the comment is older than `keep_days` and the session has had nothing in that time: no trace of it ended and no call of it started in the last `keep_days`. So a comment dated long ago, such as an imported one, stays while its session is active, and goes `keep_days` after the session's last trace or call, even when the session's calls (ledger rows, which are never deleted) remain.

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

`bobr traces settings --search-text on --note <why>` turns on full-text search for the project. It is an admin write. A job then indexes the words of each span's and each call's text, the first 256 KiB of each side, and backfills the text already stored. `--search-text off` empties the index again. Read the warning under [Privacy](#privacy) before turning it on.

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
bobr set alert refund-errors --spec '{"measure":"tool_error_rate","where":"tool:refund","window":"5m","condition":{"op":">","value":0.5},"min_calls":5,"notify":["ops"]}' --note "refund tool"
```

## Scores, comments and datasets

**Scores.** `bobr score add` scores a trace (`--trace`), a span of it (`--trace` and `--span`) or a session (`--session`), as it scores a call (`--call`). The score is stored with source `feedback`, through `POST /v1/scores` with a `call` key. `bobr score list --trace` lists a trace's scores together with its spans' and calls' scores, oldest first, 1,000 a page. When more follow, the answer's `next_cursor` (in text, the last line `more: --after <cursor>`) is the `after` of the next page: `GET /admin/v1/traces/<id>/scores?after=<cursor>`, `bobr score list --trace <id> --after <cursor>`, or the `score_list` tool's `after`. A session's scores page the same way. `bobr score delete` withdraws a score an app posted, by its id or `--external-id` ([Evals](evals.md#withdraw-a-score)).

The SDKs take the same targets:
- TypeScript: `ScoreTarget{callId, traceId, spanId, sessionId}`;
- Python: `score(..., trace_id=, span_id=, session_id=)`;
- C#: `ScoreTarget(CallId, TraceId, SpanId, SessionId)`.

A stored span's `gen_ai.evaluation.result` events become scores with source `imported`, counted `score_imported`, at most 1,000 per request. The score goes on that span, and also on its call when the span is a model call. Each takes its name, value, label and explanation from `gen_ai.evaluation.name`, `gen_ai.evaluation.score.value`, `gen_ai.evaluation.score.label` and `gen_ai.evaluation.explanation`.

```sh
bobr score add --trace 4bf92f3577b34da6a3ce929d0e0e4736 --name user_rating --choice good
```

**Comments.** `bobr comment add` comments on a trace, a span of it or a session, with `--text` of 1 to 4,000 characters (`-` reads standard input). It needs the `change` role. `bobr comment list` answers the comments oldest first, at most 500, with a `read` key. `bobr comment delete <id>` deletes a comment your key posted, and an admin key deletes any comment. With an `admin` key, `--at` (an RFC 3339 time) and `--author` (1 to 128 characters) keep a comment's original time and author, for comments moved from another tool. Such a comment stays the admin key's: a key named like its author cannot delete it. A comment posted before bobr kept which key posted it is deleted only with an admin key. Each comment in an answer carries `can_delete`, whether the key that asked may delete it, and the web app shows its delete button only then.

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

`bobr traces delete <trace-id> --note <why>` deletes one trace. `--where` with `--since` and `--until` deletes the traces a filter selects, at most 100,000. Deletion removes:
- the spans and the summary;
- the comments and scores;
- the text, including the captures of the trace's calls;
- the media;
- the record that the trace is capture off, so a span that comes later with the same trace id decides capture again.

A deletion holds the lock of each trace it deletes, as a span write does, until it ends, so a span of the trace that comes in meanwhile waits and then decides capture again; retention deletes the same way. A trace never reads capture on while a span of it stored capture off is kept. The ledger rows and their costs stay. Each deletion writes an audit change of kind `trace_deletion`. It is an admin command, and `--dry-run` shows what it would delete.

```sh
bobr traces delete --where 'user:user-7' --since 90d --note "user asked for deletion"
```

To delete a whole tenant's traces with the rest of its data, ledger rows included, use `bobr tenant delete` ([Deleting a tenant's data](tenancy.md#deleting-a-tenants-data)). It deletes a trace whole only when no other tenant's span or call is in it. With `--keep-usage` its ledger rows stay as usage records, no longer linked to any trace.

## The app

The web app's **Traces** page, a tab of Calls, lists traces with a search field that takes the trace filter and **Add filter**, which builds its terms. A text search shows each trace's matches as chips that open the trace at that step. A row opens its trace beside the list. It has three parts: All (`#/traces`), Sessions (`#/traces/sessions`) and Users (`#/traces/users`).
- A session (`#/traces/sessions/<id>`) shows its traces in order, with their input and output, then its calls outside traces.
- A user (`#/traces/users/<id>`) shows their totals and sessions.
- A trace (`#/traces/t/<trace_id>`) has its failed steps marked, and a switch over its steps with four views:
  - **Tree**: the spans and call nodes;
  - **Timeline**: each step on a time axis;
  - **Step totals**: each step name's count, errors, p95, total time and cost;
  - **Graph**: the steps as a graph, aggregated or expanded, shown when the trace has two or more steps.

  Beside the tree and the timeline, the selected step shows its input and output, media, attributes and events, and its scores and comments with forms to add them, under the tabs Input, Output, Attributes and Feedback.

## The agent graph

`bobr traces graph <trace-id>` draws one trace as steps and edges. It is the MCP tool `traces_graph` and the route `GET /admin/v1/traces/{trace_id}/graph`, with a `read` key. The graph reads no text: only names, types, statuses, times and ledger rows. So it works the same on a sensitive trace, and shows its steps by name.

**Nodes.** `--mode aggregated`, the default, draws one node per step, with the id `type:name`: every run of `execute_tool lookup_order` is one node. `--mode expanded` draws one node per run, with its span id or call node id as the id. A span that went through bobr, with exactly one call node under it, is one node with that call, named by the call's operation. Event spans are left out, and so are spans with no length and nothing under them. Each node has:
- `count`, its runs, and `errors`, its failed runs;
- `total_ms` and `p95_ms`;
- `cost_usd` and its tokens: the ledger rows placed on its own runs;
- `subtree_cost_usd`: the rows under its runs, a step nested in itself counted once. The root's is the trace's `cost_usd`;
- `max_in_parent`, the most runs under one run of its parent, and `max_in_a_row`, the most in a row among its siblings;
- `loop`: true when `max_in_parent` is above 9 or `max_in_a_row` is above 4;
- `span_ids`: its first 20 runs, in tree order.

Every cost comes from the ledger, never from a span attribute.

**Edges.** Each edge has a `kind` and a `count`:
- `calls` joins a step to a step its runs started. `failing` is true when one of those runs, or a run under it, failed.
- `next` joins a step to the step that started next under the same run of their parent. `back` is true when the edge closes a loop: a step follows itself, or leads back to a step that started earlier under that parent.

**Limits.** The aggregated graph keeps 200 nodes. Past that, the rest fold into one `other <type>` node per type, whose `folded` says how many nodes it holds. A fold is never a loop. The expanded graph keeps the first 200 runs in tree order. Past 2,000 edges, the edges with the smallest counts are dropped. A cut graph has `truncated` true, and so has the graph of a trace that reached its span limit.

The human output has one line per node (type, name, runs, errors, total and p95 time, cost, and `loop` on a step that loops), then one line per edge, with `back` and `failing` where they hold.

```sh
bobr traces graph 4bf92f3577b34da6a3ce929d0e0e4736
bobr traces graph 4bf92f3577b34da6a3ce929d0e0e4736 --mode expanded --json
```

In the app, a trace's **Graph** view draws the same graph, Aggregated or Expanded. A step has the icon of its type and a status mark: a failed step has the red mark, and its box and numbers stay as the others'. A failing edge is in the error color, and a loop has its mark and a back arc. A legend at the end of the graph's bar names the lines it draws: Calls (solid), Next (dashed) and Failed (red). Drag to pan, and pinch, or turn the wheel with Ctrl or Cmd held, to zoom; a plain wheel scrolls. Fit shows the whole graph, and Reset zoom goes back to its own size. Selecting a node shows its numbers and runs, and a run opens the **Tree** with that span selected.

## Full-text search

Search over span and call text is off by default. `bobr traces settings --search-text on --note <why>` turns it on for the project, and `--search-text off` turns it off. It is an admin write of the setting `observability.traces.search_text`. While it is off, `text`, `input` and `output` in a trace filter answer 400, `full-text search is off for project <project>`.

### What is indexed, and when a row goes

The job `observability.trace_search` keeps the index, the table `trace_text_index`. It holds one row per capture, with the words of each side, the input and the output, as Postgres `tsvector` values. A word is a run of letters and digits, lowercased. There is no stemming, so `ship` does not find `shipped`: use `ship*`.

It indexes:
- the text of each span that kept its text and is not sensitive;
- the text of each gateway call made inside a trace, under one of its spans, when the call kept a capture and is not sensitive or zero-retention.

It never indexes sensitive text, text that was never captured, or a call outside a trace. Each side is indexed up to its first 256 KiB. New text is indexed within seconds, up to 500 captures a round. Turning search on also indexes the text already stored, 1,000 captures a round, newest first.

A row goes:
- with its capture, when the capture expires or is deleted, for example by `bobr traces delete`. A search reads only rows whose capture is still kept, so an expired capture stops matching at once, before the purge deletes it;
- when its operation becomes sensitive, or its tenant comes to require zero retention: the job deletes those rows;
- when search is turned off: the job empties the project's index, 10,000 rows a round.

### The keys

- `text:` searches both sides, `input:` the input and `output:` the output.
- A word: `text:refund`. A phrase, its words next to each other and in order: `output:"ships today"`.
- A prefix: a `*` after the last word, which needs at least 3 characters before it: `text:ship*`.
- Alternatives, any of which matches: `text:5678,1234`.
- Negation, the traces with no matching text: `-output:shipped`.

A filter takes at most 5 text values, each 1 to 200 characters. A search that takes more than 10 seconds answers 503: narrow the time range. `bobr query` takes no text key.

Each trace in the answer of `bobr traces list` lists its `matches`, at most 20: the step that matched (`span_id`, or `call_id` for a gateway call), its `name`, and the `side`. A match never holds text.

```sh
bobr traces settings --search-text on --note "find traces by their text"
bobr traces list --where 'text:5678,1234 -output:shipped' --since 24h --json
```

### What it weakens

**Turning it on weakens three things.**

1. **Sealing at rest, for words.** Text is sealed in `captures`. The index is not. The words of every indexed input and output sit unsealed, lowercased and with their positions, in `trace_text_index` and its GIN indexes. They are also in the write-ahead log, on replicas and in backups. Anyone who can read the database can read those words without bobr's master key: an operator, or whoever holds a copied backup or disk. The positions let them rebuild most of each text in order. Only case and punctuation are lost.
2. **Expiry, in copies outside bobr.** Inside bobr an index row dies with its text ([What is indexed, and when a row goes](#what-is-indexed-and-when-a-row-goes)). A backup taken while text was indexed keeps those words for as long as the backup lives. Sealed captures in the same backup stay unreadable without the key, but the index rows do not. Deleted rows also stay in the table files until vacuum reuses the space, as for any delete.
3. **What the redactor misses.** The index holds text after the secret redactor ran, because captures are masked before they are sealed. A secret the redactor did not catch becomes a plain word in the database.

It also costs disk and write time, in proportion to the text indexed. A `tsvector` with positions plus its GIN index is often as large as the text itself.

It weakens nothing else. Sensitive text is never indexed. Captures stay sealed, and inside bobr no index row outlives its capture. The job logs counts only, never a search term or a word. The graph, the trace list's other keys, and the Langfuse reads without `matches` work the same with search off.

## Evals on traces and sessions

An eval can score a whole agent run, not only one call. A dataset, a rubric or a suite of subject `trace` or `session` works on traces or sessions:
- `bobr dataset add <name> --from-traces` makes cases from traces;
- `trace_tools`, `trace_loops` and `trace_limits` check the steps;
- a judge reads the numbered steps, or a session's turns;
- `bobr eval backfill` scores past traces, and an online suite scores traces as they end;
- `bobr label enqueue --from-traces` puts whole traces in front of people.

A sensitive trace never becomes a case, an eval item or a label item. [Whole traces and sessions](evals.md#whole-traces-and-sessions) in Evals covers it all.

## Langfuse's read API

Tools built for Langfuse read bobr's traces through Langfuse's public read routes, v1 and the current ones. Each takes Basic auth: any public key as the user, and a bobr key with the role `read` as the password. Each answers in Langfuse's shapes and errors, reads only the key's project, and never writes.

| Route | Answers |
| -- | -- |
| `GET /api/public/traces` | traces, newest first, with `userId`, `sessionId`, `name`, `tags`, `environment`, `release`, `orderBy` and `fields` (`core`, `io`, `scores`, `observations`, `metrics`) |
| `GET /api/public/traces/{traceId}` | one trace with all its observations (the first 200 with their input and output) and its scores |
| `GET /api/public/observations` | observations, with `traceId`, `type`, `name`, `level`, `parentObservationId` and the like; without `traceId` it reads at most 200 traces |
| `GET /api/public/observations/{observationId}` | one observation: a span, or a gateway call node |
| `GET /api/public/sessions` | sessions, the most recently active first |
| `GET /api/public/sessions/{sessionId}` | one session with its traces in start order |
| `GET /api/public/scores`, `GET /api/public/v2/scores` | the scores of one trace, session or run, newest first |
| `GET /api/public/v2/observations` | observations by cursor, with field groups and `filter` |
| `GET /api/public/v3/scores` | scores by cursor, with the `details`, `subject` and `annotation` groups |

```sh
curl -u "pk-any:$BOBR_READ_KEY" "$BOBR_URL/api/public/traces?userId=user-7&limit=2"
```

**The mapping.**
- A trace's name, user, session, tags, metadata, environment, release, input and output come from its summary and its root span. `totalCost` is its ledger cost, and `htmlPath` is `/#/traces/t/<trace id>`, the trace in bobr's app.
- A span is an observation of its type in capitals (`GENERATION`, `TOOL`, `AGENT`, ...). A failed span has `level` `ERROR`.
- A gateway call is one `GENERATION`, all its attempts together, under the span it was made from. Its cost is the ledger's, in `calculatedTotalCost`, and its `metadata` holds `bobr.call_id`, `bobr.fell_back` and `bobr.attempts`: each attempt's vendor, vendor model, status, error kind and cost.
- A score's source maps to Langfuse's: `human` to `ANNOTATION`, `judge` and `code` to `EVAL`, `feedback` and `imported` to `API`. A judge score's criterion, rubric and judge are in its `metadata`.
- A sensitive trace answers no text: `input` and `output` are null. On `v2/observations`, a sensitive trace also blanks the text, metadata and status of every observation in it, which is stricter than v1's rule for each span. Each side is cut to 1 MiB.

**Paging and limits.**
- v1 lists take `page` and `limit`. `limit` is 1 to 100, 50 by default, and `page` times `limit` is at most 100,000. Past that, the answer is 400: narrow the time range.
- `v2/observations` pages by `cursor`, at most 200 a page, with `limit` up to 1,000. Its field groups are `core`, `basic`, `time`, `io`, `metadata`, `model`, `usage`, `prompt`, `metrics` and `trace_context`, and the default is `core,basic`. A span's `statusMessage` is filled only when `io` is asked for too, because its status lives with its text.
- `v3/scores` pages by `cursor`, with `limit` 1 to 100.
- A list with no start time covers the last 7 days.

**`filter` on `v2/observations`.** It is a JSON list of at most 50 conditions. `startTime` takes `>`, `>=`, `<` and `<=`. `name`, `type`, `level`, `traceId`, `userId`, `sessionId` and `environment` take `=`. `metadata` takes `=` with one `key`. `input` and `output` take `matches`, which uses [full-text search](#full-text-search): with search off, it answers 400. A `matches` condition finds only the first 20 matches of each trace.

```sh
curl -u "pk-any:$BOBR_READ_KEY" "$BOBR_URL/api/public/v2/observations" -G \
  --data-urlencode 'filter=[{"type":"string","column":"output","operator":"matches","value":"shipped"}]'
```

**What bobr does not answer, and why.**
- A score list needs `traceId`, `sessionId` or `datasetRunId`, and `v3/scores` one kind of `traceId`, `sessionId` or `experimentId`. bobr reads scores by what they are on and keeps no project-wide score list.
- `version` on the trace list answers 400: bobr's traces have no version, so filter by `release`.
- `filter` on a v1 list answers 400: only `v2/observations` takes it.
- `parseIoAsJson=true` on `v2/observations` answers 400: `input` and `output` are raw strings. The v1 routes ignore it.
