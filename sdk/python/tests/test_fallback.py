# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The direct call while the gateway is down (R8, R9): the plan, the request, the answer and the row, then
the same through both clients with httpx.MockTransport."""

from __future__ import annotations

import asyncio
import copy
import inspect
import json
import os
import re
import stat
from collections.abc import Callable, Generator
from pathlib import Path
from typing import Any, cast
from urllib.parse import parse_qs

import httpx
import pytest

import bobr
from bobr._core import call, fallback, ledger, resolve
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, WriteFile
from bobr._core.state import CachedConfig, State, new_state
from bobr._core.usage import from_openai
from bobr._errors import GatewayUnreachable, Timeout, VendorError
from bobr._types import CallRow, Resolved, Result

UUID7 = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
NOW = 1_800_000_000_000
KEY = "sk-x"

COMPLETION: dict[str, Any] = {
    "id": "chatcmpl-1",
    "object": "chat.completion",
    "model": "small-1-v",
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5, "total_tokens": 17},
}

CONFIG: dict[str, Any] = {
    "operation": "support.reply",
    "group": "support",
    "variant": "default",
    "type": "chat",
    "settings": {"model": "small-1", "thinking": "low", "max_tokens": 512},
    "model_name": "small-1",
    "model_version": 1,
    "model": {
        "price": {"input": 1, "output": 2},
        "route": [
            {"vendors": [{"vendor": "fake-a", "vendor_model": "small-1-v"}]},
            {"vendors": [{"vendor": "fake-b", "vendor_model": "small-1"}]},
        ],
    },
    "vendors": {
        "fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1/"},
        "fake-b": {"adapter": "anthropic", "base_url": "http://127.0.0.1:9"},
    },
    "config_hash": "h1",
}


def config(
    *, endpoint: dict[str, Any] | None = None, route_vendor: dict[str, Any] | None = None, **top: Any
) -> dict[str, Any]:
    """CONFIG with fields of fake-a's endpoint, of the first route vendor, and top-level keys changed."""
    c = copy.deepcopy(CONFIG)
    c["vendors"]["fake-a"].update(endpoint or {})
    c["model"]["route"][0]["vendors"][0].update(route_vendor or {})
    c.update(top)
    return c


def state(cfg: dict[str, Any] | None = CONFIG, r: call.CallRequest | None = None, **kw: Any) -> State:
    """A State whose cache holds cfg for r's key (nothing for None)."""
    args: dict[str, Any] = {
        "url": "http://bobr.test",
        "key": "k",
        "vendor_keys": {"fake-a": KEY},
        "vendor_hosts": None,
        "timeout": 60.0,
        "resolve_ttl": 300.0,
        "config_path": None,
        "environ": {},
    }
    args.update(kw)
    st = new_state(**args)
    r = r or req()
    if cfg is not None:
        st.configs[resolve.cache_key(r.operation, r.tenant, r.entity, r.variant)] = CachedConfig(cast(Resolved, cfg), 1)
    return st


def req(**kw: Any) -> call.CallRequest:
    return call.CallRequest("support.reply", [{"role": "user", "content": "Say hi"}], **kw)


def answer(status: int, body: Any) -> HTTPResponse:
    return HTTPResponse(status, {}, body if isinstance(body, bytes) else json.dumps(body).encode())


class Ledger:
    """Recorders for ledger.direct_row and ledger.enqueue."""

    def __init__(self) -> None:
        self.rows: list[dict[str, Any]] = []  # direct_row's keyword arguments
        self.queued: list[CallRow] = []
        self.events: list[str] = []


@pytest.fixture
def book(monkeypatch: pytest.MonkeyPatch) -> Ledger:
    rec = Ledger()

    def direct_row(r: call.CallRequest, resolved: Resolved, **kw: Any) -> CallRow:
        rec.rows.append(kw)
        row = CallRow(call_id=kw["call_id"], status="ok" if kw["status"] == 200 else "error")
        if kw["status"] == 200:
            row["finish_reason"] = kw["finish_reason"]
        return row

    def enqueue(st: State, row: CallRow) -> Generator[Effect, Any, None]:
        rec.queued.append(row)
        rec.events.append("enqueue")
        yield WriteFile("queue", b"")  # the queue file, written before the call returns

    monkeypatch.setattr(ledger, "direct_row", direct_row)
    monkeypatch.setattr(ledger, "enqueue", enqueue)
    monkeypatch.setattr(fallback, "_now_ms", lambda: NOW)
    return rec


def send(gen: Generator[Effect, Any, Result], value: Any) -> Result:
    """Send the vendor's answer, answer the queue's WriteFile, and return the result."""
    assert isinstance(gen.send(value), WriteFile)
    with pytest.raises(StopIteration) as stop:
        gen.send(None)
    return stop.value.value


def fail(gen: Generator[Effect, Any, Result], value: Any) -> BaseException:
    """Send the vendor's answer, answer the queue's WriteFile, and return the error raised."""
    assert isinstance(gen.send(value), WriteFile)
    with pytest.raises(Exception) as e:
        gen.send(None)
    return e.value


def first_request(st: State, r: call.CallRequest | None = None) -> HTTPRequest:
    gen = fallback.direct_call(st, r or req())
    effect = next(gen)
    gen.close()
    assert isinstance(effect, HTTPRequest)
    return effect


def refusal(st: State, r: call.CallRequest | None = None) -> GatewayUnreachable:
    gen = fallback.direct_call(st, r or req())
    with pytest.raises(GatewayUnreachable) as e:
        next(gen)  # raised before anything is yielded: no request goes out
    return e.value


# The core, driven by hand.


def test_refusals_send_nothing(book: Ledger) -> None:
    scoped = req(tenant="t1", variant="cand")
    cases: list[tuple[State, call.CallRequest, list[str]]] = [
        (state(None), req(), ['no config is cached for operation "support.reply"']),
        (state(None), scoped, ['(tenant "t1", variant "cand")']),
        (state(), scoped, ["no config is cached"]),  # cached for no tenant and no variant only
        (state(config(no_direct_fallback=True)), req(), ['operation "support.reply" says no_direct_fallback']),
        (state(config(model={"route": []})), req(), ["has no route"]),
        (state(config(model={"route": [{"vendors": [{"vendor_model": "x"}]}]})), req(), ["has no route"]),
        (state(config(vendors={})), req(), ["no endpoint for vendor fake-a"]),
        (state(config(endpoint={"base_url": ""})), req(), ["no endpoint for vendor fake-a"]),
        (state(config(endpoint={"base_url": "ftp://vendor.test/v1"})), req(), ["not a valid http or https URL"]),
        (state(config(endpoint={"base_url": "vendor.test/v1"})), req(), ["not a valid http or https URL"]),
        (state(config(endpoint={"base_url": "https://u:p@vendor.test"})), req(), ["not a valid http or https URL"]),
        (state(config(endpoint={"base_url": "https://vendor.test:x/v1"})), req(), ["not a valid http or https URL"]),
        (state(config(endpoint={"base_url": "https://vendor.test/v1?x=1"})), req(), ["not a valid http or https URL"]),
        (state(config(endpoint={"base_url": "https://vendor.test#x"})), req(), ["not a valid http or https URL"]),
        (state(config(endpoint={"base_url": "https://vendor.test/v1?"})), req(), ["not a valid http or https URL"]),
        (
            state(config(endpoint={"base_url": "http://vendor.test/v1"})),
            req(),
            ["https or to a loopback address", "vendor fake-a is http://vendor.test"],
        ),
        (
            state(config(endpoint={"base_url": "https://evil.test/v1"}), vendor_hosts={"fake-a": "api.vendor.test"}),
            req(),
            ["pinned to host api.vendor.test", "endpoint is on evil.test"],
        ),
        (state(config(endpoint={"adapter": "anthropic"})), req(), ["the anthropic adapter of vendor fake-a"]),
        (state(config(endpoint={"adapter": None})), req(), ["the unnamed adapter of vendor fake-a"]),
        (state(vendor_keys={}), req(), ["the app holds no key for vendor fake-a"]),
        (state(vendor_keys={"fake-b": KEY}), req(), ["the app holds no key for vendor fake-a"]),
    ]
    for st, r, words in cases:
        e = refusal(st, r)
        assert (e.code, e.status, e.call_id, e.retryable) == ("gateway_unreachable", 0, "", False)
        assert e.message.startswith("bobr at http://bobr.test is down, and "), e.message
        for word in words:
            assert word in e.message, (word, e.message)
        assert KEY not in e.message and KEY not in str(e)
    assert book.rows == [] and book.queued == []


def test_plan_repr_hides_key() -> None:
    plan = fallback._plan(state(), req(), cast(Resolved, CONFIG))  # pyright: ignore[reportPrivateUsage]
    assert plan.key == KEY
    assert KEY not in repr(plan)


def test_loopback_hosts(book: Ledger) -> None:
    for url in ("http://localhost:9901/v1", "http://127.0.0.5/v1", "http://[::1]:8/v1", "https://anything.test"):
        effect = first_request(state(config(endpoint={"base_url": url})))
        assert effect.url == url.rstrip("/") + "/chat/completions"
    for url in ("http://127.0.0.1.example.com", "http://0.0.0.0", "http://10.0.0.1", "http://[::ffff:127.0.0.1]"):
        e = refusal(state(config(endpoint={"base_url": url})))
        assert "https or to a loopback address" in e.message, url
    assert book.queued == []


def test_vendor_hosts_pin(book: Ledger) -> None:
    pinned = {"fake-a": "api.vendor.test"}
    effect = first_request(state(config(endpoint={"base_url": "https://API.vendor.test:8443/v1"}), vendor_hosts=pinned))
    assert effect.url == "https://API.vendor.test:8443/v1/chat/completions"
    effect = first_request(
        state(
            config(endpoint={"base_url": "https://api.vendor.test/v1"}), vendor_hosts={"fake-a": "API.Vendor.test:443"}
        )
    )
    assert effect.url == "https://api.vendor.test/v1/chat/completions"
    e = refusal(state(config(endpoint={"base_url": "https://evil.test/v1"}), vendor_hosts=pinned))
    assert "api.vendor.test" in e.message and "evil.test" in e.message
    # A pin for another vendor leaves this one free to go to any https host.
    effect = first_request(state(config(endpoint={"base_url": "https://evil.test/v1"}), vendor_hosts={"fake-b": "x"}))
    assert effect.url == "https://evil.test/v1/chat/completions"
    assert book.queued == []


def test_direct_request(book: Ledger) -> None:
    effect = first_request(state(config(endpoint={"base_url": "https://vendor.test/v1//"})), req(max_tokens=100))
    assert (effect.method, effect.url) == ("POST", "https://vendor.test/v1/chat/completions")
    assert effect.headers == {
        "Content-Type": "application/json",
        "Accept": "application/json",
        "Authorization": "Bearer sk-x",
    }
    assert effect.body is not None and not effect.stream
    assert json.loads(effect.body) == {
        "model": "small-1-v",
        "messages": [{"role": "user", "content": "Say hi"}],
        "max_tokens": 512,
        "reasoning_effort": "low",
    }

    effect = first_request(state(config(endpoint={"key_header": "x-api-key"})))
    assert effect.headers == {"Content-Type": "application/json", "Accept": "application/json", "x-api-key": "sk-x"}

    # Settings win over the caller, field by field, under the endpoint's max tokens field.
    cfg = config(
        endpoint={"max_tokens_field": "max_completion_tokens"},
        route_vendor={"vendor_model": ""},
        settings={"max_tokens": 512, "temperature": 0, "thinking": "max"},
    )
    r = req(max_tokens=100, temperature=0.7, thinking="low")
    body = json.loads(first_request(state(cfg, r), r).body or b"")
    assert body == {
        "model": "small-1",  # no vendor_model: model_name
        "messages": [{"role": "user", "content": "Say hi"}],
        "max_completion_tokens": 512,
        "temperature": 0,  # 0 is set
        "reasoning_effort": "xhigh",
    }

    # Settings with nothing set: the caller's values.
    r = req(max_tokens=100, temperature=0.7, thinking="max")
    body = json.loads(first_request(state(config(settings={"max_tokens": 0}), r), r).body or b"")
    assert body == {
        "model": "small-1-v",
        "messages": [{"role": "user", "content": "Say hi"}],
        "max_tokens": 100,
        "temperature": 0.7,
        "reasoning_effort": "xhigh",
    }
    # Neither: no key at all, and never a stream key.
    r = req(max_tokens=0)
    body = json.loads(first_request(state(config(settings={"temperature": True}), r), r).body or b"")
    assert body == {"model": "small-1-v", "messages": [{"role": "user", "content": "Say hi"}]}
    assert book.queued == []


def test_direct_success(book: Ledger) -> None:
    cfg = config(route_vendor={"price": {"input": 3, "output": 4}})
    gen = fallback.direct_call(state(cfg), req())
    assert isinstance(next(gen), HTTPRequest)
    result = send(gen, answer(200, COMPLETION))
    usage = from_openai(COMPLETION["usage"])
    assert UUID7.match(result.call_id)
    assert result == Result(
        text="Hello.",
        finish_reason="stop",
        usage=usage,
        call_id=result.call_id,
        vendor="fake-a",
        model="small-1",
        variant="default",
        cost_usd=0.000056,  # the route vendor's price: 12 at 3 and 5 at 4 per million
        fell_back=False,
        via="direct",
        trace_id=result.call_id.replace("-", ""),  # no traceparent: the row's trace id is the call id (R11)
    )
    assert book.rows == [
        {
            "call_id": result.call_id,
            "started_at_ms": NOW,
            "latency_ms": 0,
            "vendor": "fake-a",
            "vendor_model": "small-1-v",
            "status": 200,
            "finish_reason": "stop",
            "usage": usage,
            "cost_usd": 0.000056,
            "cost_source": "price_table",
            "error_code": "",
        }
    ]
    assert book.events == ["enqueue"]
    assert book.queued == [{"call_id": result.call_id, "status": "ok", "finish_reason": "stop"}]

    # The model's price when the route vendor has none.
    gen = fallback.direct_call(state(), req())
    next(gen)
    assert send(gen, answer(200, COMPLETION)).cost_usd == 0.000022


def test_direct_failures(book: Ledger) -> None:
    zeros = {
        "input_tokens": 0,
        "cache_read_tokens": 0,
        "cache_write_tokens": 0,
        "cache_write_long_tokens": 0,
        "reasoning_tokens": 0,
        "output_tokens": 0,
    }
    cases: list[tuple[Any, type[Exception], int, str]] = [
        (
            answer(429, {"error": {"code": "rate_limit_exceeded", "message": "slow down"}}),
            VendorError,
            429,
            "rate_limit_exceeded",
        ),
        (
            answer(400, {"error": {"code": "context_length_exceeded", "message": "too long"}}),
            VendorError,
            400,
            "context_length_exceeded",
        ),
        (answer(500, b"<html>oops</html>"), VendorError, 500, ""),
        (NoAnswer(timeout=False, detail="ConnectError"), VendorError, 0, ""),
        (NoAnswer(timeout=True, detail="ReadTimeout"), Timeout, 0, ""),
        (answer(200, b"[]"), VendorError, 200, ""),
        (answer(401, {"error": {"message": f"the key {KEY} is not valid, {KEY}"}}), VendorError, 401, ""),
    ]
    for value, cls, status, code in cases:
        before = len(book.queued)
        gen = fallback.direct_call(state(), req())
        next(gen)
        e = fail(gen, value)
        assert isinstance(e, cls), (value, e)
        assert isinstance(e, VendorError | Timeout)
        assert e.status == status
        assert e.code == ("timeout" if cls is Timeout else "vendor_error")
        assert KEY not in e.message and KEY not in str(e)
        assert len(book.queued) == before + 1  # exactly one row, queued before the raise
        row = book.rows[-1]
        assert (row["status"], row["error_code"], row["cost_usd"], row["cost_source"]) == (status, code, 0, "none")
        assert row["usage"] == zeros and row["finish_reason"] == ""
        if status == 429:
            assert e.message == "vendor fake-a answered 429: slow down"
        if status == 401:
            assert e.message == "vendor fake-a answered 401: the key *** is not valid, ***"
        if isinstance(value, NoAnswer) and not value.timeout:
            assert "ConnectError" in e.message
        if status == 200:
            assert book.queued[-1] == {
                "call_id": row["call_id"],
                "status": "error",
                "error_kind": "server_error",
                "http_status": 200,
            }

    # The loop could not send the request: its error comes back, and the row is queued all the same.
    gen = fallback.direct_call(state(), req())
    next(gen)
    assert isinstance(gen.throw(ValueError("the request could not be sent as given (UnicodeEncodeError)")), WriteFile)
    with pytest.raises(ValueError):
        gen.send(None)
    assert book.rows[-1]["status"] == 0


def test_enqueue_failure_ignored(book: Ledger, monkeypatch: pytest.MonkeyPatch) -> None:
    def enqueue(st: State, row: CallRow) -> Generator[Effect, Any, None]:
        raise RuntimeError("queue broke")
        yield

    monkeypatch.setattr(ledger, "enqueue", enqueue)
    gen = fallback.direct_call(state(), req())
    next(gen)
    with pytest.raises(StopIteration) as stop:
        gen.send(answer(200, COMPLETION))
    assert stop.value.value.via == "direct"
    gen = fallback.direct_call(state(), req())
    next(gen)
    with pytest.raises(VendorError) as e:
        gen.send(answer(429, {"error": {"code": "rate_limit_exceeded"}}))
    assert e.value.status == 429

    def direct_row(r: call.CallRequest, resolved: Resolved, **kw: Any) -> CallRow:
        raise RuntimeError("row broke")

    monkeypatch.setattr(ledger, "direct_row", direct_row)
    gen = fallback.direct_call(state(), req())
    next(gen)
    with pytest.raises(StopIteration) as stop:
        gen.send(answer(200, COMPLETION))
    assert stop.value.value.text == "Hello."


# The clients, sync and async: bobr refuses every call, the vendor answers.

KINDS = ["sync", "async"]
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "Say hi"}]
BOBR_HEADERS = {
    "X-Bobr-Call-Id": "c1",
    "X-Bobr-Vendor": "fake-a",
    "X-Bobr-Model": "small-1",
    "X-Bobr-Variant": "default",
}


def make(kind: str, handler: Callable[[httpx.Request], httpx.Response], **kw: Any) -> Any:
    args: dict[str, Any] = {
        "url": "http://bobr.test",
        "key": "k",
        "vendor_keys": {"fake-a": "sk-fake-a"},
        "transport": httpx.MockTransport(handler),
    }
    args.update(kw)
    return bobr.Client(**args) if kind == "sync" else bobr.AsyncClient(**args)


async def go(value: Any) -> Any:
    return await value if inspect.isawaitable(value) else value


def down_gateway(cfg: dict[str, Any], seen: list[httpx.Request], *, resolves: bool = True) -> Callable[..., Any]:
    """bobr answers resolve with cfg (when resolves) and refuses everything else; any other host is the vendor."""

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.host == "bobr.test":
            if resolves and request.url.path == "/admin/v1/resolve":
                return httpx.Response(200, json=cfg)
            raise httpx.ConnectError("connection refused", request=request)
        return httpx.Response(200, json=COMPLETION)

    return handler


def refused_without_vendor(kind: str, cfg: dict[str, Any], **kw: Any) -> None:
    seen: list[httpx.Request] = []

    async def body() -> None:
        client = make(kind, down_gateway(cfg, seen), **kw)
        await go(client.resolve("support.reply"))
        seen.clear()
        with pytest.raises(bobr.GatewayUnreachable):
            await go(client.call("support.reply", MESSAGES))
        await go(client.close())

    asyncio.run(body())
    assert [(r.method, str(r.url)) for r in seen] == [("POST", "http://bobr.test/v1/chat/completions")]


@pytest.mark.parametrize("kind", KINDS)
def test_https_rule_opens_no_connection(kind: str) -> None:
    refused_without_vendor(kind, config(endpoint={"base_url": "http://vendor.test/v1"}))


@pytest.mark.parametrize("kind", KINDS)
def test_pinned_host_opens_no_connection(kind: str) -> None:
    cfg = config(endpoint={"base_url": "https://other.test/v1"})
    refused_without_vendor(kind, cfg, vendor_hosts={"fake-a": "api.vendor.test"})


@pytest.mark.parametrize("kind", KINDS)
def test_config_file_survives_a_new_client(kind: str, tmp_path: Path) -> None:
    path = str(tmp_path / "bobr-config.json")
    cfg = config(endpoint={"base_url": "https://vendor.test/v1"})
    seen: list[httpx.Request] = []

    async def body() -> Any:
        client = make(kind, down_gateway(cfg, seen), config_path=path)
        assert await go(client.resolve("support.reply")) == cfg
        await go(client.close())
        assert os.path.exists(path)
        if os.name == "posix":
            assert stat.S_IMODE(os.stat(path).st_mode) == 0o600
        seen.clear()
        client = make(kind, down_gateway(cfg, seen, resolves=False), config_path=path)  # bobr is down at start
        r = await go(client.call("support.reply", MESSAGES))
        await go(client.close())
        return r

    r = asyncio.run(body())
    assert (r.via, r.vendor, r.model, r.variant, r.text) == ("direct", "fake-a", "small-1", "default", "Hello.")
    vendor = [x for x in seen if x.url.host == "vendor.test"]
    assert [str(x.url) for x in vendor] == ["https://vendor.test/v1/chat/completions"]
    assert vendor[0].headers["authorization"] == "Bearer sk-fake-a"
    assert json.loads(vendor[0].content)["max_tokens"] == 512


@pytest.mark.parametrize("kind", KINDS)
def test_refresh_after_call(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.path == "/admin/v1/resolve":
            return httpx.Response(200, json=CONFIG)
        return httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)

    def resolves() -> list[httpx.Request]:
        return [r for r in seen if r.url.path == "/admin/v1/resolve"]

    async def body() -> None:
        client = make(kind, handler)
        r = await go(client.call("support.reply", MESSAGES, model="small-1", unit="u1"))
        assert r.via == "gateway"
        assert await go(client.flush()) == 0
        assert len(resolves()) == 1
        q = parse_qs(resolves()[0].url.query.decode())
        assert q == {"operation": ["support.reply"], "type": ["chat"], "model": ["small-1"], "fallback": ["true"]}
        await go(client.call("support.reply", MESSAGES, unit="u2"))  # within the time-to-live
        await go(client.flush())
        assert len(resolves()) == 1
        await go(client.close())

    asyncio.run(body())
