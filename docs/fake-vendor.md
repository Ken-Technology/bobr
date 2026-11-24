# The fake vendor

The fake vendor stands in for real AI vendors in every test, so no test makes a paid call. It speaks the OpenAI chat, embeddings and models formats, the Anthropic messages and models formats, and a rerank format. It answers with replies a test scripts and records every request it gets.

A Go test starts one in-process with `fakevendor.Start(t)` and scripts it with `Script`, `SetDefault` and `Requests` (code in `internal/fakevendor`). A test in another process or container, a shell script or a person runs the command `bin/fakevendor` and scripts it over HTTP with the control routes under `/_fake/`. Both change the same state: the routes are thin wrappers over the Go methods.

## Start it

`make build` builds `bin/bobr` and `bin/fakevendor`.

```sh
bin/fakevendor -listen 127.0.0.1:9901 -key sk-fake-a
```

It prints `fake vendor at http://127.0.0.1:9901` and serves until it gets SIGINT or SIGTERM. Point a bobr vendor at it: an OpenAI-compatible vendor's base URL is `http://127.0.0.1:9901/v1`, an Anthropic vendor's is `http://127.0.0.1:9901`. `-listen 127.0.0.1:0` picks a free port; read it from the printed line.

| Flag | Default | Meaning |
| -- | -- | -- |
| `-listen` | `127.0.0.1:9901` | the address to listen on |
| `-key` | none | the key every vendor-path request must carry, as `Authorization: Bearer <key>` or bare in any header (`x-api-key`, `api-key`). A request without it gets a 401 in the format's error shape. Empty means no key is checked. |
| `-delay` | `0` | the default answer's delay, a Go duration such as `300ms` |
| `-max-inflight` | `0` | above 0: a chat, messages, embeddings or rerank request that would make more than this many in flight gets a 429 with `Retry-After: 1` |
| `-ratelimit-requests` | `0` | above 0: OpenAI-format answers carry the `x-ratelimit-*-requests` headers for this many requests a minute |
| `-ratelimit-tokens` | `0` | above 0: OpenAI-format answers carry the `x-ratelimit-*-tokens` headers for this many tokens a minute |

`-delay` sets the starting default answer. `PUT /_fake/default` with `{}` and `POST /_fake/reset` bring back the built-in default, which has no delay.

## Vendor paths

| Path | Format | Answer |
| -- | -- | -- |
| `/v1/chat/completions` | OpenAI | a chat completion, or a stream of chunks when the body has `"stream": true` (with a usage chunk when `stream_options.include_usage` is true) |
| `/v1/messages` | Anthropic | a message, or its server-sent events when the body has `"stream": true` |
| `/v1/embeddings` | OpenAI | one vector per input, listed in reverse index order |
| `/v1/rerank` | Cohere v2, Jina and Together | the documents scored by length, highest first |
| `GET /v1/models` | OpenAI or Anthropic | the list `PUT /_fake/models` set; see below |
| `/hook`, `/hook/...` | none | the webhook receiver; see below |

The built-in answer says `Hello from the fake vendor.`, finishes with `stop` and reports 12 prompt and 5 completion tokens. Each vendor-path request takes the next queued reply, or the default when the queue has none for its path. A path the fake does not know also takes the next queued reply: one with a `body` answers it, otherwise it gets a 404.

```sh
curl 127.0.0.1:9901/v1/chat/completions -H 'Authorization: Bearer sk-fake-a' \
  -d '{"model":"m-1","messages":[{"role":"user","content":"hi"}]}'
```

## Control routes

The routes under `/_fake/` take no key, are not recorded and never take a scripted reply. A body that is not JSON, has an unknown field, or has a bad value (a duration, a status, a count) answers 400 with `{"error": "<what is wrong>"}`. A wrong method answers 405, an unknown route under `/_fake/` 404, both with the same `error` shape. Every other answer is 200 with a JSON body.

| Route | Body | Does |
| -- | -- | -- |
| `POST /_fake/script` | a JSON array of entries | appends the entries to the reply queue; answers `{"queued": <queue length>}` |
| `PUT /_fake/default` | one entry | replaces the default answer for every request the queue does not answer; `{}` restores the built-in default |
| `GET /_fake/requests` | none; optional `?path=<exact path>` | answers `{"count": <n>, "requests": [<request>, ...]}`, oldest first, only that path when given |
| `POST /_fake/reset` | none | clears the queue, the default, the request log, the model list, the missing models and the rate-limit counts |
| `PUT /_fake/models` | a JSON array of models | sets the list `GET /v1/models` answers |
| `PUT /_fake/missing` | a JSON array of model ids | every chat, messages and embeddings request naming one of them answers 404 model not found; `[]` clears it |

### POST /_fake/script

Queue the next answers. The vendor falls back to another one when it gets a 429:

```sh
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":429}]'
```

Two 500s, then a chosen text, then the default again:

```sh
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":500,"count":2},{"text":"third"}]'
```

### PUT /_fake/default

Make every request fail until you restore the default:

```sh
curl -X PUT 127.0.0.1:9901/_fake/default -d '{"status":503}'
curl -X PUT 127.0.0.1:9901/_fake/default -d '{}'
```

### GET /_fake/requests

```sh
curl '127.0.0.1:9901/_fake/requests?path=/v1/chat/completions'
```

Each request in the list:

| Field | Meaning |
| -- | -- |
| `method` | the HTTP method |
| `path` | the path, without the query |
| `query` | the raw query string, `""` for none |
| `headers` | an object of each header's canonical name to its values joined with `", "`, the `Authorization` value included |
| `body` | the body as a JSON value when it is JSON, else as text, `""` when empty |
| `received_at` | when it arrived, RFC 3339 with nanoseconds, UTC |
| `answered_at` | when its answer was written, in the same form; absent while the answer is still being written |

### POST /_fake/reset

```sh
curl -X POST 127.0.0.1:9901/_fake/reset
```

### PUT /_fake/models

```sh
curl -X PUT 127.0.0.1:9901/_fake/models \
  -d '[{"id":"m-1","created":1767225600,"owned_by":"acme","display_name":"Model One"},{"id":"m-2"}]'
curl 127.0.0.1:9901/v1/models -H 'Authorization: Bearer sk-fake-a'
curl 127.0.0.1:9901/v1/models -H 'x-api-key: sk-fake-a' -H 'anthropic-version: 2023-06-01'
```

A model is `{"id", "created", "owned_by", "display_name"}`; only `id` is required. `created` is unix seconds and defaults to 0, `owned_by` defaults to `fake`, `display_name` to the id. Until a list is set, the list is empty.

`GET /v1/models` checks the key like any vendor path, is recorded and takes no scripted reply. With an `anthropic-version` header it answers Anthropic's shape, `{"data": [{"id", "type": "model", "display_name", "created_at"}], "has_more": false, "first_id", "last_id"}`, with `created_at` the `created` time in RFC 3339. Without one it answers OpenAI's, `{"object": "list", "data": [{"id", "object": "model", "created", "owned_by"}]}`.

### PUT /_fake/missing

```sh
curl -X PUT 127.0.0.1:9901/_fake/missing -d '["old-1"]'
curl -X PUT 127.0.0.1:9901/_fake/missing -d '[]'
```

A chat, messages or embeddings request whose body's `model` is a missing model is recorded, takes no scripted reply and answers 404. On the OpenAI paths: `{"error": {"message": "The model old-1 does not exist", "type": "invalid_request_error", "code": "model_not_found"}}`. On `/v1/messages`: `{"type": "error", "error": {"type": "not_found_error", "message": "model: old-1"}}`.

## Entries

An entry is one answer, for `POST /_fake/script` and `PUT /_fake/default`. Every field is optional; `{}` is the built-in answer.

| Field | Type | Meaning |
| -- | -- | -- |
| `status` | number | the HTTP status, 200 to 599; 0 or absent is 200. Not 200 and no `body`: the format's own error shape for that status |
| `retry_after` | string | the `Retry-After` header |
| `delay` | string, a Go duration such as `"300ms"` | wait this long before answering, so also before a stream's first chunk |
| `headers` | object of name to value | extra response headers, on any answer |
| `body` | string | sent as is, with `status` and `Content-Type: application/json`, instead of a built answer |
| `text` | string | the built answer's text |
| `finish_reason` | string | the built answer's finish reason, in OpenAI's terms (`stop`, `length`, `tool_calls`, `content_filter`); Anthropic answers map it to their `stop_reason` |
| `usage` | object: `prompt`, `completion`, `cached`, `reasoning` (numbers), `cost` (number), `completion_span` (number) | the built answer's usage, in OpenAI's terms: `prompt` includes `cached`, `completion` includes `reasoning`. `cost` adds a `cost` field to the OpenAI usage object, the way OpenRouter reports one. `completion_span` above 0 makes the completion tokens `completion + (h mod completion_span)`, where `h` is the first 4 bytes of the SHA-256 of the last user message's text as a big-endian number, so answers to different prompts cost different amounts |
| `stream` | object: `pieces` (array of strings), `gap` (duration string), `break_after` (number) | shapes a streamed OpenAI chat answer: one chunk per piece (absent splits the text before each space), `gap` before each piece after the first. `break_after` above 0 ends the stream after that many pieces with no finish chunk, no usage and no `[DONE]` |
| `count` | number, 1 to 10000 | `/_fake/script` only: queue the entry this many times; absent is 1 |
| `path` | string | `/_fake/script` only: only a request on this exact path takes the entry; a request on another path passes it by and takes the first entry it matches |

One `curl` per field:

```sh
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":529}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":429,"retry_after":"2"}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"delay":"300ms"}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"headers":{"x-request-id":"req-1"}}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":400,"body":"{\"error\":{\"message\":\"bad\"}}"}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"text":"a chosen answer"}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"finish_reason":"length"}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"usage":{"prompt":100,"completion":20,"cached":40,"reasoning":5,"cost":0.25}}]'
curl -X PUT 127.0.0.1:9901/_fake/default -d '{"usage":{"prompt":10,"completion":5,"completion_span":10}}'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"stream":{"pieces":["a","b","c"],"gap":"100ms","break_after":2}}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":500,"count":3}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"path":"/v1/embeddings","status":503}]'
```

## Webhook receiver

Any request to `/hook` or under `/hook/` is recorded and answered `200 {}`, with no key check, and takes no scripted reply. So a fake vendor can stand in for the change webhook, a notice channel or an alert receiver, and a reply scripted for the next vendor call is not taken by a webhook. Read what arrived with `GET /_fake/requests?path=`:

```sh
curl -X POST 127.0.0.1:9901/hook/changes -d '{"event":"changed"}'
curl '127.0.0.1:9901/_fake/requests?path=/hook/changes'
```

## Load controls

For gate and budget tests. Set them with the flags, or on `Vendor` in Go before the first request.

**Requests in flight** (`-max-inflight`, `Vendor.MaxInFlight`): above 0, a request on a format path (chat, messages, embeddings, rerank and any format a feature adds) that would make more than that many in flight answers 429 in the format's error shape with `Retry-After: 1`. It is recorded and takes no scripted reply. Two requests at once against a 300 ms default give one 200 and one 429:

```sh
bin/fakevendor -listen 127.0.0.1:9901 -max-inflight 1 -delay 300ms &
for i in 1 2; do curl -s -o /dev/null -w '%{http_code}\n' 127.0.0.1:9901/v1/chat/completions -d '{"model":"m-1"}' & done; wait
```

**Rate-limit headers** (`-ratelimit-requests` and `-ratelimit-tokens`, `Vendor.RateLimit`): above 0, every answer on an OpenAI-format path (chat and embeddings) carries `x-ratelimit-limit-requests`, `x-ratelimit-remaining-requests` and `x-ratelimit-reset-requests`, and the same three for `-tokens`. Remaining is the limit minus the requests, or the prompt plus completion tokens answered, in the current UTC minute, never below 0. Reset is the seconds left in that minute with an `s` suffix, like `42s`. The fake only reports the limits; it does not refuse a request over them (script a 429 for that).

```sh
bin/fakevendor -listen 127.0.0.1:9901 -ratelimit-requests 3 -ratelimit-tokens 1000 &
curl -si 127.0.0.1:9901/v1/chat/completions -d '{"model":"m-1"}' | grep -i x-ratelimit
```

## Adding vendor emulation (contributors)

A workstream adds what it emulates as a new file in `internal/fakevendor`, without editing the router or the control code. Each vendor gets its own `http.ServeMux`, built by `New` from what the files register in `init()`.

- **Pattern routes.** `addFormat(pattern, format{answer: ..., fail: ...})` serves a `net/http` pattern such as `GET /v1/batches/{id}`. A request there is recorded, its key checked, and it takes the next queued reply; `answer` builds a 200, `fail` writes the format's error shape for any other status. In `answer`, `req.in.PathValue("id")` reads a wildcard and `req.v` is the vendor, for state a feature keeps per vendor. `Request.Pattern` holds the matched pattern (`""` for an unknown path). Set `missing` to check `PUT /_fake/missing`, `openAI` for the rate-limit headers, and `promptOnly` when the answer reports prompt tokens only.
- **Named controls.** `addControl(name, func(v *Vendor, w http.ResponseWriter, r *http.Request))` serves `/_fake/<name>` and everything under it, on every vendor, with no key and no recording. Use it for a feature's own controls, such as a batch's state.
- **Reset.** `POST /_fake/reset` (and `Vendor.Reset`) clears the built-in state, then calls each func in `Vendor.OnReset`. A feature that keeps state per vendor appends one, before the first request or while it holds the vendor's lock.
- **Usage of a built answer.** `Vendor.UsageFor func(Request) *Usage`, when set, gives the usage of a built answer whose reply has none; returning nil means the default 12 and 5. A scripted `usage` wins over it.

A Go test can do everything the routes do: `Script`, `SetDefault`, `Requests`, `SetModels`, `SetMissing`, `Reset` and the `Vendor` fields `Key`, `MaxInFlight`, `RateLimit`, `UsageFor` and `OnReset`.
