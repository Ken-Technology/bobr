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
- **Scores and outcomes**: `client.score(call_id, name=...)` scores a call, and `client.outcome(name, ...)` records a business result.
- **Cache and budgets**: `cache=bobr.CacheOptions(...)` steers bobr's response cache, `result.cache` and `result.budget` say what happened, and `client.check_budgets(operation)` asks before a call.
- **Pick and privacy**: `pick=` runs a model from the operation's allow-list, `privacy=bobr.PrivacyNeed(...)` sets what the vendor must meet, and `client.tenant_keys` and `client.picks` manage tenants' own keys and stored picks.
- **Batch jobs**: `client.batch.submit(operation, rows, within="4h")` starts a batch job, and its handle waits for it and reads the results.
- **Prompts**: `client.prompts.get(name)` fetches a versioned prompt, cached and with a fallback, and `prompt=` and `variables=` render it on a call.
- **Evaluate and OCR**: `client.evaluate(...)` judges items against questions, and `client.ocr(...)` reads a document as markdown pages.

## Docs

- [The Python SDK](https://github.com/Ken-Technology/bobr/blob/main/docs/surfaces/sdk-python.md): every option, method and error.
- [bobr on GitHub](https://github.com/Ken-Technology/bobr): the server, its docs, and the TypeScript and C# SDKs.

## License

Apache-2.0. See [LICENSE](https://github.com/Ken-Technology/bobr/blob/main/sdk/python/LICENSE).
