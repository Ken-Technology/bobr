---
test: demo
---

# Python SDK

The Python SDK, `pip install bobr`, is a thin client for one bobr gateway: it makes chat calls, streams them, and gives the official OpenAI client an HTTP client that goes through bobr, and when the gateway is down it calls the operation's first vendor directly with your app's own key and reports the call later. This page covers building a client, each method with its signature, the fallback and the errors.

The package needs Python 3.10 or later, and its one dependency is httpx. It follows the rules every bobr SDK follows, written in `sdk/testcases/README.md` in the repo, and passes the shared test cases there. `bobr.Client` and `bobr.AsyncClient` have the same methods: the async ones are awaited.

## Install

```sh
pip install bobr
```

The examples on this page run on the demo stack of the [quickstart](../quickstart.md). From a checkout of the repo, `scripts/uv.sh run --project sdk/python python -` runs Python with the SDK and the `openai` package, and reads the code on standard input:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

The demo's `BOBR_KEY` is an admin key. Give a real app a `call` key: it can make calls and report rows, and it cannot change the config.

## Build a client

```python
import bobr

client = bobr.Client()  # reads BOBR_URL and BOBR_KEY
```

`bobr.Client(url=None, key=None, vendor_keys=None, vendor_hosts=None, timeout=60.0, resolve_ttl=300.0, config_path=None, cache_dir=None, prompt_ttl=60.0)` takes these arguments, each optional:

| Argument | Default | What it is |
| -- | -- | -- |
| `url` | `BOBR_URL`, else `http://127.0.0.1:8080` | bobr's root URL. It must be an absolute http or https URL, else `ValueError`. |
| `key` | `BOBR_KEY` | Your bobr key, sent as `Authorization: Bearer <key>`. |
| `vendor_keys` | `{}` | The vendor keys your app holds, by vendor name, such as `{"fake-a": "sk-..."}`. Used only for the direct call while the gateway is down. |
| `vendor_hosts` | `{}` | A host for each vendor, such as `{"fake-a": "api.fake-a.example"}`: the client sends that vendor's key to no other host, whatever the config says. |
| `timeout` | `60.0` | Seconds to wait for the response headers of each request. A stream's body has no timeout once its headers have arrived. |
| `resolve_ttl` | `300.0` | Seconds a resolved config counts as fresh. |
| `config_path` | none | A file that keeps the resolved configs across restarts, with the queue of rows next to it in `<config_path>.queue`. Without it they live in memory only. |
| `cache_dir` | none | A folder that keeps a copy of each fetched prompt across restarts. |
| `prompt_ttl` | `60.0` | Seconds a fetched prompt counts as fresh. |

The client sends a vendor key only to an `https` base URL or a loopback address (`localhost`, `127.0.0.0/8` or `::1`), and only to the host `vendor_hosts` names for that vendor when you set one. No key appears in a `repr`, a log line or an error, and the client never logs message text.

A client holds an HTTP connection pool and background work. Use it as a context manager, or call `client.close()`, which waits for the background work first.

## call

`client.call(operation, messages, *, model=None, max_tokens=None, temperature=None, thinking=None, tenant=None, entity=None, unit=None, session=None, variant=None, run=None, traceparent=None, tracestate=None, cache=None, pick=None, privacy=None, variables=None, prompt=None)` sends one chat call through the gateway and returns a `Result`:

```python test
import bobr

messages = [{"role": "user", "content": "I was charged twice this month. Can you help?"}]
with bobr.Client() as client:
    result = client.call("support.triage", messages, tenant="acme")
print(f"via={result.via} vendor={result.vendor} model={result.model} variant={result.variant}")
print(f"call_id={result.call_id} cost_usd={result.cost_usd} finish_reason={result.finish_reason}")
print(f"answered={bool(result.text)}")
```

```text output
via=gateway vendor=fake-a model=small-1 variant=<any>
call_id=<any> cost_usd=<any> finish_reason=<any>
answered=True
```

The call's options:

| Option | What it is |
| -- | -- |
| `operation` | The operation, sent as `X-Bobr-Operation`. |
| `messages` | Text messages, each `{"role": ..., "content": ...}` with role `system`, `user` or `assistant`. |
| `model` | The model in the request. It runs when the registry sets no model, and over the project defaults' and the group's model for a new operation or one still in group `unsorted`; a model set on the operation, a variant or an override beats it. |
| `max_tokens`, `temperature` | Sent as `max_tokens` and `temperature`. The registry's settings win over them. |
| `thinking` | The thinking level: `none`, `minimal`, `low`, `medium`, `high` or `max`. |
| `tenant`, `entity`, `unit`, `session` | Sent as `X-Bobr-Tenant`, `X-Bobr-Entity`, `X-Bobr-Unit` and `X-Bobr-Session`. |
| `run` | The eval run or climb the call belongs to, sent as `X-Bobr-Run`. |
| `variant` | Run this variant of the operation instead of drawing one, sent as `X-Bobr-Variant`. |
| `traceparent`, `tracestate` | The W3C trace context. With none, the client takes the active OpenTelemetry span's, when `opentelemetry-api` is installed. |
| `cache`, `pick`, `privacy`, `variables`, `prompt` | See [Cache and budgets](#cache-and-budgets), [Pick and privacy](#pick-and-privacy) and [Prompts](#prompts). |

bobr's registry decides the model, the vendor, the max tokens and the thinking level of the operation; the call only fills what the registry leaves open.

`Result` is a frozen dataclass:

| Field | What it is |
| -- | -- |
| `text` | The answer's text. |
| `finish_reason` | Why the answer ended, such as `stop` or `length`. |
| `usage` | A dict of six token counts that do not overlap: `input_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_write_long_tokens`, `reasoning_tokens`, `output_tokens`. |
| `call_id` | The call's id in the ledger (`X-Bobr-Call-Id`). |
| `vendor`, `model`, `variant` | The vendor that answered, bobr's model name and the variant the call ran. |
| `cost_usd` | The cost in USD from `X-Bobr-Cost`, or `None` when bobr sent none (a stream). |
| `fell_back` | True when the gateway moved to another vendor after an earlier attempt failed. |
| `via` | `gateway`, or `direct` when the client called the vendor itself. |
| `payer` | `operator` or `tenant`: whose vendor key paid. `""` when bobr did not say. |
| `privacy` | The privacy requirement the call met, as `X-Bobr-Privacy` writes it; `""` for none. |
| `cache` | A `CacheResult`: `status` (`off`, `hit`, `miss`, `partial`, `bypass` or `refresh`), `reason` and `age_seconds`. |
| `budget` | A `BudgetMark` when a budget acted on the call, else `None`. |
| `trace_id` | bobr's `X-Bobr-Trace-Id`, or on a direct call the trace id of its ledger row. |

## stream

`client.stream(...)` takes the same arguments as `call` and returns a `Stream`. Iterate it for each piece of text as it arrives; after the end, `stream.result` holds the `Result`:

```python test
import bobr

messages = [{"role": "user", "content": "I was charged twice this month. Can you help?"}]
with bobr.Client() as client, client.stream("support.triage", messages) as stream:
    for text in stream:
        print(text, end="", flush=True)
print()
print(f"via={stream.result.via} model={stream.result.model} cost_usd={stream.result.cost_usd}")
```

```text output
...
via=gateway model=small-1 cost_usd=None
```

bobr sends no cost on a stream: the cost is on the call's ledger row. When the gateway is down, the stream makes the direct call, not streamed, and yields its whole text as one piece.

## Operation handles

`client.operation(operation, *, <the call's options>)` binds options once. `op.call(messages, ...)` and `op.stream(messages, ...)` take the rest, and an option you pass wins over a bound one:

```python test
import bobr

with bobr.Client() as client:
    triage = client.operation("support.triage", tenant="acme", session="s-42")
    result = triage.call([{"role": "user", "content": "Where is my invoice?"}])
    other = triage.call([{"role": "user", "content": "Where is my invoice?"}], tenant="t1")
print(f"via={result.via} model={result.model}")
print(f"via={other.via} model={other.model}")
```

```text output
via=gateway model=small-1
via=gateway model=small-1
```

## AsyncClient

`bobr.AsyncClient` takes the same arguments and has the same methods, awaited. `stream` returns an `AsyncStream`: use `async with` and `async for`. Close the client with `await client.close()`, or use it with `async with`:

```python test
import asyncio

import bobr


async def main() -> None:
    messages = [{"role": "user", "content": "I was charged twice this month. Can you help?"}]
    async with bobr.AsyncClient() as client:
        result = await client.call("support.triage", messages)
        async with client.stream("support.triage", messages) as stream:
            pieces = [text async for text in stream]
    print(f"via={result.via} streamed={len(pieces) > 0} model={stream.result.model}")


asyncio.run(main())
```

```text output
via=gateway streamed=True model=small-1
```

## resolve

`client.resolve(operation, *, model=None, tenant=None, entity=None, variant=None, pick=None, privacy=None)` returns the config a direct call would run with, as bobr sends it (a `Resolved` dict): the named variant, or the operation's stable variant when none is named. You rarely need it: after every successful call, when the client holds no config for that operation and scope, or one older than `resolve_ttl`, it resolves one in the background. The call does not wait for it, and a failed resolve keeps the old config.

## When bobr is down

The gateway is down when a request to bobr gets no HTTP answer (the connection is refused or reset, the name does not resolve, TLS fails), or gets a 502, 503 or 504 without an `X-Bobr-Call-Id` header: a proxy in front of bobr answered. Nothing else counts. A timeout, a 401 and every error bobr answers are errors, never a reason to fall back: after a timeout the gateway may still be calling the vendor, and a direct call would run the call twice.

When the gateway is down, the client calls the operation's first vendor directly, with the last config it resolved for the call's operation and scope, and your key for that vendor. The result's `via` is `direct`. It fails with `GatewayUnreachable` instead, sending nothing, when:

- no config is held for the call;
- the config says `no_direct_fallback`, a rule that holds even while the gateway is down;
- the first vendor's base URL is not https and not a loopback address, or is not on the host `vendor_hosts` pins;
- the vendor does not speak the OpenAI format (adapter `openai`), the only one the client calls directly;
- your app holds no key for that vendor.

Every direct call, failed or not, queues one ledger row. The client posts the queue after the next successful answer from bobr, up to 100 rows per request, and keeps at most 1,000 rows: past that, the oldest is dropped. A failed post keeps the rows and never fails a call. `client.flush()` waits for the background work, posts the queued rows, and returns how many are still queued. Call it before your process exits.

With `config_path`, the configs and the queue survive a restart, so an app that starts while bobr is down can still fall back. Both files are written with mode 0600, and on Unix the client ignores either one when its group or other users may read, write or run it: another local user could plant a vendor URL there that receives your key. Give each process its own `config_path`.

This block plays an outage: one client resolves the config while bobr is up, a second one on the same `config_path` finds bobr down (nothing listens on port 1) and calls the vendor itself, and a third one, with bobr back, posts the queued row:

```python test
import os
import tempfile

import bobr

config = os.path.join(tempfile.mkdtemp(), "bobr-config.json")
keys = {"fake-a": "sk-demo"}  # the demo's key for its fake vendor
messages = [{"role": "user", "content": "I was charged twice this month. Can you help?"}]

with bobr.Client(vendor_keys=keys, config_path=config) as up:
    up.call("support.triage", messages)
    print(f"up: pending={up.flush()}")

with bobr.Client(url="http://127.0.0.1:1", vendor_keys=keys, config_path=config) as down:
    result = down.call("support.triage", messages)
    print(f"down: via={result.via} vendor={result.vendor} pending={down.flush()}")

with bobr.Client(vendor_keys=keys, config_path=config) as back:
    print(f"back: pending={back.flush()}")
```

```text output
up: pending=0
down: via=direct vendor=fake-a pending=1
back: pending=0
```

## The official OpenAI client

`client.http_client()` returns an `httpx.Client` (on `AsyncClient`, an `httpx.AsyncClient`) for `openai.OpenAI` (or `openai.AsyncOpenAI`). Its chat completions go through bobr, and while bobr is down they take the same direct call, answered in the OpenAI format with `Bobr-Via: direct`, and queued for the ledger. It shares the client's configs, config file and queue. Every other request, such as embeddings or models, passes through as it came.

`bobr.headers(operation, *, tenant=None, entity=None, unit=None, session=None, variant=None, run=None, traceparent=None, tracestate=None, cache=None, pick=None, privacy=None, prompt=None)` returns the headers a call would send, as a dict for `extra_headers`. Build the official client with `max_retries=0`: bobr already walks the route and its fallbacks, and a retry there could run one call twice.

```python test
import bobr
import openai

client = bobr.Client(vendor_keys={"fake-a": "sk-demo"})
oa = openai.OpenAI(base_url=client.url + "/v1", api_key=client.key, max_retries=0, http_client=client.http_client())
raw = oa.chat.completions.with_raw_response.create(
    model="small-1",
    messages=[{"role": "user", "content": "I was charged twice this month. Can you help?"}],
    extra_headers=bobr.headers("support.triage", tenant="acme"),
)
raw.parse()
print(bobr.headers("support.triage", tenant="acme"))
print(f'via={raw.headers["Bobr-Via"]} vendor={raw.headers["X-Bobr-Vendor"]} call={raw.headers["X-Bobr-Call-Id"]}')
client.close()
```

```text output
{'X-Bobr-Operation': 'support.triage', 'X-Bobr-Tenant': 'acme'}
via=gateway vendor=fake-a call=<any>
```

[Put the OpenAI client through bobr](../recipes/put-the-openai-client-through-bobr.md) covers the client on its own, and [Survive a gateway outage](../recipes/survive-a-gateway-outage.md) runs it through an outage.

## report

`client.report(rows)` posts ledger rows your app made elsewhere, in bobr's call row JSON (a `CallRow` dict), and returns a `ReportResult` with `inserted` and `skipped`. A row needs `started_at`, `operation` and `status`. A row with no `id` gets a new UUIDv7, and a row with no `call_id` or `external_id` gets its `id`. The rows are changed in place, so sending the same rows again stores them once:

```python test
from datetime import datetime, timezone

import bobr

now = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
rows: list[bobr.CallRow] = [
    {"external_id": "billing-app-1001", "operation": "support.triage", "status": "ok", "started_at": now}
]
with bobr.Client() as client:
    first = client.report(rows)
    again = client.report(rows)
print(f"inserted={first.inserted} skipped={first.skipped}")
print(f"inserted={again.inserted} skipped={again.skipped}")
```

```text output
inserted=1 skipped=0
inserted=0 skipped=1
```

## Errors

Every error the SDK raises is a `bobr.Error` with six fields: `code`, `message`, `status` (0 when there was no HTTP answer), `retry_after_ms` (from `Retry-After`, 0 when absent), `call_id` (`""` when absent) and `retryable` (true only when bobr says a retry may succeed). The classes:

| Class | Code | When |
| -- | -- | -- |
| `GatewayUnreachable` | `gateway_unreachable` | The gateway is down and the client cannot call the vendor directly, or a method that needs bobr got no answer. |
| `VendorError` | `vendor_error` | The direct call to the vendor failed; `status` is the vendor's. |
| `Timeout` | `timeout` | No response headers within `timeout`. |
| `StreamError` | `stream_error`, or the code of an error chunk | A stream broke before its end. Its message says which: `the stream ended before data: [DONE]` when the body ended, `the stream broke before data: [DONE]: <type>: <text>` when the connection broke. |
| `BadResponse` | `bad_response` | A 200 answer that is not a JSON object. |
| `APIError` | bobr's code, or `http_<status>` | Any other error answer from bobr. |
| `AuthError` | bobr's code | An `APIError` with status 401 or 403. |
| `RateLimited` | bobr's code | An `APIError` with status 429. |
| `InvalidRequest` | bobr's code | An `APIError` with status 400, 404 or 422. |
| `UpstreamError` | bobr's code | An `APIError` with status 502, 503 or 504. |

An option the SDK refuses before sending, such as a bad privacy region, raises a `ValueError` that is also a `bobr.Error` with code `invalid`.

The client never retries. An answer with a call id is final: bobr already walked the operation's route, and a retry would bill the call again. Your app decides from `retryable` and `retry_after_ms`:

```python
import time

try:
    result = client.call("support.triage", messages)
except bobr.Error as e:
    if not e.retryable:
        raise
    time.sleep(e.retry_after_ms / 1000)
    result = client.call("support.triage", messages)
```

## Scores and outcomes

```python
client.score(call_id=None, *, name, value=None, choice=None, comment=None, external_id=None, trace_id=None, span_id=None, session_id=None) -> bobr.ScoreResult
client.outcome(name, *, unit=None, tenant=None, entity=None, call_id=None, value=None, at=None, external_id=None) -> bobr.OutcomeResult
```

`score` posts one score on a call, or with `trace_id`, `span_id` or `session_id` on a trace, a span or a session: a `value` or a `choice`, and a `comment` the SDK never logs. A repeat with the same `external_id` replaces it. `ScoreResult` has `ok`, `score` (bobr's `Score` dict) and `error`. `outcome` posts one business result for a unit, a tenant, an entity or a call; retry with the same `external_id` and bobr stores it once. `OutcomeResult` has `inserted`, `duplicates` and `error`. Neither method raises: a failure is the result's `error`, with one warning on the logger `bobr`.

```python
result = client.call("support.triage", messages, unit="ticket-1001")
client.score(result.call_id, name="helpful", value=1.0)
client.outcome("ticket_resolved", unit="ticket-1001", value=1.0, external_id="ticket-1001-resolved")
```

A call made inside an OpenTelemetry span joins that span's trace, and `result.trace_id` names the trace.

## Tracing

```python
bobr.trace(name, *, type="agent", session=None, user=None, tags=None, metadata=None, environment=None, release=None, input=None, sensitive=False) -> bobr.TraceHandle
bobr.span(name, *, type="span", input=None, sensitive=False) -> bobr.TraceHandle
bobr.tool(name, args, fn, *, sensitive=False)
bobr.retrieval(query, fn, *, source=None, sensitive=False)
@bobr.observe(type="span", *, name=None, sensitive=False)
client.otlp_config() -> bobr.OtlpConfig
```

The helpers record an agent's work as OpenTelemetry spans with the attributes bobr reads. They write through your app's own OpenTelemetry setup: the SDK adds no exporter and no dependency, and without OpenTelemetry they run your code and record nothing. `trace` and `span` are context managers (`with` or `async with`) whose handle has `trace_id`, `span_id` and `output(value)`. `tool` and `retrieval` run `fn` inside a span and return its result; given a function that returns an awaitable, they return one to await. `@bobr.observe()` records each call of a plain or async function, its arguments as the input and its return value as the output.

A call or stream inside a trace sends the active span as its `traceparent` and the trace's session as its session, unless the call sets its own. `client.otlp_config()` answers the URL of bobr's `/otlp/v1/traces` and the `Authorization` header for your app's OTLP exporter. `sensitive=True` records no text on that span or any span under it. The [README](../../sdk/python/README.md) has a full example, and [Traces](../traces.md) covers what bobr does with the spans.

## Cache and budgets

`cache=bobr.CacheOptions(no_cache=False, no_store=False, max_age_seconds=None)` on `call`, `stream`, `operation` or `bobr.headers` sends `X-Bobr-Cache-Control`: `no_cache` skips the stored answer and stores the fresh one, `no_store` neither reads nor stores one, and `max_age_seconds` (0 to 31536000) accepts a stored answer at most that old. Any other `max_age_seconds` raises `ValueError` (a `bobr.Error` with code `invalid`) before anything is sent, where the TypeScript and C# SDKs leave `max-age` out and send the call. `result.cache` says what bobr did; a direct call has no cache.

`result.budget` is a `BudgetMark` when a budget acted on the call: `name`, `bucket`, `used` (the share of the limit), `remaining`, `resets` (Unix seconds, `None` for a total window) and `action` (`rerouted`, `over`, `blocked` or `switched`). A call a hard budget blocks raises `RateLimited` (429, code `budget_exceeded`) with its call id and `retry_after_ms`: it never falls back.

```python
client.check_budgets(operation, *, tenant=None, entity=None) -> bobr.BudgetCheck
```

`check_budgets` asks bobr how its budgets would treat one call now: `would_admit`, `switch_to` and each budget bucket. It never falls back. See [Budgets](../budgets.md).

## Pick and privacy

`pick="<model>"` runs a model from the operation's allow-list, sent as `X-Bobr-Pick`. `privacy=bobr.PrivacyNeed(zdr=False, no_training=False, regions=())` sets what the vendor must meet, sent as `X-Bobr-Privacy`. bobr refuses a call it cannot serve that way with a final code, which never falls back: `bobr.PRIVACY_UNMET`, `bobr.PICK_NOT_ALLOWED`, `bobr.TENANT_KEY_REQUIRED` and `bobr.TENANT_KEY_REJECTED`, all in `bobr.FINAL_CODES`.

`client.tenant_keys` manages a tenant's own vendor keys, and `client.picks` stores picks. Each write takes `reason`, the change's optional note, sent as `X-Bobr-Reason` (a write without one is made, and its change has no note), `on_behalf_of`, sent as `X-Bobr-On-Behalf-Of` (who the write acts for, kept in the audit), and `dry_run`:

```python
client.tenant_keys.set(tenant, vendor, key, *, verify=True, privacy=None, evidence=None, mode=None, dry_run=False, reason=None, on_behalf_of=None) -> dict
client.tenant_keys.set_mode(tenant, vendor, mode, *, dry_run=False, reason=None, on_behalf_of=None) -> dict
client.tenant_keys.list(tenant=None, *, vendor=None) -> list[bobr.TenantKey]
client.tenant_keys.revoke(tenant, vendor, *, dry_run=False, reason=None, on_behalf_of=None) -> dict

client.picks.set(model, *, operation=None, group=None, tenant=None, entity=None, dry_run=False, reason=None, on_behalf_of=None) -> dict
client.picks.list(*, operation=None, group=None, tenant=None, entity=None) -> list[bobr.Pick]
client.picks.delete(*, operation=None, group=None, tenant=None, entity=None, dry_run=False, reason=None, on_behalf_of=None) -> dict
```

A tenant key goes only in the body of the request that sets it: the SDK keeps no copy. `mode` is `fallback` or `exclusive`. `tenant_keys.list` with no tenant lists every tenant's keys, and `vendor` keeps one vendor's; both lists return every entry, reading bobr's pages one request at a time. A pick names exactly one of `operation` and `group`. See [Tenancy](../tenancy.md).

```python
client.tenant_keys.set("acme", "fake-a", acme_key, reason="acme brings its own key")
client.picks.set("small-2", operation="support.triage", tenant="acme", reason="acme asked for small-2")
```

## Batch jobs

```python
client.batch.submit(operation, rows, *, within=None, deadline=None, lanes=None, escalate=None, max_cost_usd=None, confidence=None, max_concurrency=None, page_rows=10000) -> bobr.BatchJobHandle
client.batch.open(operation, *, within=None, deadline=None, lanes=None, escalate=None, max_cost_usd=None, confidence=None, max_concurrency=None, min_chunk_rows=None, max_wait_s=None) -> bobr.BatchJobHandle
client.batch.plan(operation, rows, *, within=None, deadline=None, lanes=None, escalate=None, max_cost_usd=None, confidence=None, max_concurrency=None) -> dict
client.batch.get(job_id) -> bobr.BatchJobHandle
```

`submit` creates a job, adds the rows in pages and starts it. `open` starts a job you feed with `add` until `close`. `plan` says which lane and vendor would run each row and at what cost, and stores nothing. A `BatchJobHandle` has `id`, `job` (the last `BatchJob` bobr answered), `added` and `skipped`, and the methods `add(rows, *, page_rows=10000)`, `close()`, `cancel(reason=None)`, `refresh()`, `wait(*, first_delay=1.0, max_delay=30.0)` and `results(*, state=None, limit=1000)`, which reads every row result page by page.

```python
rows = [{"custom_id": f"ticket-{i}", "request": {"messages": [{"role": "user", "content": text}]}} for i, text in enumerate(tickets)]
job = client.batch.submit("support.triage", rows, within="4h")
job.wait()
for row in job.results():
    print(row["custom_id"], row["state"])
```

## Prompts

```python
client.prompts.get(name, *, label=None, version=None, fallback=None) -> bobr.Prompt
client.prompts.preload(*, label="production") -> int
client.prompts.idle() -> None
prompt.render(variables=None) -> str | list[dict]
```

`get` returns the prompt at `label` (`production` by default) or `version`, from the client's cache when it holds a fresh copy (`prompt_ttl`), and keeps a copy in `cache_dir` when you set one. While bobr is down and nothing is cached it returns `fallback` (a text, or messages) with `is_fallback` true; with no fallback it raises `GatewayUnreachable`. `preload` fetches every prompt at a label in one request. A stale copy is returned at once while a background refresh runs; `idle` waits for every refresh in flight, and `flush()` waits for them too before it posts the ledger queue. A `Prompt` has `name`, `version`, `label`, `type` (`text` or `chat`), `hash`, `is_fallback`, `text`, `messages` and `variables`, and `render` fills its `{{ variable }}` slots.

On a call, `prompt=` names the prompt the call used (`X-Bobr-Prompt`), and `variables=` fills the prompt the operation's registry entry binds, on the gateway. See [Prompts](../prompts.md).

```python
reply = client.prompts.get("support.reply", fallback="Answer the customer politely.")
messages = [{"role": "system", "content": reply.render({"customer": "acme"})}, {"role": "user", "content": text}]
result = client.call("support.triage", messages, prompt=reply)
```

## Evaluate and OCR

```python
client.evaluate(operation, items, questions, *, allow_abstain=False, context=None, extra=None, model=None, tenant=None, entity=None, unit=None, session=None, run=None, variant=None, traceparent=None) -> bobr.EvalResult
client.ocr(operation, document, *, model=None, pages=None, include_image_base64=None, tenant=None, entity=None, unit=None, session=None, run=None, variant=None, traceparent=None) -> bobr.OcrResult
```

`evaluate` judges items against questions on an operation whose model judges, and returns an `EvalResult`: a verdict per item with typed answers (`boolean`, `choice` or `score`), the usage, the call id and the cost. `ocr` reads a document or an image as markdown pages and returns an `OcrResult` with its `pages`. Neither falls back to a direct call: with the gateway down they raise `GatewayUnreachable`.

```python
verdict = client.evaluate(
    "lead.fit",
    items=[{"id": "c1", "text": "A payroll tool for mid-size firms."}],
    questions=[{"id": "b2b", "kind": "boolean", "instructions": "Does it sell to businesses?"}],
)
print(verdict.verdicts[0].answers[0].boolean)

scan = client.ocr("docs.read", {"type": "document_url", "document_url": "https://example.com/deck.pdf"})
print(scan.pages[0].markdown)
```

## Next

- [Call API](call-api.md): the HTTP routes the client calls, for apps that call bobr without an SDK.
- [When the gateway is down](../concepts/when-the-gateway-is-down.md): the fallback, from bobr's side.
- [TypeScript SDK](sdk-typescript.md) and [C# SDK](sdk-csharp.md): the same client for other languages.
