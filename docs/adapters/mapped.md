---
test: none
---

# mapped vendors

A `mapped` vendor is a vendor described as data: for each type it serves, a few CEL expressions turn bobr's canonical request into the vendor's JSON and the vendor's answer back into bobr's. This page is for anyone who wants to add a vendor with a plain JSON API that no built-in adapter speaks, without forking bobr or running a server of their own. It walks through one invented vendor, judge-x, from the spec to a priced call.

## The example

judge-x scores texts against named checks. It takes `POST /score` and bills in credits:

```yaml
kind: vendor
name: judge-x
spec:
  adapter: mapped
  base_url: https://api.judge-x.example
  key_ref: judge-x
  key_header: X-Judge-Key
  mapping:
    evaluation:
      method: POST
      path: /score
      request: >-
        {"subjects": req.items.map(i, {"ref": i.id, "text": i.text}),
         "checks": req.questions.map(q, {"name": q.id, "ask": q.instructions})}
      response: >-
        {"verdicts": req.items.map(i, {"item": i.id, "answers":
          resp.body.results.filter(r, r.ref == i.id).map(r,
            {"question": r.name, "kind": "boolean", "boolean": r.p >= 0.5, "probability": r.p})})}
      usage: >-
        {"units": double(resp.body.billing.credits), "unit_kind": "vendor_unit"}
  samples:
    - type: evaluation
      request: {"items": [{"id": "a", "text": "hello"}], "questions": [{"id": "q1", "kind": "boolean", "instructions": "Is it a greeting?"}]}
      status: 200
      response: {"results": [{"ref": "a", "name": "q1", "p": 0.8}], "billing": {"credits": 1}}
```

`key_ref` names the secret that holds the key, which `bobr vendor key set judge-x` stores. A vendor written with `bobr apply` needs it: without `key_ref` bobr sends no key. `key_header` sends the key bare in `X-Judge-Key`; without it, a `mapped` vendor sends `Authorization: Bearer <key>`.

## The parts

`mapping` holds one entry per type, keyed by the type's name. Each entry has:

| Field | Required | What it is |
| -- | -- | -- |
| `method` | no | `GET`, `POST` or `PUT`; empty means `POST` |
| `path` | yes | appended to `base_url`. It starts with `/` and holds no `?` or `#`. Its only placeholders are `{model}`, the vendor's model id path-escaped as one segment (a `/` is sent as `%2F`), and `{model_path}`, the model id as path segments (each part path-escaped, the slashes kept, so `org/model` stays two segments). A model id with an empty, `.` or `..` part is `bad_request` before any request |
| `request` | yes | a CEL expression that builds the vendor's JSON body. It must give a JSON object |
| `response` | yes | a CEL expression that builds bobr's canonical answer from a 2xx answer |
| `usage` | no | a CEL expression that builds the usage. Without it, the usage is the `usage` field of what `response` gave |
| `error` | no | a CEL expression that names the error kind of a non-2xx answer, as a string. `""` or no `error` uses the table below |
| `refuse` | no | a CEL expression run on a 2xx answer, after `usage`. A non-empty string makes the attempt a refusal, kind `refused`, with that message (at most 200 bytes); the attempt keeps its usage, so it is billed as the vendor billed. `""` means the answer stands. A mapping with `refuse` needs `usage`: a refused answer runs no `response` to take the usage from, so without it the attempt would cost nothing |

The vendor's static `query` and `headers` go on every request, and the key goes last, so a header cannot replace it.

The body `request` builds is also what a route entry's [`max_input_tokens`](../concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input) measures for an evaluation: bobr builds it before routing, sends nothing, and estimates its tokens. A field of the request the mapping leaves out counts nothing at that entry.

**The variables.**

- `req` is the canonical request as JSON: the body the caller sent to bobr's route, as a map. Numbers are doubles. For transcription, the media is `req.url`: its URL, which bobr never fetches, or a data URI of its bytes. `req.multichannel` is `true` on a call that asks for one transcript per audio channel, and absent otherwise, so read it as `has(req.multichannel) && req.multichannel`. A transcription mapping whose `request` does not name `req.multichannel` cannot split channels: bobr answers such a call `unavailable` before any call, and the route tries its next vendor. Its `response` then gives `channels` (each `{"channel", "text", "language", "words"}`) and each segment's `channel`, numbered from 0; channels on a call that did not ask for them are `bad_output`. For image, an edit's reference images are `req.images` (`[{"url": ...}]`, each an http(s) URL or a data URI, never fetched) and its mask `req.mask` (`{"url": ...}`). A generation has neither key, so a mapping that serves both guards them: `has(req.images) ? req.images.map(i, i.url) : []`. A mapping whose `request` does not name `req.images` answers an edit `unavailable`, and one that does not name `req.mask` answers an edit with a mask `unavailable`, before any call. An image call's aspect ratio, resolution and animated GIF frames are `req.aspect_ratio` (`"W:H"`), `req.resolution` (such as `"1k"`), `req.frame_count` and `req.frame_duration_ms`, each absent when the caller did not set it. The same rule holds for them, and for `req.output_format` on a call that asks for a GIF: a mapping whose `request` does not name one answers a call that sets it `unavailable`, before any call, so the route tries its next vendor and the field is never dropped. Its optional output fields are `req.output_compression` (a number), `req.moderation`, `req.style` and `req.user`, each absent when the caller did not set it; a mapping reads those it can send, and a call is served without the others ([Image output options](types.md#image-output-options)).
- `resp` is the vendor's answer: `resp.status` (an int), `resp.headers` (by lower-case name, the first value of each) and `resp.body` (the JSON value, or the text when the body is not JSON).
- `model` is the vendor's model id, a string. It is `""` when a sample runs.

**What `response` and `usage` give.** `response` gives the canonical answer of its type, decoded strictly: a field the type does not have fails the answer. The shapes are those of [api/openapi.yaml](../../api/openapi.yaml):

| Type | `response` gives | Then bobr checks |
| -- | -- | -- |
| `chat` | `{"id", "vendor_model", "content": [{"type": "text", "text"}], "tool_calls", "finish_reason"}` | a text or a tool call (`empty_output`); `finish_reason` is `stop` (the default), `length`, `tool_calls` or `content_filter`; each tool call's `arguments` is a JSON object, or a string that holds one. A part's `raw` is dropped, so a vendor's own block never reaches the caller |
| `embedding` | `{"vectors": [[...], ...]}` | one vector per input, all of one length above 0 |
| `rerank` | `{"results": [{"index", "score"}, ...]}` | each index points into the documents, none twice |
| `evaluation` | `{"verdicts": [{"item", "answers": [...]}]}` | every check of [Evaluation](types.md#evaluation) |
| `ocr` | `{"model", "pages": [{"index", "markdown", "images", "dimensions"}]}` | at least one page (`empty_output`) |
| `image` | `{"created", "images": [{"b64_json", "revised_prompt"}]}` | at least one image, each with base64 in `b64_json` |
| `transcription` | `{"text", "language", "duration", "segments", "words", "channels"}` | a `duration` of 0 or more; empty text is valid |

`usage` gives bobr's usage: `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_write_long_tokens`, `reasoning_tokens`, the four modality counts, `units`, `unit_kind`, `vendor_cost_usd`, `raw` and `facts` (see [Units and prices](types.md#units-and-prices)). No count may be negative. bobr runs `usage` first, then `refuse`, then `response`, so an answer that is refused or fails later still keeps what the vendor billed.

**Errors.** With no `error` expression, or when it gives `""`, a non-2xx status maps by this table:

| Status | Kind |
| -- | -- |
| 429 | `rate_limit` |
| 408 and 504 | `timeout` |
| other 5xx | `server_error` |
| 401 and 403 | `auth` |
| 404 | `unavailable` |
| other 4xx | `bad_request` |

504 is `timeout`, not `server_error`, because a gateway timeout says nothing about the vendor's own work: it may still have done it. An image call stops on `timeout` by default rather than run on the next vendor and bill twice. An `error` expression may name `rate_limit`, `server_error`, `timeout`, `empty_output`, `bad_output`, `billing`, `refused`, `auth`, `bad_request`, `context_length` or `unavailable`; bobr's own kinds are never taken from a vendor.

## The write-time check

bobr checks a `mapped` vendor every time it is written:

- every expression compiles and type-checks (`request`, `response` and `usage` give a map, `error` and `refuse` a string);
- every sample runs through its mapping and then through the type's own check, with no vendor call. A 2xx sample whose `refuse` gives a non-empty string passes as `refused`, and runs no `response` or type check;
- each mapped type has at least one sample (at most 32 samples, each request and response at most 64 KiB);
- a type with a `refuse` has at least one 2xx sample it does not refuse, so `response` is checked on an answer that stands. Without one, a `refuse` that fires on every answer would hide a broken `response`, and refuse every call while each is still billed.

A mapping that fails is refused, with the expression and the sample named. Here `response` reads `resp.body.result` in place of `resp.body.results`:

```text
error: invalid: vendor judge-x: invalid vendor spec: mapping.evaluation.response: sample 1: no such key: result
```

The write changes nothing, and the CLI exits 5.

## The bounds

- **No network, file or clock functions.** Expressions get CEL's standard library, its string functions and its two-variable comprehensions `transformList`, `transformMap` and `transformMapEntry`, nothing else. `transformMapEntry` builds a map whose keys are computed: `[["a", 1]].transformMapEntry(i, kv, {kv[0]: kv[1]})` gives `{"a": 1}`.
- **A cost limit** of 1,000,000 per evaluation of an expression. An expression that goes over it fails.
- **Programs are cached** by a hash of the mapping, so a changed mapping never runs an old program, and a passed check is not run again on every snapshot load.
- **A mapped vendor is untrusted.** Its answers are capped at 32 MiB, decoded strictly and checked like any vendor's.

## What mapped serves

`mapped` serves JSON in and JSON out: chat (not streamed), embedding, rerank, evaluation, OCR, image (base64 out) and transcription (the audio by URL or data URI). Binary bodies and streams, such as speech audio or a streamed chat, need a [wire](wire.md) vendor or a [built-in adapter](built-in.md). Its auth mode is `header`.

## Privacy request claims

A mapped vendor or route entry can claim zero retention or no training `request`: only for requests that carry certain fields. On a call that needs that property, bobr adds the claim's `request.headers` to the vendor request, and its `request.body` fields at the top level of the object the request mapping builds, for every type the vendor maps. A field the mapping already writes must hold the same JSON value as the claim. When it holds another value, the attempt fails with kind `privacy` before anything is sent, so its row has status `refused`, and the route moves on to its next vendor, the default action for that kind:

```text
bobr: mapping.evaluation.request writes zdr, which a privacy claim sets to another value: the call was not sent
```

The key header is set last, so a claim header never replaces it. See [Tenancy](../tenancy.md) for the claims themselves.

## A native image API: DeepInfra

DeepInfra's own inference API takes `POST /v1/inference/<model id>` with the model id's slash kept (`black-forest-labs/FLUX-2-dev`), and a JSON body of `prompt`, `width`, `height` and, for an edit, the reference images as numbered fields `input_image_1`, `input_image_2` and on, each a data URI or a URL. It answers `{"images": [...], "nsfw_content_detected": [...], "inference_status": {"status", "cost"}}`, each image a data URI and `cost` in US dollars. The mapping below puts the model in the path with `{model_path}`, so a route's `vendor_model` is DeepInfra's id with its slash. It reads `size` (`WxH`; 1024 by 1024 when absent or not `WxH`, such as the `auto` OpenAI clients may send) into `width` and `height`, and builds the numbered fields from `req.images` with `transformList` and `transformMapEntry`, so both generations and edits reach it. It keeps each image's base64 and leaves out one the vendor answers by URL, as a mapped image answer is base64 only; with none left the answer is `empty_output`. Its `usage` gives the vendor's cost as `vendor_cost_usd`, so the attempt costs what DeepInfra billed (cost source `vendor_reported`): FLUX bills by pixels, so a flat price per image would bill larger sizes wrong. An answer flagged as unsafe (an `nsfw_content_detected` entry true, or status `moderated`) comes back 200 and is still billed, so `refuse` makes it kind `refused` after `usage` has kept the cost. A 402 means the account is out of balance, which `error` names `billing`; every other status follows the standard table. The numbered fields fit FLUX-2 dev and klein and FLUX-1, which take at most 4 references: a fifth goes out as `input_image_5` and the vendor's 4xx answer is `bad_request`, so nothing is dropped. Model families with other field names (FLUX-2 max and pro, with `input_image` then `input_image_2` to `input_image_8`, Seedream, Wan) need their own mapping or a branch on `model`. For DeepInfra's OpenAI-compatible API, use the `deepinfra` [preset](dialects-and-presets.md#presets) instead.

```yaml
kind: vendor
name: deepinfra-native
spec:
  adapter: mapped
  base_url: https://api.deepinfra.com
  key_ref: deepinfra
  mapping:
    image:
      method: POST
      path: /v1/inference/{model_path}
      request: |-
        ([["prompt", req.prompt],
          ["width", has(req.size) && req.size.matches("^[0-9]+x[0-9]+$") ? int(req.size.split("x")[0]) : 1024],
          ["height", has(req.size) && req.size.matches("^[0-9]+x[0-9]+$") ? int(req.size.split("x")[1]) : 1024]]
         + (has(req.images) ? req.images.transformList(i, im, ["input_image_" + string(i + 1), im.url]) : []))
        .transformMapEntry(i, kv, {kv[0]: kv[1]})
      response: |-
        {"images": resp.body.images.filter(i, !i.startsWith("http")).map(i,
          {"b64_json": i.startsWith("data:") ? i.substring(i.indexOf(",") + 1) : i})}
      usage: |-
        has(resp.body.inference_status) && has(resp.body.inference_status.cost)
         ? {"units": double(size(resp.body.images)), "unit_kind": "image", "vendor_cost_usd": double(resp.body.inference_status.cost)}
         : {"units": double(size(resp.body.images)), "unit_kind": "image"}
      refuse: |-
        (has(resp.body.nsfw_content_detected) && resp.body.nsfw_content_detected.exists(f, f == true))
         || (has(resp.body.inference_status) && has(resp.body.inference_status.status) && resp.body.inference_status.status == "moderated")
         ? "the vendor flagged the image as unsafe" : ""
      error: 'resp.status == 402 ? "billing" : ""'
  samples:
    - type: image
      request: {"prompt": "a red cube", "size": "1024x768", "images": [{"url": "data:image/png;base64,aGk="}]}
      status: 200
      response: {"images": ["data:image/png;base64,aGk="], "nsfw_content_detected": [false], "inference_status": {"status": "succeeded", "cost": 0.0179}}
    - type: image
      request: {"prompt": "a red cube"}
      status: 200
      response: {"images": ["data:image/png;base64,aGk="], "nsfw_content_detected": [true], "inference_status": {"status": "succeeded", "cost": 0.0179}}
    - type: image
      request: {"prompt": "a red cube"}
      status: 402
      response: {"detail": {"error": "insufficient balance"}}
```

Its tests run the spec in `internal/adapter/mapped/testdata/deepinfra_native.json`.

## Walkthrough

These steps run judge-x against the fake vendor, which answers `POST /score` as judge-x would: `p` 0.8 for every pair and one credit per pair. Start it with an invented key:

```sh
bin/fakevendor -listen 127.0.0.1:9901 -key k-j
```

In `judge-x.yaml`, set `base_url: http://127.0.0.1:9901`. Then:

**1. Apply the vendor.**

```sh
bobr apply judge-x.yaml --note "add the judge-x scoring vendor"
```

```text
created vendor judge-x (change 2)
  adapter: (none) -> "mapped"
  base_url: (none) -> "http://127.0.0.1:9901"
  key_header: (none) -> "X-Judge-Key"
  key_ref: (none) -> "judge-x"
  mapping.evaluation.method: (none) -> "POST"
  mapping.evaluation.path: (none) -> "/score"
  ...
```

**2. Store the key.** `--value -` reads it from standard input, so it stays out of shell history and the process list. `bobr vendor key set` is CLI-only: a key never passes through an MCP transcript.

```sh
printf k-j | bobr vendor key set judge-x --value - --note "the judge-x key"
```

```text
key stored
```

With a real key, pipe it from where you keep it (`printf '%s' "$JUDGE_X_KEY"`) or type it and press Ctrl-D.

**3. Test the samples.** `bobr vendor test` runs the stored samples through the mappings and calls no vendor:

```sh
bobr vendor test judge-x --type evaluation
```

```text
sample 1 (evaluation): passed
  request: {"checks":[{"ask":"Is it a greeting?","name":"q1"}],"subjects":[{"ref":"a","text":"hello"}]}
  answer: {"verdicts":[{"item":"a","answers":[{"question":"q1","kind":"boolean","boolean":true,"probability":0.8}]}],"usage":{"input_tokens":0,"cache_read_tokens":0,"cache_write_tokens":0,"cache_write_long_tokens":0,"reasoning_tokens":0,"output_tokens":0,"units":1,"unit_kind":"vendor_unit"}}
1 of 1 samples passed
```

With `--json` it prints `{"vendor": "judge-x", "passed": true, "samples": [...]}`, each sample with its `index`, `type`, `passed`, mapped `request`, canonical `answer` and `usage`; a sample with a non-2xx `status` gives the `error_kind` bobr would answer, and a failed one its `error`, with an `answer` only when `response` built one that decoded. It exits 0 when every sample passes and 7 when one fails. Each sample passes or fails inside bobr, so it exits 8 only on an answer the CLI cannot read, one with no `passed`. An error from bobr keeps the CLI's codes 3 to 6: a vendor that is not `mapped`, or a type with no mapping, is exit 5.

**4. Add a model, its price and an operation.**

```sh
bobr model add judge-1 --tier judge-x --type evaluation --note "a judge model on judge-x"
bobr price set judge-1 --per-unit 0.01 --unit-kind vendor_unit --unit-name credits --note "judge-x bills credits"
bobr group add leads --note "the leads group"
bobr op add lead.fit --group leads --type evaluation --model judge-1 --note "score leads with judge-x"
```

**5. Call it.**

```sh
curl -s -i "$BOBR_URL/v1/evaluations" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: lead.fit' -H 'Content-Type: application/json' \
  -d '{"items": [{"id": "lead-1", "text": "Acme, 40 people, hiring a data engineer"}, {"id": "lead-2", "text": "Solo bakery"}],
       "questions": [{"id": "fit", "kind": "boolean", "instructions": "Is this a fit for a data tool?"}]}'
```

```text
HTTP/1.1 200 OK
X-Bobr-Call-Id: 01a21713-5ed8-7dfc-8555-02e8f52be251
X-Bobr-Cost: 0.02
X-Bobr-Model: judge-1
X-Bobr-Vendor: judge-x
...
{"id":"01a21713-5ed8-7dfc-8555-02e8f52be251","verdicts":[{"item":"lead-1","answers":[{"question":"fit","kind":"boolean","boolean":true,"probability":0.8}]},{"item":"lead-2","answers":[{"question":"fit","kind":"boolean","boolean":true,"probability":0.8}]}],"usage":{...,"units":2,"unit_kind":"vendor_unit"}}
```

Two pairs bill two credits at 0.01 each. `bobr calls verdicts 01a21713-5ed8-7dfc-8555-02e8f52be251` shows the two verdict rows.

## In the app

On the Vendors screen and on the vendor's own page, a `mapped` vendor has **Mapping** in its More menu. It opens the vendor's call types and samples in a form: each call type's method, path and its request, response, usage, error and refuse expressions, and each sample's status, response headers, and request and answer bodies as JSON. **Add a call type** and **Add a sample** add them. **Run samples** runs every sample on the server against the form as it is, unsaved, and shows each sample's request to the vendor, bobr's answer and usage. No vendor is called. **Review changes** says what changes, and the note is optional. New vendor with the `mapped` adapter draws the same call types and samples. See [docs/web.md](../web.md) for the app's screens.

## Next

- [wire vendors](wire.md): when the vendor needs a binary body or a stream.
- [Model types](types.md): the requests and answers the mappings build.
