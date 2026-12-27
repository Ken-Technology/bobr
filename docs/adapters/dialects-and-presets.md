---
test: none
---

# Dialects, auth modes and presets

This page is for whoever adds a vendor that a built-in adapter serves: an OpenAI-compatible host that differs from OpenAI in small ways, a cloud platform that signs its requests, or a vendor bobr ships a preset for. It covers the dialects of the `openai` adapter, the auth modes, the platforms and regions, and the presets.

## Dialects

The `openai` adapter serves every host that speaks Chat Completions. A vendor declares how its host differs in `dialect` (`VendorSpec.dialect`). A model's route vendor may override it in its own `dialect` (`RouteVendor.dialect`), field by field: each field the route vendor sets wins, and the others stay the vendor's. Only the `openai` adapter takes a dialect; on another adapter the write is refused ("adapter anthropic takes no dialect").

| Field | Value | What it changes |
| -- | -- | -- |
| `thinking` | `reasoning_effort` (the default) | sends the level as `reasoning_effort`, with `max` as `xhigh`; OpenAI, Azure, xAI, Groq and Fireworks |
| | `reasoning` | sends `reasoning: {effort: <level>}`, the level written as for `reasoning_effort`; OpenRouter |
| | `thinking_type` | sends `thinking: {type: enabled}`, or `disabled` for level `none`; Zhipu GLM |
| | `enable_thinking` | sends `enable_thinking: true`, or `false` for level `none`; Qwen on DashScope |
| | `chat_template_kwargs` | sends `chat_template_kwargs: {enable_thinking: true}`, or `false` for level `none`; vLLM and SGLang |
| | `none` | sends no thinking field |
| `stream_usage` | `include_usage` (the default) | asks a stream for its usage with `stream_options: {include_usage: true}` |
| | `always` | sends no `stream_options`: the host sends the usage unasked |
| | `none` | sends no `stream_options`, which the host refuses; bobr counts the stream's tokens itself, so its usage is `units_counted` and its cost an `estimate` |
| `cost_field` | none (the default) | reads no cost from the host |
| | `openrouter` | asks for `usage: {include: true}` and takes `usage.cost` as the vendor's reported cost. A call the host served on your own provider key (`usage.is_byok: true`) reports the host's fee there, not what the call cost, so the price table prices that call |
| `image_options` | `top_level` (the default) | sends an image call's `output_format`, `output_compression`, `moderation`, `style`, `frame_count` and `frame_duration_ms` at the body's top level, as OpenAI takes them |
| | `provider_options` | sends them as `outputFormat`, `outputCompression`, `moderation`, `style`, `frameCount` and `frameDurationMs` under `providerOptions.<maker>`, where the maker is the vendor model before its first `/` (`openai/gpt-image-2` gives `openai`); an AI-SDK gateway reads a maker's own options there. A call that sets one of them on a model with no maker is `unavailable`, not sent, so the route tries its next vendor; `output_compression`, `moderation` and `style` are left out instead, as before bobr sent them. Every other image field stays at the top level |
| `image_api` | `images` (the default) | sends an image call to the host's images endpoint, `/images/generations` or `/images/edits` |
| | `chat` | sends it to `/chat/completions` with image output (`modalities: ["image", "text"]`), for an image model a host serves only through chat, and reads the images from the answer's `message.images`. A route vendor usually sets it ([Image models served through chat](types.md#image-models-served-through-chat)) |
| `image_inputs` | `image_url` (the default) | sends an image edit's reference images and mask as `{"image_url": ...}` objects, the references in `images`, as OpenAI's JSON edit body takes them |
| | `url` | sends the reference images as `{"url": ...}` objects, one as `image` and several as `images`, as xAI's edits endpoint takes them; the `xai` preset sets it. xAI documents no mask, so an edit with a `mask` is `unavailable`, not sent, and the route tries its next vendor |
| `speed` | none (the default) | the host has no fast mode: a route entry with `speed: fast` on it is refused when written |
| | `provider_options` | sends a fast entry's call with `providerOptions.gateway: {speed: "fast", allowFallbackFromFast: false}`, as an AI-SDK gateway takes it, so the host fails rather than answer at the standard speed a call bobr bills at the fast rate. The call bills the fast rate only when the answer's `provider_metadata` says `fast` ([Fast mode](../concepts/models-vendors-and-routes.md#fast-mode)). A privacy claim's `providerOptions.gateway` merges with it key by key |
| `upstream` | `as_asked` (the default) | sends a chat as the caller asks: a stream when the caller streams, else one request and one answer |
| | `stream` | sends every chat as a stream, with its usage asked for as `stream_usage` says, for a host that wants every chat streamed. A call the caller did not stream is read from the stream to its end and answered whole (Upstream streams, below) |

**The toggle rule.** `thinking_type`, `enable_thinking` and `chat_template_kwargs` are toggles: on or off. So a model on a vendor whose merged dialect is a toggle declares at most `none` and one other level. bobr checks it when the model or the vendor is written:

```text
error: invalid: model small-q: vendor fake-q sends thinking as an on and off toggle (enable_thinking), so the model declares at most none and one other level
```

A model that declares no thinking levels never gets a thinking field, whatever the dialect. An OpenAI-format caller's own `reasoning`, `thinking`, `enable_thinking` or `chat_template_kwargs` field is never sent: the dialect writes the call's level in its own form.

**Reasoning text.** The adapter reads a host's reasoning from `reasoning_content`, else from `reasoning`, whichever is a non-empty string, and returns it as thinking parts.

**Upstream streams.** With `upstream: stream`, a chat the caller did not stream goes to the host with `"stream": true`, and bobr reads the stream to its end. The caller gets the answer a host that answers whole would give: the reasoning as thinking parts, the text, the tool calls in the order they began, the finish reason, `length` included, the refusal (an answer with only a refusal is `refused`, as a whole one is), and the usage of the last chunk that carried one. A tool call delta joins the call its index names, unless it names another id: that starts a new call, for a host that numbers no calls. A stream that carried none is counted by bobr (`units_counted`, cost `estimate`). bobr reads no `system_fingerprint` or `service_tier` from a stream, so an answer read from one carries neither. A caller that streams gets the host's stream as before.

A stream can fail after it opened: an error event, a connection that broke, or an end before a chunk with a finish reason. Before the host's first output (text, reasoning, a tool call or a refusal), such a failure is an attempt that failed like an error answer, and the route vendor's rules pick what runs next: a retry, the next vendor. After it, the host already made and billed that output, so the attempt is committed, as a streamed attempt is once its first chunk went to the caller: the call fails and is not sent again, on the flex lane and in a batch row too, and the row carries the usage the host reported, each count raised to what bobr counts of the request and the streamed text (`units_counted`, cost `estimate`). A timeout, or a caller that went away, is not the host's failure: the route's rules decide it as before. After the chunk with the finish reason the answer is whole, and nothing that follows it fails the call.

A host that wants every chat streamed reports in the stream what it answers with a status otherwise, so on such a host an error event's `error.type` gives its kind as that status would: `rate_limit_exceeded` a rate limit (429), `billing_error` billing (402), `invalid_request_error` a bad request (400), or what its code says, such as `context_length_exceeded`. Any other error event is a `server_error`, as on every host.

A host may treat a streamed answer differently: some repair the JSON of a `json_schema` answer only when it is not streamed. To send one model's calls whole, set `dialect: {upstream: as_asked}` on its route vendor; removing `upstream` from the vendor sends every call as the caller asks again.

**`max_tokens_field` stays where it was:** on the vendor (`--max-tokens-field max_completion_tokens`), not in the dialect.

**Image options.** `image_options` matters only on image calls (generations and edits); chat, embeddings and the other types ignore it. A gateway that takes a maker's options under `providerOptions` often takes its own privacy switch there too, such as `providerOptions.gateway.disallowPromptTraining`, declared as a `request` privacy claim. On an image call bobr merges the claim's `providerOptions` and the maker's key by key, so both are sent; a claim that sets one of the maker's options to another value still fails the call closed ([Tenancy](../tenancy.md)).

**Image API.** A host usually serves most of its image models on its images endpoint and only some, such as Gemini's image models on OpenRouter or an AI-SDK gateway, through Chat Completions. So `image_api: chat` usually goes on the route vendor of the model that needs it, not on the vendor, and the vendor's other image models keep the images endpoint:

```json
{"types": ["image"], "price": {"per_unit": 0.04, "unit_kind": "image"},
 "route": [{"vendors": [{"vendor": "router-a", "vendor_model": "google/gemini-image-x", "dialect": {"image_api": "chat"}}]}]}
```

On such a call `image_options` says where the aspect ratio and resolution go: `image_config: {aspect_ratio, image_size}` for `top_level`, `providerOptions.<maker>.imageConfig: {aspectRatio, imageSize}` for `provider_options`. `cost_field: openrouter` reads the host's cost as on chat. `image_api` matters only on image calls.

`bobr vendor add` takes `--dialect k=v`, once per field:

```sh
bobr vendor add fake-q --adapter openai --base-url http://127.0.0.1:9901/v1 \
  --dialect thinking=enable_thinking --dialect stream_usage=always --note "a host that takes a thinking toggle"
bobr model add small-q --tier fake-q --thinking-levels none,high --note "none and one level on a toggle host"
```

## Auth modes

A vendor's `auth` says how its requests are signed. The auth material is always the secret `key_ref` names, never a field of the spec.

| Mode | Adapters | Vendor fields | The secret |
| -- | -- | -- | -- |
| `header` (the default) | every adapter | `key_header`, else the adapter's own | the key as text |
| `aws_sigv4` | `bedrock` | `region` (required), `service` (default `bedrock`) | `{"access_key_id": "...", "secret_access_key": "...", "session_token": "..."}`; `session_token` is optional |
| `google_service_account` | `gemini` and `anthropic`, on `platform: vertex` | `project` (default: the key's `project_id`), `region` | the service-account key JSON that Google hands out |

`bobr adapters` lists the modes each adapter signs with and its default key header.

**Setting the secret.** `bobr vendor key set <name> --value -` reads the secret from standard input, so it stays out of shell history and the process list. It is CLI-only: a key never passes through an MCP transcript. bobr checks a JSON secret for its mode before it stores it, and stores it compact, so a pretty-printed file is fine. With AWS's documented example key:

```sh
bobr vendor add demo-bedrock --preset bedrock --region us-east-1 --note "Bedrock in us-east-1"
bobr vendor key set demo-bedrock --value - --note "the Bedrock key" < aws-key.json
```

```json
{
  "access_key_id": "AKIAIOSFODNN7EXAMPLE",
  "secret_access_key": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
}
```

Keep such a file outside any repo, and delete it once the key is stored.

**`token_uri`.** A service-account key's `token_uri` must be on `oauth2.googleapis.com` over https, or on the vendor's own `base_url` (same scheme, host and port). A key with no `token_uri` uses Google's endpoint. Any other is refused, so a key cannot send its signed assertion to another host:

```text
error: invalid: vendor demo-vertex: token_uri must be https://oauth2.googleapis.com/... or on the vendor's base_url (same scheme, host and port)
```

**Google tokens** are minted from the key when a call needs one, kept in memory only, and refreshed 5 minutes before they expire (an hour at most). bobr never writes them anywhere.

**No instance credentials.** bobr never reads the credentials of the machine it runs on: no EC2 or ECS role, no SSO, no Google metadata server or default credentials. Every vendor's access is a secret that bobr seals, audits and can revoke, and no project borrows the access of the machine.

**A Bedrock API key** is `header` mode: the `bedrock` adapter sends it as `Authorization: Bearer <key>`.

## Platforms and regions

- **`gemini`** runs on `ai_studio` (the default), with an API key in `x-goog-api-key`, or on `vertex`, which needs a `region` and usually `auth: google_service_account`. `google_service_account` needs `platform: vertex`.
- **Claude on Vertex** is the `anthropic` adapter with `platform: vertex`, a `region` and a service account (the `vertex-anthropic` preset).
- **`bedrock`** needs a `region` for `aws_sigv4`. Its preset's base URL holds `{region}`, which `bobr vendor add` fills from `--region`.

The `bobr vendor add` flags:

| Flag | What it sets |
| -- | -- |
| `--auth` | `header` (the default), `aws_sigv4` or `google_service_account` |
| `--platform` | `ai_studio` or `vertex`, for the `gemini` and `anthropic` adapters |
| `--region` | the AWS or Google region |
| `--service` | `aws_sigv4` only: the AWS service; default `bedrock` |
| `--project` | `vertex` only: the Google project; default the service account's |
| `--query k=v` | a query parameter sent on every request; repeat for more |

```sh
bobr vendor add demo-vertex --preset vertex-gemini --region us-central1 --project demo-proj --note "Gemini on Vertex"
bobr vendor key set demo-vertex --value - --note "the demo-proj service account" < service-account.json
```

The stored vendor:

```json
{"adapter": "gemini", "base_url": "https://us-central1-aiplatform.googleapis.com", "key_ref": "demo-vertex",
 "auth": "google_service_account", "region": "us-central1", "platform": "vertex", "project": "demo-proj"}
```

The Vertex presets use a regional endpoint. For the `global` location, pass `--region global --base-url https://aiplatform.googleapis.com`.

## Presets

A preset says where a vendor's API is and how bobr talks to it: its name, adapter, base URL, auth mode, key header, platform, dialect, static query, the types it serves and its API docs URL. It holds no models, prices or families: those belong to the catalog. It holds no privacy claim either. Zero retention, no training and regions describe the operator's own account with a vendor, so the operator declares them on the vendor, with their evidence.

`bobr vendor presets` lists them; `--json` prints each with its fields:

```text
NAME              ADAPTER     BASE URL                                          TYPES
anthropic         anthropic   https://api.anthropic.com                         chat
azure-openai      openai      (--base-url)                                      chat,embedding
bedrock           bedrock     https://bedrock-runtime.{region}.amazonaws.com    chat
cerebras          openai      https://api.cerebras.ai/v1                        chat
deepgram          deepgram    https://api.deepgram.com                          transcription,speech,realtime
deepinfra         openai      https://api.deepinfra.com/v1/openai               chat,embedding,image
deepseek          openai      https://api.deepseek.com                          chat
elevenlabs        elevenlabs  https://api.elevenlabs.io                         speech,transcription
fireworks         openai      https://api.fireworks.ai/inference/v1             chat,embedding
gemini            gemini      https://generativelanguage.googleapis.com/v1beta  chat,embedding
groq              openai      https://api.groq.com/openai/v1                    chat,transcription
lmstudio          openai      http://localhost:1234/v1                          chat,embedding
mistral           mistral     https://api.mistral.ai                            ocr
ollama            openai      http://localhost:11434/v1                         chat,embedding
openai            openai      https://api.openai.com/v1                         chat,embedding,transcription,speech,image
openrouter        openai      https://openrouter.ai/api/v1                      chat
together          openai      https://api.together.xyz/v1                       chat,embedding,rerank
vertex-anthropic  anthropic   https://{region}-aiplatform.googleapis.com        chat
vertex-gemini     gemini      https://{region}-aiplatform.googleapis.com        chat
vllm              openai      http://localhost:8000/v1                          chat,embedding,rerank
xai               openai      https://api.x.ai/v1                               chat,image
```

`deepinfra` is DeepInfra's OpenAI-compatible API; it answers images as base64 only. For its native API (reference images, its own cost) add a [mapped vendor](mapped.md#a-native-image-api-deepinfra).

`xai` sets `image_inputs: url`, the form xAI's image edits read; xAI takes at most 5 reference images on an edit. A preset is copied into a vendor only when the vendor is added, so a vendor added from the `xai` preset with bobr 0.2.17 or earlier keeps the dialect it was added with: set `image_inputs: url` in its `dialect` yourself.

`azure-openai` has no base URL: give yours with `--base-url`. The `mistral` preset is Mistral's OCR on the `mistral` adapter; Mistral's chat is OpenAI-compatible, so add it with `--adapter openai --base-url https://api.mistral.ai/v1`. `ollama`, `vllm` and `lmstudio` run on your own machine, and bobr reaches them only while `BOBR_OUTBOUND_PRIVATE` is `allow` (the default).

`bobr vendor add <name> --preset P` starts from preset `P`, and any other flag overrides its field:

```sh
bobr vendor add demo-or --preset openrouter --note "OpenRouter from its preset"
bobr vendor add demo-azure --preset azure-openai --base-url https://demo-proj.openai.azure.com/openai/v1 --note "Azure OpenAI"
```

An unknown preset is a usage error (exit 2) that lists the presets:

```text
bobr vendor add: unknown preset "nosuch"; the presets are: anthropic, azure-openai, bedrock, cerebras, deepgram, deepinfra, deepseek, elevenlabs, fireworks, gemini, groq, lmstudio, mistral, ollama, openai, openrouter, together, vertex-anthropic, vertex-gemini, vllm, xai
```

In the app, **New vendor** on the Vendors screen opens the presets as cards: pick a preset, name the vendor and adjust its fields, and **Continue** opens the vendor form filled from the preset, where you review and create it. The sheet shows the picked preset's API docs link.

A preset is added only for a vendor with public API docs. To add one, add an entry to `internal/adapter/presets/presets.yaml`, sorted by name, with its `docs_url`.

## Next

- [Adapters](README.md): the four ways to add a vendor.
- [Adding a built-in adapter](built-in.md): when no adapter speaks the vendor's format.
