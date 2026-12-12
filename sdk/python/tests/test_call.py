# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The core of a call, with no network: ids, usage, state, headers, body, the readers, R5 and the call generator."""

from __future__ import annotations

import json
import re
import time
from collections.abc import Generator
from typing import Any

import pytest

from bobr import _errors
from bobr._core import call, fallback, ledger, resolve
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, WaitBackground
from bobr._core.ids import uuid7
from bobr._core.state import State, new_state
from bobr._core.usage import from_openai
from bobr._errors import (
    APIError,
    AuthError,
    BadResponse,
    GatewayUnreachable,
    InvalidRequest,
    RateLimited,
    Timeout,
    UpstreamError,
)
from bobr._types import Result

UUID7 = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

COMPLETION: dict[str, Any] = {
    "id": "chatcmpl-1",
    "object": "chat.completion",
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5, "total_tokens": 17},
}

BOBR_HEADERS = {
    "x-bobr-call-id": "c1",
    "x-bobr-vendor": "fake-a",
    "x-bobr-model": "small-1",
    "x-bobr-variant": "default",
    "x-bobr-cost": "0.000022",
}


def state(**kw: Any) -> State:
    args: dict[str, Any] = {
        "url": "http://bobr.test",
        "key": "k",
        "vendor_keys": None,
        "vendor_hosts": None,
        "timeout": 60.0,
        "resolve_ttl": 300.0,
        "config_path": None,
        "environ": {},
    }
    args.update(kw)
    return new_state(**args)


def req(**kw: Any) -> call.CallRequest:
    return call.CallRequest("support.reply", [{"role": "user", "content": "hi"}], **kw)


def ok(body: Any = COMPLETION, **headers: str) -> HTTPResponse:
    return HTTPResponse(200, {**BOBR_HEADERS, **headers}, json.dumps(body).encode())


def answer(status: int, body: bytes = b"", **headers: str) -> HTTPResponse:
    return HTTPResponse(status, {k.replace("_", "-"): v for k, v in headers.items()}, body)


def finish(gen: Generator[Effect, Any, Any], value: Any) -> Any:
    """Send value into gen and return what it returns; fail when it yields again."""
    with pytest.raises(StopIteration) as stop:
        gen.send(value)
    return stop.value.value


def test_uuid7_shape() -> None:
    ids = [uuid7() for _ in range(1000)]
    now_ms = time.time() * 1000
    for i in ids:
        assert UUID7.match(i), i
        ms = int(i.replace("-", "")[:12], 16)
        assert abs(ms - now_ms) < 1000
    assert len(set(ids)) == len(ids)


def test_usage_r10() -> None:
    u = from_openai(
        {
            "prompt_tokens": 100,
            "completion_tokens": 40,
            "prompt_tokens_details": {"cached_tokens": 30, "cache_write_tokens": 20},
            "completion_tokens_details": {"reasoning_tokens": 15},
        }
    )
    assert u == {
        "input_tokens": 50,
        "cache_read_tokens": 30,
        "cache_write_tokens": 20,
        "cache_write_long_tokens": 0,
        "reasoning_tokens": 15,
        "output_tokens": 25,
    }
    zeros = {
        "input_tokens": 0,
        "cache_read_tokens": 0,
        "cache_write_tokens": 0,
        "cache_write_long_tokens": 0,
        "reasoning_tokens": 0,
        "output_tokens": 0,
    }
    not_usage: list[object] = [None, {}, "usage", [1, 2]]
    for bad in not_usage:
        assert from_openai(bad) == zeros
    over = from_openai({"prompt_tokens": 10, "prompt_tokens_details": {"cached_tokens": 30}})
    assert (over.get("input_tokens"), over.get("cache_read_tokens")) == (0, 30)
    assert from_openai({"prompt_tokens": 12.0, "completion_tokens": 5}).get("input_tokens") == 0
    assert from_openai({"prompt_tokens": "12", "completion_tokens": True}) == zeros


def test_new_state_defaults() -> None:
    s = new_state(None, None, None, None, 60.0, 300.0, None, environ={})
    assert (s.url, s.key, s.vendor_keys, s.vendor_hosts, s.config_path) == ("http://127.0.0.1:8080", "", {}, {}, None)
    env = {"BOBR_URL": "http://h:1/", "BOBR_KEY": "k"}
    s = new_state(None, None, None, None, 60.0, 300.0, None, environ=env)
    assert (s.url, s.key) == ("http://h:1", "k")
    s = new_state("http://arg:2//", "k2", None, None, 60.0, 300.0, None, environ=env)
    assert (s.url, s.key) == ("http://arg:2", "k2")
    vendor_keys = {"fake-a": "sk-fake-a"}
    s = new_state(None, None, vendor_keys, {"fake-a": "127.0.0.1"}, 5.0, 10.0, "/tmp/c.json", environ={})
    assert s.vendor_keys == vendor_keys
    assert s.vendor_keys is not vendor_keys
    assert (s.vendor_hosts, s.timeout, s.resolve_ttl, s.config_path) == (
        {"fake-a": "127.0.0.1"},
        5.0,
        10.0,
        "/tmp/c.json",
    )
    for timeout, ttl in ((0, 300.0), (-1, 300.0), (float("nan"), 300.0), (60.0, 0), (60.0, -5)):
        with pytest.raises(ValueError):
            new_state(None, None, None, None, timeout, ttl, None, environ={})
    assert new_state("https://h", None, None, None, 60.0, 300.0, None, environ={}).url == "https://h"
    # A URL httpx cannot send to fails here, never at the first call as a gateway that is down (R5).
    for bad in ("127.0.0.1:8080", "localhost:8080", "ftp://h", "http://", "/v1"):
        with pytest.raises(ValueError) as e:
            new_state(bad, None, None, None, 60.0, 300.0, None, environ={})
        assert str(e.value) == "bobr's URL must be an absolute http or https URL, like http://127.0.0.1:8080"
        with pytest.raises(ValueError):
            new_state(None, None, None, None, 60.0, 300.0, None, environ={"BOBR_URL": bad})


def test_api_error_classes() -> None:
    cases: list[tuple[int, type[APIError]]] = [
        (401, AuthError),
        (403, AuthError),
        (429, RateLimited),
        (400, InvalidRequest),
        (404, InvalidRequest),
        (422, InvalidRequest),
        (502, UpstreamError),
        (503, UpstreamError),
        (504, UpstreamError),
        (500, APIError),
        (418, APIError),
    ]
    for status, cls in cases:
        e = _errors.api_error("c", "m", status=status, retry_after_ms=1000, call_id="id", retryable=True)
        assert type(e) is cls, status
        assert (e.code, e.message, e.status, e.retry_after_ms, e.call_id, e.retryable) == (
            "c",
            "m",
            status,
            1000,
            "id",
            True,
        )


def test_scope_headers() -> None:
    assert call.scope_headers(
        "op",
        tenant="t",
        entity="e",
        unit="u",
        session="s",
        variant="v",
        run="r",
        traceparent="00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
    ) == {
        "X-Bobr-Operation": "op",
        "X-Bobr-Tenant": "t",
        "X-Bobr-Entity": "e",
        "X-Bobr-Unit": "u",
        "X-Bobr-Session": "s",
        "X-Bobr-Variant": "v",
        "X-Bobr-Run": "r",
        "traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
    }
    assert call.scope_headers("op", tenant="", entity=None, unit="", session=None) == {"X-Bobr-Operation": "op"}


def test_call_headers_and_body() -> None:
    s = state()
    h = call.call_headers(s, req(tenant="t1"))
    assert h == {
        "Authorization": "Bearer k",
        "Content-Type": "application/json",
        "Accept": "application/json",
        "X-Bobr-Operation": "support.reply",
        "X-Bobr-Tenant": "t1",
    }
    body = call.call_body(req())
    assert b" " not in body  # compact
    assert json.loads(body) == {"messages": [{"role": "user", "content": "hi"}]}
    full = json.loads(call.call_body(req(model="small-1", max_tokens=64, temperature=0.5, thinking="max")))
    assert full == {
        "messages": [{"role": "user", "content": "hi"}],
        "model": "small-1",
        "max_tokens": 64,
        "temperature": 0.5,
        "reasoning_effort": "xhigh",
    }
    assert list(full) == ["messages", "model", "max_tokens", "temperature", "reasoning_effort"]
    assert json.loads(call.call_body(req(thinking="low")))["reasoning_effort"] == "low"
    assert json.loads(call.call_body(req(temperature=0.0)))["temperature"] == 0.0
    assert "max_tokens" not in json.loads(call.call_body(req(max_tokens=0)))
    assert call.call_headers(s, req(), stream=True)["Accept"] == "text/event-stream"
    streamed = json.loads(call.call_body(req(), stream=True))
    assert streamed == {
        "messages": [{"role": "user", "content": "hi"}],
        "stream": True,
        "stream_options": {"include_usage": True},
    }


def test_gateway_down() -> None:
    assert call.gateway_down(NoAnswer(timeout=False, detail="ConnectError"))
    assert not call.gateway_down(NoAnswer(timeout=True, detail="ReadTimeout"))
    for status in (502, 503, 504):
        assert call.gateway_down(answer(status))
        assert not call.gateway_down(answer(status, x_bobr_call_id="c1"))
    for status in (401, 500, 200):
        assert not call.gateway_down(answer(status))


def test_read_result() -> None:
    r = call.read_result(ok(**{"x-bobr-fell-back": "false"}))
    assert r == Result(
        text="Hello.",
        finish_reason="stop",
        usage=from_openai(COMPLETION["usage"]),
        call_id="c1",
        vendor="fake-a",
        model="small-1",
        variant="default",
        cost_usd=0.000022,
        fell_back=False,
        via="gateway",
    )
    parts = {
        "choices": [
            {
                "message": {
                    "content": [
                        {"type": "text", "text": "Hello, "},
                        {"type": "image_url", "image_url": {"url": "data:,"}},
                        {"type": "text", "text": "world."},
                    ]
                },
                "finish_reason": "weird_new_reason",
            }
        ]
    }
    r = call.read_result(ok(parts, **{"x-bobr-fell-back": "true"}))
    assert (r.text, r.finish_reason, r.fell_back) == ("Hello, world.", "weird_new_reason", True)
    no_cost = HTTPResponse(200, {"x-bobr-call-id": "c1"}, json.dumps(COMPLETION).encode())
    r = call.read_result(no_cost)
    assert (r.cost_usd, r.vendor, r.model, r.variant, r.fell_back) == (None, "", "", "", False)
    assert call.read_result(ok(**{"x-bobr-cost": "abc"})).cost_usd is None
    assert call.read_result(ok({"choices": []})).text == ""
    assert call.read_result(ok({"unknown": 1})).finish_reason == ""


def test_read_result_bad_response() -> None:
    for body in (b"not json", b"[1]"):
        with pytest.raises(BadResponse) as e:
            call.read_result(HTTPResponse(200, {"x-bobr-call-id": "c9"}, body))
        assert (e.value.code, e.value.status, e.value.call_id) == ("bad_response", 200, "c9")
    with pytest.raises(BadResponse) as e:
        call.read_completion([1])
    assert (e.value.code, e.value.status) == ("bad_response", 200)


def test_read_error_r4() -> None:
    body = json.dumps({"error": {"code": "rate_limit", "message": "slow down"}}).encode()
    e = call.read_error(answer(429, body, retry_after="2", x_bobr_call_id="c1", x_should_retry="true"))
    assert isinstance(e, RateLimited)
    assert (e.code, e.message, e.status, e.retry_after_ms, e.call_id, e.retryable) == (
        "rate_limit",
        "slow down",
        429,
        2000,
        "c1",
        True,
    )
    for retry_after in ("1.5", "Wed, 21 Oct 2015 07:28:00 GMT", "-1", ""):
        assert call.read_error(answer(429, body, retry_after=retry_after)).retry_after_ms == 0
    assert not call.read_error(answer(429, body, x_should_retry="false")).retryable
    e = call.read_error(answer(503, b"gateway unavailable"))
    assert isinstance(e, UpstreamError)
    assert (e.code, e.message, e.status, e.call_id, e.retryable) == (
        "http_503",
        "503 Service Unavailable",
        503,
        "",
        False,
    )
    e = call.read_error(answer(599, b'{"error": "flat"}'))
    assert (type(e), e.code, e.message) == (APIError, "http_599", "HTTP 599")
    e = call.read_error(NoAnswer(timeout=True, detail="ReadTimeout"))
    assert isinstance(e, Timeout)
    assert (e.code, e.status, e.retry_after_ms, e.call_id, e.retryable) == ("timeout", 0, 0, "", False)
    e = call.read_error(NoAnswer(timeout=False, detail="ConnectError"))
    assert isinstance(e, GatewayUnreachable)
    assert (e.code, e.status, e.retry_after_ms, e.call_id, e.retryable) == ("gateway_unreachable", 0, 0, "", False)
    assert "ConnectError" in e.message


def record_hooks(monkeypatch: pytest.MonkeyPatch, *, refresh_raises: bool = False) -> list[str]:
    """Replace the resolve refresh and the ledger post with recorders; return the list they append to."""
    seen: list[str] = []

    def maybe_refresh(st: State, r: call.CallRequest) -> Generator[Effect, Any, None]:
        seen.append(f"refresh {r.operation}")
        if refresh_raises:
            raise RuntimeError("refresh broke")
        return
        yield

    def post_after_success(st: State) -> Generator[Effect, Any, None]:
        seen.append("post")
        return
        yield

    monkeypatch.setattr(resolve, "maybe_refresh", maybe_refresh)
    monkeypatch.setattr(ledger, "post_after_success", post_after_success)
    return seen


def test_call_sends_the_request() -> None:
    gen = call.call(state(), req(model="small-1"))
    effect = next(gen)
    assert effect == HTTPRequest(
        "POST",
        "http://bobr.test/v1/chat/completions",
        call.call_headers(state(), req(model="small-1")),
        call.call_body(req(model="small-1")),
    )
    assert isinstance(effect, HTTPRequest)
    assert not effect.stream


def test_call_success_runs_the_hooks(monkeypatch: pytest.MonkeyPatch) -> None:
    seen = record_hooks(monkeypatch)
    gen = call.call(state(), req())
    next(gen)
    result = finish(gen, ok())
    assert isinstance(result, Result)
    assert (result.text, result.via, result.call_id) == ("Hello.", "gateway", "c1")
    assert seen == ["refresh support.reply", "post"]


def test_call_falls_back_only_when_down(monkeypatch: pytest.MonkeyPatch) -> None:
    record_hooks(monkeypatch)
    direct = Result(
        text="direct",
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
    calls: list[call.CallRequest] = []

    def direct_call(st: State, r: call.CallRequest) -> Generator[Effect, Any, Result]:
        calls.append(r)
        return direct
        yield

    monkeypatch.setattr(fallback, "direct_call", direct_call)
    for down in (NoAnswer(timeout=False, detail="ConnectError"), answer(503, b"gateway unavailable")):
        gen = call.call(state(), req())
        next(gen)
        assert finish(gen, down) is direct
    assert len(calls) == 2
    errors: list[tuple[HTTPResponse | NoAnswer, type[Exception]]] = [
        (NoAnswer(timeout=True, detail="ReadTimeout"), Timeout),
        (answer(401, b'{"error": {"code": "unauthorized", "message": "no"}}'), AuthError),
        (answer(503, b'{"error": {"code": "server_error", "message": "x"}}', x_bobr_call_id="c1"), UpstreamError),
    ]
    for not_down, cls in errors:
        gen = call.call(state(), req())
        next(gen)
        with pytest.raises(cls):
            gen.send(not_down)
    assert len(calls) == 2


def test_call_error_runs_no_hooks(monkeypatch: pytest.MonkeyPatch) -> None:
    seen = record_hooks(monkeypatch)
    gen = call.call(state(), req())
    next(gen)
    with pytest.raises(APIError) as e:
        gen.send(answer(500, b'{"error": {"code": "server_error", "message": "x"}}', x_bobr_call_id="c1"))
    assert (type(e.value), e.value.code, e.value.call_id) == (APIError, "server_error", "c1")
    assert seen == []


def test_after_success_never_raises(monkeypatch: pytest.MonkeyPatch) -> None:
    seen = record_hooks(monkeypatch, refresh_raises=True)
    gen = call.call(state(), req())
    next(gen)
    result = finish(gen, ok())
    assert result.text == "Hello."
    assert seen == ["refresh support.reply", "post"]  # a failed refresh still lets the post run

    def post_raises(st: State) -> Generator[Effect, Any, None]:
        raise OSError("post broke")
        yield

    monkeypatch.setattr(ledger, "post_after_success", post_raises)
    gen = call.call(state(), req())
    next(gen)
    assert finish(gen, ok()).text == "Hello."
    assert list(call.after_success(state(), None)) == []  # no request: no refresh, and the post still runs quietly


def test_flush_waits_then_posts(monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[str] = []

    def ledger_flush(st: State) -> Generator[Effect, Any, int]:
        seen.append("ledger.flush")
        return 3
        yield

    monkeypatch.setattr(ledger, "flush", ledger_flush)
    gen = call.flush(state())
    assert next(gen) == WaitBackground()
    assert seen == []
    assert finish(gen, None) == 3
    assert seen == ["ledger.flush"]
