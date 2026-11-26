# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The trace context (R15): a call or stream with no traceparent of its own sends the active OpenTelemetry span's,
results carry trace_id, and a direct call's row carries the span. With the real opentelemetry-api."""

# The tests clear the module's cached import and read the queue the client keeps.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import asyncio
import json
import sys
from collections.abc import Callable, Iterator
from typing import Any

import httpx
import pytest
from opentelemetry import trace as otel
from opentelemetry.trace import NonRecordingSpan, SpanContext, TraceFlags, TraceState

import bobr
from bobr._core import ledger
from bobr._core import trace as core_trace
from bobr.transport import BobrTransport

URL = "http://bobr.test"
TRACE_ID = "4bf92f3577b34da6a3ce929d0e0e4736"
SPAN_ID = "00f067aa0ba902b7"
TRACEPARENT = f"00-{TRACE_ID}-{SPAN_ID}-01"
CALLERS = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "Say hi"}]

COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}
CHUNKS = (
    b'data: {"choices":[{"index":0,"delta":{"content":"Hello."},"finish_reason":"stop"}]}\n\n'
    b'data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5}}\n\n'
    b"data: [DONE]\n\n"
)
CONFIG: dict[str, Any] = {
    "operation": "support.reply",
    "group": "support",
    "variant": "default",
    "type": "chat",
    "model_name": "small-1",
    "model_version": 1,
    "model": {"price": {"input": 1, "output": 2}, "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "s1"}]}]},
    "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1"}},
    "config_hash": "h1",
}


def span(
    trace_id: int = int(TRACE_ID, 16), span_id: int = int(SPAN_ID, 16), state: TraceState | None = None
) -> NonRecordingSpan:
    ctx = SpanContext(
        trace_id=trace_id,
        span_id=span_id,
        is_remote=True,
        trace_flags=TraceFlags(1),
        trace_state=TraceState([("k", "v")]) if state is None else state,
    )
    return NonRecordingSpan(ctx)


def gateway(seen: list[httpx.Request], *, trace_id: str = TRACE_ID) -> Callable[[httpx.Request], httpx.Response]:
    """bobr answering every chat call, and a stream when it asks for one, with X-Bobr-Trace-Id. seen gets the chat
    calls only, not the refresh that follows a success."""

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path != "/v1/chat/completions":
            return httpx.Response(404, json={"error": {"code": "not_found", "message": "no"}})
        seen.append(request)
        headers = {"X-Bobr-Call-Id": "c1", "X-Bobr-Trace-Id": trace_id}
        if json.loads(request.content).get("stream"):
            return httpx.Response(200, headers={**headers, "Content-Type": "text/event-stream"}, content=CHUNKS)
        return httpx.Response(200, headers=headers, json=COMPLETION)

    return handler


def down(seen: list[httpx.Request]) -> Callable[[httpx.Request], httpx.Response]:
    """bobr answers resolve with CONFIG and refuses every call; the vendor answers."""

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.host == "bobr.test":
            if request.url.path == "/admin/v1/resolve":
                return httpx.Response(200, json=CONFIG)
            raise httpx.ConnectError("connection refused", request=request)
        return httpx.Response(200, json=COMPLETION)

    return handler


def client(handler: Callable[[httpx.Request], httpx.Response]) -> bobr.Client:
    return bobr.Client(url=URL, key="k", vendor_keys={"fake-a": "sk-a"}, transport=httpx.MockTransport(handler))


def async_client(handler: Callable[[httpx.Request], httpx.Response]) -> bobr.AsyncClient:
    return bobr.AsyncClient(url=URL, key="k", vendor_keys={"fake-a": "sk-a"}, transport=httpx.MockTransport(handler))


def trace_headers(request: httpx.Request) -> tuple[str | None, str | None]:
    return request.headers.get("traceparent"), request.headers.get("tracestate")


@pytest.fixture(autouse=True)
def fresh_import(monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
    """Each test imports opentelemetry afresh through the SDK's cache."""
    monkeypatch.setattr(core_trace, "_otel_trace", core_trace._NOT_LOADED)
    yield


def test_call_in_an_active_span_sends_its_traceparent() -> None:
    seen: list[httpx.Request] = []
    c = client(gateway(seen))
    with otel.use_span(span(), end_on_exit=False):
        c.call("support.reply", MESSAGES)
        with c.stream("support.reply", MESSAGES) as s:
            assert list(s) == ["Hello."]
        c.operation("support.reply").call(MESSAGES)

    async def run() -> None:
        ac = async_client(gateway(seen))
        with otel.use_span(span(), end_on_exit=False):
            await ac.call("support.reply", MESSAGES)
            async with ac.stream("support.reply", MESSAGES) as s:
                assert [t async for t in s] == ["Hello."]
            await ac.operation("support.reply").call(MESSAGES)
        await ac.close()

    asyncio.run(run())
    assert [trace_headers(q) for q in seen] == [(TRACEPARENT, "k=v")] * 6


def test_callers_traceparent_wins() -> None:
    seen: list[httpx.Request] = []
    c = client(gateway(seen))
    with otel.use_span(span(), end_on_exit=False):
        c.call("support.reply", MESSAGES, traceparent=CALLERS)
        c.call("support.reply", MESSAGES, traceparent=CALLERS, tracestate="mine=1")
        c.call("support.reply", MESSAGES, tracestate="mine=1")  # no traceparent: the span's pair, never the caller's
    c.call("support.reply", MESSAGES, tracestate="mine=1")  # a tracestate never goes without a traceparent
    assert [trace_headers(q) for q in seen] == [
        (CALLERS, None),
        (CALLERS, "mine=1"),
        (TRACEPARENT, "k=v"),
        (None, None),
    ]


def test_no_span_sends_none() -> None:
    seen: list[httpx.Request] = []
    c = client(gateway(seen))
    c.call("support.reply", MESSAGES)
    with otel.use_span(span(trace_id=0), end_on_exit=False):  # an invalid span
        c.call("support.reply", MESSAGES)
    assert [trace_headers(q) for q in seen] == [(None, None)] * 2
    assert core_trace.active_context() == ("", "")


def test_tracestate_travels_only_when_short_and_printable() -> None:
    with otel.use_span(span(state=TraceState()), end_on_exit=False):
        assert core_trace.active_context() == (TRACEPARENT, "")
    long = TraceState([(f"k{i}", "v" * 30) for i in range(20)])  # past 512 bytes as a header
    with otel.use_span(span(state=long), end_on_exit=False):
        assert core_trace.active_context() == (TRACEPARENT, "")
    unflagged = NonRecordingSpan(SpanContext(int(TRACE_ID, 16), int(SPAN_ID, 16), is_remote=False))
    with otel.use_span(unflagged, end_on_exit=False):
        assert core_trace.active_context() == (f"00-{TRACE_ID}-{SPAN_ID}-00", "")


def test_without_opentelemetry(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setitem(sys.modules, "opentelemetry", None)
    monkeypatch.setitem(sys.modules, "opentelemetry.trace", None)
    seen: list[httpx.Request] = []
    c = client(gateway(seen))
    with otel.use_span(span(), end_on_exit=False):  # the module object the test holds still works
        result = c.call("support.reply", MESSAGES)
        assert bobr.headers("support.reply") == {"X-Bobr-Operation": "support.reply"}
    assert result.text == "Hello."
    assert [trace_headers(q) for q in seen] == [(None, None)]
    assert core_trace.active_context() == ("", "")


def test_result_carries_trace_id() -> None:
    c = client(gateway([], trace_id="abc"))
    assert c.call("support.reply", MESSAGES).trace_id == "abc"
    with c.stream("support.reply", MESSAGES) as s:
        list(s)
    assert s.result.trace_id == "abc"
    plain = client(lambda q: httpx.Response(200, json=COMPLETION))
    assert plain.call("support.reply", MESSAGES).trace_id == ""


def test_direct_call_row_carries_the_span() -> None:
    seen: list[httpx.Request] = []
    c = client(down(seen))
    c.resolve("support.reply")
    with otel.use_span(span(), end_on_exit=False):
        result = c.call("support.reply", MESSAGES, session="s1")
    assert (result.via, result.trace_id) == ("direct", TRACE_ID)
    row = c._state.queue[-1]
    assert (row.get("trace_id"), row.get("parent_span_id"), row.get("session_id")) == (TRACE_ID, SPAN_ID, "s1")
    assert "traceparent" not in seen[-1].headers  # the vendor gets no trace context

    result = c.call("support.reply", MESSAGES)
    row = c._state.queue[-1]
    assert result.trace_id == result.call_id.replace("-", "") == row.get("trace_id")
    assert (row.get("parent_span_id", ""), row.get("session_id", "")) == ("", "")

    async def run() -> None:
        ac = async_client(down([]))
        await ac.resolve("support.reply")
        with otel.use_span(span(), end_on_exit=False):
            async with ac.stream("support.reply", MESSAGES, session="s2") as s:
                assert [t async for t in s] == ["Hello."]
        assert (s.result.via, s.result.trace_id) == ("direct", TRACE_ID)
        row = ac._state.queue[-1]
        assert (row.get("trace_id"), row.get("parent_span_id"), row.get("session_id")) == (TRACE_ID, SPAN_ID, "s2")
        await ac.close()

    asyncio.run(run())


def test_transport_answers_a_direct_call_with_its_trace_id() -> None:
    c = client(down([]))
    c.resolve("support.reply")
    http = httpx.Client(transport=BobrTransport(c, inner=httpx.MockTransport(down([]))))
    headers = {**bobr.headers("support.reply", traceparent=TRACEPARENT), "Content-Type": "application/json"}
    for stream in (False, True):
        body = {"messages": MESSAGES, **({"stream": True} if stream else {})}
        resp = http.post(f"{URL}/v1/chat/completions", headers=headers, json=body)
        assert (resp.headers["bobr-via"], resp.headers["x-bobr-trace-id"]) == ("direct", TRACE_ID)
    assert c._state.queue[-1].get("parent_span_id") == SPAN_ID


def test_headers_read_the_span() -> None:
    with otel.use_span(span(), end_on_exit=False):
        assert bobr.headers("support.reply") == {
            "X-Bobr-Operation": "support.reply",
            "traceparent": TRACEPARENT,
            "tracestate": "k=v",
        }
        assert bobr.headers("support.reply", traceparent=CALLERS) == {
            "X-Bobr-Operation": "support.reply",
            "traceparent": CALLERS,
        }
    assert bobr.headers("support.reply", tracestate="k=v") == {"X-Bobr-Operation": "support.reply"}


def test_parent_span_id() -> None:
    assert ledger.parent_span_id(TRACEPARENT) == SPAN_ID
    assert ledger.parent_span_id(f"00-{TRACE_ID}-{'0' * 16}-01") == ""
    assert ledger.parent_span_id(f"01-{TRACE_ID}-{SPAN_ID}-01") == ""
    assert ledger.parent_span_id("") == ""
