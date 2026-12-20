---
test: demo
---

# Quickstart

This page brings bobr up on your machine with a fake vendor behind it, so you need no vendor account and no key. You make one call through bobr with the OpenAI client, read the row it left in the ledger, switch the operation to another model with a note that says why, and undo the switch. You need Docker with Compose 2.24 or later, make, curl and jq.

## Start the demo

From a checkout of the repo, build the CLI and start the demo stack. It runs Postgres, bobr and the fake vendor, then a one-time setup that creates project `demo` with an admin key and loads the demo registry: one vendor, four models and one operation.

```sh test setup
make build &&
  export PATH="$PWD/bin:$PATH" &&
  scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

`scripts/demo.sh up` ends by printing that `export` line too. The `bobr` CLI finds the server and your key in `BOBR_URL` and `BOBR_KEY`. Check that the server is ready:

```sh test
bobr status --json | jq .ready
```

```text output
true
```

## The operation

An operation is one named kind of AI call your app makes. The demo has one, `support.triage`, which sorts support tickets. It runs on the model `small-1` with the thinking level `low`:

```sh test
bobr op show support.triage --json | jq -r '.spec.settings.model, .spec.settings.thinking'
```

```text output
small-1
low
```

## Make a call

Point the official OpenAI client at bobr: the base URL is `$BOBR_URL/v1` and the API key is your bobr key. The `X-Bobr-Operation` header says which operation the call is. bobr picks the vendor, sends the call, and names the vendor that answered in the `X-Bobr-Vendor` header.

```python test
import os

import openai

client = openai.OpenAI(base_url=os.environ["BOBR_URL"] + "/v1", api_key=os.environ["BOBR_KEY"], max_retries=0)
raw = client.chat.completions.with_raw_response.create(
    model="small-1",
    messages=[{"role": "user", "content": "I was charged twice this month. Can you help?"}],
    extra_headers={"X-Bobr-Operation": "support.triage"},
)
answer = raw.parse()
print(answer.choices[0].message.content)
print(raw.headers["X-Bobr-Vendor"])
```

```text output
<any>
...
fake-a
```

Run it with any Python that has the `openai` package. From the repo, `scripts/uv.sh run --project sdk/python python -` brings both, and reads the code on standard input.

## The row it left

Every call attempt leaves one row in the ledger, with its cost. The ledger writes the row a moment after the answer, so this waits up to 5 seconds for it:

```sh test
for i in 1 2 3 4 5 6 7 8 9 10; do
  row=$(bobr calls list --op support.triage --limit 1 --json | jq -c '.calls[0] // empty')
  [ -n "$row" ] && break
  sleep 0.5
done
echo "$row" | jq -r '.source, .cost_usd > 0'
```

```text output
gateway
true
```

The `source` is `gateway` because the call went through bobr. The cost comes from the model's price in the registry.

## Switch the model

Every change to the config is stored with who made it and why, and you can revert it. Switch the operation to `small-2`, and keep the change's id. `small-2` has no thinking levels, so the switch also clears the operation's `low` (`--thinking ''`); bobr refuses to keep a level the new model does not have:

```sh test
out=$(bobr op set support.triage --model small-2 --thinking '' --note "quickstart: try small-2" --json)
change=$(echo "$out" | jq -r .change.id)
echo "$out" | jq -r .object.spec.settings.model
```

```text output
small-2
```

The next call of `support.triage` runs on `small-2`. Your app did not change.

## Undo it

Revert the change, with a note too, and the operation is back on `small-1`:

```sh test
bobr audit revert "$change" --note "quickstart: back to small-1"
bobr op show support.triage --json | jq -r .spec.settings.model
```

```text output
operation support.triage is now version <any> (change <any>)
small-1
```

When you are done, stop the demo and delete its data:

```sh
scripts/demo.sh down
```

## Next

- [How a call is resolved](concepts/how-a-call-is-resolved.md): how bobr picks the model and the vendor for each call.
- [Switch a model safely](recipes/switch-a-model-safely.md): move an operation to a new model step by step.
