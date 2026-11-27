# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A streamed call (R3): the core generator driven by hand, the two Streams with httpx.MockTransport, and the
chunk gap and header wait against a real server on 127.0.0.1 (R6)."""

from __future__ import annotations

import asyncio
import contextlib
import dataclasses
import json
import threading
import time
from collections.abc import AsyncIterator, Callable, Generator, Iterator, Sequence
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any

import httpx
import pytest

import bobr
from bobr import _configfile
from bobr._core import call, fallback, ledger, resolve, sse
from bobr._core import stream as core
from bobr._core.effects import (
    CloseBody,
    Effect,
    HTTPRequest,
    HTTPResponse,
    NoAnswer,
    ReadBody,
    TextEvent,
    WriteFile,
)
from bobr._core.state import State, new_state
from bobr._errors import APIError, AuthError, StreamError, Timeout, UpstreamError
from bobr._types import Result

URL = "http://bobr.test"
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "hi"}]
KINDS = ["sync", "async"]

HEADERS = {
    "content-type": "text/event-stream; charset=utf-8",
    "x-bobr-call-id": "c1",
    "x-bobr-vendor": "fake-a",
    "x-bobr-model": "small-1",
    "x-bobr-variant": "default",
    "x-bobr-cost": "0.5",  # a stream has no cost: the header is not read
}

ZEROS = {
    "input_tokens": 0,
    "cache_read_tokens": 0,
    "cache_write_tokens": 0,
    "cache_write_long_tokens": 0,
    "reasoning_tokens": 0,
    "output_tokens": 0,
}

DONE = b"data: [DONE]\n\n"

DIRECT = Result(
    text="Hi",
    finish_reason="stop",
    usage={},
    call_id="d1",
    vendor="fake-a",
    model="small-1",
    variant="default",
    cost_usd=0.0,
    fell_back=False,
    via="direct",
)


def text(content: str) -> bytes:
    """One SSE chunk with content as its delta."""
    return b"data: " + json.dumps({"choices": [{"index": 0, "delta": {"content": content}}]}).encode() + b"\n\n"


def state() -> State:
    return new_state(URL, "k", None, None, 60.0, 300.0, None, environ={})


def req() -> call.CallRequest:
    return call.CallRequest("support.reply", [{"role": "user", "content": "hi"}])


def ok(**headers: str) -> HTTPResponse:
    return HTTPResponse(200, {**HEADERS, **headers}, b"")


def record_hooks(monkeypatch: pytest.MonkeyPatch) -> list[str]:
    """Replace R7's refresh and R11's post with recorders that yield a WriteFile marker each."""
    seen: list[str] = []

    def maybe_refresh(st: State, r: call.CallRequest) -> Generator[Effect, Any, None]:
        seen.append(f"refresh {r.operation}")
        yield WriteFile("refresh", b"")

    def post_after_success(st: State) -> Generator[Effect, Any, None]:
        seen.append("post")
        yield WriteFile("post", b"")

    monkeypatch.setattr(resolve, "maybe_refresh", maybe_refresh)
    monkeypatch.setattr(ledger, "post_after_success", post_after_success)
    return seen


def record_writes(monkeypatch: pytest.MonkeyPatch) -> list[str]:
    """Replace the config file write the loops perform for a WriteFile with a recorder of its paths."""
    written: list[str] = []

    def write(path: str, data: bytes) -> None:
        written.append(path)

    monkeypatch.setattr(_configfile, "write", write)
    return written


def record_direct(monkeypatch: pytest.MonkeyPatch, result: Result = DIRECT) -> list[str]:
    """Replace the direct call of R8 with a recorder that returns result."""
    calls: list[str] = []

    def direct_call(st: State, r: call.CallRequest) -> Generator[Effect, Any, Result]:
        calls.append(r.operation)
        return result
        yield

    monkeypatch.setattr(fallback, "direct_call", direct_call)
    return calls


def drive(answer: HTTPResponse | NoAnswer, body: Sequence[bytes | NoAnswer]) -> tuple[list[Effect], Result]:
    """Run a stream with answer for its request and body for its ReadBody effects (b"" after the last).

    Returns every effect it yielded and its result; an error it raises goes to the caller.
    """
    gen = core.stream(state(), req())
    pieces = list(body)
    effects: list[Effect] = []
    try:
        effect = next(gen)
        while True:
            effects.append(effect)
            if isinstance(effect, HTTPRequest):
                reply: Any = answer
            elif isinstance(effect, ReadBody):
                reply = pieces.pop(0) if pieces else b""
            else:
                reply = None
            effect = gen.send(reply)
    except StopIteration as stop:
        return effects, stop.value


# ---- The core ----


def test_stream_events_and_result(monkeypatch: pytest.MonkeyPatch) -> None:
    seen = record_hooks(monkeypatch)
    gen = core.stream(state(), req())
    assert next(gen) == HTTPRequest(
        "POST",
        "http://bobr.test/v1/chat/completions",
        call.call_headers(state(), req(), stream=True),
        call.call_body(req(), stream=True),
        stream=True,
    )
    assert gen.send(ok()) == ReadBody()
    assert gen.send(text("Hel")) == TextEvent("Hel")
    assert gen.send(None) == ReadBody()
    assert gen.send(text("lo")) == TextEvent("lo")
    assert gen.send(None) == ReadBody()
    assert gen.send(b'data: {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]}\n\n') == ReadBody()
    usage = b'{"prompt_tokens": 12, "completion_tokens": 5, "prompt_tokens_details": {"cached_tokens": 2}}'
    assert gen.send(b'data: {"choices": [], "usage": ' + usage + b"}\n\n") == ReadBody()
    assert seen == []
    assert gen.send(DONE) == CloseBody()
    assert gen.send(None) == WriteFile("refresh", b"")
    assert gen.send(None) == WriteFile("post", b"")
    with pytest.raises(StopIteration) as stop:
        gen.send(None)
    assert seen == ["refresh support.reply", "post"]
    assert stop.value.value == Result(
        text="Hello",
        finish_reason="stop",
        usage={
            "input_tokens": 10,
            "cache_read_tokens": 2,
            "cache_write_tokens": 0,
            "cache_write_long_tokens": 0,
            "reasoning_tokens": 0,
            "output_tokens": 5,
        },
        call_id="c1",
        vendor="fake-a",
        model="small-1",
        variant="default",
        cost_usd=None,
        fell_back=False,
        via="gateway",
    )


def test_stream_result_defaults_and_headers(monkeypatch: pytest.MonkeyPatch) -> None:
    record_hooks(monkeypatch)
    # No text, no finish reason and no usage: "", "" and six zeros; X-Bobr-Fell-Back: true sets fell_back.
    effects, result = drive(ok(**{"x-bobr-fell-back": "true"}), [DONE])
    assert effects == [effects[0], ReadBody(), CloseBody(), WriteFile("refresh", b""), WriteFile("post", b"")]
    assert (result.text, result.finish_reason, result.usage, result.fell_back) == ("", "", ZEROS, True)
    # Many chunks in one read, a split line, and [DONE] with no line ending at the end of the body.
    effects, result = drive(ok(), [text("a") + text("b")[:9], text("b")[9:] + b"data: [DONE]"])
    assert [e for e in effects if isinstance(e, TextEvent)] == [TextEvent("a"), TextEvent("b")]
    assert result.text == "ab"
    # Text after [DONE] is not read.
    _, result = drive(ok(), [text("a") + DONE + text("late")])
    assert result.text == "a"


def test_stream_error_chunk() -> None:
    with pytest.raises(StreamError) as err:
        drive(ok(), [text("Hel"), b'data: {"error": {"code": "rate_limit", "message": "slow"}}\n\n', DONE])
    e = err.value
    assert (e.code, e.message, e.status, e.call_id) == ("rate_limit", "slow", 200, "c1")
    with pytest.raises(StreamError) as err:
        drive(ok(), [b'data: {"error": {}}\n\n'])
    assert (err.value.code, err.value.message, err.value.status) == ("stream_error", "the stream sent an error", 200)
    _, result = drive(ok(), [b'data: {"error": null}\n\n', b'data: {"error": "x"}\n\n', DONE])  # not an object
    assert result.via == "gateway"


def test_stream_ends_early(monkeypatch: pytest.MonkeyPatch) -> None:
    # A body that ended, and one whose connection broke: one code, and a message that says which.
    ended = "the stream ended before data: [DONE]"
    broke = "the stream broke before data: [DONE]: "
    for body, message in (
        ([text("Hel")], ended),
        ([b"data: [DON"], ended),
        (
            [text("Hel"), NoAnswer(timeout=False, detail="ReadError", text="[Errno 104] reset")],
            broke + "ReadError: [Errno 104] reset",
        ),
        ([text("Hel"), NoAnswer(timeout=False, detail="ReadError")], broke + "ReadError"),
    ):
        with pytest.raises(StreamError) as err:
            drive(ok(), body)
        e = err.value
        assert (e.code, e.message, e.status, e.call_id) == ("stream_error", message, 200, "c1")
    with pytest.raises(StreamError) as err:  # a stall in the body is a broken stream, never a Timeout
        drive(ok(), [text("Hel"), NoAnswer(timeout=True, detail="ReadTimeout")])
    assert type(err.value) is StreamError
    monkeypatch.setattr(sse, "MAX_LINE", 64)
    with pytest.raises(StreamError) as err:
        drive(ok(), [b"data: " + b"x" * 100])
    e = err.value
    assert (e.code, e.message, e.status, e.call_id) == (
        "stream_error",
        "an event line is longer than 16 MiB",
        200,
        "c1",
    )


def test_stream_skips_non_json() -> None:
    body = [b": comment\nevent: x\nid: 1\nretry: 5\n\ndata: hello\n\ndata: [1]\n\ndata: null\n\n", text("ok"), DONE]
    effects, result = drive(ok(), body)
    assert [e for e in effects if isinstance(e, TextEvent)] == [TextEvent("ok")]
    assert result.text == "ok"
    # A chunk with no choices, an empty or non-string content, or a delta that is not an object has no text.
    odd = b'data: {"choices": [{"delta": {"content": ""}}, {"delta": {"content": "second"}}]}\n\n'
    odd += b'data: {"choices": [{"delta": {"content": 5}, "finish_reason": 7}]}\n\n'
    odd += b'data: {"choices": [{"delta": "x"}]}\n\ndata: {"choices": "x"}\n\ndata: {}\n\n'
    effects, result = drive(ok(), [odd, DONE])
    assert not [e for e in effects if isinstance(e, TextEvent)]
    assert (result.text, result.finish_reason) == ("", "")


def test_stream_error_answer(monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)
    headers = {"content-type": "application/json", "x-bobr-call-id": "c1", "retry-after": "2", "x-should-retry": "true"}
    gen = core.stream(state(), req())
    next(gen)
    assert gen.send(HTTPResponse(401, headers, b"")) == ReadBody()
    assert gen.send(b'{"error": {"code": "bad_key", ') == ReadBody()
    assert gen.send(b'"message": "no"}}') == ReadBody()
    assert gen.send(b"") == CloseBody()
    with pytest.raises(AuthError) as err:
        gen.send(None)
    e = err.value
    assert (e.code, e.message, e.status, e.retry_after_ms, e.call_id, e.retryable) == (
        "bad_key",
        "no",
        401,
        2000,
        "c1",
        True,
    )

    # A 200 that is not text/event-stream is read by R4 too.
    with pytest.raises(APIError) as err:
        drive(HTTPResponse(200, {**HEADERS, "content-type": "application/json"}, b""), [b'{"choices": []}'])
    assert (type(err.value), err.value.code, err.value.message, err.value.status) == (
        APIError,
        "http_200",
        "200 OK",
        200,
    )
    with pytest.raises(APIError):
        drive(HTTPResponse(200, {"x-bobr-call-id": "c1"}, b""), [DONE])  # no content type at all

    # A body that breaks while being read gives the error with what was read.
    effects: list[Effect] = []
    with pytest.raises(AuthError) as err:
        gen = core.stream(state(), req())
        effects.append(next(gen))
        effects.append(gen.send(HTTPResponse(401, headers, b"")))
        effects.append(gen.send(b'{"error": {"code": "bad_key", "message": "no"}}'))
        effects.append(gen.send(NoAnswer(timeout=False, detail="ReadError")))
        gen.send(None)
    assert effects[1:] == [ReadBody(), ReadBody(), CloseBody()]
    assert err.value.code == "bad_key"

    # bobr's own 503 carries a call id: an error, not a fallback.
    with pytest.raises(UpstreamError):
        drive(HTTPResponse(503, {"x-bobr-call-id": "c1"}, b""), [b'{"error": {"code": "unavailable"}}'])
    assert calls == []


def test_stream_falls_back(monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)
    effects, result = drive(NoAnswer(timeout=False, detail="ConnectError"), [])
    assert effects[1:] == [TextEvent("Hi")]
    assert result == DIRECT
    effects, result = drive(HTTPResponse(503, {"content-type": "text/html"}, b""), [])
    assert effects[1:] == [CloseBody(), TextEvent("Hi")]  # the proxy's body is closed before the direct call
    assert result == DIRECT
    assert calls == ["support.reply", "support.reply"]

    empty = dataclasses.replace(DIRECT, text="")
    record_direct(monkeypatch, empty)
    effects, result = drive(NoAnswer(timeout=False, detail="ConnectError"), [])
    assert effects[1:] == []  # no text, no text event
    assert result == empty


def test_stream_timeout_no_fallback(monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)
    with pytest.raises(Timeout) as err:
        drive(NoAnswer(timeout=True, detail="ReadTimeout"), [])
    assert (err.value.code, err.value.status) == ("timeout", 0)
    assert calls == []


# ---- The clients, with httpx.MockTransport ----


class Body(httpx.SyncByteStream, httpx.AsyncByteStream):
    """A response body of SSE chunks that records its close, and may break after them."""

    def __init__(self, chunks: list[bytes], error: type[httpx.TransportError] | None = None) -> None:
        self.chunks = chunks
        self.error = error
        self.closed = 0

    def __iter__(self) -> Iterator[bytes]:
        yield from self.chunks
        if self.error:
            raise self.error("broken")

    async def __aiter__(self) -> AsyncIterator[bytes]:
        for chunk in self.chunks:
            yield chunk
        if self.error:
            raise self.error("broken")

    def close(self) -> None:
        self.closed += 1

    async def aclose(self) -> None:
        self.closed += 1


CHUNKS = [
    text("Hel"),
    text("lo"),
    b'data: {"choices": [], "usage": {"prompt_tokens": 12, "completion_tokens": 5}}\n\n',
    DONE,
]


def mock(body: Body, requests: list[httpx.Request], status: int = 200, headers: dict[str, str] | None = None) -> Any:
    """A MockTransport that answers every request with body, and records the requests."""

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        return httpx.Response(status, headers=HEADERS if headers is None else headers, stream=body)

    return httpx.MockTransport(handler)


def check_request(request: httpx.Request) -> None:
    assert (request.method, str(request.url)) == ("POST", "http://bobr.test/v1/chat/completions")
    assert request.headers["accept"] == "text/event-stream"
    assert request.headers["x-bobr-operation"] == "op"
    body = json.loads(request.content)
    assert body["stream"] is True
    assert body["stream_options"] == {"include_usage": True}


def test_client_stream(monkeypatch: pytest.MonkeyPatch) -> None:
    seen = record_hooks(monkeypatch)
    written = record_writes(monkeypatch)
    requests: list[httpx.Request] = []
    body = Body(CHUNKS)
    client = bobr.Client(url=URL, key="k", transport=mock(body, requests))
    messages: list[Any] = [{"role": "user", "content": "hi", "name": "dropped"}]
    s = client.stream("op", messages, tenant="t1")
    assert requests == []  # nothing is sent before the first next
    with s:
        texts = list(s)
        assert texts == ["Hel", "lo"]
        r = s.result
    assert (r.text, r.call_id, r.vendor, r.model, r.variant, r.cost_usd, r.via) == (
        "Hello",
        "c1",
        "fake-a",
        "small-1",
        "default",
        None,
        "gateway",
    )
    assert r.usage == {**ZEROS, "input_tokens": 12, "output_tokens": 5}
    assert len(requests) == 1
    check_request(requests[0])
    assert requests[0].headers["x-bobr-tenant"] == "t1"
    assert json.loads(requests[0].content)["messages"] == [{"role": "user", "content": "hi"}]
    assert body.closed == 1
    assert seen == ["refresh op", "post"]  # the after-success step ran, its effects on the client's loop
    assert written == ["refresh", "post"]
    assert list(s) == []  # a stream is read once
    client.close()


def test_result_before_end() -> None:
    client = bobr.Client(url=URL, key="k", transport=mock(Body(CHUNKS), []))
    with client.stream("op", MESSAGES) as s:
        with pytest.raises(RuntimeError, match="the stream has not ended"):
            _ = s.result
        it = iter(s)
        assert next(it) == "Hel"
        with pytest.raises(RuntimeError, match="the stream has not ended"):
            _ = s.result
        assert list(it) == ["lo"]
        assert s.result.text == "Hello"
    client.close()


def test_close_early() -> None:
    body = Body(CHUNKS)
    client = bobr.Client(url=URL, key="k", transport=mock(body, []))
    with client.stream("op", MESSAGES) as s:
        for t in s:
            assert t == "Hel"
            break
        assert body.closed == 0
    assert body.closed == 1
    s.close()
    s.close()
    assert body.closed == 1
    assert list(s) == []
    with pytest.raises(RuntimeError, match="the stream has not ended"):
        _ = s.result
    # A stream closed before it started sends nothing.
    requests: list[httpx.Request] = []
    unread = bobr.Client(url=URL, key="k", transport=mock(Body(CHUNKS), requests)).stream("op", MESSAGES)
    unread.close()
    assert list(unread) == []
    assert requests == []
    client.close()


def test_error_reaches_reader() -> None:
    body = Body([text("Hel"), b'data: {"error": {"code": "rate_limit", "message": "slow"}}\n\n'])
    client = bobr.Client(url=URL, key="k", transport=mock(body, []))
    texts: list[str] = []
    with pytest.raises(StreamError) as err, client.stream("op", MESSAGES) as s:
        for t in s:
            texts.append(t)
    assert texts == ["Hel"]
    assert (err.value.code, err.value.call_id) == ("rate_limit", "c1")
    assert body.closed == 1
    # An error answer, and a body that breaks after the headers.
    body = Body([b'{"error": {"code": "bad_key", "message": "no"}}'])
    client = bobr.Client(url=URL, key="k", transport=mock(body, [], 401, {"content-type": "application/json"}))
    with pytest.raises(AuthError), client.stream("op", MESSAGES) as s:
        list(s)
    assert body.closed == 1
    body = Body([text("Hel")], httpx.ReadError)
    client = bobr.Client(url=URL, key="k", transport=mock(body, []))
    with pytest.raises(StreamError) as err, client.stream("op", MESSAGES) as s:
        list(s)
    assert err.value.message == "the stream broke before data: [DONE]: ReadError: broken"
    assert body.closed == 1


@pytest.mark.parametrize("kind", KINDS)
def test_client_says_why_a_stream_ended_early(kind: str) -> None:
    """Both clients: a body that ends before [DONE] and one whose connection breaks are both stream_error, and
    the message tells them apart, with the transport error's type and text for a break."""

    async def end(body: Body) -> StreamError:
        transport = mock(body, [])
        with pytest.raises(StreamError) as err:
            if kind == "sync":
                with bobr.Client(url=URL, key="k", transport=transport) as client, client.stream("op", MESSAGES) as s:
                    list(s)
            else:
                async with (
                    bobr.AsyncClient(url=URL, key="k", transport=transport) as client,
                    client.stream("op", MESSAGES) as s,
                ):
                    _ = [t async for t in s]
        return err.value

    ended = asyncio.run(end(Body([text("Hel")])))
    assert (ended.code, ended.message, ended.status) == ("stream_error", "the stream ended before data: [DONE]", 200)
    broke = asyncio.run(end(Body([text("Hel")], httpx.RemoteProtocolError)))
    assert (broke.code, broke.message, broke.status) == (
        "stream_error",
        "the stream broke before data: [DONE]: RemoteProtocolError: broken",
        200,
    )


@pytest.mark.parametrize("kind", KINDS)
def test_client_stream_falls_back(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)

    def refuse(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("refused")

    async def body() -> tuple[list[str], Result]:
        transport = httpx.MockTransport(refuse)
        if kind == "sync":
            with bobr.Client(url=URL, key="k", transport=transport) as client, client.stream("op", MESSAGES) as s:
                return list(s), s.result
        async with (
            bobr.AsyncClient(url=URL, key="k", transport=transport) as client,
            client.stream("op", MESSAGES) as s,
        ):
            return [t async for t in s], s.result

    assert asyncio.run(body()) == (["Hi"], DIRECT)
    assert calls == ["op"]


def test_async_client_stream(monkeypatch: pytest.MonkeyPatch) -> None:
    seen = record_hooks(monkeypatch)
    written = record_writes(monkeypatch)
    requests: list[httpx.Request] = []
    body = Body(CHUNKS)

    async def run() -> tuple[list[str], Result]:
        client = bobr.AsyncClient(url=URL, key="k", transport=mock(body, requests))
        s = client.stream("op", MESSAGES)
        assert requests == []
        async with s:
            with pytest.raises(RuntimeError, match="the stream has not ended"):
                _ = s.result
            texts = [t async for t in s]
            result = s.result
        assert [t async for t in s] == []
        await client.close()
        return texts, result

    texts, r = asyncio.run(run())
    assert texts == ["Hel", "lo"]
    assert (r.text, r.call_id, r.vendor, r.cost_usd, r.via) == ("Hello", "c1", "fake-a", None, "gateway")
    assert r.usage == {**ZEROS, "input_tokens": 12, "output_tokens": 5}
    check_request(requests[0])
    assert body.closed == 1
    assert seen == ["refresh op", "post"]
    assert written == ["refresh", "post"]


def test_async_close_early() -> None:
    body = Body(CHUNKS)

    async def run() -> None:
        client = bobr.AsyncClient(url=URL, key="k", transport=mock(body, []))
        async with client.stream("op", MESSAGES) as s:
            async for t in s:
                assert t == "Hel"
                break
            assert body.closed == 0
        assert body.closed == 1
        await s.aclose()
        await s.aclose()
        assert body.closed == 1
        with pytest.raises(RuntimeError, match="the stream has not ended"):
            _ = s.result
        await client.close()

    asyncio.run(run())


def test_async_error_reaches_reader() -> None:
    body = Body([text("Hel"), b'data: {"error": {"code": "rate_limit", "message": "slow"}}\n\n'])

    async def run() -> list[str]:
        client = bobr.AsyncClient(url=URL, key="k", transport=mock(body, []))
        texts: list[str] = []
        with pytest.raises(StreamError) as err:
            async with client.stream("op", MESSAGES) as s:
                async for t in s:
                    texts.append(t)
        assert err.value.code == "rate_limit"
        broken = Body([text("Hel")], httpx.ReadError)
        client = bobr.AsyncClient(url=URL, key="k", transport=mock(broken, []))
        with pytest.raises(StreamError):
            async with client.stream("op", MESSAGES) as s:
                async for _ in s:
                    pass
        assert broken.closed == 1
        return texts

    assert asyncio.run(run()) == ["Hel"]
    assert body.closed == 1


# ---- The chunk gap and the header wait, against a real server on 127.0.0.1 (R6) ----


@contextlib.contextmanager
def serve(handle: Callable[[BaseHTTPRequestHandler, int], None]) -> Generator[str, None, None]:
    """An HTTP server on 127.0.0.1 that answers each POST with handle(handler, n), n counting from 1."""
    count = [0]

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self) -> None:
            self.rfile.read(int(self.headers.get("Content-Length", "0")))
            count[0] += 1
            with contextlib.suppress(OSError):  # the client hung up
                handle(self, count[0])

        def log_message(self, format: str, *args: Any) -> None:
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    server.daemon_threads = True
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_address[1]}"
    finally:
        server.shutdown()
        server.server_close()


def sse_headers(h: BaseHTTPRequestHandler) -> None:
    h.send_response(200)
    h.send_header("Content-Type", "text/event-stream")
    h.send_header("X-Bobr-Call-Id", "g1")
    h.end_headers()  # HTTP/1.0 with no length: the body runs until the server closes


def gap(h: BaseHTTPRequestHandler, n: int) -> None:
    """Headers and one chunk at once, then a gap of 1.0 second before the second chunk and [DONE]."""
    sse_headers(h)
    h.wfile.write(text("one"))
    h.wfile.flush()
    time.sleep(1.0)
    h.wfile.write(text("two") + DONE)
    h.wfile.flush()


HOLD = 10.0
"""How long held_headers_after_first holds headers the test never releases: far past the client's 0.3 s, so
only a client that waits for the headers gets them, and it fails the test instead of hanging it."""


def held_headers_after_first(release: threading.Event) -> Callable[[BaseHTTPRequestHandler, int], None]:
    """The first stream at once; every later one holds its headers until release is set, or for HOLD seconds."""

    def handle(h: BaseHTTPRequestHandler, n: int) -> None:
        if n > 1:
            release.wait(HOLD)
        sse_headers(h)
        h.wfile.write(text("fast") + DONE)
        h.wfile.flush()

    return handle


def read_stream(kind: str, url: str, times: int = 1) -> list[tuple[list[str], Result]]:
    """Read times streams one after the other on one client with timeout=0.3."""

    async def run() -> list[tuple[list[str], Result]]:
        out: list[tuple[list[str], Result]] = []
        if kind == "sync":
            with bobr.Client(url=url, key="k", timeout=0.3) as client:
                for _ in range(times):
                    with client.stream("op", MESSAGES) as s:
                        out.append((list(s), s.result))
            return out
        async with bobr.AsyncClient(url=url, key="k", timeout=0.3) as client:
            for _ in range(times):
                async with client.stream("op", MESSAGES) as s:
                    out.append(([t async for t in s], s.result))
        return out

    return asyncio.run(run())


@pytest.mark.parametrize("kind", KINDS)
def test_chunk_gap_longer_than_timeout(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    record_hooks(monkeypatch)
    record_writes(monkeypatch)
    with serve(gap) as url:
        start = time.monotonic()
        [(texts, result)] = read_stream(kind, url)
        took = time.monotonic() - start
    assert texts == ["one", "two"]
    assert (result.text, result.call_id, result.via) == ("onetwo", "g1", "gateway")
    assert took >= 0.9  # the gap really passed, three times the timeout


def stalled_error(release: threading.Event) -> Callable[[BaseHTTPRequestHandler, int], None]:
    """A 500 whose JSON body stops halfway, and holds the rest until release is set or HOLD passes."""

    def handle(h: BaseHTTPRequestHandler, n: int) -> None:
        body = json.dumps({"error": {"code": "upstream_error", "message": "the vendor failed"}}).encode()
        h.send_response(500)
        h.send_header("Content-Type", "application/json")
        h.send_header("X-Bobr-Call-Id", "e1")
        h.send_header("Content-Length", str(len(body)))
        h.end_headers()
        h.wfile.write(body[:10])
        h.wfile.flush()
        release.wait(HOLD)
        h.wfile.write(body[10:])
        h.wfile.flush()

    return handle


@pytest.mark.parametrize("kind", KINDS)
def test_error_body_keeps_the_timeout(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    """R6 lifts the timeout for an event stream's body only: a 500 whose body stalls ends after the timeout with
    what was read. The server holds the rest until the client has given up, so no clock decides: a client that
    waited would read the whole body and raise its code, upstream_error."""
    record_hooks(monkeypatch)
    calls = record_direct(monkeypatch)
    release = threading.Event()
    with serve(stalled_error(release)) as url:
        try:
            with pytest.raises(bobr.APIError) as err:
                read_stream(kind, url)
        finally:
            release.set()
    assert (err.value.code, err.value.status, err.value.call_id) == ("http_500", 500, "e1")
    assert calls == []


@pytest.mark.parametrize("kind", KINDS)
def test_header_wait_still_bounded(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    record_hooks(monkeypatch)
    record_writes(monkeypatch)
    calls = record_direct(monkeypatch)
    release = threading.Event()
    with serve(held_headers_after_first(release)) as url:
        # The first stream lifts its own body's timeout; the second, on the same client, still gives up after
        # 0.3 s. The server holds its headers until the client has given up, so no clock decides the outcome:
        # a client that waited for them would get them after HOLD seconds and raise nothing.
        try:
            with pytest.raises(bobr.Timeout) as err:
                read_stream(kind, url, times=2)
        finally:
            release.set()  # the held handler ends now, so the server closes at once
    assert (err.value.code, err.value.status) == ("timeout", 0)
    assert calls == []
