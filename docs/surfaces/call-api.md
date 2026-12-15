---
test: demo
---

# Call API

Your app calls bobr over HTTP in one of three formats: OpenAI's (`/v1/chat/completions` and its siblings), Anthropic's (`/v1/messages`) or bobr's own native format (`/v1/calls`). This page shows each route, the headers a call sends and the headers its answer carries, the errors, and how an app that calls vendors without bobr reports those calls to the ledger.

The examples run on the demo stack. To follow along, start it from a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## Keys and the operation

Every route takes a bobr key in `Authorization: Bearer <key>`. A key of any role works: `call`, `read`, `change` or `admin`. `POST /v1/messages` also takes the key in `x-api-key`, the header Anthropic's clients send. Give each app its own `call` key: the lowest role, enough to make calls and report rows. The examples below use `$BOBR_KEY`, the demo's admin key; a `call` key works the same on every route of this page, except for `settings` on the native route.

```sh test
APP_KEY=$(bobr key create my-app --role call --reason "the support app's key" --json | jq -r .key)
curl -s -o /dev/null -w '%{http_code}\n' "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $APP_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}'
```

```text output
200
```

`X-Bobr-Operation` names the operation the call is. When the registry knows the operation, the registry decides the model, the vendor and the settings, and the body's `model` counts only when the registry sets no model. When the registry does not know the name, or the call names none, the call runs on the body's `model`. A name the registry has not seen is registered under the group `unsorted` with no settings, so its calls keep running on their own model until someone sets one. A call with a run tag (`X-Bobr-Run`) registers nothing. A call with neither an operation nor a model answers 400 `invalid`.

```sh test
curl -sS -o /dev/null -D - "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.summary" \
  -d '{"model": "tiny-1", "messages": [{"role": "user", "content": "Sum up this ticket."}]}' |
  tr -d '\r' | grep -E '^X-Bobr-Model:'
bobr op show support.summary --json | jq -r .spec.group
```

```text output
X-Bobr-Model: tiny-1
unsorted
```

## The headers a call can send

The operation, tenant, entity, unit, session, variant, run and prompt values are each at most 256 bytes of UTF-8 with no control characters.

| Header | What it does |
| -- | -- |
| `X-Bobr-Operation` | The registry operation this call is. |
| `X-Bobr-Tenant` | The caller's tenant, for overrides and the ledger. |
| `X-Bobr-Entity` | The entity the call is about, such as a ticket, for overrides and the ledger. |
| `X-Bobr-Unit` | A stable key for variant assignment: one unit always gets the same variant. |
| `X-Bobr-Session` | A conversation or agent session. The route engine sends the calls of one session to the same vendor while it stays healthy, so the vendor's prompt cache stays warm. Chat routes only. |
| `X-Bobr-Variant` | The variant to run instead of drawing one, even a variant of weight 0. An operation with no variant of that name answers 404 `not_found`, and a call that names no operation answers 400. The rows record `variant_forced`. |
| `X-Bobr-Run` | A run tag: the eval run or climb the call belongs to, recorded on its rows as `run`. Use it for test and eval calls. A tagged call registers no operation. |
| `X-Bobr-Prompt` | The prompt version the app rendered, as `name@version`. Recorded on the rows when the server's prompt store holds that version; a server without prompts ignores it. |
| `X-Bobr-Cache-Control` | Directives for bobr's response cache, comma separated: `no-cache`, `no-store`, `max-age=<seconds>`. Unknown ones are ignored. With the response cache off it changes nothing. |
| `X-Bobr-Deadline-Ms` | The whole call's deadline in milliseconds, every attempt included, from 1 to 600000. On `/v1/calls` the body's `deadline_ms` wins. |
| `X-Bobr-Reserve-Ms` | The part of the deadline kept for the last tier of the model's route, from 0 to 600000, over the model's `reserve_ms`: an attempt on an earlier tier ends that long before the deadline. 0 keeps none, and a call with no deadline keeps none. See [Keep time for the last tier](../concepts/models-vendors-and-routes.md#keep-time-for-the-last-tier). |
| `X-Bobr-First-Token-Deadline-Ms` | Streams: per attempt, the most milliseconds until the first content: text or a tool call delta. A breach moves the call to the next vendor. The route entry's `timeout_ms` or `first_answer_ms` wins when shorter, and its `first_token_ms` bounds the wait for any output, reasoning included ([Bound a slow stream](../concepts/models-vendors-and-routes.md#bound-a-slow-stream)). |
| `X-Bobr-Idle-Deadline-Ms` | Streams: per attempt, the longest gap between two chunks in milliseconds. A breach before the first content moves the call to the next vendor; after it, the stream ends with a `timeout` error event. From the vendor's first output, reasoning included, the route entry's `idle_ms` wins when shorter. |
| `X-Bobr-Attempts` | `1` lists the call's attempts on its answer, in the `X-Bobr-Attempts` answer header, with their count in `X-Bobr-Attempts-Total`, or on a stream in its closing `: bobr-attempts` comment. Any other value answers 400 `invalid`. |
| `traceparent` | W3C trace context, version `00`, so bobr's spans join your trace. A malformed value counts as absent. |
| `tracestate` | W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. |

A deadline header that is not a whole number from 1 to 600000 answers 400 `invalid`. On the native route the operation, tenant, entity and unit go in the body instead (see [Native format](#native-format)).

Three more request headers are in bobr but not for your calls. bobr sends `X-Bobr-Hop` on every vendor request, one above the value the call arrived with, and answers 508 `loop` to a call that arrives with more than 2, so a vendor pointed back at bobr cannot loop. `X-Bobr-Reason` and `X-Bobr-On-Behalf-Of` go with admin writes, not calls.

## The headers an answer carries

| Header | What it says |
| -- | -- |
| `X-Bobr-Call-Id` | The call's id in the ledger, its `call_id`. On every answer after the key check, an error included. |
| `X-Bobr-Vendor` | The vendor that answered. |
| `X-Bobr-Model` | bobr's name of the model the call ran on. |
| `X-Bobr-Variant` | The operation variant the call ran. |
| `X-Bobr-Cost` | The call's cost in USD, as a decimal. Absent on a stream, whose headers go out before the cost is known. |
| `X-Bobr-Fell-Back` | `true` when an earlier attempt failed and a later one answered. Absent otherwise. |
| `X-Bobr-Cache` | What the response cache did: `off`, `hit`, `miss`, `partial`, `bypass` or `refresh`. |
| `X-Bobr-Cache-Age` | On a cache hit, the stored answer's age in whole seconds. |
| `X-Bobr-Cache-Reason` | Why the cache bypassed, refreshed or did not store the answer. |
| `X-Bobr-Budget` | The budget closest to its limit, as an RFC 8941 dictionary: `name`, `bucket`, `used`, `remaining`, `resets`, `action`. Absent when no budget applies. |
| `X-Bobr-Trace-Id` | The call's trace id: your W3C trace id, else the call id without dashes. |
| `X-Bobr-Overhead-Ms` | bobr's own time for the call in whole milliseconds, before the first vendor attempt and after the last. On a stream it is a trailer after the last event. |
| `X-Bobr-Thinking-Override` | Sent when the registry's thinking level replaced a different level the request asked for: `caller=<the request's level>, registry=<the registry's level>`. The call ran with the registry's level. |
| `X-Bobr-Renamed` | Sent when the request named an operation or a model by a former name: one value each, like `operation support.reply is now support.answer`. The call ran on the current name ([former names](../concepts/how-a-call-is-resolved.md#former-names)). |
| `X-Bobr-Attempts` | Sent when the call asked with `X-Bobr-Attempts: 1`: the call's attempts, in order, as the base64url (no padding) of a JSON array of the objects the native answer lists in `attempts`, in at most 2048 bytes, about four attempts. When they do not all fit, it holds the newest that do, so the last attempt stays. On success and on an error alike; a call refused before any vendor lists its one refused attempt. No prompt, answer or vendor message. Left out on a stream, which ends with every attempt, encoded the same way and never cut, in a `: bobr-attempts` comment; a streamed call that fails before its first chunk answers as an error, which carries it. |
| `X-Bobr-Attempts-Total` | Sent with `X-Bobr-Attempts`: how many attempts the call made. When it is more than `X-Bobr-Attempts` lists, `GET /admin/v1/calls/{id}` with a `read` key lists every attempt. |
| `x-should-retry` | On every error answer of a call route. `true` only when bobr itself held the call back (`limited`, `circuit_open`), with `Retry-After`, and no route entry's `retry_ms` ran out in the call, stopping a retry ([retries](../concepts/models-vendors-and-routes.md#retry-a-vendor-through-a-short-outage)); `false` on every other error. |

`X-Bobr-Signature` is not on call answers: it signs bobr's change webhooks.

To read `X-Bobr-Attempts`, turn its base64url back into base64 (`-` to `+`, `_` to `/`, and `=` until the length is a multiple of 4) and decode it:

```sh test
headers=$(curl -sS -o /dev/null -D - "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Attempts: 1" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' | tr -d '\r')
echo "$headers" | grep '^X-Bobr-Attempts-Total:'
echo "$headers" | sed -n 's/^X-Bobr-Attempts: //p' | tr -- '-_' '+/' |
  awk '{ while (length($0) % 4) $0 = $0 "="; print }' | base64 -d | jq -c '.[] | {attempt, vendor, status}'
```

```text output
X-Bobr-Attempts-Total: 1
{"attempt":1,"vendor":"<any>","status":"ok"}
```

## OpenAI format

`POST /v1/chat/completions` takes OpenAI's chat completions body. A plain call:

```sh test
curl -sS "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' | jq .
```

```text output
{
  "id": "<any>",
  "object": "chat.completion",
  "created": <any>,
  "model": "small-1",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "<any>",
...
  "usage": {
    "prompt_tokens": <any>,
    "completion_tokens": <any>,
...
}
```

The same call with `-D -` prints the answer's headers. bobr picked the model and the vendor from the registry and priced the call:

```sh test
curl -sS -o /dev/null -D - "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | grep -E '^(X-Bobr-Call-Id|X-Bobr-Cost|X-Bobr-Model|X-Bobr-Variant|X-Bobr-Vendor):'
```

```text output
X-Bobr-Call-Id: <any>
X-Bobr-Cost: <any>
X-Bobr-Model: small-1
X-Bobr-Variant: default
X-Bobr-Vendor: fake-a
```

With `"stream": true` the answer is a `text/event-stream` of `chat.completion.chunk` objects that ends with `data: [DONE]`. Add `"stream_options": {"include_usage": true}` for a last chunk with the usage. A stream's answer has no `X-Bobr-Cost` header:

```sh test
curl -sS -N "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"stream": true, "messages": [{"role": "user", "content": "I was charged twice this month."}]}'
```

```text output
data: {"id":"<any>","object":"chat.completion.chunk",<any>}
...
data: [DONE]
```

With `X-Bobr-Attempts: 1`, a stream lists every attempt of the call, those that failed before the stream began included, in one SSE comment right before its last event (`data: [DONE]`, or the error event of a stream that failed after its first chunk): `: bobr-attempts <value>`, the value encoded as the `X-Bobr-Attempts` header's. SSE clients skip comment lines, so a client that does not read it sees no change.

`GET /v1/models` lists the registry's models in OpenAI's format:

```sh test
curl -sS "$BOBR_URL/v1/models" -H "Authorization: Bearer $BOBR_KEY" | jq -r '.data[].id'
```

```text output
judge-1
small-1
small-2
tiny-1
```

Fields bobr does not model pass through to OpenAI-format vendors, except `service_tier` and `speed`, which only the route sets, and `providerOptions`, of which only the gateway's `caching`, `user` and `tags` pass, so a caller cannot pick the speed, the model or the providers a call runs on ([fast mode](../concepts/models-vendors-and-routes.md#fast-mode)). `logprobs: true`, `top_logprobs`, `audio` and `modalities` with `"audio"` answer 400 `invalid`, because bobr would drop that part of the answer. The body is at most 32 MiB.

### Embeddings and rerank

`POST /v1/embeddings` takes OpenAI's embeddings body, and `POST /v1/rerank` a query and documents. `POST /v2/rerank` reads the same body and answers in Cohere's v2 rerank format, with the call id as `id`. The demo has no model of these types, so these are not run here:

```sh
curl -sS "$BOBR_URL/v1/embeddings" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.embed" \
  -d '{"input": ["I was charged twice this month.", "My card was declined."]}'

curl -sS "$BOBR_URL/v1/rerank" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.rerank" \
  -d '{"query": "double charge", "documents": ["Refunds take 5 days.", "We bill on the 1st."], "top_n": 1}'
```

The embeddings answer is OpenAI's, the vectors in input order. The rerank answer is `{"results": [...], "usage": {...}}`, most relevant first; `/v2/rerank` answers `{"id", "results": [{"index", "relevance_score"}], "meta"}`.

### The official OpenAI clients

Point the client at bobr: the base URL is `<bobr>/v1`, the API key is your bobr key, and the `X-Bobr-*` headers go in as extra headers. Set the client's retries to 0: bobr already retries along the operation's route, and the client would send a call again after a timeout or a 5xx from a proxy in front of bobr. The client reads `x-should-retry` before its own rules, so it does not retry an error bobr answers.

```python test
import os

from openai import OpenAI

client = OpenAI(base_url=os.environ["BOBR_URL"] + "/v1", api_key=os.environ["BOBR_KEY"], max_retries=0)
raw = client.chat.completions.with_raw_response.create(
    model="small-1",
    messages=[{"role": "user", "content": "I was charged twice this month."}],
    extra_headers={"X-Bobr-Operation": "support.triage"},
)
answer = raw.parse()
print(answer.choices[0].message.content)
print(raw.headers["X-Bobr-Vendor"], raw.headers["X-Bobr-Model"])
```

```text output
<any>
fake-a small-1
```

The `openai` npm package works the same way:

```ts
import OpenAI from "openai";

const client = new OpenAI({ baseURL: `${process.env.BOBR_URL}/v1`, apiKey: process.env.BOBR_KEY, maxRetries: 0 });

const { data, response } = await client.chat.completions
  .create(
    { model: "small-1", messages: [{ role: "user", content: "I was charged twice this month." }] },
    { headers: { "X-Bobr-Operation": "support.triage", "X-Bobr-Tenant": "acme" } },
  )
  .withResponse();
console.log(data.choices[0].message.content, response.headers.get("X-Bobr-Cost"));
```

## Anthropic format

`POST /v1/messages` takes Anthropic's messages body, with the key in `x-api-key` or `Authorization`. It runs on any vendor bobr routes the operation to: the demo's vendor speaks the OpenAI format, and bobr translates both ways. Fields bobr does not model pass through to Anthropic-format vendors.

```sh test
curl -sS "$BOBR_URL/v1/messages" \
  -H "x-api-key: $BOBR_KEY" -H "anthropic-version: 2023-06-01" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"model": "small-1", "max_tokens": 256, "messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  jq '{type, role, model, text: .content[0].text}'
```

```text output
{
  "type": "message",
  "role": "assistant",
  "model": "small-1",
  "text": "<any>"
}
```

This route does not stream yet: a body with `"stream": true` answers 400 `invalid`. Stream through `/v1/chat/completions` for now.

The official Anthropic clients add `/v1/messages` to their base URL, so the base URL is bobr's root, without `/v1`. They send the key as `x-api-key`:

```python
import os

from anthropic import Anthropic

client = Anthropic(base_url=os.environ["BOBR_URL"], api_key=os.environ["BOBR_KEY"], max_retries=0)
message = client.messages.create(
    model="small-1",
    max_tokens=256,
    messages=[{"role": "user", "content": "I was charged twice this month."}],
    extra_headers={"X-Bobr-Operation": "support.triage"},
)
print(message.content[0].text)
```

```ts
import Anthropic from "@anthropic-ai/sdk";

const client = new Anthropic({ baseURL: process.env.BOBR_URL, apiKey: process.env.BOBR_KEY, maxRetries: 0 });
const message = await client.messages.create(
  { model: "small-1", max_tokens: 256, messages: [{ role: "user", content: "I was charged twice this month." }] },
  { headers: { "X-Bobr-Operation": "support.triage" } },
);
```

## Native format

`POST /v1/calls` is bobr's own format. The body names the call in fields, not headers:

| Field | What it is |
| -- | -- |
| `operation` | The operation. Required. |
| `request` | The chat request in bobr's canonical form: `messages`, each with a `role` and `content` as a list of parts such as `{"type": "text", "text": "..."}`, and optionally `system`, `max_tokens`, `temperature`, `thinking`, `tools`. Required. |
| `model` | The model in the request. It runs when the registry sets no model, and over the project defaults' and the group's model for a new operation or one still in group `unsorted`; a model set on the operation, a variant or an override beats it. |
| `tenant`, `entity`, `unit` | As `X-Bobr-Tenant`, `X-Bobr-Entity` and `X-Bobr-Unit`. |
| `deadline_ms` | The whole call's deadline, at most 600000. 0 or absent means `X-Bobr-Deadline-Ms`, or 10 minutes without it. |
| `variant` | As `X-Bobr-Variant`. Both set and different is 400. |
| `run` | As `X-Bobr-Run`. Both set and different is 400. |
| `settings` | Settings merged last, after every override. They need a run tag (400 without) and a key with role `change` or `admin` (403 without). |

The answer is one JSON body with `call_id`, `response` (the answer in bobr's canonical form), `vendor`, `model`, `variant`, `cost_usd` and `attempts`: one entry per ledger row the call wrote, each with its vendor, status, usage, cost and latency. The native route does not stream: `request.stream: true` answers 400 `invalid`.

```sh test
curl -sS "$BOBR_URL/v1/calls" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -d '{
    "operation": "support.triage",
    "tenant": "acme",
    "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "I was charged twice this month."}]}]}
  }' | jq '{call_id, vendor, model, variant, cost_usd, text: .response.content[0].text, attempts: [.attempts[] | {attempt, vendor, status}]}'
```

```text output
{
  "call_id": "<any>",
  "vendor": "fake-a",
  "model": "small-1",
  "variant": "default",
  "cost_usd": <any>,
  "text": "<any>",
  "attempts": [
    {
      "attempt": 1,
      "vendor": "fake-a",
      "status": "ok"
    }
  ]
}
```

To try other settings without changing the registry, send them with a run tag. Here the call runs on `small-2` while the operation stays on `small-1`:

```sh test
curl -sS "$BOBR_URL/v1/calls" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -d '{
    "operation": "support.triage",
    "run": "try-small-2",
    "settings": {"model": "small-2"},
    "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "I was charged twice this month."}]}]}
  }' | jq -r .model
bobr op show support.triage --json | jq -r .spec.settings.model
```

```text output
small-2
small-1
```

## Errors

Each format has its own error body:

| Format | Routes | Error body |
| -- | -- | -- |
| OpenAI | `/v1/chat/completions`, `/v1/embeddings`, `/v1/models` | `{"error": {"message", "type", "param", "code"}}`: `code` is bobr's error code, or the error kind when a vendor failed |
| Anthropic | `/v1/messages` | `{"type": "error", "error": {"type", "message"}}`: `type` is Anthropic's error type for the status |
| Native | `/v1/calls`, `/v1/rerank`, `/v2/rerank`, `/v1/ledger/calls` | `{"error": {"code", "message", "kind"}}`: `code` is `vendor_error` when a vendor failed, with the error kind in `kind` |

bobr's own codes are `unauthorized` (401), `forbidden` (403), `invalid` (400, or 413 for a body over 32 MiB), `not_found` (404), `canceled` (499, the caller went away), `limited` (503, bobr holds too many request bodies), `unavailable` (503), `loop` (508) and `internal` (500). A budget that refuses the call answers 429 `budget_exceeded`. The tenancy features add `privacy_unmet` (400, no vendor meets the call's privacy requirement), `pick_not_allowed` (400), `tenant_key_required` (400) and `tenant_key_rejected` (502, the tenant's own vendor key failed).

When every attempt failed, the error kind of the last vendor the call was sent to sets the status:

| Status | Kinds |
| -- | -- |
| 400 | `bad_request`, `refused`, `context_length` |
| 429 | `rate_limit` |
| 499 | `canceled` |
| 502 | `server_error`, `auth`, `billing`, `empty_output`, `bad_output`, `unavailable` |
| 503 | `limited`, `circuit_open` |
| 504 | `timeout`, `expired` |

One exception: when a vendor answered that it does not take a field the call set (the fact `declined` on its row, see [Model types](../adapters/types.md#the-routes)) and no other vendor the route considered could serve the call as asked, the call answers 400 `bad_request`, since the request has to change; the rows keep their kinds. A [fast](../concepts/models-vendors-and-routes.md#fast-mode) entry whose vendor answered a 4xx declines its `speed` the same way, so a route whose every entry refused the call answers 400 too. Another vendor could not serve it when it declined it too, or failed or was skipped with kind `unavailable`, `privacy`, `bad_request` or `context_length`, which no retry changes. When one of them failed, was skipped or was left out for a reason a retry can change, such as a 5xx, an open circuit, a limit, a budget, a billing hold or the call's deadline ([every reason](../adapters/types.md#the-routes)), the table above applies. On `/v1/messages` the kind `unavailable` answers 404 instead, which Anthropic's clients never retry. A call whose input is over every route entry's `max_input_tokens` answers 400 `context_length` and sends nothing ([Leave out a vendor that cannot take the input](../concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input)). `Retry-After` gives the seconds to wait when the kind is `rate_limit`, `limited` or `circuit_open`, and on a `budget_exceeded` answer when the budget says when it resets.

An answer that carries `X-Bobr-Call-Id` is final. The gateway already walked the operation's route, trying each vendor it allows, and a blind retry would bill the call again. Read `x-should-retry`: it is `true` only when bobr held the call back before any vendor was billed, and then `Retry-After` says when to try again. This error came from bobr, so it has a call id and says not to retry:

```sh test
curl -sS -o /dev/null -D - "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Variant: concise" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | grep -iE '^(HTTP/|X-Bobr-Call-Id|x-should-retry)'
```

```text output
HTTP/1.1 404 Not Found
X-Bobr-Call-Id: <any>
X-Should-Retry: false
```

The key check answers before any of that. A wrong key is 401 `unauthorized`, with no call id and no ledger row:

```sh test
curl -s -o /dev/null -w '%{http_code}\n' "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer bobr_not-a-real-key" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}'
```

```text output
401
```

## Reporting calls from other apps

An app that calls a vendor without bobr can still put its calls in the ledger. `POST /v1/ledger/calls` takes `{"calls": [...]}`, up to 1,000 rows of bobr's call row JSON per request, and answers `{"inserted", "skipped"}`. A row needs `operation`, `status` (`ok`, `error` or `refused`) and `started_at`; bobr fills the ids and defaults it leaves out. A row sent twice is stored once: bobr skips a row whose `id` is already stored, or whose `external_id` the project already holds, so give each row your own `external_id`.

```sh test
row='{"calls": [{
  "external_id": "billing-app-1001",
  "operation": "support.triage",
  "model": "small-1",
  "vendor": "fake-a",
  "status": "ok",
  "started_at": "2026-11-01T10:00:00Z",
  "latency_ms": 840,
  "usage": {"input_tokens": 120, "output_tokens": 40}
}]}'
for attempt in 1 2; do
  curl -sS "$BOBR_URL/v1/ledger/calls" \
    -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" -d "$row"
done
```

```text output
{"inserted":1,"skipped":0}
{"inserted":0,"skipped":1}
```

A reported row is stored with `source` `ingest` and `trusted` false, in the key's project, with `caller` set to the key's name, whatever the row says. bobr prices it from its own price table: a `cost_usd` in the row is checked but not kept. The `usage` the price comes from is still the key's word, so a `call` key can report spend that never happened; `trusted` false marks the row as the key's word. Reported rows never count toward a budget or a limit.

```sh test
bobr calls list --source ingest --json | jq '.calls[0] | {source, trusted, cost_source, external_id}'
```

```text output
{
  "source": "ingest",
  "trusted": false,
  "cost_source": "price_table",
  "external_id": "billing-app-1001"
}
```

The bobr SDKs post the rows of the calls they make directly while the gateway is down the same way, so those calls land in the ledger too.

## Next

- [How a call is resolved](../concepts/how-a-call-is-resolved.md): how bobr picks the model, the variant and the vendor of a call.
- [The ledger](../concepts/the-ledger.md): what a call row holds.
- [Realtime sockets](../realtime.md): `GET /v1/realtime/{kind}`, live speech to text, text to speech and voice agents through bobr.
- [When the gateway is down](../concepts/when-the-gateway-is-down.md): what the SDKs do when bobr does not answer.
- [TypeScript SDK](sdk-typescript.md) and [C# SDK](sdk-csharp.md): clients that call these routes for you.
- [HTTP API: gateway](../reference/api/gateway.md): every field of every call route.
