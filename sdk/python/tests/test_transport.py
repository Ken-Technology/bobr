# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The transport for the official OpenAI client, driven through a real openai.OpenAI and openai.AsyncOpenAI.

Two httpx.MockTransport handlers stand in for the network: the transport's inner one is bobr's chat route
(and any other request the app sends), and the client's own one serves the requests its core makes: the
resolve, the ledger post and the direct call to the vendor.
"""

# pyright: reportPrivateUsage=false, reportTypedDictNotRequiredAccess=false

from __future__ import annotations

import asyncio
import gzip
import json
import re
import zlib
from collections.abc import AsyncIterator, Callable, Iterator, Mapping
from typing import Any, cast
from urllib.parse import parse_qs

import httpx
import openai
import pytest
from openai.types.chat import ChatCompletionMessageParam

import bobr
from bobr._client import _response
from bobr._core import cost, resolve
from bobr._core.call import read_error
from bobr._core.usage import from_openai
from bobr._types import Price, Usage
from bobr.transport import AsyncBobrTransport, BobrTransport, _Ending

URL = "http://bobr.test"
BOBR_KEY = "bobr_test-key-7f3a91"
APP_KEY = "sk-app-key-5c2e08"
OP = "support.triage"
UUID7 = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
MESSAGES: list[ChatCompletionMessageParam] = [{"role": "user", "content": "My invoice is wrong"}]

Handler = Callable[[httpx.Request], httpx.Response]

CONFIG: dict[str, Any] = {
    "operation": OP,
    "group": "support",
    "variant": "default",
    "type": "chat",
    "settings": {"model": "small-1", "max_tokens": 64},
    "model_name": "small-1",
    "model_version": 1,
    "model": {"price": {"input": 1, "output": 2}, "route": [{"vendors": [{"vendor": "fake-a"}]}]},
    "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1"}},
    "config_hash": "h1",
}

GATEWAY_COMPLETION: dict[str, Any] = {
    "id": "chatcmpl-g1",
    "object": "chat.completion",
    "created": 1,
    "model": "small-1",
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "billing"}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5, "total_tokens": 17},
}

GATEWAY_HEADERS = {
    "X-Bobr-Call-Id": "c1",
    "X-Bobr-Vendor": "fake-a",
    "X-Bobr-Model": "small-1",
    "X-Bobr-Variant": "default",
    "X-Bobr-Cost": "0.000022",
}

VENDOR_USAGE: dict[str, Any] = {
    "prompt_tokens": 100,
    "completion_tokens": 20,
    "prompt_tokens_details": {"cached_tokens": 40, "cache_write_tokens": 30},
    "completion_tokens_details": {"reasoning_tokens": 5},
}

VENDOR_COMPLETION: dict[str, Any] = {
    "id": "chatcmpl-v1",
    "object": "chat.completion",
    "created": 2,
    "model": "small-1",
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "refund"}, "finish_reason": "length"}],
    "usage": VENDOR_USAGE,
}

SIX: Usage = {
    "input_tokens": 30,
    "cache_read_tokens": 40,
    "cache_write_tokens": 30,
    "cache_write_long_tokens": 0,
    "reasoning_tokens": 5,
    "output_tokens": 15,
}


def legacy(http: httpx.Client | httpx.AsyncClient) -> Any:
    """http for the official client's http_client: openai 3.x types it as httpx2's client and takes httpx's."""
    return http


def gateway_ok(request: httpx.Request) -> httpx.Response:
    return httpx.Response(200, json=GATEWAY_COMPLETION, headers=GATEWAY_HEADERS)


def refused(request: httpx.Request) -> httpx.Response:
    raise httpx.ConnectError("refused", request=request)


class World:
    """The requests each side saw, and the answers each side gives (a handler each, replaceable)."""

    def __init__(self, gateway: Handler = gateway_ok) -> None:
        self.gateway: Handler = gateway
        self.resolve: Handler = lambda r: httpx.Response(200, json=CONFIG)
        self.ledger: Handler = lambda r: httpx.Response(503, json={"error": {"code": "unavailable"}})
        self.vendor: Handler = lambda r: httpx.Response(200, json=VENDOR_COMPLETION)
        self.gateway_requests: list[httpx.Request] = []
        self.resolves: list[httpx.Request] = []
        self.posts: list[httpx.Request] = []
        self.vendor_requests: list[httpx.Request] = []
        self.unexpected: list[str] = []

    def on_gateway(self, request: httpx.Request) -> httpx.Response:
        self.gateway_requests.append(request)
        return self.gateway(request)

    def on_side(self, request: httpx.Request) -> httpx.Response:
        """The client's own requests: resolve, ledger and the vendor."""
        if request.url.host == "vendor.test":
            self.vendor_requests.append(request)
            return self.vendor(request)
        if request.url.path == "/admin/v1/resolve":
            self.resolves.append(request)
            return self.resolve(request)
        if request.url.path == "/v1/ledger/calls":
            self.posts.append(request)
            return self.ledger(request)
        self.unexpected.append(f"{request.method} {request.url}")
        return httpx.Response(404)

    def client(self, **kw: Any) -> bobr.Client:
        return bobr.Client(
            url=URL,
            key=BOBR_KEY,
            vendor_keys={"fake-a": APP_KEY},
            transport=httpx.MockTransport(self.on_side),
            **kw,
        )

    def openai(self, client: bobr.Client) -> openai.OpenAI:
        """An OpenAI client on an httpx.Client with the transport over client, bobr's side mocked."""
        http = httpx.Client(transport=BobrTransport(client, httpx.MockTransport(self.on_gateway)))
        return openai.OpenAI(base_url=URL + "/v1", api_key=BOBR_KEY, max_retries=0, http_client=legacy(http))

    def async_client(self) -> bobr.AsyncClient:
        return bobr.AsyncClient(
            url=URL, key=BOBR_KEY, vendor_keys={"fake-a": APP_KEY}, transport=httpx.MockTransport(self.on_side)
        )

    def async_openai(self, client: bobr.AsyncClient) -> openai.AsyncOpenAI:
        http = httpx.AsyncClient(transport=AsyncBobrTransport(client, httpx.MockTransport(self.on_gateway)))
        return openai.AsyncOpenAI(base_url=URL + "/v1", api_key=BOBR_KEY, max_retries=0, http_client=legacy(http))


ERRORS: list[BaseException] = []
"""Every error the tests below caught, for test_no_key_in_repr_or_errors."""


def caught(e: BaseException) -> BaseException:
    """Keep e and its chain for the key check, and return it."""
    seen: BaseException | None = e
    while seen is not None and seen not in ERRORS:
        ERRORS.append(seen)
        seen = seen.__cause__ or seen.__context__
    return e


def create(oa: openai.OpenAI, **headers: Any) -> Any:
    """One chat completion of OP through oa, with the raw response."""
    return oa.chat.completions.with_raw_response.create(
        model="small-1",
        messages=MESSAGES,
        extra_headers=bobr.headers(OP, **headers),
    )


def resolved(client: bobr.Client) -> None:
    """Cache CONFIG for OP: the world's resolve answers it."""
    client.resolve(OP)


# ---- What passes through ----


def test_other_requests_pass_through() -> None:
    seen: list[httpx.Request] = []
    answers: list[httpx.Response] = []

    def gateway(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.path == "/v1/models":
            answer = httpx.Response(200, json={"object": "list", "data": []}, headers={"X-Mine": "1"})
        else:
            answer = httpx.Response(
                200, json={"object": "list", "data": [], "model": "e", "usage": {"prompt_tokens": 1, "total_tokens": 1}}
            )
        answers.append(answer)
        return answer

    world = World(gateway)
    client = world.client()
    oa = world.openai(client)
    models = oa.models.with_raw_response.list()
    emb = oa.embeddings.with_raw_response.create(model="e", input="hi")
    assert [(r.method, r.url.path) for r in seen] == [("GET", "/v1/models"), ("POST", "/v1/embeddings")]
    # The very response the inner transport gave, untouched.
    assert models.http_response is answers[0] and emb.http_response is answers[1]
    assert models.headers["x-mine"] == "1"
    assert "bobr-via" not in models.headers and "bobr-via" not in emb.headers
    assert models.http_response.content == answers[0].content
    assert emb.http_response.content == answers[1].content
    assert json.loads(seen[1].content)["input"] == "hi"
    assert world.resolves == [] and world.vendor_requests == [] and world.posts == []

    world.gateway = refused
    resolved(client)
    with pytest.raises(openai.APIConnectionError) as e:
        oa.embeddings.create(model="e", input="hi")
    caught(e.value)
    assert isinstance(e.value.__cause__, httpx.ConnectError)
    assert not isinstance(e.value.__cause__, bobr.Error)
    assert world.vendor_requests == []
    client.close()


def test_pass_through_request_is_unchanged() -> None:
    """The inner transport gets the very request the httpx client built."""
    got: list[httpx.Request] = []

    def gateway(request: httpx.Request) -> httpx.Response:
        got.append(request)
        return httpx.Response(204)

    world = World(gateway)
    transport = BobrTransport(world.client(), httpx.MockTransport(world.on_gateway))
    request = httpx.Request("PUT", URL + "/v1/chat/completions", headers={"X-A": "b"}, content=b"raw")
    response = transport.handle_request(request)
    assert got == [request] and response.status_code == 204 and "bobr-via" not in response.headers


def test_chat_to_another_host_passes_through() -> None:
    world = World()
    client = world.client()
    resolved(client)
    http = httpx.Client(transport=BobrTransport(client, httpx.MockTransport(world.on_gateway)))
    oa = openai.OpenAI(base_url="http://other.test/v1", api_key="other", max_retries=0, http_client=legacy(http))
    raw = oa.chat.completions.with_raw_response.create(
        model="small-1", messages=MESSAGES, extra_headers=bobr.headers(OP)
    )
    assert world.gateway_requests[0].url.host == "other.test"
    assert "bobr-via" not in raw.headers
    world.gateway = refused
    with pytest.raises(openai.APIConnectionError) as e:
        oa.chat.completions.create(model="small-1", messages=MESSAGES, extra_headers=bobr.headers(OP))
    caught(e.value)
    assert isinstance(e.value.__cause__, httpx.ConnectError)
    assert world.vendor_requests == [] and world.resolves[1:] == []
    client.close()


# ---- The gateway answers ----


def test_gateway_answer_then_bookkeeping() -> None:
    sent: list[bytes] = []

    def gateway(request: httpx.Request) -> httpx.Response:
        sent.append(request.content)
        return gateway_ok(request)

    world = World(gateway)
    client = world.client()
    oa = world.openai(client)
    raw = create(oa, tenant="t1", variant="cand")
    assert raw.http_response.content == httpx.Response(200, json=GATEWAY_COMPLETION).content
    assert raw.headers["bobr-via"] == "gateway"
    assert raw.headers["x-bobr-call-id"] == "c1"
    assert raw.parse().choices[0].message.content == "billing"
    request = world.gateway_requests[0]
    assert request.headers["authorization"] == f"Bearer {BOBR_KEY}"
    assert request.headers["x-bobr-operation"] == OP
    assert json.loads(sent[0]) == {"model": "small-1", "messages": MESSAGES}
    # The refresh started inside create; flush waits for it.
    assert client.flush() == 0
    assert len(world.resolves) == 1
    query = parse_qs(world.resolves[0].url.query.decode())
    assert query == {"operation": [OP], "type": ["chat"], "model": ["small-1"], "tenant": ["t1"], "variant": ["cand"]}

    create(oa)  # no variant: the stable config
    client.flush()
    assert len(world.resolves) == 2
    query = parse_qs(world.resolves[1].url.query.decode())
    assert query["fallback"] == ["true"] and "variant" not in query and "tenant" not in query

    create(oa)  # the config is fresh now: no refresh
    client.flush()
    assert len(world.resolves) == 2
    client.close()


def test_bookkeeping_never_fails_the_call(monkeypatch: pytest.MonkeyPatch) -> None:
    # The config cache reads the test's clock, never the wall clock: the config ages only when the test moves it.
    clock_ms = [1_000_000]
    monkeypatch.setattr(resolve, "_now_ms", lambda: clock_ms[0])
    world = World()
    client = world.client(resolve_ttl=1)
    oa = world.openai(client)
    resolved(client)
    world.gateway = refused
    create(oa)  # a direct call: one row queued
    clock_ms[0] += 1001  # past the TTL, so the second call starts a refresh
    world.gateway = gateway_ok
    world.resolve = lambda r: httpx.Response(500)

    def no_answer(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("no ledger", request=request)

    world.ledger = no_answer
    raw = create(oa)
    assert raw.parse().choices[0].message.content == "billing"
    assert client.flush() == 1  # the row stays queued
    assert len(world.resolves) == 2 and len(world.posts) >= 1
    client.close()


def test_no_fallback_on_bobr_error() -> None:
    world = World(
        lambda r: httpx.Response(429, json={"error": {"code": "rate_limit"}}, headers={"X-Bobr-Call-Id": "c9"})
    )
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    with pytest.raises(openai.RateLimitError) as e:
        create(oa)
    caught(e.value)
    assert e.value.response.headers["bobr-via"] == "gateway"
    r = cast(httpx.Response, e.value.response)
    assert read_error(_response(r, r.content)).code == "rate_limit"  # R4 read from it
    client.flush()
    assert world.vendor_requests == [] and len(world.resolves) == 1  # the resolve above, no refresh
    client.close()


# ---- The gateway is down ----


def check_direct_headers(h: Mapping[str, str]) -> None:
    usd, source = cost.cost(cast(Price, CONFIG["model"]["price"]), None, SIX)
    assert (usd, source) == (0.00014, "estimate")
    assert UUID7.match(h["x-bobr-call-id"])
    assert h["x-bobr-vendor"] == "fake-a"
    assert h["x-bobr-model"] == "small-1"
    assert h["x-bobr-variant"] == "default"
    assert h["x-bobr-cost"] == "0.00014" and float(h["x-bobr-cost"]) == usd
    assert h["x-bobr-fell-back"] == "false"
    assert h["bobr-via"] == "direct"


def test_fallback_on_no_answer() -> None:
    world = World(refused)
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    raw = create(oa, tenant="", unit="u1")
    completion = raw.parse()
    assert len(world.vendor_requests) == 1
    vendor = world.vendor_requests[0]
    assert str(vendor.url) == "https://vendor.test/v1/chat/completions"
    assert vendor.headers["authorization"] == f"Bearer {APP_KEY}"
    body = json.loads(vendor.content)
    assert "stream" not in body and body["max_tokens"] == 64 and body["messages"] == MESSAGES
    assert completion.choices[0].message.content == "refund"
    assert completion.choices[0].finish_reason == "length"
    assert completion.usage is not None
    assert from_openai(completion.usage.model_dump()) == SIX
    assert completion.id == "chatcmpl-" + raw.headers["x-bobr-call-id"]
    assert completion.model == "small-1"
    check_direct_headers(raw.headers)
    assert raw.headers["content-type"] == "application/json"
    assert client.flush() == 1  # the ledger refuses: the row stays queued
    row = client._state.queue[0]
    assert (row["source"], row["unit_key"], row["call_id"]) == ("ingest", "u1", raw.headers["x-bobr-call-id"])
    client.close()


def test_fallback_on_proxy_answer() -> None:
    world = World(lambda r: httpx.Response(503, text="gateway unavailable"))
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    raw = create(oa)
    assert raw.parse().choices[0].message.content == "refund"
    assert raw.headers["bobr-via"] == "direct"
    assert len(world.vendor_requests) == 1

    world.gateway = lambda r: httpx.Response(
        502, json={"error": {"code": "server_error"}}, headers={"X-Bobr-Call-Id": "c2"}
    )
    with pytest.raises(openai.InternalServerError) as e:
        create(oa)
    caught(e.value)
    assert e.value.status_code == 502
    assert len(world.vendor_requests) == 1
    client.close()


def test_no_fallback_on_timeout_or_401() -> None:
    def slow(request: httpx.Request) -> httpx.Response:
        raise httpx.ReadTimeout("slow", request=request)

    world = World(slow)
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    with pytest.raises(openai.APITimeoutError) as e:
        create(oa)
    caught(e.value)
    assert isinstance(e.value.__cause__, httpx.ReadTimeout)
    world.gateway = lambda r: httpx.Response(401, json={"error": {"code": "unauthorized", "message": "bad key"}})
    with pytest.raises(openai.AuthenticationError) as e2:
        create(oa)
    caught(e2.value)
    assert world.vendor_requests == []
    client.close()


def test_unsendable_request_is_not_a_fallback() -> None:
    def bad(request: httpx.Request) -> httpx.Response:
        raise httpx.LocalProtocolError(f"Illegal header value b'Bearer {BOBR_KEY}\\n'", request=request)

    world = World(bad)
    client = world.client()
    resolved(client)
    with pytest.raises(openai.APIConnectionError) as e:
        create(world.openai(client))
    caught(e.value)
    assert BOBR_KEY not in repr(e.value.__cause__) and e.value.__cause__ is not None
    assert e.value.__cause__.__cause__ is None and e.value.__cause__.__context__ is None
    assert world.vendor_requests == []
    client.close()


def stream_chunks(oa: openai.OpenAI) -> tuple[list[Any], Mapping[str, str]]:
    stream = oa.chat.completions.create(
        model="small-1",
        messages=MESSAGES,
        stream=True,
        stream_options={"include_usage": True},
        extra_headers=bobr.headers(OP),
    )
    chunks = list(stream)
    stream.close()
    return chunks, stream.response.headers


def test_stream_fallback_is_sse() -> None:
    world = World(refused)
    client = world.client()
    resolved(client)
    chunks, headers = stream_chunks(world.openai(client))
    texts = [c.choices[0].delta.content for c in chunks if c.choices and c.choices[0].delta.content]
    assert texts == ["refund"]
    assert [c.choices[0].finish_reason for c in chunks] == [None, "length"]
    assert chunks[-1].usage is not None and from_openai(chunks[-1].usage.model_dump()) == SIX
    assert chunks[0].id == "chatcmpl-" + headers["x-bobr-call-id"]
    assert headers["content-type"] == "text/event-stream"
    check_direct_headers(headers)
    assert len(world.vendor_requests) == 1
    assert "stream" not in json.loads(world.vendor_requests[0].content)
    client.close()


def sse_stream(request: httpx.Request) -> httpx.Response:
    chunk = {
        "id": "chatcmpl-g2",
        "object": "chat.completion.chunk",
        "created": 1,
        "model": "small-1",
        "choices": [{"index": 0, "delta": {"content": "bill"}, "finish_reason": None}],
    }
    last = {**chunk, "choices": [{"index": 0, "delta": {"content": "ing"}, "finish_reason": "stop"}]}

    body = f"data: {json.dumps(chunk)}\n\ndata: {json.dumps(last)}\n\ndata: [DONE]\n\n".encode()
    headers = {"Content-Type": "text/event-stream", **GATEWAY_HEADERS}
    # A stream, not content: the transport sees an unread body, as from the network.
    return httpx.Response(200, headers=headers, stream=httpx.ByteStream(body))


def test_stream_bookkeeping_after_read() -> None:
    world = World(sse_stream)
    client = world.client()
    oa = world.openai(client)
    stream = oa.chat.completions.create(
        model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP, tenant="t1")
    )
    assert stream.response.headers["bobr-via"] == "gateway"
    client.flush()
    assert world.resolves == []  # nothing before the app read it
    text = "".join(c.choices[0].delta.content or "" for c in stream)
    assert text == "billing"
    stream.close()
    client.flush()
    assert len(world.resolves) == 1
    assert parse_qs(world.resolves[0].url.query.decode())["tenant"] == ["t1"]

    # A stream the app leaves before its end runs no bookkeeping.
    world.resolves.clear()
    client._state.configs.clear()
    stream = oa.chat.completions.create(model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP))
    stream.close()
    client.flush()
    assert world.resolves == []
    client.close()


def test_stream_error_chunk_runs_no_bookkeeping() -> None:
    def gateway(request: httpx.Request) -> httpx.Response:
        body = b'data: {"error": {"code": "server_error", "message": "vendor broke"}}\n\ndata: [DONE]\n\n'
        return httpx.Response(200, headers={"Content-Type": "text/event-stream", **GATEWAY_HEADERS}, content=body)

    world = World(gateway)
    client = world.client()
    stream = world.openai(client).chat.completions.create(
        model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP)
    )
    with pytest.raises(openai.APIError) as e:
        list(stream)
    caught(e.value)
    stream.close()
    client.flush()
    assert world.resolves == []
    client.close()


class Pieces(httpx.SyncByteStream, httpx.AsyncByteStream):
    """A body sent a few bytes at a time, as a proxy streams it."""

    def __init__(self, body: bytes, size: int = 7) -> None:
        self._pieces = [body[i : i + size] for i in range(0, len(body), size)]

    def __iter__(self) -> Iterator[bytes]:
        yield from self._pieces

    async def __aiter__(self) -> AsyncIterator[bytes]:
        for piece in self._pieces:
            yield piece


def encoded_stream(encoding: str, body: bytes) -> Handler:
    """bobr's answer, an event stream, as a proxy in front of it sends it: compressed with encoding."""
    compress = {"gzip": gzip.compress, "deflate": zlib.compress}[encoding]

    def gateway(request: httpx.Request) -> httpx.Response:
        headers = {"Content-Type": "text/event-stream", "Content-Encoding": encoding, **GATEWAY_HEADERS}
        return httpx.Response(200, headers=headers, stream=Pieces(compress(body)))

    return gateway


def test_compressed_stream_bookkeeping() -> None:
    # A proxy in front of bobr gzips or deflates the event stream: the app reads it decoded, and so does the
    # transport, so the refresh runs after a stream that ended with [DONE], and not after an error chunk.
    plain = sse_stream(httpx.Request("POST", URL)).read()
    error = b'data: {"error": {"code": "server_error", "message": "vendor broke"}}\n\ndata: [DONE]\n\n'
    for encoding in ("gzip", "deflate"):
        world = World(encoded_stream(encoding, plain))
        client = world.client()
        oa = world.openai(client)
        stream = oa.chat.completions.create(
            model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP)
        )
        assert "".join(c.choices[0].delta.content or "" for c in stream) == "billing"
        stream.close()
        client.flush()
        assert len(world.resolves) == 1, encoding

        world.gateway = encoded_stream(encoding, error)
        client._state.configs.clear()
        stream = oa.chat.completions.create(
            model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP)
        )
        with pytest.raises(openai.APIError) as e:
            list(stream)
        caught(e.value)
        stream.close()
        client.flush()
        assert len(world.resolves) == 1, encoding
        client.close()


def test_stream_in_another_encoding_ends_at_its_end() -> None:
    # An encoding the transport does not read: the stream is a success once read to its end, as any body.
    def ending(encoding: str) -> _Ending:
        headers = {"Content-Type": "text/event-stream", "Content-Encoding": encoding}
        return _Ending(httpx.Response(200, headers=headers, stream=httpx.ByteStream(b"")))

    other = ending("br")
    other.saw(b"\x1b\x00\xf8\x25")
    assert not other.ok
    other.end()
    assert other.ok
    broken = ending("gzip")  # a body zlib cannot read is no success
    broken.saw(b"not gzip at all")
    broken.end()
    assert not broken.ok


# ---- Refusals ----


def test_refusals_raise_bobr_errors() -> None:
    # Through http_client() itself, to a loopback port where nothing listens: no config is cached.
    world = World()
    client = bobr.Client(
        url="http://127.0.0.1:1",
        key=BOBR_KEY,
        vendor_keys={"fake-a": APP_KEY},
        transport=httpx.MockTransport(world.on_side),
    )
    oa = openai.OpenAI(
        base_url=client.url + "/v1", api_key=client.key, max_retries=0, http_client=legacy(client.http_client())
    )
    with pytest.raises(openai.APIConnectionError) as e:
        oa.chat.completions.create(model="small-1", messages=MESSAGES, extra_headers=bobr.headers(OP))
    caught(e.value)
    cause = e.value.__cause__
    assert isinstance(cause, bobr.GatewayUnreachable)
    assert (cause.code, cause.status, cause.call_id, cause.retryable) == ("gateway_unreachable", 0, "", False)
    assert "no config is cached" in cause.message
    assert world.vendor_requests == []
    client.close()

    # An endpoint that is not https and not loopback.
    world = World(refused)
    world.resolve = lambda r: httpx.Response(
        200, json={**CONFIG, "vendors": {"fake-a": {"adapter": "openai", "base_url": "http://api.example.test/v1"}}}
    )
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    with pytest.raises(openai.APIConnectionError) as e:
        create(oa)
    caught(e.value)
    cause = e.value.__cause__
    assert isinstance(cause, bobr.GatewayUnreachable)
    assert "sends a vendor key only over https or to a loopback address" in cause.message
    assert world.vendor_requests == []

    # No X-Bobr-Operation: nothing is sent and no row is queued.
    with pytest.raises(openai.APIConnectionError) as e:
        oa.chat.completions.create(model="small-1", messages=MESSAGES)
    caught(e.value)
    cause = e.value.__cause__
    assert isinstance(cause, bobr.GatewayUnreachable)
    assert "bobr.headers" in cause.message
    assert world.vendor_requests == [] and client._state.queue == []
    client.close()


def test_unreadable_body_is_refused() -> None:
    world = World(refused)
    client = world.client()
    resolved(client)
    transport = BobrTransport(client, httpx.MockTransport(world.on_gateway))
    for content in (b"not json", b"[]", b'{"messages": "hi"}'):
        request = httpx.Request("POST", URL + "/v1/chat/completions", headers=bobr.headers(OP), content=content)
        with pytest.raises(bobr.GatewayUnreachable) as e:
            transport.handle_request(request)
        caught(e.value)
        assert isinstance(e.value, httpx.TransportError)  # so the official client wraps it
        assert "cannot be read" in e.value.message
    assert world.vendor_requests == [] and client._state.queue == []
    client.close()


TOOLS: list[Any] = [{"type": "function", "function": {"name": "lookup", "parameters": {"type": "object"}}}]
TOOL_HISTORY: list[Any] = [
    *MESSAGES,
    {
        "role": "assistant",
        "content": None,
        "tool_calls": [{"id": "call_1", "type": "function", "function": {"name": "lookup", "arguments": "{}"}}],
    },
    {"role": "tool", "tool_call_id": "call_1", "content": '{"invoice": "late"}'},
]


def test_direct_call_refuses_what_it_cannot_carry() -> None:
    # The direct call sends each message's role and content, the model, max tokens, temperature and reasoning
    # effort. A request that needs more is refused while bobr is down: nothing goes to the vendor or the queue.
    world = World(refused)
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    cases: list[tuple[dict[str, Any], str]] = [
        ({"response_format": {"type": "json_object"}}, "response_format"),
        ({"tools": TOOLS}, "tools"),
        ({"tool_choice": "none"}, "tool_choice"),
        ({"extra_body": {"functions": [TOOLS[0]["function"]]}}, "functions"),
        ({"extra_body": {"function_call": "auto"}}, "function_call"),
        ({"n": 2}, "n other than 1"),
        ({"messages": TOOL_HISTORY}, "a message with tool_calls"),
        ({"messages": [TOOL_HISTORY[2]]}, "a message with role tool"),
        ({"messages": [{"role": "function", "name": "lookup", "content": "{}"}]}, "a message with role function"),
    ]
    for kw, what in cases:
        args: dict[str, Any] = {"model": "small-1", "messages": MESSAGES, "extra_headers": bobr.headers(OP), **kw}
        with pytest.raises(openai.APIConnectionError) as e:
            oa.chat.completions.create(**args)
        caught(e.value)
        cause = e.value.__cause__
        assert isinstance(cause, bobr.GatewayUnreachable), what
        assert cause.message == f"bobr at {URL} is down, and the request uses {what}, which a direct call cannot carry"
    assert world.vendor_requests == [] and client._state.queue == []

    # What a direct call gives anyway still falls back.
    raw = oa.chat.completions.with_raw_response.create(
        model="small-1", messages=MESSAGES, response_format={"type": "text"}, n=1, extra_headers=bobr.headers(OP)
    )
    assert raw.headers["bobr-via"] == "direct" and len(world.vendor_requests) == 1
    client.close()


def test_gateway_carries_tools_then_refreshes() -> None:
    # bobr carries the whole body, so the refusal is the direct call's alone: the refresh after it still runs.
    world = World()
    client = world.client()
    oa = world.openai(client)
    raw = oa.chat.completions.with_raw_response.create(
        model="small-1", messages=TOOL_HISTORY, tools=TOOLS, extra_headers=bobr.headers(OP)
    )
    assert raw.headers["bobr-via"] == "gateway"
    assert json.loads(world.gateway_requests[0].content)["tools"] == TOOLS
    client.flush()
    assert len(world.resolves) == 1
    client.close()


def test_vendor_error_status() -> None:
    world = World(refused)
    world.vendor = lambda r: httpx.Response(
        429, json={"error": {"code": "rate_limit_exceeded", "message": "slow down"}}, headers={"Retry-After": "3"}
    )
    client = world.client()
    resolved(client)
    oa = world.openai(client)
    with pytest.raises(openai.RateLimitError) as e:
        create(oa)
    caught(e.value)
    r = cast(httpx.Response, e.value.response)
    assert r.status_code == 429
    assert r.headers["x-should-retry"] == "false"
    assert r.headers["bobr-via"] == "direct"
    assert "retry-after" not in r.headers and "x-bobr-call-id" not in r.headers
    assert e.value.body == {
        "code": "vendor_error",
        "type": "vendor_error",
        "message": "vendor fake-a answered 429: slow down",
    }
    err = read_error(_response(r, r.content))
    assert isinstance(err, bobr.RateLimited)
    assert (err.code, err.message, err.status, err.retry_after_ms, err.call_id, err.retryable) == (
        "vendor_error",
        "vendor fake-a answered 429: slow down",
        429,
        0,
        "",
        False,
    )
    assert len(client._state.queue) == 1 and client._state.queue[0]["status"] == "error"

    # A vendor that does not answer: the native client's VendorError, wrapped.
    world.vendor = refused
    with pytest.raises(openai.APIConnectionError) as e2:
        create(oa)
    caught(e2.value)
    assert isinstance(e2.value.__cause__, bobr.VendorError) and e2.value.__cause__.status == 0
    assert len(client._state.queue) == 2
    client.close()


def test_cost_text() -> None:
    from bobr.transport import _cost_text

    assert [_cost_text(v) for v in (0.0, 0.000022, 0.00014, 1.0, 12.5, 0.123456789)] == [
        "0",
        "0.000022",
        "0.00014",
        "1",
        "12.5",
        "0.123456789",
    ]


def test_no_key_in_repr_or_errors() -> None:
    world = World(refused)
    world.vendor = lambda r: httpx.Response(401, json={"error": {"message": f"bad key {APP_KEY}"}})
    client = world.client()
    resolved(client)
    with pytest.raises(openai.AuthenticationError) as e:
        create(world.openai(client))  # a vendor that echoes the key it got
    caught(e.value)
    http = client.http_client()
    texts = [repr(BobrTransport(client)), repr(http), repr(client), repr(AsyncBobrTransport(world.async_client()))]
    texts += [str(err) for err in ERRORS] + [repr(err) for err in ERRORS]
    texts += [json.dumps(e.value.body)]
    assert ERRORS  # with the whole file, the errors of the tests above too
    for text in texts:
        assert BOBR_KEY not in text and APP_KEY not in text, text
    http.close()
    client.close()


def test_http_client_is_new_each_time() -> None:
    client = World().client()
    a, b = client.http_client(), client.http_client()
    assert isinstance(a, httpx.Client) and a is not b
    a.close()
    b.close()
    client.close()


# ---- Async ----


def test_async_transport() -> None:
    async def body() -> None:
        world = World()
        client = world.async_client()
        oa = world.async_openai(client)

        # Pass-through.
        world.gateway = lambda r: httpx.Response(
            200, json={"object": "list", "data": [], "model": "e", "usage": {"prompt_tokens": 1, "total_tokens": 1}}
        )
        emb = await oa.embeddings.with_raw_response.create(model="e", input="hi")
        assert "bobr-via" not in emb.headers
        assert world.gateway_requests[-1].url.path == "/v1/embeddings"

        # Through the gateway, then one resolve.
        world.gateway = gateway_ok
        raw = await oa.chat.completions.with_raw_response.create(
            model="small-1", messages=MESSAGES, extra_headers=bobr.headers(OP)
        )
        assert raw.headers["bobr-via"] == "gateway"
        assert raw.parse().choices[0].message.content == "billing"
        assert await client.flush() == 0
        assert len(world.resolves) == 1

        # Down: the direct call.
        world.gateway = refused
        raw = await oa.chat.completions.with_raw_response.create(
            model="small-1", messages=MESSAGES, extra_headers=bobr.headers(OP)
        )
        assert raw.headers["bobr-via"] == "direct"
        assert raw.parse().choices[0].message.content == "refund"
        check_direct_headers(raw.headers)
        assert len(world.vendor_requests) == 1

        # A stream that falls back, then one from the gateway with its bookkeeping after the read.
        stream = await oa.chat.completions.create(
            model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP)
        )
        texts = [c.choices[0].delta.content async for c in stream if c.choices and c.choices[0].delta.content]
        assert texts == ["refund"] and stream.response.headers["bobr-via"] == "direct"
        world.gateway = sse_stream
        client._state.configs.clear()
        stream = await oa.chat.completions.create(
            model="small-1", messages=MESSAGES, stream=True, extra_headers=bobr.headers(OP)
        )
        await client.flush()
        assert len(world.resolves) == 1
        assert "".join([c.choices[0].delta.content or "" async for c in stream]) == "billing"
        await stream.close()
        await client.flush()
        assert len(world.resolves) == 2

        # A body the direct call cannot carry, refused with the config held.
        world.gateway = refused
        sent = len(world.vendor_requests)
        with pytest.raises(openai.APIConnectionError) as e:
            await oa.chat.completions.create(
                model="small-1", messages=MESSAGES, tools=TOOLS, extra_headers=bobr.headers(OP)
            )
        assert isinstance(e.value.__cause__, bobr.GatewayUnreachable)
        assert "the request uses tools" in e.value.__cause__.message
        assert len(world.vendor_requests) == sent

        # A refusal: the bobr error as the cause.
        client._state.configs.clear()
        world.gateway = refused
        with pytest.raises(openai.APIConnectionError) as e:
            await oa.chat.completions.create(model="small-1", messages=MESSAGES, extra_headers=bobr.headers(OP))
        assert isinstance(e.value.__cause__, bobr.GatewayUnreachable)
        assert isinstance(client.http_client(), httpx.AsyncClient)
        await client.close()

    asyncio.run(body())
