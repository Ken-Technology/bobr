# bobr

bobr is an open-source, self-hosted control plane for every AI call an app makes: one gateway with an OpenAI-compatible API, a registry that decides which model and vendor run each operation, and a ledger with one row per call and its cost. This package is its Python SDK: a thin client that calls the gateway, and when the gateway is down calls the vendor directly with your app's own key and reports the call later.

It needs Python 3.10 or later, and its one dependency is [httpx](https://www.python-httpx.org/).

## Install

```sh
pip install bobr
```

## A first call

`bobr.Client()` reads bobr's URL from `BOBR_URL` and your key from `BOBR_KEY`:

```python
import bobr

client = bobr.Client()
result = client.call("support.triage", [{"role": "user", "content": "I was charged twice this month."}])
print(result.text, result.via)
```

The registry decides the model and the vendor of `support.triage`. `result.via` is `gateway`, or `direct` when bobr was down and the client called the vendor itself.

The async client has the same methods, awaited:

```python
async with bobr.AsyncClient() as client:
    result = await client.call("support.triage", [{"role": "user", "content": "I was charged twice this month."}])
```

## The official OpenAI client

Keep `openai.OpenAI` in your app and give it the SDK's HTTP client: chat completions go through bobr, and while bobr is down they go to the vendor directly. `bobr.headers()` names the operation. Build the client with `max_retries=0`, since bobr already walks the route and its fallbacks:

```python
import bobr
import openai

client = bobr.Client(vendor_keys={"fake-a": "sk-..."})
oa = openai.OpenAI(base_url=client.url + "/v1", api_key=client.key, max_retries=0, http_client=client.http_client())
answer = oa.chat.completions.create(
    model="small-1",
    messages=[{"role": "user", "content": "I was charged twice this month."}],
    extra_headers=bobr.headers("support.triage", tenant="acme"),
)
```

## What else it does

- **Fallback and the ledger queue**: when the gateway is down, a call goes to the operation's first vendor with your key, and its row waits in a queue; `client.flush()` posts it, and `config_path` keeps configs and rows across restarts.
- **Scores and outcomes**: `client.score(call_id, name=...)` scores a call, `client.delete_score(external_id=...)` (or `delete_score(score_id)`) withdraws a score, and `client.outcome(name, ...)` records a business result.
- **Cache and budgets**: `cache=bobr.CacheOptions(...)` steers bobr's response cache, `result.cache` and `result.budget` say what happened, and `client.check_budgets(operation)` asks before a call.
- **Pick and privacy**: `pick=` runs a model from the operation's allow-list, `privacy=bobr.PrivacyNeed(...)` sets what the vendor must meet, and `client.tenant_keys` and `client.picks` manage tenants' own keys and stored picks.
- **Batch jobs**: `client.batch.submit(operation, rows, within="4h")` starts a batch job, and its handle waits for it and reads the results.
- **Prompts**: `client.prompts.get(name)` fetches a versioned prompt, cached and with a fallback, and `prompt=` and `variables=` render it on a call.
- **Evaluate and OCR**: `client.evaluate(...)` judges items against questions, and `client.ocr(...)` reads a document as markdown pages.

## Tracing

`bobr.trace`, `bobr.span`, `bobr.tool` and `bobr.retrieval` record an agent's work as OpenTelemetry spans, with the attributes bobr reads. They are thin wrappers over your app's own OpenTelemetry setup: the SDK adds no exporter and no dependency, and without OpenTelemetry they run your code and record nothing.

```python
with bobr.trace("support-bot", type="agent", session="sess-42", user="user-7", input=question) as t:
    order = bobr.tool("lookup_order", {"order_id": "1234"}, lambda: lookup_order("1234"))
    docs = bobr.retrieval("shipping policy", lambda: kb.search("shipping policy"), source="kb")
    answer = client.call("support.reply", messages)  # joins this trace, with its session
    t.output(answer.text)
```

A call or stream through the client inside a trace sends the active span as its `traceparent` and the trace's session as its session, unless the call sets its own. `bobr.headers()` does the same for the official OpenAI client. `retrieval` records a result that is a list of `{"id", "score"}` mappings as the documents it found.

Point your app's OTLP exporter at bobr with `otlp_config`; the SDK sends nothing on its own:

```python
from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor

cfg = client.otlp_config()  # bobr's /otlp/v1/traces, with your key in the Authorization header
provider = TracerProvider()
provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter(endpoint=cfg.url, headers=dict(cfg.headers))))
trace.set_tracer_provider(provider)
```

`@bobr.observe()` records each call of a function as a span, its arguments as the input and its return value as the output; `@bobr.observe(type="tool")` records a tool call:

```python
@bobr.observe(type="tool")
def lookup_order(order_id: str) -> dict[str, str]: ...
```

The async forms: `trace` and `span` work with `async with`, `@observe` works on an `async def`, and `tool` and `retrieval` take a function that returns an awaitable and return one to await, keeping the span open until it finishes:

```python
order = await bobr.tool("lookup_order", {"order_id": "1234"}, lambda: lookup_order_async("1234"))
```

`sensitive=True` on any helper records no input, output, tool arguments or result, query or documents on that span or any span under it, and an error there keeps its type but not its message. Names, types, tags and metadata are still recorded.

A score can target a trace, a span or a session instead of a call: `client.score(trace_id=t.trace_id, name="helpful", value=1)`, or `span_id=` and `session_id=`.

## Docs

- [The Python SDK](https://github.com/Ken-Technology/bobr/blob/main/docs/surfaces/sdk-python.md): every option, method and error.
- [bobr on GitHub](https://github.com/Ken-Technology/bobr): the server, its docs, and the TypeScript and C# SDKs.

## License

Apache-2.0. See [LICENSE](https://github.com/Ken-Technology/bobr/blob/main/sdk/python/LICENSE).
