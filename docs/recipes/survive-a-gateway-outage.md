---
test: demo
---

# Survive a gateway outage

Keep the official OpenAI client in your Python app and still get bobr's fallback when bobr is down. The bobr SDK gives the client an HTTP client that sends chat completions through bobr, and only while bobr is down calls the operation's first vendor directly with your app's own key, answers in the OpenAI format, and queues the call for the ledger. This page runs one call each way, checks which key the vendor got, and shows what an app sees during a real outage.

Build the official client with `max_retries=0`. bobr already walks the route and its fallbacks, and the official client retries a 5xx on its own by default, so a retry there could run one call twice.

## You need

The demo stack of the [quickstart](../quickstart.md), and Python with the SDK and the `openai` package: from the repo, `scripts/uv.sh run --project sdk/python python` brings both. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. A normal call

`examples/python/quickstart.py` calls `support.triage` with the native client, `bobr.Client()`, which reads `BOBR_URL` and `BOBR_KEY` from the environment. It prints the label, how the call went and its cost:

```sh test
scripts/uv.sh run --project sdk/python python examples/python/quickstart.py
```

```text output
label=<any> via=gateway vendor=fake-a cost=<any>
```

## 2. The app on the official client

`examples/python/outage.py` is an app on `openai.OpenAI`. The only bobr parts are the HTTP client and the headers that name the operation:

```python
client = bobr.Client(vendor_keys={"fake-a": "sk-demo"}, config_path=".bobr-demo/bobr-config.json")
oa = openai.OpenAI(base_url=client.url + "/v1", api_key=client.key, max_retries=0,
                   http_client=client.http_client())
oa.chat.completions.create(model="small-1", messages=messages,
                           extra_headers=bobr.headers("support.triage"))
```

`http_client()` returns an `httpx.Client`. The `openai` package types `http_client` as its own client class, so a type checker such as pyright or mypy flags that line, though it runs: pass it as `cast(Any, client.http_client())`, or add `# type: ignore[arg-type]`.

`vendor_keys` holds the app's own key for each vendor it may call directly. The demo's fake vendor takes `sk-demo`; a real app reads its key from its own secrets. With bobr up, the call goes through bobr, and the answer's `Bobr-Via` header says so. After each call the app prints that header, the vendor bobr named, and how many rows wait in the queue:

```sh test
export CFG="$(mktemp -d)/bobr-config.json"
scripts/uv.sh run --project sdk/python python examples/python/outage.py --calls 1 --config "$CFG"
```

```text output
via=gateway vendor=fake-a pending=0
```

After a successful call the client fetches the operation's config from bobr in the background, and with `--config` it writes it to that file. The file is what lets a process that starts during an outage still reach the vendor: without it, a fresh process holds no config, and a call while bobr is down fails with `gateway_unreachable`.

## 3. bobr is down

The page cannot stop the gateway it runs against, so it plays the outage the way an app sees one at start-up: a new process whose `BOBR_URL` points at an address where nothing listens. It loads the config from the file, finds bobr down, and calls the vendor itself:

```sh test
BOBR_URL=http://127.0.0.1:1 scripts/uv.sh run --project sdk/python python examples/python/outage.py --calls 1 --config "$CFG"
```

```text output
via=direct vendor=fake-a pending=1
```

The answer is a normal chat completion, with the same `X-Bobr-Call-Id`, `X-Bobr-Vendor`, `X-Bobr-Model`, `X-Bobr-Variant` and `X-Bobr-Cost` headers bobr sends, and `Bobr-Via: direct`. A streamed call gets the same direct call, not streamed, as a short event stream the official client reads as usual. The row of the call waits in the queue, here `pending=1`, because the ledger cannot be reached either.

## 4. The vendor got the app's key

The direct call carries the app's vendor key, and never bobr's key. The fake vendor keeps a log of what it received:

```python test
import json
import os

import httpx

log = httpx.get(os.environ["BOBR_FAKE_URL"] + "/_fake/requests", params={"path": "/v1/chat/completions"}).json()
last = log["requests"][-1]
print(last["headers"]["Authorization"])
print(os.environ["BOBR_KEY"] in json.dumps(last["headers"]))
```

```text output
Bearer sk-demo
False
```

The SDK sends a vendor key only to an `https` URL or a loopback address, and only to the host a `vendor_hosts` pin names when you set one.

## A real outage

On the demo stack you can stop bobr while the app runs. Run the app in one terminal: it calls every 2 seconds until Ctrl-C. Let it make one call while bobr is up, so it holds the config:

```sh
scripts/uv.sh run --project sdk/python python examples/python/outage.py
```

Then stop bobr in another terminal, wait for a few lines, and start it again:

```sh
scripts/demo.sh stop bobr
scripts/demo.sh start bobr
```

The app prints lines like these:

```text
via=gateway vendor=fake-a pending=0
via=direct vendor=fake-a pending=1
via=direct vendor=fake-a pending=2
via=gateway vendor=fake-a pending=0
```

- `via=gateway ... pending=0`: bobr answered, and no row waits.
- `via=direct ... pending=N`: bobr is down, the app called the vendor itself, and N rows wait for the ledger.
- The first `via=gateway` after the restart: the call went through bobr, and the queued rows went to the ledger after it, so none waits.
- `error=<code> pending=N`: the call failed. The code is the bobr error's, such as `gateway_unreachable` when no config is held, or the HTTP status the official client got.

The direct calls are in the ledger now, as rows bobr did not see itself:

```sh
bobr calls list --op support.triage --source ingest --json
```

Look at `source` (`ingest`: the SDK reported the row), `trusted` (`false`: bobr did not make the call, so it cannot vouch for it) and `cost_source` (`price_table`: the SDK priced it from the config's prices).

Queued rows live in the process. One that exits before bobr is back loses them, unless it was built with a config path: then they are also kept in `<config path>.queue`, and the next process on that path posts them. Give each process its own config path.

## What does not fall back

- Only chat completions to bobr's own URL go through the fallback. Embeddings, rerank, models and every other request pass through as they came, with no fallback.
- A timeout, a 401 and an error bobr answered never fall back: bobr may still be calling the vendor, or already did. The official client raises its usual error, `APITimeoutError`, `AuthenticationError` and so on.
- The direct call carries each message's role and content, the model, max tokens, temperature and reasoning effort, and nothing else. A request that needs more is not called directly, so it never gets a different answer with no error: one with `tools`, `tool_choice`, `functions`, `function_call`, a `response_format` other than text, an `n` other than 1, or a message with `tool_calls`, `function_call` or role `tool` or `function`. The official client then raises `APIConnectionError`, as below, and the cause's message names the field.
- An operation whose config says `no_direct_fallback` is never called directly. Nor is a call with no config held, no key for the vendor, or a vendor the SDK may not reach. The official client then raises `APIConnectionError`, with the bobr error as its cause:

```python
try:
    oa.chat.completions.create(model="small-1", messages=messages, extra_headers=bobr.headers("support.triage"))
except openai.APIConnectionError as e:
    if isinstance(e.__cause__, bobr.GatewayUnreachable):
        print(e.__cause__.code, e.__cause__.message)
```

A call the vendor itself refuses comes back as the vendor's status, such as a 429 as `RateLimitError`, with `x-should-retry: false`, and its row is queued too.

## See also

- [When the gateway is down](../concepts/when-the-gateway-is-down.md): the rules every SDK follows when bobr is down.
- [Put the OpenAI client through bobr](put-the-openai-client-through-bobr.md): the same client without the fallback.
- [Report calls from other apps](report-calls-from-other-apps.md): rows for calls that do not go through bobr.
