---
test: none
---

# Model types

This page is the reference for the model types beyond chat, embeddings and rerank: evaluation, transcription, speech, OCR, image and realtime. Read it when you call one of them, price one, or need to know what bobr keeps of a call. Each type has its own route. [api/openapi.yaml](../../api/openapi.yaml) holds every field and status; where this page is shorter, the file wins.

## The routes

| Type | Route | Request and answer | Errors | Unit kind | Where the count comes from |
| -- | -- | -- | -- | -- | -- |
| `evaluation` | `POST /v1/evaluations` | bobr's own (`EvaluationCallRequest`) | bobr's admin format | the vendor's | what the vendor reports; through a [bridge](#bridges), the chat tokens |
| `transcription` | `POST /v1/audio/transcriptions` | OpenAI's (a multipart form with `file`), or bobr's JSON with `url` or `data` | `openai` | `second` | the seconds the vendor reports |
| `speech` | `POST /v1/audio/speech` | OpenAI's; the answer is the audio bytes | `openai` | `character` | the characters the vendor reports, else the characters of `input` as bobr counts them |
| `ocr` | `POST /v1/ocr` | Mistral's OCR format | `openai` | `page` | the pages the vendor counts |
| `image` | `POST /v1/images/generations` | OpenAI's | `openai` | `image` | the images the vendor answers |
| `image` | `POST /v1/images/edits` | OpenAI's JSON edit body (reference images as `image_url`); the answer is the generation's | `openai` | `image` | the images the vendor answers |
| `realtime` | `GET /v1/realtime/{kind}` | a websocket in the vendor's own protocol; see [Realtime sockets](../realtime.md) | bobr's admin format, before the upgrade | `second` or `character` | what the vendor reports on the socket, else what bobr counts |

The `openai` error format is `{"error": {"message", "type", "param", "code"}}`, so OpenAI's own clients read it. bobr's admin format is `{"error": {"code", "message"}}`, with `kind` when a vendor failed.

Each example below names an invented operation. `$BOBR_URL` is your bobr and `$BOBR_KEY` a key that may call.

**Evaluation.** One verdict per item and question:

```sh
curl -s "$BOBR_URL/v1/evaluations" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: lead.fit' -H 'Content-Type: application/json' \
  -d '{"items": [{"id": "lead-1", "text": "Acme, 40 people, hiring a data engineer"}],
       "questions": [{"id": "fit", "kind": "boolean", "instructions": "Is this a fit for a data tool?"}]}'
```

```json
{"id": "01a21713-5ed8-7dfc-8555-02e8f52be251",
 "verdicts": [{"item": "lead-1", "answers": [{"question": "fit", "kind": "boolean", "boolean": true, "probability": 0.8}]}],
 "usage": {"input_tokens": 0, "cache_read_tokens": 0, "cache_write_tokens": 0, "cache_write_long_tokens": 0,
           "reasoning_tokens": 0, "output_tokens": 0, "units": 1, "unit_kind": "vendor_unit"}}
```

**Transcription.** A file by multipart, or JSON with `url` or `data`:

```sh
curl -s "$BOBR_URL/v1/audio/transcriptions" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: call.notes' -F file=@call.wav -F response_format=json

curl -s "$BOBR_URL/v1/audio/transcriptions" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: call.notes' -H 'Content-Type: application/json' \
  -d '{"url": "https://media.example/calls/0412.wav", "response_format": "verbose_json"}'
```

`response_format` is `json` (the default, `{"text": "..."}`), `text` or `verbose_json`, which adds the language, the duration, the segments and the words. `diarize: true` asks the vendor to tell the speakers apart, and each segment then names its `speaker`.

`multichannel: true` (`-F multichannel=true` in the form) asks for one transcript per audio channel, for a recording with one speaker on each channel, such as a phone call:

```sh
curl -s "$BOBR_URL/v1/audio/transcriptions" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: call.notes' -H 'Content-Type: application/json' \
  -d '{"url": "https://media.example/calls/0412.wav", "multichannel": true, "response_format": "verbose_json"}'
```

```json
{"task": "transcribe", "language": "en", "duration": 12.5, "text": "hello\nworld.",
 "segments": [{"id": 0, "start": 0, "end": 0.5, "text": "Hello", "channel": 0},
              {"id": 1, "start": 0.6, "end": 1, "text": "world.", "channel": 1}],
 "channels": [{"channel": 0, "text": "hello", "language": "en", "words": [{"word": "Hello", "start": 0, "end": 0.5}]},
              {"channel": 1, "text": "world.", "words": [{"word": "world.", "start": 0.6, "end": 1}]}]}
```

- `channels` holds one entry per channel, in channel order, each with its text, the language the vendor detected on it and its words. The top-level `words` stay empty: each channel holds its own.
- Each segment names its `channel`, and its `speaker` too when the call also asked to diarize.
- `text` is the channels' texts joined with a newline, in channel order, so `json` and `text` answer that. `language` is the first channel's.
- Only `deepgram` serves it, and a `mapped` vendor whose transcription mapping reads `req.multichannel`. `openai`, `elevenlabs`, `wire` and any other `mapped` vendor answer `unavailable` before any call, so the route tries its next vendor.
- Deepgram bills each channel's audio, so a `deepgram` answer's units are the audio's seconds times the channels it answered: 12.5 seconds of stereo audio are 25 units. `duration` stays the audio's length.
- A `deepgram` vendor whose static `query` sets `multichannel=true` answers every call this way, since Deepgram splits and bills the channels of every call it is sent. One whose static `query` sets `multichannel=false` answers a multichannel call `unavailable` before any call: Deepgram would mix the channels.
- Deepgram reads `multichannel` and `diarize` in any case, so `multichannel=True` splits and bills every channel. bobr meters only `true` and `false`, so a `deepgram` vendor whose static `query` sets either in another form is refused when it is written. A privacy claim's body field that sets either in another form fails the attempt with kind `privacy` before any call. A caller's `multichannel` and `diarize` are booleans (`True` in a multipart form is true), and bobr sends them as `true`.

`detect_language` lists the languages the vendor picks the audio's language from, instead of one `language`: an array in JSON (`"detect_language": ["en", "es", "fr"]`), one `-F detect_language=...` per language in the form. It lists at most 16 codes of 1 to 32 bytes, and a call that also sends `language` is refused `invalid`. Deepgram's own boolean form reads the same in both: JSON's `"detect_language": true` and the form's `detect_language=true` are the one code `true`, which `deepgram` sends as Deepgram's boolean, detecting among every language it knows, and JSON's `false` and the form's lone `detect_language=false` are no list at all. So `language` with `detect_language=true` is refused too, since the call sent both.

- `deepgram` sends one `detect_language` query parameter per code, so Deepgram transcribes the audio (each channel, on a multichannel call) in the language it detected among them, and the answer's `language` (and each channel's) is that language. Its units stay the audio's seconds. A `deepgram` vendor whose static `query` sets `detect_language` sends that instead, and one whose static `query` sets `language` sends no list at all: Deepgram's detection would override that `language`, as a caller's own `language` never can.
- `openai`, `elevenlabs` and `wire` take no list: without `language` they detect among every language they know. A `mapped` vendor's mapping reads it as `req.detect_language`.

**Speech.** The answer is the whole audio, buffered, with the `Content-Type` of its format (`audio/mpeg` for the default `mp3`):

```sh
curl -s "$BOBR_URL/v1/audio/speech" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: call.voice' -H 'Content-Type: application/json' \
  -d '{"input": "Thanks for your time today.", "voice": "alloy"}' -o reply.mp3
```

`speed` (0.25 to 4) and `instructions` are OpenAI's. `voice_settings` is an object of voice settings, each key optional, at least one set: `stability`, `similarity_boost` and `style` (each a number from 0 to 1), `use_speaker_boost` (true or false) and `speed` (0.25 to 4). Another key, a wrong type or a value out of range is 400 `invalid` naming the key. bobr adds no defaults: a key you leave out is not sent. A key set to `null` counts as left out.

```sh
curl -s "$BOBR_URL/v1/audio/speech" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: call.voice' -H 'Content-Type: application/json' \
  -d '{"input": "Thanks for your time today.", "voice": "v-123", "speed": 1.1,
       "voice_settings": {"stability": 0.5, "similarity_boost": 0.75}}' -o reply.mp3
```

What each adapter sends:

| Adapter | `speed` | `voice_settings` | `instructions` |
| -- | -- | -- | -- |
| `openai` (and every host on it) | sent | `unavailable` | sent |
| `deepgram` | sent as the query parameter `speed` | `unavailable`: send `speed` | not sent |
| `elevenlabs` | sent as `voice_settings.speed`, unless `voice_settings.speed` is set, which wins | sent with exactly the keys set | not sent |
| `wire` | sent | `unavailable` (not part of the wire protocol yet) | sent |

**`speed` and `voice_settings` are never dropped.** Every adapter sends `speed`. One that cannot send `voice_settings` answers `unavailable` before any vendor call, so the route tries its next vendor; with none left, the call fails with 502 `unavailable`. `instructions` is different: `deepgram` and `elevenlabs` leave it out, and the call goes on without it. bobr does not check a vendor's own ranges (Deepgram's speed range, for one): the vendor's 400 is `bad_request`, as for any field.

**Deepgram's voices are models.** A `voice` that starts with `aura-` or `flux-` is the model sent, else the vendor model is. A model that starts with `flux-` posts to Deepgram's `/v2/speak`, any other to `/v1/speak`, with the same query, body and headers.

**OCR.** A document or an image, as a URL or a base64 data URI. It goes to the vendor as it is: bobr fetches nothing for OCR.

```sh
curl -s "$BOBR_URL/v1/ocr" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: invoice.read' -H 'Content-Type: application/json' \
  -d '{"document": {"type": "document_url", "document_url": "https://files.example/invoice-0412.pdf"}}'
```

```json
{"pages": [{"index": 0, "markdown": "# Page 1", "images": [], "dimensions": {"dpi": 200, "height": 2200, "width": 1700}}],
 "model": "ocr-1", "usage_info": {"pages_processed": 1}}
```

`pages` names 0-based page indexes to read (at most 1,000); leave it out for every page. An image is `{"type": "image_url", "image_url": "..."}`.

**Image.** An image comes back as the vendor gave it, a URL or base64. bobr never fetches an image URL.

```sh
curl -s "$BOBR_URL/v1/images/generations" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: poster.draw' -H 'Content-Type: application/json' \
  -d '{"prompt": "a red bicycle on a white wall", "n": 2, "size": "1024x1792"}'
```

`n` is 1 to 10. A body with `images` or `mask` answers 400: reference images go to the edits route.

**Aspect ratio, resolution and animated GIFs.** Both image routes take `aspect_ratio` (`W:H`, each side a whole number from 1 to 9999 with no sign, space or leading zero, such as `3:2` or `16:9`), `resolution` (a vendor's size class such as `1k` or `2K`, at most 32 bytes) and, for an animated GIF, `frame_count` (2 to 100) and `frame_duration_ms` (1 to 60000). The two frame fields need `output_format` `gif`, in any case; `output_format` `gif` alone asks for the vendor's default frames. bobr checks only these shapes and answers 400 for another. Each vendor checks its own ranges (OpenAI takes 2 to 16 frames of 20 to 2000 ms).

```sh
curl -s "$BOBR_URL/v1/images/generations" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: poster.draw' -H 'Content-Type: application/json' \
  -d '{"prompt": "a spinning bicycle wheel", "output_format": "gif", "frame_count": 9, "frame_duration_ms": 200}'
```

`openai` sends each of the four you set at the body's top level under the same name (OpenAI's GIF fields, xAI's `aspect_ratio` and `resolution`) and leaves out the ones you did not. On a vendor whose [dialect](dialects-and-presets.md#dialects) sets `image_options: provider_options`, such as an AI-SDK gateway, it sends `output_format`, `frame_count` and `frame_duration_ms` instead as `outputFormat`, `frameCount` and `frameDurationMs` under `providerOptions.<maker>`, the maker being the vendor model before its first `/`; a call that sets one of them on a model with no maker is `unavailable` before any call. On every image call, `openai` merges a `request` privacy claim's body into an object the body already holds, key by key, so a claim's own `providerOptions` and the maker's are both sent; a claim that sets one of the same fields to another value still refuses the call with kind `privacy` ([Tenancy](../tenancy.md)). `mapped` reads them as `req.aspect_ratio`, `req.resolution`, `req.frame_count` and `req.frame_duration_ms`, and answers a call that sets one `unavailable` before any call when its image mapping's `request` does not read it; the same holds for `output_format` `gif` and `req.output_format`, so a GIF ask alone is never sent as a still image's request. `wire` answers a call that sets any of them `unavailable`. So on `mapped` and `wire` a vendor that would drop one is skipped before any call, and the route goes on to its next vendor.

`openai` cannot know which fields a host takes, so it sends them as you set them. A host that refuses one is skipped: a 400 whose `error.param` is one of the four you set, or `output_format` when it is `gif`, or whose `error.code` is `unknown_parameter` or `unsupported_parameter` with that field in its message, is `unavailable`, and the route goes on to its next vendor whatever the vendor's `on` rule says: a `retry`, `next_tier` or `stop` rule for `unavailable` does not apply to a declined field. That covers a value the host refuses too, such as too many frames. The attempt's row has status `error`, kind `unavailable` and the fact `declined` naming the field, and since your request chose it, it never counts toward the vendor's circuit or toward marking the model [gone](../catalog.md#retirement-gone-and-drift). The call answers 400 `bad_request` with `x-should-retry: false`, as a single host's refusal would, only when every attempt declined the field or failed for a reason no retry changes (kind `unavailable`, such as a field its adapter cannot send as on `wire` or a model it does not serve, `privacy`, `bad_request` or `context_length`), and bobr left no vendor out for a reason a retry can change. Otherwise it answers by the last vendor's error kind as any failed call does ([Call API](../surfaces/call-api.md#errors)), a 502 (`x-should-retry: false`; the caller may send it again) for a declined field: a vendor that failed, was skipped or was left out for a reason a retry can change, such as a 5xx, an open circuit, a limit, a budget, a billing hold or the call's time running out, may serve the same request later. bobr errs toward the 5xx, and accepts that a retry of the same vendor (a 429, then a decline), a left-out vendor the route would not have reached, and a budget-held call whose time ran out after its last try all answer the 5xx. Any other 400 is `bad_request`. A host that silently ignores fields it does not know answers its default shape instead, as a success, and it is billed: bobr cannot tell. So on `openai`, route a model whose callers set these fields only to hosts that take them.

Each reason another vendor of the route did not serve the call, whether it failed, the route skipped it, or bobr left it out before the route ran, and whether the call still answers 400 `bad_request`:

| Why another vendor did not serve the call | 400 `bad_request` |
| -- | -- |
| It declined the field too | Yes |
| Kind `unavailable`: a field its adapter cannot send, or a model it does not serve | Yes |
| Kind `privacy`, or left out by the call's [privacy requirement](../tenancy.md#privacy-requirements) | Yes |
| Kind `bad_request` or `context_length` | Yes |
| Left out by the call's config: a [pick](../tenancy.md#picks), the tenant's own key where [`tenant_keys`](../tenancy.md#the-keys-mode-and-the-tenant_keys-setting) or its mode keeps the call on it, a `vendors` list in its settings, or an entry of another lane | Yes |
| A 5xx, a timeout, or any other failure kind | No |
| An open circuit, or a limit (`limited`, `rate_limit`) | No |
| A [pool](../capacity.md#spread-spill-wait) member left out as full or cooling down that the call never tried | No |
| A [billing hold](../capacity.md#holds) on its key | No |
| A [budget](../budgets.md): dropped by a hard budget, or the [switch](../budgets.md#the-cheaper-model-at-100) to a cheaper model | No |
| The call's time ran out before its try | No |
| A vendor the registry does not hold | No |

A GIF comes back as any image, in `b64_json` or `url`, and its capture descriptor has media type `image/gif`. It is billed as one image unit, or by its tokens on a token-priced model, as any other image.

**Image edits.** `POST /v1/images/edits` takes the prompt and the generation fields plus `images`, 1 to 16 reference images, and an optional `mask`, each `{"image_url": "..."}`: an `http` or `https` URL, or a base64 data URI of an `image/*` type. The body is JSON only (a multipart body answers 400) and may be as large as the media limit (`BOBR_MEDIA_MAX_BYTES`, 100 MiB by default). Each `image_url` goes to the vendor exactly as you sent it: bobr never fetches a URL, and only checks that a data URI decodes to an image. On a vendor whose [dialect](dialects-and-presets.md#dialects) sets `image_inputs: url`, such as the `xai` preset, `openai` sends each reference image as `{"url": "..."}` instead, one as `image` and several as `images`, and refuses an edit with a `mask` before sending (`unavailable`, so the route tries its next vendor). xAI takes at most 5 reference images: more is sent as you asked and comes back as xAI's own `bad_request`. The capture keeps an `input` descriptor in place of each reference image, then the mask: a data URI's media type, size and SHA-256, or a URL's host only. An edit is priced, routed and budgeted as a generation.

```sh
curl -s "$BOBR_URL/v1/images/edits" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: poster.edit' -H 'Content-Type: application/json' \
  -d '{"prompt": "put the logo on the mug", "size": "1024x1024",
       "images": [{"image_url": "https://img.example.com/mug.png"}, {"image_url": "data:image/png;base64,iVBORw0KGgo..."}]}'
```

Which adapters serve an edit: `openai` posts the JSON edit body to the vendor's `/images/edits`; `mapped` serves it only when its image mapping's `request` reads `req.images` (and `req.mask`, for an edit with a mask); every other adapter, `wire` included, answers `unavailable` before any call, so the route goes on to its next vendor and a reference image is never dropped. That refusal writes a row with status `refused`, since nothing was sent, and it never counts toward the vendor's circuit, so edits never hold up that model's generations. A route that starts with a vendor that serves edits saves the extra attempt.

### Image output options

Both image routes take OpenAI's output options: `n`, `size`, `quality`, `background`, `output_format`, `output_compression` (0 to 100, for `jpeg` and `webp`), `moderation` (such as `low` or `auto`) and `user` (your end user's id, at most 256 bytes). A generation also takes `style` (`vivid` or `natural`); OpenAI's edit body has none, so an edit ignores it. `output_compression` must be a whole number from 0 to 100, and `moderation` and `style` strings of at most 32 bytes; another value answers 400.

```sh
curl -s "$BOBR_URL/v1/images/generations" -H "Authorization: Bearer $BOBR_KEY" \
  -H 'X-Bobr-Operation: poster.draw' -H 'Content-Type: application/json' \
  -d '{"prompt": "a red bicycle on a white wall", "output_format": "jpeg", "output_compression": 80}'
```

`output_compression`, `moderation`, `style` and `user` are optional fields: each goes to the vendor where its API takes it, and where it does not, the call is served without it, as bobr served every call before it passed them on. None of them ever makes a call fail.

| Adapter | What it sends |
| -- | -- |
| `openai` | Each one you set, at the body's top level under its own name; `style` on generations only. On a vendor whose dialect sets `image_options: provider_options`, `output_compression` goes as `outputCompression`, and `moderation` and `style` under their own names, under `providerOptions.<maker>` beside `outputFormat`, while `user` stays at the top level; on a model that names no maker those three are left out. |
| `openai` with `image_api: chat` | `user`, as the chat request's `user`. Chat has no field for the other three, so they are left out. |
| `mapped` | What its image mapping's `request` reads: `req.output_compression`, `req.moderation`, `req.style` and `req.user`, each absent when you did not set it. A mapping that reads none of them sends none. |
| `wire` | None of them: they are not part of the [wire protocol](wire.md). |

`openai` cannot know which hosts and models take each one: OpenAI itself takes `style` only on its older models and `output_compression` only for `jpeg` and `webp`, and other hosts refuse a field in their own error formats. So when a host answers 400 or 422 and its body names an optional field the request holds, anywhere and in any case, as a whole word (`style` in `Argument not supported: style` or in a validator's `"loc": ["body", "style"]`, but not in `stylesheet`), `openai` sends the request once more at once without every optional field it holds: the body bobr sent before it passed them on. The call then goes on as if you had not set them. It does that once, inside the same attempt, so the attempt's row is the answer to the second request, whatever it is. A 400 or 422 that names none of them ends the call as before.

On `openai`, a `request` [privacy claim](../tenancy.md) that sets one of them wins: the claim's value is sent and yours is left out, the call is not refused for it, and a host's refusal never leaves the claim's value out. `mapped` compares a field its mapping writes with the claim's, as it does every other field: a mapping that writes `"user": req.user`, on a vendor whose claim sets another `user`, is refused with kind `privacy`, and nothing is sent.

The options change the bytes of the images, never their price. The call is billed exactly as one without them: per image (with the `size` and `quality` facts of a [unit price](#units-and-prices)) or by its tokens, whichever the price uses.

### Image models served through chat

Some hosts serve an image model only through Chat Completions with image output, such as Gemini's image models on OpenRouter or an AI-SDK gateway. On a route vendor whose [dialect](dialects-and-presets.md#dialects) sets `image_api: chat`, `openai` serves a generation or an edit there: it posts to the vendor's `/chat/completions` one user message holding the prompt, then each reference image as an `image_url` part, in order and as you sent it, with `modalities: ["image", "text"]`. `aspect_ratio` and `resolution` go to `image_config` as `aspect_ratio` and `image_size` (`image_options: top_level`, the default), or to `providerOptions.<maker>.imageConfig` as `aspectRatio` and `imageSize` (`image_options: provider_options`), each only when you set it. With `cost_field: openrouter` it also asks for `usage: {include: true}`.

Chat carries none of `mask`, `n` above 1, `size`, `quality`, `background`, `output_format`, `frame_count`, `frame_duration_ms` or `response_format` `url`: a call that sets one is `unavailable` before any call ("bobr: vendor router-a serves images through chat, which takes no size"), so the route tries its next vendor and nothing you asked for is dropped. The optional fields are the exception ([Image output options](#image-output-options)): `user` goes as chat's `user`, and `output_compression`, `moderation` and `style` are left out.

The images are every `choices[].message.images[].image_url.url` of the answer, in order. A base64 data URI labeled `image/*` whose bytes are a PNG, JPEG, WebP or GIF comes back as `b64_json`, and its capture descriptor records the type the bytes show, whatever the label names: a host may label a JPEG `image/jpg`, and a label can hide another type. An `http` or `https` URL comes back as `url`: chat lets the host pick, so you may get a `url` though you asked for `b64_json`. Any other entry, such as a data URI whose label or bytes are of another type, is skipped and counts no image unit. An answer with no image is `refused` when a choice's `finish_reason` is `content_filter`, else `empty_output`; either way its row keeps the usage, since the vendor billed it. A 2xx answer that is not a chat completion is `bad_output`, and an error answer is classified as a chat call's. The usage is one image unit per image, with the prompt and completion tokens as chat reads them, `completion_tokens_details.image_tokens` as the image output tokens, and with `cost_field: openrouter` the host's `usage.cost` as the vendor's cost. No size or quality fact is recorded. A per-image price bills the images; a token price bills the tokens.

## What every type shares

- **Headers.** The same as rerank. In: `X-Bobr-Operation`, `X-Bobr-Tenant`, `X-Bobr-Entity`, `X-Bobr-Unit`, `X-Bobr-Run`, `X-Bobr-Variant` and `traceparent`. Out: `X-Bobr-Call-Id`, `X-Bobr-Vendor`, `X-Bobr-Model`, `X-Bobr-Cost`, `X-Bobr-Fell-Back` and `X-Bobr-Trace-Id`.
- **One ledger row per attempt,** refused and failed ones included.
- **A call an adapter cannot serve as asked** (`voice_settings`, `multichannel`, a `response_format` it cannot give, an image edit, an image field such as `aspect_ratio` it does not take) is refused `unavailable` before anything is sent. It writes a row with status `refused` and error kind `unavailable`, and the route tries its next vendor. Since the vendor never saw it, it is no vendor failure: it never counts toward the vendor's circuit or toward marking the model [gone](../catalog.md#retirement-gone-and-drift), so a client that keeps sending such calls never blocks the ordinary calls on that model. The same holds for an `openai` host's 400 that names an image field you set (see [Media](#media)), though it was sent: its row has status `error` and the fact `declined`.
- **Fallback by error kind.** A route vendor's `on` map says what each kind does; with none, `bad_request`, `refused` and `canceled` stop the call and the other kinds try the next vendor. An image call stops on `timeout` too (see [Media](#media)).
- **The admit step.** Budgets and spend caps cover these calls as they cover chat.
- **No response cache** (`X-Bobr-Cache: off`) and no bobr prompt-cache markers.
- **Capture as for chat.** A call is captured exactly when a chat call of the same operation would be: the operation's `capture` setting is on and the call is not sensitive. The capture keeps the text and the parameters. Each piece of media (audio, an image, a PDF) is kept only as a descriptor: its `role` (`input` or `output`), its media type, its size and its SHA-256, or a URL's host only when bobr never held the bytes. An embedding call keeps its inputs, and of its vectors only their count and dimension. See [Capture, sensitive and zero-retention calls](../concepts/capture-and-sensitive-calls.md).
- **Sensitive and zero-retention calls** store no text and write no verdicts.
- **The native `/v1/calls` route stays chat-only.** Call these types on their own routes.

## Evaluation

An evaluation judges items against questions and answers one verdict per pair.

**The request.** Each item has an `id` and exactly one of `text`, `json` and `parts` (text and image parts). Each question has an `id`, a `kind` and `instructions`:

- `boolean`: yes or no.
- `choice`: one of 2 to 32 `options`.
- `score`: one of 2 to 32 `levels`, lowest first.

A question may add `criteria`. `context` is text every item is judged in. `allow_abstain: true` lets the vendor decline a pair. `extra` is a JSON object that goes as it is to a `wire` or `mapped` vendor. `model` picks a model, as in the rerank body.

**The limits.** 1 to 100 items, 1 to 32 questions, at most 1,000 pairs (items times questions), and ids of 1 to 128 characters with no control characters. A request over them answers 400 and calls no vendor.

**A vendor's input limit.** A route entry's `max_input_tokens` checks an evaluation before routing, at every entry that sets it, by what that entry sends: the chat request the bridge builds at a `via: chat` entry, the whole request at a `wire` entry, and the body its evaluation mapping builds at a `mapped` entry, which may leave fields out. An entry whose limit the estimate is over is left out, and the next entry answers as the call's first attempt; with none left, the call answers 400 with kind `context_length` and sends nothing. The estimate weighs what tokenizers split finely (punctuation, digits, ids, long words, accented and non-Latin letters), and on evaluation bodies in English and thirteen other languages it measured at or above five common tokenizers' count, in Finnish only just (1.02 times the largest), so keep about a quarter of headroom. A model of type `evaluation` alone takes the field. [Leave out a vendor that cannot take the input](../concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input) has the rule, the measurements and how much headroom to keep.

**The answer.** Each answer has `question` and `kind`, then the fields of its kind:

| Kind | Fields | What the probabilities mean |
| -- | -- | -- |
| `boolean` | `boolean`, `probability` | `probability` is P(true) |
| `choice` | `choice`, `probabilities`, `confidence` | `probabilities` spreads over the options; `confidence` is P(chosen) |
| `score` | `score`, `level`, `probabilities` | `score` is the expected level index (0 is the first level); `level` is the most likely level; `probabilities` spreads over the levels |

An answer may also carry `abstained: true` and a `reason`. The reason goes back to the caller and never into a verdict row.

**The checks.** bobr checks every answer before it accepts the attempt:

- every pair is answered exactly once, and each answer's kind is its question's;
- a choice is one of the options, a level one of the levels, and a score is within 0 and the number of levels minus 1;
- each probability is within 0 and 1, and a distribution sums to 1 within 0.02;
- a boolean is true exactly when its probability is 0.5 or more;
- `abstained` only when the request allows it.

An answer that fails is `bad_output`. The attempt's row keeps the usage the vendor billed, and the call moves to the next vendor. When every vendor fails this way, the call answers 502 with kind `bad_output`.

**Verdict rows.** Each answered pair of a call that is not sensitive becomes a verdict row: the ids, the kind, the value, the probability or confidence, whether it abstained, and the source of its probabilities (`vendor`, or `stated` through the bridge). A row holds no item text and no reason. Rows are on by default and kept for the project setting `verdict_days` days (30 when it is 0). A daily rollup of them is kept 400 days. Writing them never blocks or fails a call: they go through a queue of 10,000 pairs, and a full queue drops the batch.

```sh
bobr set settings project --patch '{"verdict_days": 90}' --reason "keep verdict rows 90 days"
bobr calls verdicts 01a21713-5ed8-7dfc-8555-02e8f52be251
```

```text
ITEM    QUESTION  KIND     VALUE  PROBABILITY  CONFIDENCE  ABSTAINED  SOURCE
lead-1  fit       boolean  1      0.8          -           false      vendor
lead-2  fit       boolean  1      0.8          -           false      vendor
```

**Drift.** `bobr verdicts drift --op lead.fit` shows, per question, vendor and day, how each vendor's answers moved. A day's value is the share of true for a boolean question, the mean level index for a score question, and for a choice question the total variation distance from the baseline's distribution. Each day is compared with the 14 days before it, pooled, and with the other vendors of the same question on the same day. A report reads at most 10,000 question, kind and vendor series: an operation with more answers 400, and `--question` narrows it to one question.

| Flag | Default | Rule |
| -- | -- | -- |
| `--days` | 14 | days shown, 1 to 90 |
| `--min` | 50 | answers both sides need before a flag is raised |
| `--threshold` | 0.15 | how far a value must move to be flagged; a score question's value is its level index, not scaled to 0 to 1 |

`--question` keeps one question. A row is flagged `shift` when its value moved `--threshold` or more from its baseline, `abstain` when its abstain rate rose by 0.1 or more, and `disagree` when two vendors' values on the same day differ by `--threshold` or more.

```text
DAY         QUESTION  VENDOR   N  VALUE  BASELINE  FLAGS
2026-11-26  fit       judge-x  2  1.000  -         -
```

## Bridges

A bridge serves evaluation or OCR through a chat model. Set `via: chat` on the route vendor:

```yaml
kind: model
name: judge-chat
spec:
  types: [evaluation]
  capabilities: {json_schema: true}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, via: chat}
```

The write is checked: the vendor's adapter must serve chat, the model's types must be chat, evaluation or OCR, and the model (or the route vendor's own `capabilities`) must declare `json_schema`. Otherwise the write is refused:

```text
error: invalid: model judge-chat: vendor fake-a: via chat needs json_schema in the capabilities
```

**Evaluation through chat** sends one chat request built from the template `eval/v1`, at temperature 0, and asks for JSON that follows a schema built from the questions. A model that takes no temperature, as most reasoning models, gets none: the route vendor's own `no_temperature` when set, else its capabilities say `no_temperature: true` (the route vendor's own `capabilities` when set, else the model's), which a model built from the catalog takes from models.dev's `temperature: false`. This is not only the bridges' rule: every chat adapter (openai, anthropic, gemini, bedrock, wire, mapped, and the batch lines they encode) leaves the caller's temperature out of the vendor request at such an entry. The answer goes through the same checks. Its probabilities are `stated`: the model wrote them, they were not computed from it. The call is billed by tokens at the model's chat price, and its usage carries the fact `bridge=eval/v1`.

**OCR through chat** sends one chat request built from the template `ocr/v1`, at temperature 0 unless the entry takes no temperature, as for an evaluation. A `document_url` goes as a document part and an `image_url` as an image part, each with the caller's URL or data URI unchanged. The units are the pages the model returned, kind `page`, but the call is billed by its tokens, and its usage carries the fact `bridge=ocr/v1`. A per-page price is never applied to a bridged call: on a price with no token rates it costs 0, as an `estimate`. When the model is priced per page only, give its `via: chat` route vendor a `price` with token rates.

**Which chat adapters take a document part.** `gemini` does: a data URI goes inline and an http or https URL as a file URI. `anthropic` takes a base64 PDF data URI (`data:application/pdf;base64,...`, its scheme and media type in any case) as a `document` block with a `base64` source and an https URL as one with a `url` source, which the vendor fetches itself; the file name becomes the block's `title`, and a cache hint its `cache_control`, kept however few bytes the document takes in the request, since the vendor counts every page at over a thousand tokens. `openai` takes a base64 PDF data URI only, as a `file` part (`file.file_data`, sent as `data:application/pdf;base64,<data>`, and `file.filename`: the part's file name, else `document.pdf`), and refuses a URL with `bad_request` before any request. The `openai` adapter serves every OpenAI-format host, and only a host that reads file input takes the part; another answers with its own error, whose kind its status code decides. Any other document (another media type, or another URL scheme on `anthropic`) is `bad_request` too, and `bedrock` refuses every document part. A `bad_request` stops the call, so a document URL needs every vendor on its route to take URLs: in a tier that mixes `openai` with `anthropic` or `gemini`, the vendor picked first decides whether the call answers or gets 400, and a fall back to `openai` after another vendor failed ends in 400. Send the PDF as a data URI, or give the `openai` route vendor an `on` rule that moves `bad_request` to `next_vendor`. All of them take an image part, so an `image_url` OCR works through any of them (`bedrock` only takes a base64 data URI).

## Media

**Input.** A transcription takes its audio by multipart (`file`), or as JSON with `url` or `data` (standard base64, or a base64 data URI); `mime` names its type. A URL goes to the vendor as it is when the vendor takes URLs (`deepgram`, `elevenlabs` for an `https` URL only, `wire`, and `mapped`, which passes it in `req.url`). `deepgram` refuses with `bad_request` a URL that names `localhost` or a private, loopback or link-local IP address, so a self-hosted Deepgram never fetches one for a caller. Otherwise bobr fetches it through the outbound client: no redirects, and never from a private, loopback or link-local address.

| Setting | Default | What it does |
| -- | -- | -- |
| `BOBR_MEDIA_MAX_BYTES` | 100 MiB, never above `BOBR_BODY_BUDGET` | the largest body a media route reads, and the largest media bobr fetches |
| `BOBR_SPEECH_MAX_BYTES` | 25 MiB | the largest speech answer bobr buffers, from 1 MiB to 1 GiB |
| `BOBR_MEDIA_FETCH` | `on` | `off`: bobr fetches nothing, and a URL the vendor cannot take is refused |

A body over the cap answers 413. A URL that cannot be fetched, or media over the cap, is `bad_request` and final:

```json
{"error": {"message": "vendor fake-a: bad_request: bobr: the media could not be read: the media url could not be fetched: no connection, or its address is one bobr may not fetch",
           "type": "invalid_request_error", "param": null, "code": "bad_request"}}
```

A speech answer over `BOBR_SPEECH_MAX_BYTES` is `bad_request` too, and its row keeps what the vendor billed.

**Images stop on timeout.** An image vendor that timed out may still be generating and billing, so a timeout stops an image call by default instead of sending it to the next vendor. A route vendor's own `on` entry for `timeout` wins.

## Units and prices

A model's `price` bills tokens per million, units per unit, or both. See [api/openapi.yaml](../../api/openapi.yaml) (`Price`, `UnitRule`) for every field.

- **`unit_kind`** is what one unit is: `second`, `character`, `image`, `page`, `request`, `item` or `vendor_unit`. When the price names one unit kind and the usage another, the units are not priced and the cost is an `estimate`.
- **`unit_name`** labels a `vendor_unit` for people, such as `credits`. It is never priced.
- **`units_counted`.** When bobr counted the units or the tokens itself because the vendor reported none (speech characters, a stream with no usage), a cost above 0 is an `estimate`.
- **Facts.** An adapter may set facts on a usage, such as `size`, `quality`, `voice`, `language`, `diarize` and `bridge`. Only adapters set them, never from request text: at most 8 keys, each key and value at most 64 characters. bobr adds `declined` to the row of an attempt that failed because the vendor does not take a field you set, or `speed` for a [fast](../concepts/models-vendors-and-routes.md#fast-mode) entry the vendor answered with a 4xx. `anthropic` and `openai` set `speed: fast` on the answer of a fast entry that says it ran fast, and bobr sets `speed: standard` on the row of one that did not, billed at the model's price. Neither is a price fact, so no unit rule names them.
- **`unit_rules`.** A unit price can depend on the facts. The first rule whose every `when` entry equals the call's fact sets the price per unit; else `per_unit` does.
- **List facts.** `agent_listen`, `agent_speak` and `agent_think` each hold every value a call used, joined with `,`, such as `open_ai/gpt-4o-mini,open_ai/gpt-5`. A rule names one value. bobr prices each combination of the listed values, with the first matching rule or `per_unit`, and bills the most expensive rate: a call bills at the priciest thing it used. See [Deepgram voice agents](#deepgram-voice-agents).
- **`included`.** A price with `included: true` is paid by your plan or a free allowance: each call costs 0 with cost source `subscription`, so it never counts in `unpriced_calls`, and its units are still recorded. A vendor-reported cost still wins. It takes no rate and no unit rule; `unit_kind` and `unit_name` may label the units.

```yaml
price:
  per_unit: 0.04
  unit_kind: image
  unit_rules:
    - when: {size: 1024x1792}
      per_unit: 0.08
    - when: {size: 1024x1024, quality: hd}
      per_unit: 0.08
```

With this price, two images at `1024x1792` cost 0.16 and one at the default size 0.04. An image call's `resolution` is not a price fact: bobr records no `resolution` fact for it, so no unit rule can tell `4K` from `1K`. Price a model whose vendor charges by resolution by its tokens, or by the cost the vendor reports (a [dialect](dialects-and-presets.md#dialects)'s `cost_field`).

- **Modality token prices.** `audio_input`, `image_input`, `audio_output` and `image_output` are USD per million tokens of one modality. Those tokens are part of the input and output tokens; the rest bill at `input` and `output`. A modality at 0 bills at the text rate, and the cost is then an `estimate`.

`bobr price set` writes the same fields. `--rule 'k=v,k=v:N'` adds one unit rule (the facts, then USD per unit), repeats in order, and the rules given replace the whole list:

```sh
bobr price set img-1 --per-unit 0.04 --unit-kind image \
  --rule 'size=1024x1792:0.08' --rule 'size=1024x1024,quality=hd:0.08' --reason "image prices by size"
bobr price set judge-1 --per-unit 0.01 --unit-kind vendor_unit --unit-name credits --reason "judge-x bills credits"
bobr price set judge-1 --clear --included --unit-kind vendor_unit --unit-name credits --reason "judge-x calls are in our plan"
bobr price set omni-1 --input 2.5 --output 10 --audio-input 40 --audio-output 80 --image-input 5 --image-output 40 \
  --reason "omni-1 prices by modality"
```

`bobr price set` is CLI-only. Run `bobr price set --help` for every flag, and see [docs/cli.md](../cli.md) for the exit codes.

### Deepgram live listen

A live listen socket (`GET /v1/realtime/listen` on a `deepgram` vendor) counts seconds: the duration of Deepgram's `Metadata` message when one came, else the audio bobr relayed, read with the query's `encoding` (`linear16`, `linear32`, `mulaw` or `alaw`), `sample_rate` and `channels`, else the socket's life. With `multichannel=true`, each count is times the channels, as Deepgram bills each channel's audio. With `diarize=true` the usage has the fact `diarize: "true"`, as a prerecorded transcription's does, so a price's `diarize=true` rule bills it.

Deepgram may read a parameter in more forms than the meter does, such as `multichannel=True`, which Python's `urlencode` writes for `True`. So the parameters the meter reads must come in the one form it reads, or the socket is refused `bad_request` before bobr dials, with a `refused` row:

| Parameter | Accepted form |
| -- | -- |
| `multichannel`, `diarize` | `true` or `false` |
| `encoding` | lowercase letters, digits, `-` and `_`, such as `linear16` or `ogg-opus` |
| `sample_rate`, `channels` | a whole number of 1 to 9 digits, with no sign and no leading zero, such as `16000` |

The same holds on a live speak socket, and for the vendor's static `query`. A static `multichannel` or `diarize` in another form is refused when the vendor is written, as for prerecorded transcription. A vendor whose static `query` sets `encoding`, `sample_rate` or `channels` in another form is `unavailable` for sockets, and the route tries its next vendor.

### Deepgram voice agents

Deepgram bills a voice agent socket (`GET /v1/realtime/agent` on a `deepgram` vendor) per minute, at a tier the caller's models set, not bobr's vendor model. bobr counts the socket's seconds and reads the caller's `Settings` and its `UpdateListen`, `UpdateThink` and `UpdateSpeak` messages. They must come as text: a caller binary message that is one JSON object closes the socket with 1008 and `bad_request` before the vendor gets it (`privacy_unmet` under a privacy claim). bobr records each listen, think and speak provider and model as the list facts `agent_listen`, `agent_think` and `agent_speak`:

- A value is `<provider type>/<model>`, such as `open_ai/gpt-4o-mini`, `deepgram/nova-3` or `eleven_labs/eleven_turbo_v2_5` (`model_id` for Eleven Labs and Cartesia). A provider that names no model is its type alone, such as `aws_polly`. Each provider of a fallback chain counts. A `Settings`' `think_conversational` block, an LLM Deepgram may run beside `think`, counts under `agent_think` too.
- A fact lists every value the socket used, the latest last. A caller that switches models mid-call bills at the most expensive one for the whole socket.
- The value is `unknown` for what bobr cannot read exactly: a saved agent configuration (`agent` is its id), a provider or model that is not a plain name, a key that comes twice, or more values than fit in 64 characters.

Price `unknown` at your top tier. The simplest way is `per_unit` at the top tier, so `unknown` and every model your rules do not name bill there, and a rule for each cheaper model. Two tiers, with example rates:

```yaml
price:
  unit_kind: second
  per_unit: 0.0027           # the top tier: every model no rule names, and unknown
  unit_rules:
    - when: {agent_think: open_ai/gpt-4o-mini}
      per_unit: 0.00125      # the standard tier
    - when: {agent_think: google/gemini-2.5-flash}
      per_unit: 0.00125
```

```sh
bobr price set agent-1 --unit-kind second --per-unit 0.0027 \
  --rule 'agent_think=open_ai/gpt-4o-mini:0.00125' --rule 'agent_think=google/gemini-2.5-flash:0.00125' \
  --reason "voice agent tiers"
```

With this price, a socket that ran `open_ai/gpt-4o-mini` throughout costs 0.00125 a second. One that started on it and switched to `open_ai/gpt-5` (`agent_think: open_ai/gpt-4o-mini,open_ai/gpt-5`) costs 0.0027 a second for its whole life. A rule may also name `agent_speak` or `agent_listen`, alone or with `agent_think`. bobr counted the seconds itself, so the cost is an `estimate`. Deepgram's pricing page has the tiers and rates of your plan.

## Next

- [Adapters](README.md): pick how to add a vendor.
- [mapped vendors](mapped.md) and [wire vendors](wire.md): serve these types from a vendor bobr has no adapter for.
