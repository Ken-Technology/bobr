---
test: none
---

# Realtime sockets

A realtime socket is a live websocket between your app and a vendor's streaming API, relayed by bobr: live speech to text, text to speech, or a voice agent. bobr holds the vendor key, keeps the vendor's region, applies your privacy requirement, picks the vendor by your operation's route, and writes one ledger row when the socket closes. Messages pass frame for frame: your app speaks the vendor's own socket protocol.

Only the `deepgram` adapter relays sockets today. Every operation, tenant and price on this page is invented.

## Open one

`GET /v1/realtime/{kind}` upgrades to a websocket (RFC 6455). `kind` is `listen` (speech to text: audio in, transcripts out), `speak` (text to speech: text in, audio out) or `agent` (a voice agent: audio both ways on one socket). Another kind answers 404 `not_found`, and a request that is not a websocket upgrade answers 400 `invalid`.

| Header | What it does |
| -- | -- |
| `Authorization: Bearer <key>` | a key that may call, as on any call |
| `X-Bobr-Operation` | the operation; its route picks the vendor |
| `X-Bobr-Tenant` | the tenant, for its settings, privacy requirement, own vendor keys and budgets, as on any call |
| `X-Bobr-Privacy` | the call's own privacy requirement: `zdr`, `no-training`, `region=<label>`, comma separated |
| `X-Bobr-Pick` | a model the operation lets a call pick |
| `X-Bobr-Deadline-Ms` | the socket's whole life, from when bobr takes the request to the close, so a rate limit's wait, failed attempts and the dial count against it: 1 to 14400000 (4 hours), default 3600000 (1 hour). Anything else answers 400 `invalid` |

`X-Bobr-Entity`, `X-Bobr-Unit`, `X-Bobr-Run` and `traceparent` work as on any call. `X-Bobr-Reserve-Ms` is ignored: a socket keeps no reserve for a later tier.

The query string holds the vendor's own options, such as `encoding=linear16&sample_rate=16000`. bobr passes the ones the vendor's adapter allows and refuses any other with 400 before it dials. `model` in the query is the call's model, as a body's `model` is on other routes: the operation's registered model wins. It never reaches the vendor: the adapter sends the route's vendor model where the vendor takes one.

The 101 carries `X-Bobr-Call-Id`, `X-Bobr-Vendor` and `X-Bobr-Model`, the vendor's request id header (`dg-request-id` for Deepgram), and `X-Bobr-Rate-Wait` and `X-Bobr-Rate-Limit` when a [rate limit](rate-limits.md) held the socket. Every other answer is an HTTP error in bobr's admin format, `{"error": {"code", "message", "kind"}}`, sent before any upgrade. Most websocket clients cannot read that body, so bobr also puts the code in `X-Bobr-Error` (such as `invalid`, `unauthorized`, `privacy_unmet`, `budget_exceeded`, `limited` or `vendor_error`) and the kind, when there is one, in `X-Bobr-Error-Kind` (such as `rate_limit`).

From a server, with Python's [`websockets`](https://websockets.readthedocs.io/):

```python
import asyncio, json, os
from websockets.asyncio.client import connect
from websockets.exceptions import InvalidStatus

async def main():
    url = os.environ["BOBR_URL"].replace("http", "ws", 1) + "/v1/realtime/listen?encoding=linear16&sample_rate=16000"
    headers = {
        "Authorization": "Bearer " + os.environ["BOBR_KEY"],
        "X-Bobr-Operation": "calls.listen",
        "X-Bobr-Tenant": "acme",
        "X-Bobr-Privacy": "no-training",
    }
    try:
        async with connect(url, additional_headers=headers, max_size=1 << 20) as ws:
            print(ws.response.headers["X-Bobr-Call-Id"], ws.response.headers["X-Bobr-Vendor"])
            with open("call.raw", "rb") as audio:  # 16 kHz mono linear16
                while chunk := audio.read(3200):  # 100 ms of audio
                    await ws.send(chunk)
            await ws.send(json.dumps({"type": "CloseStream"}))
            async for msg in ws:  # transcripts, then Metadata; ends at the vendor's close
                print(msg)
    except InvalidStatus as e:
        h = e.response.headers
        print(e.response.status_code, h.get("X-Bobr-Error"), h.get("X-Bobr-Error-Kind"))

asyncio.run(main())
```

## How the vendor is picked

The operation's route picks the vendor as it does for any call ([Models, vendors and routes](concepts/models-vendors-and-routes.md)), once, before the upgrade. bobr dials the vendor's socket and waits for its 101. A vendor whose upgrade fails (a 429, a 5xx, no answer in time) is a failed attempt with its own row, and the route moves to its next entry by the same rules as a call. Once a vendor's 101 is in, bobr answers the caller's upgrade and nothing fails over after that: a socket that breaks later ends, and the caller opens a new one.

A route entry's `timeout_ms` bounds the dial only: TCP, TLS and the vendor's 101, 30 seconds when the entry sets none. The socket's life bounds it too, so a dial gets the smaller of the life left and that timeout. When the life runs out during a dial, the call ends with 504 `vendor_error`, kind `timeout`, and no later entry is tried. The circuit breaker scores a socket at its 101, as a success, so how a socket ends never opens a circuit.

## The socket's row

A socket writes one row when it closes, with type `realtime`, the fact `realtime=<kind>`, and the time from the start of its dial to its close as the latency. A dial that failed wrote its own row before it, and a socket refused before any dial writes one row with status `refused`. The units depend on the kind:

| Kind | Unit kind | Count |
| -- | -- | -- |
| `listen` | `second` | the audio's duration from the vendor's `Metadata` message; else the audio bobr relayed, read with the query's `encoding` (`linear16`, `linear32`, `mulaw` or `alaw`), `sample_rate` and `channels`; else the socket's life. With `multichannel=true`, each is times the channels |
| `speak` | `character` | the billable characters of the vendor's `SessionMetadata`; else the sum of its `SpeechMetadata` counts, or bobr's own count of the caller's `Speak` texts when that is larger |
| `agent` | `second` | the seconds from the vendor's 101 to the close, with the agent's models as the facts `agent_listen`, `agent_think` and `agent_speak` |

The row's `units_counted` is true when bobr counted rather than read the vendor's own number. [Model types](adapters/types.md#units-and-prices) has the metered query forms and the voice agent's price tiers.

How the socket closed sets the row's status and error kind:

| How it closed | Row |
| -- | -- |
| the caller closed, or its connection dropped | `ok` |
| the vendor closed with 1000, 1001 or 1005 | `ok` |
| the vendor closed with 1002, 1003, 1007, 1008 or 1009 | `error`, `bad_request` |
| the vendor closed with another code, or its connection dropped | `error`, `server_error` |
| the caller broke the protocol or sent a message over 1 MiB | `error`, `bad_request` |
| the vendor broke the protocol or sent a message over 1 MiB | `error`, `bad_output` |
| bobr refused a caller's message (1008) | `error`, `privacy` or `bad_request`, by the check that refused it |
| the socket's life ran out (1001) | `error`, `timeout` |
| bobr stopped and the socket was still open at `BOBR_SHUTDOWN_TIMEOUT` (1001) | `error`, `canceled` |

## Privacy

A privacy requirement, from `X-Bobr-Privacy` or the settings, drops every route entry that does not meet it, as on any call ([Tenancy](tenancy.md)). When none is left, the answer is 400 `privacy_unmet`, nothing is dialed, and the call writes one `refused` row with kind `privacy`.

A `request` claim's headers go on the vendor's handshake. Its body fields go where the vendor takes its options, and only on sockets that need the property the claim offers:

- **listen and speak:** as query parameters, over any value the caller or the vendor's static `query` set. A field must be a string, a number or a boolean, and must not set `model` to another model; anything else fails the attempt with kind `privacy` before the dial, and the route tries its next entry.
- **agent:** at the top level of the caller's first message, over the caller's own value. That message must be the agent's `Settings`. Anything else, such as audio first, closes the socket with 1008 and a `privacy` row, and the vendor gets none of the caller's messages.

On an agent socket under any privacy requirement, whichever claim meets it, bobr also refuses with 1008 whatever could send the conversation to another address: a saved agent configuration, an `endpoint` in a `think` or `speak` block or a function, and a message it cannot read exactly. It refuses a later `Settings` too, which could undo what the first one carried. [Adding a built-in adapter](adapters/built-in.md#privacy-request-claims) has the full list.

The agent's listen, think and speak models run through the vendor: Deepgram calls the providers the `Settings` names, so the conversation's only vendor is Deepgram and the claim that covers it is the Deepgram vendor's, not another model vendor's. Make that claim only with evidence that covers the agent's providers too.

## Limits

- **Message size:** one message is at most 1 MiB either way. A larger one closes the sender's side with 1009 and the other side with 1001.
- **Life:** `X-Bobr-Deadline-Ms`, 1 hour by default and 4 hours at most, counted from the request. When it runs out, both sides get 1001 with the reason "bobr: the socket's time is up".
- **Concurrency:** a route entry's `limits.concurrency` counts a socket for its whole life, from the dial to the close.
- **Budgets:** a hard [budget](budgets.md#hard-budgets) keeps its hold on a socket for the socket's whole life, until its row is written.
- **Rate limits:** a socket is one call ([Rate limits](rate-limits.md)).
- **Per process:** `BOBR_REALTIME_MAX_SOCKETS` (default 256, 1 to 100000) caps the sockets one bobr process holds at once. One over it answers 503 `limited` with `Retry-After: 1` and writes a `refused` row. [`/metrics`](observability.md#metrics) has `bobr_realtime_sockets`, a gauge of the open sockets, and `bobr_realtime_refused_total`, the sockets the cap refused, each by project.

## When bobr stops

When shutdown starts, bobr stops taking sockets: its listener closes, so a proxy sends a new socket to another process, and one that still reaches it is answered 503 `limited`. The open sockets go on relaying, and bobr waits for them to end the way it waits for calls in flight, up to `BOBR_SHUTDOWN_TIMEOUT` (default `120s`). A socket still open then is closed with 1001 and the reason "bobr: the server is stopping", and its row is written before the ledger closes. Its client reconnects, to another process when there is one ([Two processes](run/two-processes.md#stopping-one)).

So with two processes restarted one at a time, an upgrade cuts no socket that ends within `BOBR_SHUTDOWN_TIMEOUT` of its own process's stop. Size the timeout to your sockets: a voice call of a few minutes needs `5m`, and the process manager's stop timeout must stay above it ([Upgrades and migrations](run/upgrades-and-migrations.md#stopping-waits-for-calls-in-flight)). A stop with a socket open takes as long as that socket, up to the timeout.

## Behind a proxy, and from a browser

A reverse proxy in front of bobr must pass the upgrade: HTTP/1.1, with the `Upgrade` and `Connection` headers. Keep its read timeout above the longest silence a socket can have, or the proxy cuts the socket. A load balancer's idle timeout counts the same way. With nginx:

```nginx
location /v1/realtime/ {
    proxy_pass http://bobr;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
}
```

A browser's `WebSocket` cannot send an `Authorization` header, and a bobr key never belongs in a browser anyway. So a browser connects to your own server, with your own sign-in, and your server opens the bobr socket with its key and relays the messages.

## Deepgram

A `deepgram` vendor relays all three kinds:

| Kind | Path | Vendor model | Query bobr passes |
| -- | -- | -- | -- |
| `listen` | `/v1/listen` | Nova and the other v1 models, sent as `model` | `channels`, `diarize`, `dictation`, `encoding`, `endpointing`, `extra`, `filler_words`, `interim_results`, `keyterm`, `keywords`, `language`, `mip_opt_out`, `multichannel`, `numerals`, `profanity_filter`, `punctuate`, `redact`, `replace`, `sample_rate`, `search`, `smart_format`, `tag`, `utterance_end_ms`, `vad_events`, `version` |
| `listen` | `/v2/listen` | a name that starts with `flux`, sent as `model` | `encoding`, `sample_rate`, `eager_eot_threshold`, `eot_threshold`, `eot_timeout_ms`, `keyterm`, `mip_opt_out`, `tag` |
| `speak` | `/v1/speak`, or `/v2/speak` for a name that starts with `flux` | sent as `model` | `encoding`, `sample_rate`, `mip_opt_out`, `tag` |
| `agent` | `/v1/agent/converse` | not sent: the caller's `Settings` picks the models | none |

- **Host:** the vendor's base URL host, so its region, with `https` as `wss` (`http` as `ws`). Deepgram serves the voice agent on `agent.deepgram.com` (and in the EU on `api.eu.deepgram.com`), so an agent operation routes to a vendor with that base URL.
- **Key:** `Authorization: Token <key>`, or the bare key in the vendor's `key_header`.
- **Model:** a listen or speak socket dials the route entry's vendor model, which also picks the path and prices the row. A vendor whose static `query` sets `model` to another model cannot serve one: that attempt is `unavailable` before the dial, and the route tries its next entry. A static `model` equal to the route entry's is sent once, as on a prerecorded call.
- **Query:** `extra`, `keyterm`, `keywords`, `redact`, `replace`, `search` and `tag` may repeat; any other parameter twice is 400. The parameters the meters read must come in one form, such as `true` and not `True` ([Deepgram live listen](adapters/types.md#deepgram-live-listen)). `callback` is refused: it would send the transcript to a third address.
- **speak:** the caller sends JSON text messages only. A binary message closes the socket with 1008 and `bad_request` before the vendor gets any of it.
- **agent:** the socket takes no query, and a vendor with a static `query` cannot serve it: that attempt is `unavailable` before the dial, and the route tries its next entry. Put a `mip_opt_out` there in a `request` claim instead. A caller binary message that is one JSON object closes the socket with 1008, since bobr reads control messages only as text.
- **Refused upgrades** map to error kinds as Deepgram's other error answers do.

## Register a realtime operation

An operation of type `realtime` is written like any other, on a model whose `types` include `realtime`. Two Deepgram vendors, one per host, each with a no-training claim, and one operation per kind:

```sh
bobr group add voice --reason "live voice"
bobr vendor add dg --preset deepgram --reason "live speech"
printf '%s' "$DEEPGRAM_API_KEY" | bobr vendor key set dg --value -
bobr vendor add dg-agent --preset deepgram --base-url https://agent.deepgram.com --reason "voice agents"
printf '%s' "$DEEPGRAM_API_KEY" | bobr vendor key set dg-agent --value -

# Only with your own evidence that Deepgram keeps a request with mip_opt_out=true out of its model training:
bobr set vendor dg --patch '{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true}}}}' --reason "mip_opt_out on request"
bobr set vendor dg-agent --patch '{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true}}}}' --reason "mip_opt_out on request"

bobr model add nova-live --type realtime --tier dg=nova-3
bobr price set nova-live --per-unit 0.0001 --unit-kind second --reason "example rate"
bobr op add calls.listen --group voice --type realtime --model nova-live

bobr model add aura-live --type realtime --tier dg=aura-2-thalia-en
bobr price set aura-live --per-unit 0.00003 --unit-kind character --reason "example rate"
bobr op add calls.speak --group voice --type realtime --model aura-live

bobr model add agent-live --type realtime --tier dg-agent=voice-agent
bobr price set agent-live --per-unit 0.002 --unit-kind second --rule 'agent_think=open_ai/gpt-4o-mini:0.001' --reason "example rates"
bobr op add calls.agent --group voice --type realtime --model agent-live
```

The rates are examples: price each model from your own contract. A `no-training` call on `calls.listen` then sends `mip_opt_out=true` in the socket's query, and one on `calls.agent` gets `"mip_opt_out": true` in its `Settings`. A call without the requirement gets neither.

## Add a vendor

An adapter relays sockets by implementing `core.Relayer` (`Relay(t, req) (*core.RelayPlan, error)`) and listing `realtime` in its types. bobr dials, relays, enforces the limits and writes the row; the plan says where to dial, which headers to send and copy back, how to carry a privacy claim and how to count usage. See [Adding a built-in adapter](adapters/built-in.md#realtime-sockets).
