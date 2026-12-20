---
test: none
---
# The fake vendor

The fake vendor stands in for real AI vendors in every test, so no test makes a paid call. It speaks the OpenAI chat, embeddings and models formats, the Anthropic messages and models formats, and a rerank format. It answers with replies a test scripts and records every request it gets.

A Go test starts one in-process with `fakevendor.Start(t)` and scripts it with `Script`, `SetDefault`, `SetRules` and `Requests` (code in `internal/fakevendor`). A Go program that sets the `Vendor` fields before any request is answered uses `fakevendor.Listen(addr)`, sets them, then calls `Serve`: a request that comes in before `Serve` waits. `New` is `Listen` then `Serve`. `fakevendor.StartIsolated(t)` is `Start` with a random path prefix of its own at the end of `URL`: it answers only under the prefix, and a request outside it, from another program that reached the port, is answered 421 and kept in `Strays`, never in `Requests`. A test in another process or container, a shell script or a person runs the command `bin/fakevendor` and scripts it over HTTP with the control routes under `/_fake/`. Both change the same state: the routes are thin wrappers over the Go methods.

## Start it

`make build` builds `bin/bobr` and `bin/fakevendor`.

```sh
bin/fakevendor -listen 127.0.0.1:9901 -key sk-fake-a
```

It prints `fake vendor at http://127.0.0.1:9901` and serves until it gets SIGINT or SIGTERM. Point a bobr vendor at it: an OpenAI-compatible vendor's base URL is `http://127.0.0.1:9901/v1`, an Anthropic, ElevenLabs or Bedrock vendor's is `http://127.0.0.1:9901`. `-listen 127.0.0.1:0` picks a free port; read it from the printed line.

The release archives hold `fakevendor` next to `bobr`, and the bobr image holds it in `/usr/local/bin/fakevendor`. `docker compose --profile fake up -d` runs it next to bobr from `compose.yaml`, with `-listen :9901 -key sk-fake-a`: bobr reaches it at `http://fakevendor:9901/v1` (an Anthropic vendor at `http://fakevendor:9901`). Its port is not published on the host.

| Flag | Default | Meaning |
| -- | -- | -- |
| `-listen` | `127.0.0.1:9901` | the address to listen on |
| `-key` | none | the key every vendor-path request must carry, as `Authorization: Bearer <key>` or bare in any header (`x-api-key`, `api-key`). A request that carries neither it nor one of `-keys` gets a 401 in the format's error shape. With `-key` and `-keys` both empty, no key is checked. |
| `-keys` | none | more keys, comma-separated, that a request may carry instead of `-key`, such as `-keys tk-acme,tk-globex`. See [Keys](#keys) |
| `-delay` | `0` | the default answer's delay, a Go duration such as `300ms`. `POST /_fake/reset` keeps it |
| `-max-inflight` | `0` | above 0: a chat, messages, embeddings or rerank request that would make more than this many in flight gets a 429 with `Retry-After: 1` |
| `-ratelimit-requests` | `0` | above 0: OpenAI-format answers carry the `x-ratelimit-*-requests` headers for this many requests a minute |
| `-ratelimit-tokens` | `0` | above 0: OpenAI-format answers carry the `x-ratelimit-*-tokens` headers for this many tokens a minute |
| `-rules` | none | a JSON file of [rules](#rules), loaded at start. `POST /_fake/reset` brings them back |
| `-seed` | `1` | seeds the draw that picks which answers of a rule with a `flip` use its other text, and the cache's replica draw; 0 means 1 |

`-delay` sets the starting default answer, and `POST /_fake/reset` brings it back. `PUT /_fake/default` with `{}` brings back the built-in default, which has no delay.

The command sets every flag before it answers its first request, and prints its URL after.

## Vendor paths

| Path | Format | Answer |
| -- | -- | -- |
| `/v1/chat/completions` | OpenAI | a chat completion, or a stream of chunks when the body has `"stream": true` (with a usage chunk when `stream_options.include_usage` is true). When the body's `modalities` holds `image` and the reply's finish reason is not `content_filter`, the message also carries one 1x1 PNG as `images: [{"type": "image_url", "image_url": {"url": "data:image/png;base64,..."}}]` and the usage reports the completion tokens as `completion_tokens_details.image_tokens`, as a host that serves image models through chat answers; a stream never does |
| `/v1/messages` | Anthropic | a message, or its server-sent events when the body has `"stream": true` |
| `/v1/embeddings` | OpenAI | one vector per input, listed in reverse index order |
| `/v1/rerank` | Cohere v2, Jina and Together | the documents scored by length, highest first |
| `POST /v1/images/generations`, `POST /v1/images/edits` | OpenAI | the request's `n` images (default 1, at most 10), each a 1x1 PNG in `b64_json` (a 2x2 animated GIF of 2 frames when `output_format`, or any `providerOptions.<name>.outputFormat` as an AI-SDK gateway takes it, is `gif`, in any case), or `https://images.example/fake-<i>.png` in `url` when `response_format` is `url`. It reports no usage and no size |
| `POST /v1beta/models/<model>:generateContent` | Gemini on AI Studio | a `generateContent` answer: one candidate with the reply's text, else `hello`, and `modelVersion` `<model>`. A reply finish reason `length` is `MAX_TOKENS`, `content_filter` is `SAFETY`, else `STOP`. With no reply usage it reports 12 prompt, 5 candidate and 7 thought tokens. The key may also come as `?key=<key>` |
| `POST /v1beta/models/<model>:streamGenerateContent` | Gemini on AI Studio | the same answer as server-sent events: one event per piece of the reply's text, split before each space unless the stream reply sets its pieces, each ending with `\r\n\r\n`; the last event adds the finish reason and the usage. There is no `[DONE]` |
| `POST /v1beta/models/<model>:embedContent` | Gemini on AI Studio | `{"embedding": {"values": [...]}}`: one vector of `outputDimensionality` values (default 4), element j being 1/(j+2) |
| `POST /v1beta/models/<model>:batchEmbedContents` | Gemini on AI Studio | `{"embeddings": [...]}`: one vector per request, in request order, element j of request i being (i+1)/(j+2). Gemini reports no usage for embeddings |
| `POST /v1/projects/<project>/locations/<region>/publishers/google/models/<model>:<verb>` | Gemini on Vertex AI | the same answers for the verbs `generateContent`, `streamGenerateContent`, `embedContent` and `batchEmbedContents`. On either Gemini path, another verb after the last `:`, or none, answers 404 `NOT_FOUND` |
| `POST /v1/text-to-speech/<voice>` | ElevenLabs | 2,048 bytes of `audio/mpeg`, whatever the `output_format`, with a `character-cost` header holding the number of characters in `text`. A body that is not JSON with `text` and `model_id` answers 400. ElevenLabs' `xi-api-key: <key>` passes the default key check |
| `POST /v1/speech-to-text` | ElevenLabs | a Scribe transcript: `hello world`, `language_code` `en`, two speakers, the last word ending at 12.5 seconds. A body that is not multipart with `model_id` and exactly one of `file` and `cloud_storage_url` answers 400. An error on either ElevenLabs path is `{"detail": {"status": "fake_error", "message": "..."}}` |
| `GET /v1/listen` | Deepgram (websocket) | live speech to text: each binary message is answered with a final `Results` message saying `hello`; `{"type":"Finalize"}` with a `Results` message marked `from_finalize`; `{"type":"CloseStream"}` with a `Metadata` message holding the duration of all the audio (2 bytes a sample for `linear16`, the default, 1 for `mulaw` and `alaw`, at the query's `sample_rate`, default 16000, and `channels`, default 1), then a 1000 close. `KeepAlive` is ignored |
| `GET /v2/listen` | Deepgram (websocket) | Flux: `Connected` first, a `TurnInfo` `Update` saying `hello` for each binary message, and a 1000 close on `{"type":"CloseStream"}`. It sends no `Metadata`, as Flux does not |
| `GET /v1/speak` | Deepgram (websocket) | live text to speech: `Metadata` first; `Speak` texts wait until `Flush`, which answers 2 bytes of audio per character, then `Flushed`; `Clear` drops the waiting texts and answers `Cleared`, and `Interrupt` drops them and answers `SpeechInterrupted`; `Close` ends the socket with a 1000 close |
| `GET /v2/speak` | Deepgram (websocket) | Flux speech: `Speak` texts wait until `Flush`, which answers `SpeechStarted`, 2 bytes of audio per character, then `SpeechMetadata` with `billable_character_count`; `Clear` and `Interrupt` answer as on `/v1/speak`; `Close` answers `SessionMetadata` with `total_billable_character_count`, then a 1000 close |
| `GET /v1/agent/converse` | Deepgram (websocket) | the voice agent: `Welcome` first; a first `Settings` text message is answered with `SettingsApplied`, any other first message with an `Error` and a 1008 close. Then each binary message is echoed as agent audio of the same size, and other text messages are taken silently. On every Deepgram socket path the key goes as `Authorization: Token <key>`, the 101 carries `dg-request-id: fake-dg-socket`, a queued reply with a `status` refuses the upgrade with it, and a request that is not an upgrade answers 400 |
| `POST /model/<model>/converse` | Bedrock Converse | a Converse answer with the reply's text, else `hello`, and `x-amzn-RequestId` `fake-<n>`. A reply finish reason `length` is the `stopReason` `max_tokens`, `content_filter` is `content_filtered`, else `end_turn`. The usage is the reply's, as [below](#prompt-cache-in-the-usage), else 12 input and 5 output tokens. An error is `{"message": "..."}` with its type in `X-Amzn-ErrorType`, such as `ThrottlingException` for 429; a failed key check answers 403 `InvalidSignatureException`, as AWS does. A key `AKID:SECRET` is an AWS access key: the request must carry a valid Signature Version 4 made with it, and a body whose SHA-256 is not its `X-Amz-Content-Sha256` answers 403. Any other key is a Bedrock API key, sent as `Authorization: Bearer <key>` |
| `POST /model/<model>/converse-stream` | Bedrock ConverseStream | the same answer as AWS event-stream frames: `messageStart`, one `contentBlockDelta` per piece of the reply's text, split before each space unless the entry's `stream` sets its pieces, then `contentBlockStop`, `messageStop` with the `stopReason` and `metadata` with the usage. `stream`'s `gap` and `break_after` work as on chat; after `break_after` pieces the body ends with no `messageStop` or `metadata`. The key and body checks are those of `converse` |
| `GET /v1/models` | OpenAI or Anthropic | the list `PUT /_fake/models` set; see below |
| `/hook`, `/hook/...` | none | the webhook receiver; see below |

The built-in answer says `Hello from the fake vendor.`, finishes with `stop` and reports 12 prompt and 5 completion tokens. Each vendor-path request takes the next queued reply; when the queue has none for its path, the first [rule](#rules) it matches answers, else the default. A path the fake does not know also takes the next queued reply or the first rule it matches: one with a `body` answers it, otherwise it gets a 404. A path not in clean form, such as `//v1/chat/completions`, `/v1/chat//completions` or one with a `.` or `..` element, is a path the fake does not know: it is logged as sent, not redirected to the clean path.

```sh
curl 127.0.0.1:9901/v1/chat/completions -H 'Authorization: Bearer sk-fake-a' \
  -d '{"model":"m-1","messages":[{"role":"user","content":"hi"}]}'
```

## Control routes

The routes under `/_fake/` take no key, are not recorded and never take a scripted reply or a rule. A body that is not JSON, has an unknown field, or has a bad value (a duration, a status, a count, a usage) answers 400 with `{"error": "<what is wrong>"}`. A wrong method answers 405, an unknown route under `/_fake/` 404, both with the same `error` shape. Every other answer is 200 with a JSON body.

| Route | Body | Does |
| -- | -- | -- |
| `POST /_fake/script` | a JSON array of entries | appends the entries to the reply queue; answers `{"queued": <queue length>}` |
| `PUT /_fake/default` | one entry | replaces the default answer for every request the queue does not answer; `{}` restores the built-in default |
| `GET /_fake/requests` | none; optional `?path=<exact path>` | answers `{"count": <n>, "requests": [<request>, ...]}`, oldest first, only that path when given |
| `POST /_fake/reset` | none | clears the queue, the default, the request log, the model list, the missing models and the rate-limit counts; brings back the keys, the rules and the `-delay` default the fake started with, and starts the counts of the rules' flip draw again |
| `PUT /_fake/models` | a JSON array of models | sets the list `GET /v1/models` answers |
| `PUT /_fake/missing` | a JSON array of model ids | every chat, messages and embeddings request naming one of them answers 404 model not found; `[]` clears it |
| `PUT /_fake/keys` | a JSON array of keys | replaces the accepted keys (`-key` and `-keys` together); `[]` turns the key check off. Answers `{"keys": <count>}` |
| `PUT /_fake/rules` | a JSON array of rules | replaces the rules; `[]` clears them. Answers `{"rules": <count>}` |
| `GET /_fake/rules` | none | answers the current rules, as a JSON array in the shape `PUT /_fake/rules` takes |
| `GET /_fake/cache` | none | answers the totals of the fake's own [prompt cache](#prompt-cache) |
| `DELETE /_fake/cache` | none | empties the [prompt cache](#prompt-cache) and zeroes its totals; answers the zeroed totals |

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
| `body` | the body as a JSON value when it is JSON in valid UTF-8, else as text with U+FFFD for each byte that is not valid UTF-8, `""` when empty |
| `received_at` | when it arrived, RFC 3339 with nanoseconds, UTC |
| `answered_at` | when its answer was written, in the same form; on a socket path, when the socket closed; absent while the answer is still being written |

On a socket path, the Go `Request` also holds `Messages`: each whole data message the caller sent, in order, each with `Text` (whether it was a text message) and `Data` (its bytes). The JSON log has no field for them, so read them from a Go test with `Vendor.Requests`.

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

### PUT /_fake/keys

See [Keys](#keys).

```sh
curl -X PUT 127.0.0.1:9901/_fake/keys -d '["tk-acme"]'
```

### PUT /_fake/rules and GET /_fake/rules

See [Rules](#rules).

```sh
curl -X PUT 127.0.0.1:9901/_fake/rules -d '[{"model":"judge-1","text":"{\"choice\": \"yes\"}"},{"text":"good reply"}]'
curl 127.0.0.1:9901/_fake/rules
```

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
| `usage` | object: `prompt`, `completion`, `cached`, `reasoning`, `cache_write`, `cache_write_long` (numbers), `cost` (number), `completion_span` (number) | the built answer's usage, in OpenAI's terms: `prompt` includes `cached`, `cache_write` and `cache_write_long`, and `completion` includes `reasoning`. `cached` is the prompt tokens read from the vendor's prompt cache; `cache_write` and `cache_write_long` are the prompt tokens written to it at the short and at the long lifetime (Anthropic's 5 minutes and 1 hour). A negative count, or `cached + cache_write + cache_write_long` above `prompt`, answers 400. In Go, a `Reply.Usage` or a `Vendor.UsageFor` result like that makes the vendor-path request answer the format's 500, so the test fails instead of reading a negative count. See [Prompt cache in the usage](#prompt-cache-in-the-usage). `cost` adds a `cost` field to the OpenAI usage object, the way OpenRouter reports one. `completion_span` above 0 makes the completion tokens `completion + (h mod completion_span)`, where `h` is the first 4 bytes of the SHA-256 of the last user message's text as a big-endian number, so answers to different prompts cost different amounts |
| `stream` | object: `pieces` (array of strings), `reasoning` (array of strings), `gap` (duration string), `break_after` (number) | shapes a streamed OpenAI chat answer: one chunk per `reasoning` piece as the delta's `reasoning_content`, then one chunk per piece of the text (absent `pieces` splits the text before each space), `gap` before each piece after the first, reasoning and text alike (a client that leaves during a gap ends the answer, and its `-max-inflight` slot is free at once). `break_after` above 0 ends the stream after that many pieces with no finish chunk, no usage and no `[DONE]` |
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
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"usage":{"prompt":100,"completion":20,"cached":20,"cache_write":30,"cache_write_long":10}}]'
curl -X PUT 127.0.0.1:9901/_fake/default -d '{"usage":{"prompt":10,"completion":5,"completion_span":10}}'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"stream":{"pieces":["a","b","c"],"gap":"100ms","break_after":2}}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"status":500,"count":3}]'
curl -X POST 127.0.0.1:9901/_fake/script -d '[{"path":"/v1/embeddings","status":503}]'
```

### Prompt cache in the usage

The formats report the cache counts the way the real vendors do:

| Format | Reports |
| -- | -- |
| Anthropic `/v1/messages`, plain and in the streamed `message_start` | `input_tokens`: `prompt` minus `cached`, `cache_write` and `cache_write_long`; `cache_read_input_tokens`: `cached`; `cache_creation_input_tokens`: `cache_write + cache_write_long`; and `cache_creation`: `{"ephemeral_5m_input_tokens": <cache_write>, "ephemeral_1h_input_tokens": <cache_write_long>}`, two zeros when there are no writes |
| OpenAI chat | `prompt_tokens`: `prompt`, and `prompt_tokens_details.cached_tokens`: `cached`. OpenAI reports no cache writes, so neither does the fake |
| Gemini `generateContent` | `promptTokenCount`: `prompt`; `cachedContentTokenCount`: `cached`; `thoughtsTokenCount`: `reasoning`; `candidatesTokenCount`: `completion` minus `reasoning`. Gemini reports no cache writes, so neither does the fake |
| Bedrock `converse`, and the streamed `metadata` | `inputTokens`: `prompt` minus `cached`, `cache_write` and `cache_write_long`; `cacheReadInputTokens`: `cached`; `cacheWriteInputTokens`: `cache_write + cache_write_long`; `outputTokens`: `completion`; `totalTokens`: the sum of the four |

So `{"prompt": 100, "cached": 20, "cache_write": 30, "cache_write_long": 10}` answers on `/v1/messages` with `input_tokens` 40, `cache_read_input_tokens` 20, `cache_creation_input_tokens` 40, and `cache_creation` 30 and 10. In Go the same counts are `Usage.Cached`, `Usage.CacheWrite` and `Usage.CacheWriteLong`, in a `Reply` or from `Vendor.UsageFor`.

## Keys

The fake accepts a vendor-path request that carries one of its keys: `-key` and the `-keys` list (`Vendor.Key` and `Vendor.Keys` in Go, set before the first request). With none set, it checks no key. A request without an accepted key answers 401 in the format's error shape, is recorded and takes no scripted reply or rule. `GET /v1/models` checks the same keys.

`PUT /_fake/keys` with a JSON array replaces the whole set, `-key` included, until `POST /_fake/reset` brings back the keys the fake started with. So a test can check that a key it removed is refused:

```sh
bin/fakevendor -listen 127.0.0.1:9901 -key sk-fake-a -keys tk-acme &
curl -X PUT 127.0.0.1:9901/_fake/keys -d '["tk-acme","tk-globex"]'   # sk-fake-a now gets a 401
curl -X PUT 127.0.0.1:9901/_fake/keys -d '[]'                        # any key, or none, is accepted
curl -X POST 127.0.0.1:9901/_fake/reset                               # back to sk-fake-a and tk-acme
```

An empty key answers 400: `[""]` is refused, not read as "no check".

## Rules

A rule is a standing answer: it answers every request it matches, for as long as it is in place, and never runs out. Use one when a run needs the same answer many times, or different answers for different models or texts on one fake, such as a judge model and the model it judges. A rule is an [entry](#entries) (every field but `count`) plus conditions, all optional:

| Field | Matches when |
| -- | -- |
| `path` | the request's path is exactly this |
| `model` | the JSON body's `model` field is exactly this |
| `contains` | any string value anywhere in the JSON body contains this text, case-sensitive (a field's name is not a value); for a body that is not JSON, the body's text does |
| `fields` | an object of top-level body field to value, such as `{"reasoning_effort": "high"}`: each named field is present and, read as text, equals the value. A JSON string reads as its value, anything else as its compact JSON with an object's keys sorted and numbers as written, in the rule and in the body: `{"n": 2}` matches `"n": 2` and `"n": "2"`, not `"n": 2.0` |

A rule matches when every condition it sets holds. A rule with no condition matches every request.

A rule may also carry `flip`: `{"share": <0 to 1>, "text": "<another answer>"}`. That share of the answers the rule gives use `flip.text` in place of `text`, so a run gets a steady share of wrong answers. Whether an answer flips is drawn from the seed (`-seed`, default 1; `Vendor.Seed` in Go, where 0 means 1), the request (its path and body) and how many times the fake drew for that same request before; `POST /_fake/reset` starts those counts again. The draw does not depend on the order in which requests sent at once arrive, so repeated runs against a fresh fake give each request the same answers, and the repeats of one request vary as a real model's do.

**Order of answers.** A vendor-path request takes the next queued reply that matches it; else the **first** rule it matches; else the default. A request refused for its key, its missing model or `-max-inflight` takes none of them. The control routes, `/hook/...` and `GET /v1/models` take no rule.

```sh
curl -X PUT 127.0.0.1:9901/_fake/rules -d '[
  {"model": "judge-1", "text": "{\"choice\": \"yes\"}"},
  {"contains": "BAD", "text": "BAD reply"},
  {"fields": {"reasoning_effort": "high"}, "text": "a careful answer", "flip": {"share": 0.1, "text": "a careless answer"}},
  {"path": "/v1/embeddings", "status": 503},
  {"text": "good reply"}
]'
```

With these, a request to `judge-1` answers the JSON text; any other request whose body holds `BAD` answers `BAD reply`; one that sends `"reasoning_effort": "high"` answers `a careful answer`, about one time in ten `a careless answer`; an embeddings request answers 503; and every other request answers `good reply`, as many times as it is asked.

`PUT /_fake/rules` replaces all the rules (`[]` clears them). A rule with `count`, an unknown field, a bad duration or status, or a `flip.share` outside 0 to 1 answers 400 with `{"error": "<what is wrong>"}`, and the rules stay as they were. `GET /_fake/rules` answers the current list, with only the fields that are set.

**`-rules` file.** The same JSON array in a file, loaded at start. `POST /_fake/reset` brings these rules back; without `-rules`, it clears the rules. A file the fake cannot read or that holds a bad rule stops it with an error.

```json
[
  {"model": "judge-1", "text": "{\"choice\": \"yes\"}"},
  {"text": "good reply", "flip": {"share": 0.25, "text": "wrong"}}
]
```

```sh
bin/fakevendor -listen 127.0.0.1:9901 -rules rules.json -seed 7
```

In Go, `Vendor.SetRules([]fakevendor.Rule{...})` does what `PUT /_fake/rules` does. A `Rule` is a `Reply` plus `Path`, `Model`, `Contains`, `Fields` and `Flip`; the Reply's own `Path` and `Contains` are not used. A `Reply` queued with `Vendor.Script` may set `Contains` (Go only): only a request whose body holds that text, as a rule's `contains` reads it, takes the reply, so a test can script an answer for one request among many sent at once.

## Recipes

**Fail one request in four, for as long as a run lasts.** Script `[{"count": 3}, {"status": 500}]` repeated as many rounds as the run makes requests. Each `count` is at most 10000, so 250 rounds cover 1,000 requests:

```sh
round='{"count":3},{"status":500}'
curl -X POST 127.0.0.1:9901/_fake/script -d "[$(yes "$round" | head -n 250 | paste -sd, -)]"
```

A rule cannot do this: `flip` changes only the text, and a rule's status holds for every answer it gives.

**A webhook or notification receiver.** Point the webhook, notice channel or alert at `http://<fake>/hook/<name>`, then read what arrived with `GET /_fake/requests?path=/hook/<name>`:

```sh
curl '127.0.0.1:9901/_fake/requests?path=/hook/alerts'
```

## Webhook receiver

Any request to `/hook` or under `/hook/` is recorded and answered `200 {}`, with no key check, and takes no scripted reply or rule. So a fake vendor can stand in for the change webhook, a notice channel or an alert receiver, and a reply scripted for the next vendor call is not taken by a webhook. Read what arrived with `GET /_fake/requests?path=`:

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

**Rate-limit headers** (`-ratelimit-requests` and `-ratelimit-tokens`, `Vendor.RateLimit`): above 0, every answer on an OpenAI-format path (chat and embeddings) carries `x-ratelimit-limit-requests`, `x-ratelimit-remaining-requests` and `x-ratelimit-reset-requests`, and the same three for `-tokens`. Remaining is the limit minus the requests, or the prompt plus completion tokens answered, in the current UTC minute, never below 0. Reset is the seconds left in that minute with an `s` suffix, like `42s`. A request refused for its key gets none of these headers and is not counted. The fake only reports the limits; it does not refuse a request over them (script a 429 for that).

```sh
bin/fakevendor -listen 127.0.0.1:9901 -ratelimit-requests 3 -ratelimit-tokens 1000 &
curl -si 127.0.0.1:9901/v1/chat/completions -d '{"model":"m-1"}' | grep -i x-ratelimit
```

## Prompt cache

Real vendors keep a prompt cache: a call whose prompt starts like a recent one pays less for the shared start and reports those tokens as cache reads. The fake keeps one of its own when it starts with `-cache` (`Vendor.SetCache` in Go), so a test can check bobr's cache predictions against it. It lives in `internal/fakevendor/cache.go` and never imports bobr's own simulator (`internal/promptcache` and `internal/promptcache/sim`): tests check bobr against a cache bobr cannot see inside, as with a real vendor.

```sh
bin/fakevendor -listen 127.0.0.1:9901 -cache auto -cache-block 64 -cache-min 256 -cache-ttl 2s
bin/fakevendor -listen 127.0.0.1:9902 -cache breakpoints -cache-min 256 -cache-ttl 1s -cache-long-ttl 10s
```

| Flag | Default | Meaning |
| -- | -- | -- |
| `-cache` | off | `auto` or `breakpoints`. Without it the cache is off, and any of the six flags below stops the fake with an error |
| `-cache-block` | `128` | `auto` mode: the tokens in one cached block, at most 2147483647 |
| `-cache-min` | `1024` | the shortest prefix, in tokens, the cache writes or reads |
| `-cache-ttl` | `5m` | an entry's life, renewed by each read; in `breakpoints` mode, that of a block marked without `"ttl": "1h"` |
| `-cache-long-ttl` | `1h` | `breakpoints` mode: the life of a block marked `"ttl": "1h"` |
| `-replicas` | `1` | the replicas, each with its own cache, at most 1024 |
| `-affinity` | `sticky` | how a call picks its replica: `sticky` or `random`, see below |

In Go, `Vendor.SetCache(fakevendor.CacheConfig{Mode, BlockTokens, MinTokens, TTL, LongTTL, Replicas, Affinity})` does the same, before the first request. A zero field takes the flag's default, and the zero config turns the cache off. It empties the cache and zeroes its totals.

**The prompt as the fake sees it.** Only answers on `/v1/chat/completions` and `/v1/messages` use the cache. The fake reads the body's `tools`, `system` and `messages` as an ordered list of blocks: each tool; the system text as one block, or one per element of a `system` array; then, for each message, one block per element of an array `content`, else one block of the whole message without its `role`, each led by the message's role. A block's bytes are its JSON with sorted keys and without its `cache_control`, so adding or moving a marker never changes them. The prompt is the blocks' bytes joined, and its tokens are its bytes divided by 4, rounded up. A prefix is keyed by the SHA-256 of the model and the prompt up to there, so two models never share one.

**`auto`** caches as OpenAI does, with no markers. It cuts the prompt into blocks of `-cache-block` tokens (4 bytes a token), whatever the prompt's own blocks. A call reads the longest run of cached blocks from the start, when that is at least `-cache-min` tokens. When the prompt has at least `-cache-min` tokens, the call writes every whole block, and counts as writes the blocks it did not read (OpenAI's usage shows only the reads).

**`breakpoints`** caches as Anthropic does, only up to the blocks a `cache_control` marks: one with `"ttl": "1h"` lives `-cache-long-ttl`, any other `-cache-ttl`. A top-level `cache_control` marks the last block. A call reads the longest cached prefix that ends at a marked block or at one of the 19 blocks before it, when that is at least `-cache-min` tokens. It writes each marked block's prefix of at least `-cache-min` tokens, and reports the tokens past the read as `cache_creation.ephemeral_5m_input_tokens` or `ephemeral_1h_input_tokens`, by the marker that reached them.

**Lifetime.** An entry lives its lifetime from its write. Each read, and each write of the same prefix while it lives, renews it. A call reads the cache as it stood when its request arrived and writes when its answer goes out, so a call that arrives while another with the same prefix is still answering misses, as on a real vendor.

**Replicas.** Each replica has its own cache. With `-replicas 1` every call goes to that one. With `sticky`, a call with a key goes to the replica its key picks (the key's FNV-1a hash modulo the replicas); the key is the body's `prompt_cache_key`, else the `x-session-affinity` header. A call without a key, and every call with `random`, goes to a replica drawn from a random source seeded with `-seed` and seeded again by `POST /_fake/reset`, so a run against a fresh fake repeats.

**Usage.** The cache fills the answer's usage: `prompt` is the prompt's tokens, `cached` the read, `cache_write` and `cache_write_long` the writes (the formats report them as in [Prompt cache in the usage](#prompt-cache-in-the-usage)), and `completion` 5. A scripted or rule `usage` wins: the cache then neither reads, writes nor counts that request. A `Vendor.UsageFor` set before `SetCache` still gives the other fields.

**`GET /_fake/cache`** answers the totals since the cache was set, or since the last `DELETE /_fake/cache` or `POST /_fake/reset`:

```sh
curl 127.0.0.1:9901/_fake/cache
```

```json
{"mode": "auto", "replicas": 1, "requests": 2, "prompt_tokens": 1172, "read_tokens": 448, "write_tokens": 704, "write_long_tokens": 0, "read_share": 0.3822525597269625}
```

`requests` counts the answers whose usage the cache gave. The token counts are exactly what those answers reported, and `read_share` is `read_tokens / prompt_tokens`, 0 with no tokens. With the cache off it answers `"mode": "off"` and zeros. `DELETE /_fake/cache` empties the cache, zeroes the totals and answers the zeroed totals; `POST /_fake/reset` does the same and seeds the replica draw again. In Go: `Vendor.CacheStats()` and `Vendor.ClearCache()`.

**What it does not model.** One cache per replica, with no spreading of a busy prefix to other replicas when one overflows, and no size limit. The 20-block lookback counts every block, marked or not. Tokens are bytes divided by 4, not a real tokenizer. A call that answers out of order (it arrived before another but answers after it) reads the cache as the other calls left it, so it can miss an entry another call rewrote meanwhile. Every 1,000 requests the fake drops the entries that have expired. The totals count every answer whose usage the cache gave, even one that never carried it to the client: an OpenAI stream without `stream_options.include_usage`, or one that `break_after` cut short.

## Batches

The fake runs vendor batches the way a vendor's batch API does, so a test of bobr's batch scheduler makes no paid call. Each vendor keeps its own batch state: the scripts queued for the next batches, every batch it received and the files it holds. OpenAI's file and batch endpoints and Anthropic's message batch endpoints are below; both formats share the same state and scripts.

A batch runs on the wall clock. Each batch takes the oldest queued script when it is created; with none queued it ends at once, every row answered, so its first status read finds it ended. Each answered row gets the fake's own answer for the row's `url` and `body`, as if it had been sent alone: a chat row the chat answer, an embeddings row the embeddings answer, a model `PUT /_fake/missing` names its 404, and a url the fake does not serve a 404. A row's usage is the vendor's (`Vendor.UsageFor`, the [prompt cache](#prompt-cache)); scripted replies and rules do not answer rows.

| Route | Body | Does |
| -- | -- | -- |
| `POST /_fake/batch` | one script | queues the script for the next batch created; answers `{"queued": <scripts queued>}` |
| `GET /_fake/batch` | none | answers `{"batches": [<record>, ...]}`, oldest first |

`POST /_fake/reset` empties the scripts, the batches and the files. Any other method on `/_fake/batch` answers 405. In Go, `Vendor.ScriptBatch(fakevendor.BatchScript{...})` and `Vendor.Batches()` do the same.

A script has six fields, each optional:

| Field | Meaning |
| -- | -- |
| `delay_s` | seconds from the create until the batch ends; `0` ends it at once |
| `expire` | this many rows, the last in file order, end expired and unanswered, and the batch ends `expired` |
| `fail` | `create_500`: the create answers 500 and makes no batch. `failed`: the batch is failed from the start, with no results |
| `hang` | `true`: the batch never ends on its own; only a cancel ends it |
| `cancel_delay_s` | seconds from a cancel until the batch is canceled; until then it is canceling |
| `finish_on_cancel` | when the batch is canceled, this many rows, the first in file order, end answered (billed); the rest are canceled |

A cancel that reaches a batch after it ended only counts. A script with another `fail`, or a number below 0 or above 2592000 (30 days), answers 400.

A record lists one batch as the fake received it: `id`, `format` (`openai` or `anthropic`), `endpoint`, `completion_window` and `metadata` (OpenAI's only), `rows`, `custom_ids`, `urls` and `bodies` (each row's, in the order received), `status` (its state now: `running`, `canceling`, `ended`, `canceled`, `expired` or `failed`), `cancels` (cancel requests received), `deleted_files` (the ids of its files deleted) and `created_at`.

```sh
curl -X POST 127.0.0.1:9901/_fake/batch -d '{"delay_s": 2, "expire": 1}'
curl 127.0.0.1:9901/_fake/batch
```

**OpenAI's endpoints.** Each checks the key, is recorded and answers in OpenAI's shapes, under the base URL `/v1`:

| Path | Answer |
| -- | -- |
| `POST /v1/files` | multipart with `purpose` (must be `batch`, else 400) and `file`; stores the file and answers `{id: "file-<n>", object: "file", bytes, created_at, filename, purpose}` |
| `GET /v1/files/{id}` | the file object, or 404 |
| `GET /v1/files/{id}/content` | the file's bytes, as `application/jsonl`; an output or error file is built from its batch's rows |
| `DELETE /v1/files/{id}` | `{id, object: "file", deleted: true}`, and the id is added to its batch's `deleted_files`; 404 when unknown |
| `POST /v1/batches` | `{input_file_id, endpoint, completion_window, metadata}`. Every line of the input file must have its own `custom_id`, `method` `POST`, a `body` and the batch's `endpoint` as its `url`, else 400. Makes a batch `batch_<n>` with the next script and answers its object, `validating` |
| `GET /v1/batches` | `limit` (1 to 100, default 20) and `after` (a batch id); newest first; `{object: "list", data, first_id, last_id, has_more}` |
| `GET /v1/batches/{id}` | the batch object, or 404 |
| `POST /v1/batches/{id}/cancel` | counts the cancel; the batch object |

The batch object has `id`, `object` `batch`, `endpoint`, `input_file_id`, `completion_window`, `status` (`in_progress` while it runs, `cancelling`, `completed` when it ended, `cancelled`, `expired`, `failed`), `output_file_id`, `error_file_id`, `request_counts` (`total`, `completed`, `failed`), `metadata`, `created_at` and `errors` (`{"data": [{"code": "server_error", "message": "the fake batch failed"}]}` when it failed). Once the batch ended, expired or was canceled, the output file holds a line for each row answered 200 and the error file one for each other row; each id is null while its file would be empty. An answered line is `{"id": "batch_req_<n>", "custom_id", "response": {"status_code", "request_id", "body"}, "error": null}`; an expired or canceled row's line is `{"id", "custom_id", "response": null, "error": {"code": "batch_expired" | "batch_cancelled", "message"}}`.

**Anthropic's endpoints.** Each checks the key, is recorded and answers in Anthropic's shapes, errors included:

| Path | Answer |
| -- | -- |
| `POST /v1/messages/batches` | `{"requests": [{"custom_id", "params"}]}`: 1 to 100,000 requests, each `custom_id` 1 to 64 of `a-z`, `A-Z`, `0-9`, `_` and `-` and used once, each `params` a Messages API body, else 400. Makes a batch `msgbatch_fake_<n>` with the next script and answers its object, `in_progress`. A script's `create_500` answers 500 |
| `GET /v1/messages/batches` | `limit` (1 to 100, default 20) and `after_id` (a batch id); newest first; `{data, has_more, first_id, last_id}` |
| `GET /v1/messages/batches/{id}` | the batch object, or 404 |
| `POST /v1/messages/batches/{id}/cancel` | counts the cancel; the batch object |
| `GET /v1/messages/batches/{id}/results` | once the batch has ended, one JSONL line per row, `{"custom_id", "result"}`, in reverse request order, so a reader that assumes request order fails; 400 while it is still processing |
| `DELETE /v1/messages/batches/{id}` | once the batch has ended, `{id, type: "message_batch_deleted"}`, and the batch's own id is added to its record's `deleted_files` (a message batch has no files); after that the batch answers 404 and is left out of the list. 400 before it has ended |

The batch object has `id`, `type` `message_batch`, `processing_status` (`in_progress`, `canceling`, or `ended`, which a batch that expired, failed or was canceled is too), `request_counts` (`processing`, `succeeded`, `errored`, `canceled`, `expired`), `created_at`, `expires_at` (24 hours after the create), `ended_at`, `cancel_initiated_at`, `archived_at` (always null) and `results_url`, null until the batch has ended. A row's `result` is `{"type": "succeeded", "message": <the messages answer>}`, `{"type": "errored", "error": <the error answer>}`, `{"type": "expired"}` or `{"type": "canceled"}`. A batch whose script says `failed` has every row errored with an `api_error`. In the record, each row's `url` is `/v1/messages`.

**Queued replies.** The file and batch endpoints are vendor paths: each takes the next queued reply for its path, else the first [rule](#rules) it matches, as chat does. While a test runs batches, queue each reply with a `path`, so a reply meant for a chat call is not taken by a batch request; a reply with a `body` or a status other than 200 answers a batch endpoint in its place.

## Adding vendor emulation (contributors)

A workstream adds what it emulates as a new file in `internal/fakevendor`, without editing the router or the control code. Each vendor gets its own `http.ServeMux`, built by `New` from what the files register in `init()`.

- **Pattern routes.** `addFormat(pattern, format{answer: ..., fail: ...})` serves a `net/http` pattern such as `GET /v1/batches/{id}`. A request there is recorded, its key checked, and it takes the next queued reply or rule; `answer` builds a 200, `fail` writes the format's error shape for any other status. In `answer`, `req.in.PathValue("id")` reads a wildcard and `req.v` is the vendor, for state a feature keeps per vendor. `Request.Pattern` holds the matched pattern (`""` for an unknown path). Set `missing` to check `PUT /_fake/missing`, `openAI` for the rate-limit headers, and `promptOnly` when the answer reports prompt tokens only.
- **Per-format key check.** By default a format accepts an accepted key bare in any header or as `Authorization: Bearer <key>`. A vendor that sends its key another way sets `carries func(r *http.Request, key string) bool` on its format; the fake calls it for each accepted key. Two helpers in `keys.go` cover the common ways: `tokenAuth("Token")` accepts `Authorization: Token <key>` (the scheme in any case), and `queryKey("key")` accepts the key in the `key` query parameter or bare in any header, as `x-goog-api-key` sends it. For example `addFormat("POST /v1/listen", format{answer: ..., fail: ..., carries: tokenAuth("Token")})`.
- **Named controls.** `addControl(name, func(v *Vendor, w http.ResponseWriter, r *http.Request))` serves `/_fake/<name>` and everything under it, on every vendor, with no key and no recording. Use it for a feature's own controls, such as a batch's state.
- **Reset.** `POST /_fake/reset` (and `Vendor.Reset`) clears the built-in state, then calls each func in `Vendor.OnReset`. A feature that keeps state per vendor appends one, before the first request or while it holds the vendor's lock.
- **Close.** `Vendor.Close` stops the server, then calls each func in `onClose` with the vendor. A feature that keeps state per vendor in a package map appends one in `init()` that drops the vendor's entry, as `cache.go` does.
- **Command flags.** `addFlags(func(fs *flag.FlagSet) func(v *Vendor) error)`, called in `init()`, defines a feature's flags on the command's flag set and returns the func that applies their parsed values to the vendor (nil when there is nothing to apply). The command calls `DefineFlags(fs)` before it parses its flags and the func it returns once the vendor is made, before it prints its URL; the features' funcs run in the order they were added, and the first error stops the command. `keys.go` (`-keys`) and `rules.go` (`-rules`, `-seed`) are examples.
- **Usage of a built answer.** `Vendor.UsageFor func(Request) *Usage`, when set, gives the usage of a built answer whose reply has none; returning nil means the default 12 and 5. A scripted or rule's `usage` wins over it. A fake prompt cache fills `Usage.Cached`, `Usage.CacheWrite` and `Usage.CacheWriteLong` through it; the formats report them as [above](#prompt-cache-in-the-usage).

A Go test can do everything the routes do: `Script`, `SetDefault`, `SetRules`, `Requests`, `Strays`, `SetModels`, `SetMissing`, `SetCache`, `CacheStats`, `ClearCache`, `Reset` and the `Vendor` fields `Key`, `Keys`, `Seed`, `MaxInFlight`, `RateLimit`, `UsageFor` and `OnReset`.
