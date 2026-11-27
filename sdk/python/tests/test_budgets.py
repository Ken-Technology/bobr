# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The budget mark (X-Bobr-Budget) and check_budgets(), R17."""

from __future__ import annotations

import asyncio
import inspect
import json
from collections.abc import Callable
from typing import Any

import httpx
import pytest

import bobr
from bobr import BudgetMark
from bobr._core.budgets import parse_budget_header
from bobr._core.call import read_result
from bobr._core.effects import HTTPResponse

URL = "http://bobr.test"
KINDS = ["sync", "async"]
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "hi"}]
EXAMPLE = 'name="support-tenants", bucket="tenant=t1", used=0.83, remaining=51.2, resets=1764547200, action=over'

COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}

CHECK: dict[str, Any] = {
    "operation": "support.capped",
    "tenant": "t1",
    "would_admit": False,
    "budgets": [
        {
            "budget": "capped-hard",
            "bucket": "",
            "metric": "calls",
            "spent": 1,
            "limit": 1,
            "remaining": 0,
            "hard": True,
            "mode": "enforce",
            "would_admit": False,
            "resets_at": "2026-12-01T00:00:00Z",
        }
    ],
    "added_later": {"kept": [1, 2]},
}

CONFIG: dict[str, Any] = {
    "operation": "support.capped",
    "variant": "default",
    "type": "chat",
    "settings": {"model": "small-1"},
    "model_name": "small-1",
    "model": {"route": [{"vendors": [{"vendor": "fake-a"}]}]},
    "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1"}},
}


def make(kind: str, handler: Callable[[httpx.Request], httpx.Response], **kw: Any) -> Any:
    args: dict[str, Any] = {"url": URL, "key": "k", "transport": httpx.MockTransport(handler)}
    args.update(kw)
    return bobr.Client(**args) if kind == "sync" else bobr.AsyncClient(**args)


async def go(value: Any) -> Any:
    return await value if inspect.isawaitable(value) else value


def test_parse_budget_header_reads_every_field() -> None:
    assert parse_budget_header(EXAMPLE) == BudgetMark("support-tenants", "tenant=t1", 0.83, 51.2, 1764547200, "over")
    # Tabs and spaces around members, a string action, and a negative remaining.
    mark = parse_budget_header('\tname="b" ,used=1.5,  remaining=-2, resets=0, action="switched"\t')
    assert mark == BudgetMark("b", "", 1.5, -2.0, 0, "switched")
    # A key that comes twice takes its last value.
    assert parse_budget_header('name="a", name="b", used=1, remaining=0, action=over') == BudgetMark(
        "b", "", 1.0, 0.0, None, "over"
    )


def test_parse_budget_header_defaults() -> None:
    mark = parse_budget_header('name="b", used=1, remaining=0, action=blocked')
    assert mark == BudgetMark("b", "", 1.0, 0.0, None, "blocked")
    assert mark is not None and isinstance(mark.used, float) and isinstance(mark.remaining, float)
    later = parse_budget_header('name="b", used=1, remaining=0, action="later"')
    assert later is not None and later.action == "later"
    extra = parse_budget_header('name="b", x=1, used=1, remaining=0, action=over, y="z, w", z=?1')
    assert extra == BudgetMark("b", "", 1.0, 0.0, None, "over")


def test_parse_budget_header_unescapes() -> None:
    mark = parse_budget_header('name="a\\"b\\\\c", used=0.5, remaining=1, action=over')
    assert mark is not None and mark.name == 'a"b\\c'
    mark = parse_budget_header('name="x, y", bucket="tenant=a,b", used=0.5, remaining=1, action=over')
    assert mark == BudgetMark("x, y", "tenant=a,b", 0.5, 1.0, None, "over")


def test_parse_budget_header_skips_an_unknown_key_whatever_follows_it() -> None:
    for value in (
        'name="b", fresh, used=1, remaining=0, action=over',  # a flag, with no =
        'name="b", used=1, remaining=0, action=over, x=1;a=2, y;b="c, d"',  # parameters
        'name="b", x=(1 "a, b" c);p, used=1, remaining=0, action=over',  # a list in parentheses
    ):
        assert parse_budget_header(value) == BudgetMark("b", "", 1.0, 0.0, None, "over"), value


def test_bad_budget_header_is_none() -> None:
    for value in (
        None,
        "",
        "   ",
        'name="b"',  # no action
        'name="b", used=x, remaining=1, action=over',  # used is not a number
        'name="b, used=1',  # an unclosed quote
        'name="b", used=1, action=over',  # no remaining
        'name="", used=1, remaining=0, action=over',  # an empty name
        'name="b", used=1, remaining=0, action=""',  # an empty action
        "name=b, used=1, remaining=0, action=over",  # name is not a string
        'name="b", used="1", remaining=0, action=over',  # used is not a number
        'name="b", used=1, remaining=0, resets=1.5, action=over',  # resets is not whole
        'name="b", used=1, remaining=0, resets=1234567890123456, action=over',  # more than 15 digits
        'name="b", used=1, remaining=0, action=1x',  # action is not a token
        'name="b", used=1, remaining=0, action=over,',  # an empty member
        'name="b", used=1, remaining=0 action=over',  # two members with no comma
        'name="b"x, used=1, remaining=0, action=over',  # text after the closing quote
        'name="b\\n", used=1, remaining=0, action=over',  # an escape other than \" and \\
        'name="é", used=1, remaining=0, action=over',  # outside printable ASCII
        'Name="b", used=1, remaining=0, action=over',  # a key that is not lower case
        "name, used=1, remaining=0, action=over",  # a member with no =
        'name="b", used=1., remaining=0, action=over',  # a number with no fraction digits
        'name="b", used=1, remaining=0, action',  # a known key as a flag
        'name="b";p=1, used=1, remaining=0, action=over',  # parameters on a known key
        'name="b", used=1;p, remaining=0, action=over',
        'name="b", X=1, used=1, remaining=0, action=over',  # not a key
    ):
        assert parse_budget_header(value) is None, value


def answer(**headers: str) -> HTTPResponse:
    return HTTPResponse(200, {"x-bobr-call-id": "c1", **headers}, json.dumps(COMPLETION).encode())


def test_result_carries_budget() -> None:
    r = read_result(answer(**{"x-bobr-budget": EXAMPLE}))
    assert r.budget is not None and r.budget.name == "support-tenants"
    assert r.budget == BudgetMark("support-tenants", "tenant=t1", 0.83, 51.2, 1764547200, "over")
    assert read_result(answer()).budget is None
    assert read_result(answer(**{"x-bobr-budget": "nonsense"})).budget is None


@pytest.mark.parametrize("kind", KINDS)
def test_call_result_carries_budget(kind: str) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=COMPLETION, headers={"X-Bobr-Call-Id": "c1", "X-Bobr-Budget": EXAMPLE})

    async def body() -> Any:
        client = make(kind, handler)
        r = await go(client.call("support.reply", MESSAGES))
        await go(client.close())
        return r

    r = asyncio.run(body())
    assert r.budget == BudgetMark("support-tenants", "tenant=t1", 0.83, 51.2, 1764547200, "over")


def check(
    kind: str, handler: Callable[[httpx.Request], httpx.Response], operation: str, **kw: Any
) -> tuple[Any, list[httpx.Request]]:
    """Run one check_budgets; returns what it returned or raised, and the requests it sent."""
    seen: list[httpx.Request] = []

    def recording(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return handler(request)

    async def body() -> Any:
        client = make(kind, recording)
        try:
            return await go(client.check_budgets(operation, **kw))
        except Exception as e:
            return e
        finally:
            await go(client.close())

    return asyncio.run(body()), seen


def test_check_budgets_asks_bobr() -> None:
    got, seen = check("sync", lambda request: httpx.Response(200, json=CHECK), "support.capped", tenant="t1")
    assert got == CHECK
    assert len(seen) == 1
    r = seen[0]
    assert (r.method, str(r.url)) == (
        "GET",
        "http://bobr.test/admin/v1/budget-check?operation=support.capped&tenant=t1",
    )
    assert r.headers["authorization"] == "Bearer k"
    assert r.content == b""

    _, seen = check("sync", lambda request: httpx.Response(200, json=CHECK), "a b&c", tenant="", entity="e/1")
    assert str(seen[0].url) == "http://bobr.test/admin/v1/budget-check?operation=a+b%26c&entity=e%2F1"
    _, seen = check("sync", lambda request: httpx.Response(200, json=CHECK), "support.capped", entity="e1")
    assert seen[0].url.params.multi_items() == [("operation", "support.capped"), ("entity", "e1")]


@pytest.mark.parametrize("kind", KINDS)
def test_check_budgets_failures(kind: str) -> None:
    def refused(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("connection refused", request=request)

    got, seen = check(kind, refused, "support.capped")
    assert isinstance(got, bobr.GatewayUnreachable) and got.code == "gateway_unreachable" and got.status == 0
    assert len(seen) == 1

    def proxy(request: httpx.Request) -> httpx.Response:
        return httpx.Response(502, text="Bad Gateway")

    got, seen = check(kind, proxy, "support.capped")  # R5's gateway that is down: no X-Bobr-Call-Id
    assert isinstance(got, bobr.GatewayUnreachable) and got.code == "gateway_unreachable"
    assert len(seen) == 1

    def bobr_502(request: httpx.Request) -> httpx.Response:
        body = {"error": {"code": "vendor_unavailable", "message": "every vendor failed"}}
        return httpx.Response(502, json=body, headers={"X-Bobr-Call-Id": "c9"})

    got, seen = check(kind, bobr_502, "support.capped")
    assert isinstance(got, bobr.UpstreamError) and (got.code, got.status, got.call_id) == (
        "vendor_unavailable",
        502,
        "c9",
    )
    assert len(seen) == 1

    def unauthorized(request: httpx.Request) -> httpx.Response:
        return httpx.Response(401, json={"error": {"code": "unauthorized", "message": "bad key"}})

    got, seen = check(kind, unauthorized, "support.capped")
    assert isinstance(got, bobr.AuthError) and (got.code, got.message, got.status) == ("unauthorized", "bad key", 401)
    assert len(seen) == 1

    for body in (b"[]", b"not json", b'"text"', b"null"):
        got, seen = check(kind, lambda request, body=body: httpx.Response(200, content=body), "support.capped")
        assert isinstance(got, bobr.BadResponse), body
        assert (got.code, got.status) == ("bad_response", 200)
        assert got.message == "bobr's budget check answer is not a JSON object"
        assert len(seen) == 1

    def slow(request: httpx.Request) -> httpx.Response:
        raise httpx.ReadTimeout("timed out", request=request)

    got, seen = check(kind, slow, "support.capped")
    assert isinstance(got, bobr.Timeout) and got.code == "timeout"
    assert len(seen) == 1


def test_async_check_budgets() -> None:
    got, seen = check("async", lambda request: httpx.Response(200, json=CHECK), "support.capped", tenant="t1")
    assert got == CHECK
    assert [(r.method, str(r.url)) for r in seen] == [
        ("GET", "http://bobr.test/admin/v1/budget-check?operation=support.capped&tenant=t1")
    ]
    assert seen[0].headers["authorization"] == "Bearer k"


@pytest.mark.parametrize("kind", KINDS)
def test_check_budgets_posts_no_queue(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return httpx.Response(200, json=CHECK)

    async def body() -> None:
        client = make(kind, handler)
        client._state.queue.append({"id": "r1", "call_id": "r1", "operation": "support.reply"})
        await go(client.check_budgets("support.capped"))
        await go(client.close())

    asyncio.run(body())
    assert [r.url.path for r in seen] == ["/admin/v1/budget-check"]


@pytest.mark.parametrize("kind", KINDS)
def test_budget_exceeded_is_final(kind: str) -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.host != "bobr.test":
            return httpx.Response(200, json=COMPLETION)
        if request.url.path == "/admin/v1/resolve":
            return httpx.Response(200, json=CONFIG)
        body = {"error": {"code": "budget_exceeded", "message": "budget capped-hard is spent"}}
        headers = {"Retry-After": "30", "X-Bobr-Call-Id": "c429", "x-should-retry": "false"}
        return httpx.Response(429, json=body, headers=headers)

    async def body() -> Any:
        client = make(kind, handler, vendor_keys={"fake-a": "sk-fake-a"})
        await go(client.resolve("support.capped"))  # a cached config: a fallback could run, and must not
        seen.clear()
        try:
            await go(client.call("support.capped", MESSAGES))
        except Exception as e:
            return e
        finally:
            await go(client.close())

    e = asyncio.run(body())
    assert isinstance(e, bobr.RateLimited)
    assert (e.code, e.status, e.retry_after_ms, e.call_id, e.retryable) == (
        "budget_exceeded",
        429,
        30000,
        "c429",
        False,
    )
    assert [(r.method, r.url.host, r.url.path) for r in seen] == [("POST", "bobr.test", "/v1/chat/completions")]
