# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The cache option (X-Bobr-Cache-Control) and the cache result (X-Bobr-Cache and its reason and age), R2."""

from __future__ import annotations

import asyncio
import inspect
import json
from collections.abc import Callable
from typing import Any

import httpx
import pytest

import bobr
from bobr import CacheOptions, CacheResult
from bobr._core import cache
from bobr._core.call import read_result
from bobr._core.effects import HTTPResponse
from bobr._errors import InvalidOption

URL = "http://bobr.test"
KINDS = ["sync", "async"]
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "hi"}]

COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}

BOBR_HEADERS = {"X-Bobr-Call-Id": "c1", "X-Bobr-Vendor": "fake-a", "X-Bobr-Model": "small-1"}

CONFIG: dict[str, Any] = {
    "operation": "support.reply",
    "variant": "default",
    "type": "chat",
    "settings": {"model": "small-1"},
    "model_name": "small-1",
    "model": {"price": {"input": 1, "output": 2}, "route": [{"vendors": [{"vendor": "fake-a"}]}]},
    "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1"}},
}


def make(kind: str, handler: Callable[[httpx.Request], httpx.Response], **kw: Any) -> Any:
    args: dict[str, Any] = {"url": URL, "key": "k", "transport": httpx.MockTransport(handler)}
    args.update(kw)
    return bobr.Client(**args) if kind == "sync" else bobr.AsyncClient(**args)


async def go(value: Any) -> Any:
    return await value if inspect.isawaitable(value) else value


def calls_seen(kind: str, options: CacheOptions | None) -> list[httpx.Request]:
    """The chat completion requests one call with options sends."""
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":
            seen.append(request)
        return httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)

    async def body() -> None:
        client = make(kind, handler)
        await go(client.call("support.reply", MESSAGES, cache=options))
        await go(client.close())

    asyncio.run(body())
    return seen


@pytest.mark.parametrize("kind", KINDS)
def test_cache_options_become_one_header(kind: str) -> None:
    for options, want in (
        (CacheOptions(no_cache=True, no_store=True, max_age_seconds=60), "no-cache, no-store, max-age=60"),
        (CacheOptions(max_age_seconds=0), "max-age=0"),
        (CacheOptions(no_store=True), "no-store"),
        (CacheOptions(no_cache=True, max_age_seconds=31536000), "no-cache, max-age=31536000"),
    ):
        seen = calls_seen(kind, options)
        assert len(seen) == 1
        assert seen[0].headers.get_list("x-bobr-cache-control") == [want]
    for options in (CacheOptions(), None):
        seen = calls_seen(kind, options)
        assert len(seen) == 1
        assert "x-bobr-cache-control" not in seen[0].headers


def test_cache_control_values() -> None:
    assert cache.cache_control(None) == ""
    assert cache.cache_control(CacheOptions()) == ""
    assert cache.cache_control(CacheOptions(no_cache=True)) == "no-cache"
    assert cache.cache_control(CacheOptions(no_store=True, max_age_seconds=5)) == "no-store, max-age=5"


@pytest.mark.parametrize("kind", KINDS)
def test_bad_max_age_is_refused_before_sending(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)

    bad: list[Any] = [-1, 31536001, 1.5, True, "60"]

    async def body() -> None:
        client = make(kind, handler)
        for value in bad:
            options = CacheOptions(max_age_seconds=value)
            with pytest.raises(ValueError, match="max_age_seconds"):
                await go(client.call("support.reply", MESSAGES, cache=options))
            with pytest.raises(ValueError, match="max_age_seconds"):
                if kind == "sync":
                    with client.stream("support.reply", MESSAGES, cache=options) as s:
                        list(s)
                else:
                    async with client.stream("support.reply", MESSAGES, cache=options) as s:
                        async for _ in s:
                            pass
            with pytest.raises(ValueError, match="max_age_seconds"):
                await go(client.operation("support.reply", cache=options).call(MESSAGES))
        await go(client.close())

    asyncio.run(body())
    for value in bad:
        with pytest.raises(InvalidOption, match="max_age_seconds") as e:  # a ValueError and a bobr.Error
            bobr.headers("support.reply", cache=CacheOptions(max_age_seconds=value))
        assert (e.value.code, e.value.status) == ("invalid", 0)
    assert seen == []


def answer(**headers: str) -> HTTPResponse:
    return HTTPResponse(200, {"x-bobr-call-id": "c1", **headers}, json.dumps(COMPLETION).encode())


def test_cache_result_from_headers() -> None:
    def read(**headers: str) -> CacheResult:
        return read_result(answer(**{k.replace("_", "-"): v for k, v in headers.items()})).cache

    assert read(x_bobr_cache="hit", x_bobr_cache_age="12") == CacheResult("hit", "", 12)
    assert read(x_bobr_cache="bypass", x_bobr_cache_reason="tools") == CacheResult("bypass", "tools", None)
    assert read() == CacheResult("off", "", None)
    assert read(x_bobr_cache="") == CacheResult("off", "", None)
    assert read(x_bobr_cache=" miss ", x_bobr_cache_reason="not_found") == CacheResult("miss", "not_found", None)
    assert read(x_bobr_cache="someday") == CacheResult("someday", "", None)
    assert read(x_bobr_cache="hit", x_bobr_cache_age="soon") == CacheResult("hit", "", None)
    assert read(x_bobr_cache="hit", x_bobr_cache_age="-3") == CacheResult("hit", "", None)
    assert read(x_bobr_cache="hit", x_bobr_cache_age="1.5") == CacheResult("hit", "", None)
    assert read(x_bobr_cache="hit", x_bobr_cache_age=" 7 ") == CacheResult("hit", "", 7)
    assert read_result(answer()).budget is None
    assert cache.read_cache({}) == CacheResult()
    assert CacheResult() == CacheResult("off", "", None)


@pytest.mark.parametrize("kind", KINDS)
def test_call_result_carries_cache(kind: str) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        headers = {**BOBR_HEADERS, "X-Bobr-Cache": "hit", "X-Bobr-Cache-Age": "3", "X-Bobr-Cost": "0"}
        return httpx.Response(200, json=COMPLETION, headers=headers)

    async def body() -> Any:
        client = make(kind, handler)
        r = await go(client.call("support.reply", MESSAGES))
        await go(client.close())
        return r

    r = asyncio.run(body())
    assert r.cache == CacheResult("hit", "", 3)
    assert r.cost_usd == 0


SSE = (
    b'data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}\n\n'
    b'data: {"choices":[{"index":0,"delta":{"content":"lo."},"finish_reason":"stop"}]}\n\n'
    b"data: [DONE]\n\n"
)


@pytest.mark.parametrize("kind", KINDS)
def test_stream_reads_cache_at_start(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":
            seen.append(request)
        headers = {
            **BOBR_HEADERS,
            "Content-Type": "text/event-stream",
            "X-Bobr-Cache": "miss",
            "X-Bobr-Cache-Reason": "not_found",
            "X-Bobr-Budget": 'name="b1", used=0.5, remaining=2, action=over',
        }
        return httpx.Response(200, content=SSE, headers=headers)

    async def body() -> Any:
        client = make(kind, handler)
        parts: list[str] = []
        if kind == "sync":
            with client.stream("support.reply", MESSAGES, cache=CacheOptions(no_cache=True)) as s:
                parts.extend(s)
                result = s.result
        else:
            async with client.stream("support.reply", MESSAGES, cache=CacheOptions(no_cache=True)) as s:
                async for text in s:
                    parts.append(text)
                result = s.result
        await go(client.close())
        return parts, result

    parts, result = asyncio.run(body())
    assert "".join(parts) == "Hello."
    assert result.cache == CacheResult("miss", "not_found", None)
    assert result.budget == bobr.BudgetMark("b1", "", 0.5, 2.0, None, "over")
    assert seen[0].headers["x-bobr-cache-control"] == "no-cache"


@pytest.mark.parametrize("kind", KINDS)
def test_direct_call_cache_is_off(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.host == "bobr.test":
            if request.url.path == "/admin/v1/resolve":
                return httpx.Response(200, json=CONFIG)
            raise httpx.ConnectError("connection refused", request=request)
        # A vendor that sends bobr's headers anyway: a direct result never reads them.
        return httpx.Response(200, json=COMPLETION, headers={"X-Bobr-Cache": "hit", "X-Bobr-Budget": 'name="b"'})

    async def body() -> Any:
        client = make(kind, handler, vendor_keys={"fake-a": "sk-fake-a"})
        await go(client.resolve("support.reply"))
        seen.clear()
        r = await go(client.call("support.reply", MESSAGES, cache=CacheOptions(no_store=True)))
        await go(client.close())
        return r

    r = asyncio.run(body())
    assert r.via == "direct"
    assert r.cache == CacheResult("off", "", None)
    assert r.budget is None
    vendor = [x for x in seen if x.url.host == "vendor.test"]
    assert len(vendor) == 1
    assert "x-bobr-cache-control" not in vendor[0].headers  # the option goes to bobr only


def test_headers_carry_cache() -> None:
    h = bobr.headers("support.reply", cache=CacheOptions(no_store=True))
    assert h["X-Bobr-Cache-Control"] == "no-store"
    assert h["X-Bobr-Operation"] == "support.reply"
    assert "X-Bobr-Cache-Control" not in bobr.headers("support.reply")
    assert "X-Bobr-Cache-Control" not in bobr.headers("support.reply", cache=CacheOptions())


@pytest.mark.parametrize("kind", KINDS)
def test_operation_binds_cache(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":
            seen.append(request)
            if request.headers["accept"] == "text/event-stream":
                sse = 'data: {"choices":[{"delta":{"content":"hi"}}]}\n\ndata: [DONE]\n\n'
                return httpx.Response(200, text=sse, headers={**BOBR_HEADERS, "Content-Type": "text/event-stream"})
        return httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)

    async def body() -> None:
        client = make(kind, handler)
        op = client.operation("support.reply", cache=CacheOptions(no_store=True))
        await go(op.call(MESSAGES))
        await go(op.call(MESSAGES, cache=CacheOptions(max_age_seconds=5)))
        if kind == "sync":
            with op.stream(MESSAGES) as s:
                assert list(s) == ["hi"]
        else:
            async with op.stream(MESSAGES) as s:
                assert [t async for t in s] == ["hi"]
        await go(client.close())

    asyncio.run(body())
    assert [r.headers["x-bobr-cache-control"] for r in seen] == ["no-store", "max-age=5", "no-store"]
