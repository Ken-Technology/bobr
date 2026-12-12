---
test: demo
---

# Put the OpenAI client through bobr

Keep the official OpenAI client in your app and point it at bobr, so every call runs on the model the registry picks and leaves a row with its cost in the ledger. You change the base URL, the key and two headers, and nothing else in the app.

## You need

The demo stack of the [quickstart](../quickstart.md), jq, and Python with the `openai` package: from the repo, `scripts/uv.sh run --project sdk/python python -` brings both and reads the code on standard input. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Create a key for the app

An app calls bobr with a `call` key: it can make calls and report rows, and it cannot change the config. The demo's `BOBR_KEY` is an admin key, so keep it for yourself and never put it in an app. bobr shows a new key once, so read it from the answer and keep it in the app's environment:

```sh test
created=$(bobr key create app-1 --role call --reason "app-1 calls support.triage" --json)
export APP_KEY=$(echo "$created" | jq -r .key)
echo "$created" | jq -r '"\(.api_key.name) \(.api_key.role)"'
```

```text output
app-1 call
```

## 2. Point the client at bobr

The base URL is bobr's URL with `/v1`, and the API key is the app's key. `X-Bobr-Operation` says which operation the call is, and `X-Bobr-Tenant` names the customer it is for, so the row carries it. `with_raw_response` gives you the answer's headers, where bobr names the vendor and the model that served the call and the call's id:

```python test
import os

import openai

client = openai.OpenAI(base_url=os.environ["BOBR_URL"] + "/v1", api_key=os.environ["APP_KEY"], max_retries=0)
raw = client.chat.completions.with_raw_response.create(
    model="small-1",
    messages=[{"role": "user", "content": "I was charged twice this month. Can you help?"}],
    extra_headers={"X-Bobr-Operation": "support.triage", "X-Bobr-Tenant": "t1"},
)
raw.parse()
print(f'vendor={raw.headers["X-Bobr-Vendor"]} model={raw.headers["X-Bobr-Model"]} call={raw.headers["X-Bobr-Call-Id"]}')
```

```text output
vendor=fake-a model=small-1 call=<any>
```

## 3. Read the row

Every call attempt leaves one row in the ledger, with the tenant, the vendor and the cost. The ledger writes the row a moment after the answer, so this waits up to 5 seconds for it:

```sh test
for i in 1 2 3 4 5 6 7 8 9 10; do
  row=$(bobr calls list --op support.triage --limit 1 --json | jq -c '.calls[0] // empty')
  [ -n "$row" ] && break
  sleep 0.5
done
echo "$row" | jq -r '"tenant=\(.tenant) vendor=\(.vendor) cost_usd=\(.cost_usd)"'
```

```text output
tenant=t1 vendor=fake-a cost_usd=<any>
```

## Why the operation header matters

For an operation the registry knows, bobr runs the model the registry gives it and does not use the `model` argument: the client needs one, but it does not decide. So when you switch `support.triage` to another model in bobr, the app follows on its next call, with no deploy.

## The same from TypeScript

The `openai` npm client takes the same three things. `defaultHeaders` sends the operation on every call of this client; pass the tenant per call:

```ts
import OpenAI from "openai";

const client = new OpenAI({
  baseURL: process.env.BOBR_URL + "/v1",
  apiKey: process.env.APP_KEY,
  defaultHeaders: { "X-Bobr-Operation": "support.triage" },
});

const answer = await client.chat.completions.create(
  { model: "small-1", messages: [{ role: "user", content: "I was charged twice this month." }] },
  { headers: { "X-Bobr-Tenant": "t1" } },
);
```

Set up this way, a call fails when bobr is down. [Survive a gateway outage](survive-a-gateway-outage.md) covers what to do about that.

## Undo

Your app keeps its key. To remove it from the demo, revoke it by its id:

```sh test
bobr key revoke "$(bobr key list --json | jq -r '.[] | select(.name == "app-1") | .id')" --reason "app-1 is gone"
```

```text output
key app-1 is revoked
```

## See also

- [How a call is resolved](../concepts/how-a-call-is-resolved.md): how bobr picks the model and the vendor for each call.
- [Switch a model safely](switch-a-model-safely.md): move the operation to another model while the app runs.
- [Report calls from other apps](report-calls-from-other-apps.md): rows for calls that do not go through bobr.
