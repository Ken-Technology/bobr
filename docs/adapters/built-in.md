---
test: none
---

# Adding a built-in adapter

This page is for contributors who add an adapter to bobr itself: Go code under `internal/adapter/` that speaks one vendor API format. Read it when a vendor needs something a [mapped](mapped.md) or [wire](wire.md) vendor cannot give, such as a binary body, a stream, or a signing scheme. It covers the contract, requests, errors, tests, the fake vendor, porting rules, realtime sockets, and a checklist.

## The contract

- **`core.Adapter` does not change.** Every adapter has `Name`, `Chat`, `ChatStream`, `Embed` and `Rerank`.
- **One optional interface per type.** An adapter serves a newer type by implementing its interface: `core.Transcriber` (`Transcribe`), `core.Speaker` (`Speak`), `core.OCRer` (`OCR`), `core.Imager` (`Image`), `core.Evaluator` (`Evaluate`) and `core.Relayer` (`Relay`, for `realtime` sockets). The route finds them with `core.AdapterAs`, so a wrapper never hides them.
- **`base.Base`** (`internal/adapter/base`) answers `core.ErrUnsupported` to the four chat-family methods. Embed it in an adapter whose vendor serves none of them, and write `Name` and the methods of the types it does serve.
- **`core.AdapterInfo`** describes the adapter: `Name`; `Types`, the types it serves; `Served`, a func that gives one vendor's types in place of `Types` (as `mapped` does from its mapping); `Auth`, the auth modes it signs with (`header` is always one); `KeyHeader`, the header that carries the key in `header` mode (empty or `Authorization` means `Authorization: Bearer <key>`; any other header gets the bare key); `Dialects`, whether it reads a [dialect](dialects-and-presets.md#dialects); and `Check`, a func that checks a vendor spec of this adapter after the shared checks. `Check` runs on every registry write and every snapshot load, so keep it cheap and never panic.
- **Register it** with `core.RegisterAdapter` in the package's `init()`. A file that adds a type to an adapter calls `core.AddAdapterType("<name>", core.TypeOCR)` from its own `init()`, and a file that adds an auth mode calls `core.AddAdapterAuth`.
- **Wire it in.** Add one line to the `adapters` block of `internal/server/wire.go`, after a blank line:

  ```go
  p.Adapters["<name>"] = <pkg>.New(client)
  ```

- **The write-time type check.** A model or vendor write is refused when a route vendor's adapter does not serve the model's types, so a model never routes a type to an adapter that cannot answer it:

  ```text
  error: invalid: model judge-m: vendor fake-m (adapter mistral) does not serve evaluation
  ```

`bobr adapters` lists every registered adapter with its types, auth modes and key header.

## Requests

- **The outbound client only.** `New` takes the `*http.Client` the server builds for vendors. It never follows a redirect, never uses a proxy from the environment, and never dials a link-local address (the machine's cloud metadata). Loopback and private ranges are refused too when `BOBR_OUTBOUND_PRIVATE` is `deny`.
- **`auth.Apply`** (`internal/adapter/auth`) signs the request by the vendor's auth mode: the key in a header, AWS Signature Version 4, or a Google access token. Call it last, after every other header is set, so no header replaces the key and SigV4 signs them all.
- **A cap on every answer.** Read at most a fixed size (32 MiB is the rule for JSON answers; a speech answer reads at most `SpeakRequest.MaxBytes`), and fail a larger one.
- **Strict decoding.** A missing required field or a field of the wrong type is `bad_output`, never a default. Never put the vendor's address, the key or the request's text in an error message.

## Errors

Map every vendor error onto bobr's kinds, so the route knows whether to try the next vendor. The [mapped table](mapped.md#the-parts) is the default by status: 429 `rate_limit`, 408 and 504 `timeout`, other 5xx `server_error`, 401 and 403 `auth`, 404 `unavailable`, other 4xx `bad_request`. Read the vendor's own error type first where it has one:

- `bedrock` (`internal/adapter/bedrock/errors.go`) maps the `X-Amzn-ErrorType` header or the body's `__type`: `ThrottlingException` is `rate_limit`, `ModelTimeoutException` is `timeout`, `AccessDeniedException` is `auth`, `ResourceNotFoundException` is `unavailable`, and so on, then falls back to the status table.
- `gemini` (`internal/adapter/gemini/errors.go`) maps the google.rpc status: `RESOURCE_EXHAUSTED` is `rate_limit`, `UNAUTHENTICATED` and `PERMISSION_DENIED` are `auth`, `NOT_FOUND` is `unavailable`, `DEADLINE_EXCEEDED` is `timeout`, and reads `INVALID_ARGUMENT` by its message.
- `openai` (`internal/adapter/openai/adapter.go`, `classify`) reads `error.code`, `error.type` and `error.message`, or an `error` that is a plain string, as xAI answers, as the message. A vendor's content moderation is `refused`, so the route stops rather than send the same content to its next vendor: a 403 whose `error.metadata` holds OpenRouter's moderation fields `reasons` or `flagged_input`, or names `error_type` `content_policy_violation` or `refusal`; a 400 or 422 whose `error.code` is `content_filter` or `content_policy_violation` (also on 404, 409 and 413), or whose message says "content moderation", such as xAI's "Generated image rejected by content moderation."; and on an image call, `error.code` `moderation_blocked`. Every other 401 and 403 is `auth`, so a bad key is still held.

A vendor answer the adapter cannot use (it does not decode, or fails the type's check) is `bad_output`, and its usage is kept. When the vendor billed, return the response with its usage together with the error: the attempt's ledger row then keeps what the vendor billed, and the route moves on.

## Golden tests

Each adapter has golden tests in its package's `testdata/`, recorded from the vendor's public API docs:

- a canonical request and the vendor bytes it must become;
- vendor bytes and the canonical answer they must become;
- one case per error class: a vendor error and the kind it maps to.

CI never calls a paid vendor. The `gemini` adapter's `golden_test.go` and its `request_*`, `answer_*` and `error_*` files are an example.

## The fake vendor

The fake vendor (`internal/fakevendor`, see [docs/fake-vendor.md](../fake-vendor.md)) answers a vendor's paths so tests and docs run with no paid call. Add one file per format:

- **Register it in `init()`** with `addFormat(pattern, f)`. `pattern` is a `net/http` pattern, such as `POST /v1/ocr` or `POST /model/{id}/converse`; in `answer`, `req.in.PathValue("id")` reads a wildcard. A `:verb` suffix is not part of a pattern, since a wildcard takes a whole segment: register `{call}` and split the last segment at its last `:` yourself, as the `gemini` format does.
- **The key check** is `format.carries`. Leave it nil for the default (the bare key or `Bearer <key>` in any header), use `tokenAuth("Token")` for `Authorization: Token <key>`, `queryKey("key")` for a key in the query, or write the format's own func, as `bedrock` and the Google token format do.
- **Defaults that make the numbers exact.** Answer fixed values, so a test or a doc can show its exact cost and output: the judge-x format scores every pair at 0.8 and bills one credit per pair.
- **Never edit** `fakevendor.go`, `keys.go`, `rules.go`, `flags.go` or the command (`internal/fakevendor/cmd/fakevendor`). A format needs none of them changed.

## Porting and NOTICE

Port code only from MIT, Apache-2.0 or BSD sources. Put the source and its license in a comment at the top of the file, and credit the project in `NOTICE`: one section per project, its name and URL, its license, and the bobr files that hold the port. Sections are sorted by name. When the project already has a section, add the file to it. Keep the comment at the top of `NOTICE`. An adapter written from the vendor's public docs says so in its package comment, as `deepgram` does.

Prefer a dependency to a port: the AWS SDK's SigV4 signer and its `eventstream` decoder (`github.com/aws/aws-sdk-go-v2`), `cel.dev/cel-go`, and `golang.org/x/oauth2` are already in `go.mod`. A change that adds a module runs `go mod tidy` and `make notices`, and commits `go.mod`, `go.sum` and `THIRD_PARTY_NOTICES`; CI checks that `THIRD_PARTY_NOTICES` is fresh. No vendor SDK goes on the call path: the AWS modules are its signer and stream decoder, not a Bedrock client.

## Realtime sockets

An adapter relays [realtime sockets](../realtime.md) by implementing `core.Relayer` and listing `core.TypeRealtime` in its types. `Relay(t core.Target, req core.RelayRequest) (*core.RelayPlan, error)` plans one socket: `req.Kind` is `listen`, `speak` or `agent`, `req.Query` is the caller's query without `model`, and `req.Private` says the call has a privacy requirement. The adapter never dials: bobr dials the plan's URL through the outbound dialer, bounds the handshake, relays the frames, caps each message at 1 MiB, ends the socket at its life, and writes its row. The plan says the rest:

| Field | What it is |
| -- | -- |
| `URL` | `ws://` or `wss://` on the vendor's own host (its base URL's, so its region), with the query bobr sends |
| `Header` | the key header; bobr sets `Target.Headers` (the vendor's and a privacy claim's) over it |
| `PassHeaders` | headers of the vendor's 101 that bobr copies onto its own, such as a request id |
| `ExtraBodySent` | the plan sends every field of `Target.ExtraBody`; see [Privacy request claims](#privacy-request-claims) |
| `FirstText` | rewrites the caller's first message, which must be text, before the vendor gets it; its error closes the socket with 1008 |
| `CallerText`, `CallerBinary` | check a whole message from the caller before the vendor gets it: `CallerText` each text message after the first, and the first too when there is no `FirstText`; `CallerBinary` every binary message. An error closes the socket with 1008 and is the row's error |
| `CallerTextOnly` | refuses a binary message from the caller with 1008 and `bad_request`, for a meter that reads only text |
| `Refused` | maps a handshake answer other than 101 to the attempt's error; nil makes it `server_error` |
| `Meter` | a `core.RealtimeMeter`: `Message` sees each whole data message, `Usage` gives the units at the close |

- **Refuse before the dial.** `Relay`'s error is a `*core.VendorError` with `NotSent`: `bad_request` for a kind or a query parameter the adapter does not relay, `unavailable` for a vendor config that cannot serve the socket (the route tries its next entry), `privacy` for a claim field it cannot send. Its row is `refused`.
- **Allow-list the query.** Pass only the parameters the vendor's live reference names, and leave out any that would send the conversation to a third address, as `deepgram` leaves out `callback`. A parameter the meter reads must come in the one form it reads, or the vendor may bill another usage than bobr counts.
- **Meter what the vendor reports,** such as a final duration or a billed character count, and count only when it reports nothing; set `UnitsCounted` then. bobr calls the meter from one goroutine at a time, and recovers a panic in it or in a check, so a vendor's garbage never takes the process down.
- **The fake vendor** gets the socket path as a format whose `answer` calls `socket` (`internal/fakevendor/socket.go`), which accepts the upgrade and logs each caller message on `Request.Messages`. `deepgram_socket.go` is an example.

## Privacy request claims

A tenancy privacy claim of level `request` (zero retention or no training only for requests that carry certain fields) works only when the adapter sends those fields: `Target.Headers` and `Target.ExtraBody`. An adapter that does declares it with `core.DeclarePrivacyRequest("<name>")` in the `init` function of `internal/core/privacy.go`, so the server, the CLI and the store's write check all see it. Until it does, a vendor or route entry of that adapter with a `request` claim is refused ("a request claim needs adapter <name> to send request fields, and it does not declare that"). Today `openai`, `anthropic`, `mapped`, `wire` and `deepgram` declare it.

`openai` and `anthropic` add a claim's body fields at the top level of the JSON body, before a caller's own extra fields, which then cannot undo them. A field bobr already wrote, such as `model`, `stream`, `service_tier`, `speed` or a dialect's thinking field, must hold the same JSON value as the claim, and is then sent once. On a fast entry, the `openai` adapter merges a claim's `providerOptions` with its own key by key, so a gateway's privacy switch and its speed are both sent; a claim that sets the speed to another value still fails closed. Another value, or a value that is not JSON, fails the attempt with kind `privacy` before anything is sent, so its row has status `refused` and the route tries its next vendor. A claim's `service_tier` is sent when the route entry sets none. A caller's own `stream`, `service_tier` and `speed` are still never sent: the adapter sets the first, and only the route sets the others. Of a caller's own `providerOptions`, both send only the gateway's `caching`, `user` and `tags`, so a caller cannot pick the speed, the model or the providers a call runs on ([Fast mode](../concepts/models-vendors-and-routes.md#fast-mode)).

The transcription request of `openai` is a multipart form, and a claim's body fields become form fields under the same rule, after bobr's own, in name order: a JSON string goes as its text, any other value as its JSON. A field the form already writes, such as `model`, `language`, `prompt` or `response_format`, must hold exactly that text, and is then sent once. Another value, a field the form writes more than once (`timestamp_granularities[]` with two values), the `file` part, or a value that is not JSON fails the attempt with kind `privacy` before anything is sent. It is the only multipart request `openai` sends with a claim's fields: image edits go as JSON.

On a vendor with `platform: vertex`, `anthropic` makes the body Vertex takes (no `model`, since the URL names it, and `anthropic_version` set to `vertex-2023-10-16`) before it adds the claim's fields, so the check sees the body that is sent and no later step replaces a claim field. A claim's `anthropic_version` must be `vertex-2023-10-16`, and a claim's `model` goes in the body as the claim says. A caller's own `model` and `anthropic_version` never reach Vertex.

On prerecorded transcription and speech, `deepgram` sends a claim's body fields as query parameters, since Deepgram takes its options in the query. Each field must be a string, a number or a boolean: `{"mip_opt_out": true}` is sent as `mip_opt_out=true`. A field the query already holds, from the vendor's static `query` or from bobr's own parameters such as `model`, must hold the same value, and is then sent once, as the query has it. A boolean matches in any case (`True` is `true`) and a number matches by value (`1.0` is `1`); a string must match exactly. Another value, or an object, an array or `null`, fails the attempt with kind `privacy` before anything is sent: the claim cannot be sent as declared, so the route tries its next vendor. On a listen or speak socket, the claim's value wins instead: it replaces the value the caller or the vendor's static `query` set ([Realtime sockets](../realtime.md#privacy)). See [Tenancy](../tenancy.md).

A realtime relay (`core.Relayer`) gets the headers sent for it: the route sets `Target.Headers` over the plan's `Header` before it dials. The body fields it cannot place, since each vendor takes its options in its own place. The relay sends every field of `Target.ExtraBody` there and sets `RelayPlan.ExtraBodySent`: in the URL's query, as `deepgram` does on listen and speak sockets, or, for a vendor that takes its options in the first message, in the `FirstText` rewrite of the caller's first message, as the `deepgram` voice agent does with its `Settings`. When `Target.ExtraBody` has fields and the plan leaves `ExtraBodySent` false, the route fails the attempt with kind `privacy` before it dials, writes its row as `refused` (never `privacy_met`), and tries its next vendor: a claim never reaches the vendor without its fields. `RelayRequest.Private` tells the relay that the call has a privacy requirement at all, whichever claim meets it: the vendor's account, its regions, or a request claim with or without body fields.

A `deepgram` voice agent socket (`GET /v1/realtime/agent`) takes no query, so bobr sets a request claim's fields at the top of the caller's first message, which must be its `Settings`. For the same reason a `deepgram` vendor with a static `query` cannot serve one, since a static `mip_opt_out` would be lost: bobr answers that attempt `unavailable` before it dials, its row is `refused`, and the route tries its next vendor. A query parameter from the caller is `bad_request`, also before the dial, and its row is `refused` too. A claim covers Deepgram only, and a voice agent can send the conversation (transcripts, function arguments, the agent's text) to other addresses. So under a claim, any claim the call relies on (`zdr` met by the account, `region=eu` met by the vendor's regions, or a request claim), bobr refuses these with kind `privacy` and closes the socket with 1008, before the vendor gets them:

- a first message that is not a `Settings`;
- a `Settings` whose `agent` is a string: a saved agent configuration, which bobr cannot read;
- a `Settings` with an `endpoint` in `think`, `think_conversational` or `speak` (each provider of a fallback chain included), or in any function of `think`;
- a later `UpdateThink` or `UpdateSpeak` with such an `endpoint`: bobr checks each caller text message once it is whole;
- a later `Settings`, whatever it holds: it could undo a claim field the first one carried, such as `mip_opt_out`;
- any caller text message that is not one JSON object, or that has a key twice in the parts bobr checks, since Deepgram might read the other value;
- a caller binary message that is one JSON object (after any byte order mark and white space): Deepgram might read it as a control message, which bobr checks only as text.

Without a claim, they pass as the caller sent them, except a binary message that is one JSON object: bobr meters the agent's models from the caller's text messages only, so it refuses that one with `bad_request` and 1008 too. Audio never is one. The live listen relay leaves out `callback` for the same reason as the endpoint checks.

## Checklist

- [ ] `core.Adapter` unchanged; the type interfaces (`Transcriber`, `Speaker`, `OCRer`, `Imager`, `Evaluator`, `Relayer`) for the types served
- [ ] `base.Base` embedded when the vendor serves no chat-family method
- [ ] `core.AdapterInfo` registered with `core.RegisterAdapter` in `init()`; `core.AddAdapterType` from each file that adds a type
- [ ] one `p.Adapters["<name>"] = <pkg>.New(client)` line in the `adapters` block of `internal/server/wire.go`, after a blank line
- [ ] requests through the outbound client, signed with `auth.Apply`, every answer capped and decoded strictly
- [ ] every vendor error mapped onto a bobr kind; a bad answer `bad_output` with its usage kept and returned with the error
- [ ] golden tests in `testdata/`, recorded from the public docs: request, answer, one case per error class
- [ ] a fake vendor format file registered with `addFormat`, its key check through `format.carries`, fixed defaults
- [ ] ports only from MIT, Apache-2.0 or BSD, credited in the file and in `NOTICE`; a new module with `go mod tidy`, `make notices` and its files committed
- [ ] `core.DeclarePrivacyRequest` only once the adapter sends `Target.Headers` and `Target.ExtraBody`
- [ ] a `core.Relayer` sends `Target.ExtraBody` and sets `RelayPlan.ExtraBodySent`; its query is an allow-list, and the fake vendor answers its socket paths
- [ ] a preset in `internal/adapter/presets/presets.yaml` if the vendor has public API docs (see [Presets](dialects-and-presets.md#presets))
