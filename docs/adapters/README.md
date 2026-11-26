---
test: none
---

# Adapters

This folder is for anyone who adds a vendor to bobr: an operator who wants a new host, cloud or model API behind the gateway, and a contributor who adds an adapter to bobr's code. This page says what an adapter is, the four ways a vendor is added and when to pick each, and where each one is described.

## What an adapter is

An adapter speaks one vendor API format: OpenAI's Chat Completions, Anthropic's Messages, Bedrock's Converse, Gemini's `generateContent`, and so on. It turns bobr's canonical request into the vendor's request and the vendor's answer back into bobr's, maps the vendor's errors onto bobr's error kinds, and reads the usage the vendor billed.

A vendor in the registry names one adapter in `adapter`, next to its `base_url`, its key and its auth mode. Many vendors can share an adapter: every OpenAI-compatible host is a vendor of the `openai` adapter. A model's route vendors then send each call through their vendor's adapter.

## Four ways to add a vendor

| Way | What you write | Pick it when |
| -- | -- | -- |
| A built-in adapter | `bobr vendor add <name> --adapter A --base-url U` | the vendor speaks a format bobr already has, such as an OpenAI-compatible host. Its small differences go in a [dialect](dialects-and-presets.md#dialects) |
| A preset | `bobr vendor add <name> --preset P` | bobr ships a preset for the vendor. The preset fills the built-in adapter's spec (adapter, base URL, auth, key header, dialect), and any flag you add overrides a field. See [Presets](dialects-and-presets.md#presets) |
| `mapped` | a vendor spec with a CEL mapping per type, through `bobr apply` | the vendor has a plain JSON API that no adapter speaks, and you want no code and no server of your own. See [mapped vendors](mapped.md) |
| `wire` | a server of your own that speaks bobr's JSON protocol | you run the model yourself, or the vendor needs a binary body, a stream or logic that a mapping cannot express. See [wire vendors](wire.md) |

Start from the top: a preset when there is one, then a built-in adapter, then `mapped`, then `wire`. When none fits and the vendor is one many people use, [add a built-in adapter](built-in.md) to bobr itself.

Whatever the way, the key is stored apart from the spec, from standard input:

```sh
bobr vendor add fake-a --preset openai --base-url http://127.0.0.1:9901/v1 --reason "a test vendor"
printf k-a | bobr vendor key set fake-a --value - --reason "the fake-a key"
```

## What this server has

`bobr adapters` lists the adapters this bobr serves, with their types, auth modes and default key header. `--json` prints each with its `name`, `types`, `auth`, `key_header` and `dialects` (the same as `GET /admin/v1/adapters`).

```sh
bobr adapters
```

```text
NAME        TYPES                                                            AUTH                           KEY HEADER
anthropic   chat                                                             header,google_service_account  x-api-key
bedrock     chat                                                             header,aws_sigv4               Authorization
deepgram    transcription,speech                                             header                         Authorization
elevenlabs  transcription,speech                                             header                         xi-api-key
gemini      chat,embedding                                                   header,google_service_account  x-goog-api-key
mapped      chat,embedding,rerank,evaluation,ocr,image,transcription         header                         Authorization
mistral     ocr                                                              header                         Authorization
openai      chat,embedding,rerank,transcription,speech,image                 header                         Authorization (Bearer)
wire        evaluation,chat,embedding,rerank,transcription,speech,ocr,image  header                         Authorization (Bearer)
```

A `mapped` vendor serves only the types its mapping has. `bobr vendor presets` lists the presets.

## The pages

- [Model types](types.md): the routes of evaluation, transcription, speech, OCR and image, their requests, answers, errors, units and prices; verdicts and the drift report; bridges that serve evaluation and OCR through a chat model; media input.
- [mapped vendors](mapped.md): a vendor described as data, with a walkthrough from the spec to a priced call.
- [wire vendors](wire.md): bobr's JSON protocol, `bobr wire check`, and a minimal server.
- [Dialects, auth modes and presets](dialects-and-presets.md): how OpenAI-compatible hosts differ, AWS and Google signing, platforms and regions, and the presets.
- [Adding a built-in adapter](built-in.md): the contract, golden tests, the fake vendor, porting rules and a checklist, for contributors.

Elsewhere: [docs/cli.md](../cli.md) for the CLI's commands and exit codes, [docs/web.md](../web.md) for the app's screens (vendors are on the Vendors screen), and [api/openapi.yaml](../../api/openapi.yaml) and [api/wire.yaml](../../api/wire.yaml) for the routes and shapes.
