---
test: none
---

# wire vendors

A `wire` vendor is a server that speaks bobr's own JSON protocol over HTTP: bobr sends it the canonical request and reads back the canonical answer. This page is for anyone who runs a model behind their own server, in any language, and wants bobr to call it like any other vendor, streams and binary audio included. It covers the protocol, the conformance check, and a minimal server.

## The protocol

A wire server serves each type at `{base_url}/{type}`, where `base_url` is the vendor's `base_url` in bobr:

| Path | Type | Answer |
| -- | -- | -- |
| `POST /chat` | `chat` | a chat response: a text part or a tool call, and a `finish_reason` |
| `POST /chat/stream` | `chat`, streamed | server-sent events of canonical chunks (`data: <chunk JSON>` and a blank line each), then `data: [DONE]` and a blank line; the last chunk carries the usage |
| `POST /embed` | `embedding` | one vector per input, all of one length |
| `POST /rerank` | `rerank` | results whose indexes point into the documents, none twice |
| `POST /transcribe` | `transcription` | a transcript; empty text is valid |
| `POST /speak` | `speech` | the audio bytes, not JSON |
| `POST /ocr` | `ocr` | at least one page |
| `POST /image` | `image` | at least one image |
| `POST /evaluate` | `evaluation` | one verdict per item and question |
| `GET /types` | none | `{"types": [...]}`: the types the server serves |

**Requests.** A request body is the canonical request of its type plus the vendor's model id in `model`. A transcription's audio comes as `url`, which bobr never fetches, or as base64 in `data`. Multichannel transcription is not part of the protocol yet: bobr answers a `multichannel` call `unavailable` without calling the vendor, and a transcript that holds `channels`, or a segment with a `channel`, is `bad_output`. An image edit (reference images or a mask) and an image call's `aspect_ratio`, `resolution`, `frame_count` and `frame_duration_ms` are not part of it either: bobr answers such a call `unavailable` without calling the vendor, so the route goes on to its next vendor and nothing is dropped. An image call's `output_compression`, `moderation`, `style` and `user` are not part of it either: bobr leaves them out of the body and serves the call without them. Every request carries the protocol version as `X-Bobr-Wire: 1` (the `Wire` header parameter of [api/wire.yaml](../../api/wire.yaml)), and the vendor key as `Authorization: Bearer <key>`. A vendor whose `key_header` is set sends `<key_header>: <key>` instead. A call that relies on a `request` [privacy claim](../tenancy.md) also carries the claim's headers, and its body fields at the top level of the body. A field the body already holds, a protocol field such as `model` or a caller's `extra`, must hold the same JSON value as the claim and is then sent once. Another value fails the attempt with kind `privacy` before anything is sent, so its row has status `refused`, and the route moves on to its next vendor: a caller's input never removes a claim's field.

**Usage.** Every JSON answer carries `usage` in the canonical form: counts of 0 or more, a known `unit_kind`, valid `facts`, and never `units_counted`, which only bobr sets. A speech answer carries its usage as compact JSON in the `X-Bobr-Wire-Usage` header of the `/speak` answer; with none, bobr counts the characters of `input` and marks the usage `units_counted`. A transcript with no units bills its `duration` in seconds.

**Errors.** A success is 200; on the JSON paths bobr also takes any other 2xx. Every other status is an error answer in this envelope:

```json
{"error": {"kind": "rate_limit", "message": "slow down"}}
```

`kind` is one of bobr's error kinds a vendor may name: `rate_limit`, `server_error`, `timeout`, `empty_output`, `bad_output`, `billing`, `refused`, `auth`, `bad_request`, `context_length` and `unavailable`. bobr uses it to decide whether to try the next vendor. A kind bobr does not know falls back to the kind of the status, by the [table of mapped vendors](mapped.md#the-parts). bobr keeps at most 500 bytes of `message`, and reads `Retry-After` in whole seconds, up to an hour.

**[api/wire.yaml](../../api/wire.yaml)** is the protocol as OpenAPI 3.1, version `1`. Feed it to an OpenAPI generator to get a server stub in any language. Its request and answer bodies reuse the schemas of [api/openapi.yaml](../../api/openapi.yaml).

## A wire vendor is untrusted

bobr treats a wire server as it treats any vendor:

- it reads at most 32 MiB of an answer (a speech answer: `BOBR_SPEECH_MAX_BYTES`);
- it decodes the answer strictly: a field api/wire.yaml does not define fails the attempt with `bad_output`;
- it checks the answer as it checks any vendor's, for example every [evaluation check](types.md#evaluation);
- the server cannot claim bobr's own error kinds, such as `budget` or `circuit_open`.

bobr does not read `GET /types` when it calls the server. Give a model on a wire vendor only the types its server serves.

## Check a server

`bobr wire check <base-url>` runs the protocol's conformance cases against a server before you connect it. It is a local command: it calls no bobr. It first calls `GET /types`, then the case of each type the server lists, then four cases every server runs:

| Case | What it checks |
| -- | -- |
| `types` | `GET /types` lists types the protocol defines |
| `chat_ok`, `chat_stream_ok`, `embedding_ok`, `rerank_ok`, `transcription_ok`, `speech_ok`, `ocr_ok`, `image_ok`, `evaluation_ok` | one valid request of the type gets a valid answer |
| `error_envelope` | a malformed JSON body on the first type's path answers 400 with the envelope, kind `bad_request` |
| `rate_limit` | the test header with `rate_limit` answers 429 with the envelope, kind `rate_limit`, and `Retry-After` in whole seconds |
| `slow` | the test header with `slow` waits 1 second, then answers |
| `usage_form` | every JSON answer above carried a usage bobr accepts; it sends no request |

The test header is `X-Bobr-Wire-Test` (the `WireTest` header parameter of [api/wire.yaml](../../api/wire.yaml)). bobr never sends it on a call.

`--key -` reads the server's key from the first line of standard input and sends it as `Authorization: Bearer <key>`. The fake vendor serves every wire path under `/wire`. Started as in the [mapped walkthrough](mapped.md#walkthrough), with `-key k-j`:

```sh
printf k-j | bobr wire check http://127.0.0.1:9901/wire --key -
```

```text
PASS  types  2 ms
PASS  chat_ok  0 ms
PASS  chat_stream_ok  0 ms
PASS  embedding_ok  0 ms
PASS  rerank_ok  0 ms
PASS  transcription_ok  0 ms
PASS  speech_ok  0 ms
PASS  ocr_ok  0 ms
PASS  image_ok  0 ms
PASS  evaluation_ok  0 ms
PASS  error_envelope  0 ms
PASS  rate_limit  0 ms
PASS  slow  1004 ms
PASS  usage_form  0 ms
14 of 14 cases passed
```

With `--json` it prints `base_url`, `.passed` (the cases that passed), `.total` (the cases run), `.types` (the types it ran, from `GET /types`) and `cases`, each with its `name`, `type`, `passed`, `message` and `ms`.

| Exit | When |
| -- | -- |
| 0 | every case passed |
| 7 | a case failed; each failed case prints a `FAIL` line with what was wrong |
| 8 | the server gave no HTTP answer, such as a refused connection |
| 1 | the key on standard input could not be read, or was empty |
| 2 | a usage error, such as no base URL; nothing was sent |

## Add the vendor

```sh
bobr vendor add fake-w --adapter wire --base-url http://127.0.0.1:9901/wire --reason "a wire vendor"
printf k-j | bobr vendor key set fake-w --value - --reason "the fake-w key"
bobr model add judge-w --tier fake-w --type evaluation --reason "a judge on the wire vendor"
bobr price set judge-w --per-unit 0.0001 --unit-kind vendor_unit --reason "fake-w bills vendor units"
bobr op add lead.tier --group leads --type evaluation --model judge-w --reason "tier leads on fake-w"
```

A call of `lead.tier` then goes to `POST http://127.0.0.1:9901/wire/evaluate`. The fake answers a choice with its first option at 0.7 and a score with its middle level, and bills 100 units per pair:

```json
{"id": "01a21713-e286-71ef-bd23-7c0ffa6f6c5e",
 "verdicts": [{"item": "lead-1", "answers": [
   {"question": "size", "kind": "choice", "choice": "small", "probabilities": {"large": 0.15000000000000002, "mid": 0.15000000000000002, "small": 0.7}, "confidence": 0.7},
   {"question": "fit", "kind": "score", "probabilities": {"fair": 0.6, "good": 0.2, "poor": 0.2}, "score": 1, "level": "fair"}]}],
 "usage": {"input_tokens": 0, "cache_read_tokens": 0, "cache_write_tokens": 0, "cache_write_long_tokens": 0,
           "reasoning_tokens": 0, "output_tokens": 0, "units": 200, "unit_kind": "vendor_unit"}}
```

## A minimal server

This server, in Python with the standard library only, serves evaluation and nothing else. Its judge is a stand-in for your model:

```python
# judge_wire.py: a wire server that serves evaluation only.
import json, os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

KEY = os.environ["JUDGE_KEY"]  # the key bobr sends as Authorization: Bearer <key>


def judge(item, q):
    # Your model goes here. This one says yes to short texts.
    if q["kind"] == "boolean":
        p = 0.9 if len(item.get("text", "")) < 200 else 0.1
        return {"question": q["id"], "kind": "boolean", "boolean": p >= 0.5, "probability": p}
    if q["kind"] == "choice":
        return {"question": q["id"], "kind": "choice", "choice": q["options"][0]}
    return {"question": q["id"], "kind": "score", "score": 0, "level": q["levels"][0]}


class Judge(BaseHTTPRequestHandler):
    def send(self, status, body):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def fail(self, status, kind, message):
        self.send(status, {"error": {"kind": kind, "message": message}})

    def allowed(self):
        if self.headers.get("Authorization") == "Bearer " + KEY:
            return True
        self.fail(401, "auth", "unknown key")
        return False

    def do_GET(self):
        if not self.allowed():
            return
        if self.path != "/types":
            return self.fail(404, "unavailable", "no such path")
        self.send(200, {"types": ["evaluation"]})

    def do_POST(self):
        if not self.allowed():
            return
        if self.path != "/evaluate":
            return self.fail(404, "unavailable", "no such path")
        try:
            req = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        except ValueError:
            return self.fail(400, "bad_request", "the body is not JSON")
        verdicts = [{"item": it["id"], "answers": [judge(it, q) for q in req["questions"]]} for it in req["items"]]
        self.send(200, {"verdicts": verdicts, "usage": {"units": len(req["items"]), "unit_kind": "item"}})


ThreadingHTTPServer(("127.0.0.1", 9000), Judge).serve_forever()
```

Run it with a fresh key and check it:

```sh
export JUDGE_KEY=$(openssl rand -hex 16)
python3 judge_wire.py &
printenv JUDGE_KEY | bobr wire check http://127.0.0.1:9000 --key -
```

```text
PASS  types  1 ms
PASS  evaluation_ok  1 ms
PASS  error_envelope  1 ms
FAIL  rate_limit  status 200, want 429: "{\"types\": [\"evaluation\"]}"
FAIL  slow  answered in 0 ms, want at least 1000 ms
PASS  usage_form  0 ms
4 of 6 cases passed
```

It exits 7. The server answers every call bobr makes; the two cases it fails test how it answers the test header. To pass them, read that header and answer `rate_limit` and `slow` as api/wire.yaml says. Then add it as a vendor with `--adapter wire --base-url http://127.0.0.1:9000`, and store the same key with `printenv JUDGE_KEY | bobr vendor key set <name> --value - --reason "the judge key"`.

## Next

- [mapped vendors](mapped.md): a vendor with a JSON API of its own, described as data, with no server to run.
- [Model types](types.md): the requests and answers of each type.
