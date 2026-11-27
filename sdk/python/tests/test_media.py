# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""evaluate() and ocr() (R18), sync and async, with httpx.MockTransport."""

from __future__ import annotations

import asyncio
import copy
import json
from collections.abc import Callable
from typing import Any

import httpx
import pytest

import bobr
from bobr._core import call as core_call
from bobr._core import media
from bobr._core.call import CallRequest
from bobr._core.effects import HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import new_state

URL = "http://bobr.test"

Handler = Callable[[httpx.Request], httpx.Response]

ITEMS: list[dict[str, Any]] = [
    {"id": "c1", "text": "Acme sells payroll software to mid-size firms."},
    {"id": "c2", "json": {"name": "Example Bakery", "founded": 1998}},
]

QUESTIONS: list[dict[str, Any]] = [
    {"id": "b2b", "kind": "boolean", "instructions": "Does the company sell to businesses?"},
    {"id": "size", "kind": "choice", "instructions": "Company size", "options": ["small", "mid", "large"]},
    {
        "id": "intent",
        "kind": "score",
        "instructions": "Buying intent",
        "levels": ["low", "medium", "high"],
        "criteria": "high means an open project",
    },
]

EVALUATION: dict[str, Any] = {
    "id": "0193a1b2-0000-7000-8000-000000000001",
    "verdicts": [
        {
            "item": "c1",
            "answers": [
                {"question": "b2b", "kind": "boolean", "boolean": True, "probability": 0.91},
                {
                    "question": "size",
                    "kind": "choice",
                    "choice": "mid",
                    "probabilities": {"small": 0.1, "mid": 0.8, "large": 0.1},
                    "confidence": 0.8,
                },
                {
                    "question": "intent",
                    "kind": "score",
                    "score": 1.2,
                    "level": "medium",
                    "probabilities": {"low": 0.1, "medium": 0.6, "high": 0.3},
                },
                {"question": "x", "kind": "boolean", "abstained": True},
            ],
        }
    ],
    "usage": {"units": 600, "unit_kind": "vendor_unit"},
}

DOCUMENT: dict[str, Any] = {"type": "document_url", "document_url": "https://example.com/deck.pdf"}

OCR: dict[str, Any] = {
    "pages": [
        {
            "index": i,
            "markdown": f"# Page {i + 1}",
            "images": [{"id": f"img-{i}.jpeg", "top_left_x": 0}],
            "dimensions": {"dpi": 200, "height": 2200, "width": 1700},
        }
        for i in range(3)
    ],
    "model": "mistral-ocr-latest",
    "usage_info": {"pages_processed": 3, "doc_size_bytes": 1234},
}

HEADERS = {
    "X-Bobr-Call-Id": "0193a1b2-0000-7000-8000-000000000001",
    "X-Bobr-Vendor": "fake-w",
    "X-Bobr-Model": "judge-1",
    "X-Bobr-Variant": "default",
    "X-Bobr-Cost": "0.012",
    "X-Bobr-Fell-Back": "false",
}

# A cached config for each operation, so a fallback would have all it needs: an openai endpoint, a key.
CONFIG: dict[str, Any] = {
    "operation": "leads.check",
    "variant": "default",
    "type": "chat",
    "model_name": "small-1",
    "model": {"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1-v"}]}]},
    "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1"}},
}


def make(handler: Handler, **kw: Any) -> bobr.Client:
    return bobr.Client(url=URL, key="k", transport=httpx.MockTransport(handler), **kw)


def make_async(handler: Handler, **kw: Any) -> bobr.AsyncClient:
    return bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(handler), **kw)


def answering(status: int, body: Any, seen: list[httpx.Request], headers: dict[str, str] | None = None) -> Handler:
    """A handler that records each request and answers status with body (JSON, or bytes as they are)."""

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if isinstance(body, bytes):
            return httpx.Response(status, content=body, headers=headers or {})
        return httpx.Response(status, json=body, headers=headers or {})

    return handler


def body_of(request: httpx.Request) -> dict[str, Any]:
    return json.loads(request.content)


def test_evaluate_sends_items_and_questions() -> None:
    seen: list[httpx.Request] = []
    with make(answering(200, EVALUATION, seen, HEADERS)) as client:
        client._state.queue.append({"id": "r1"})  # pyright: ignore[reportPrivateUsage]
        client.evaluate("leads.check", ITEMS, QUESTIONS, tenant="t1")
        assert len(seen) == 1  # no resolve and no ledger post after it (R18)
        r = seen[0]
        assert (r.method, str(r.url)) == ("POST", f"{URL}/v1/evaluations")
        assert r.headers["authorization"] == "Bearer k"
        assert r.headers["content-type"] == "application/json"
        assert r.headers["accept"] == "application/json"
        assert r.headers["x-bobr-operation"] == "leads.check"
        assert r.headers["x-bobr-tenant"] == "t1"
        for name in ("x-bobr-entity", "x-bobr-unit", "x-bobr-session", "x-bobr-run", "x-bobr-variant", "traceparent"):
            assert name not in r.headers
        assert body_of(r) == {"items": ITEMS, "questions": QUESTIONS, "allow_abstain": False}

        traceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
        client.evaluate(
            "leads.check",
            ITEMS[:1],
            QUESTIONS[:1],
            allow_abstain=True,
            context="Firms in the EU.",
            extra={"seed": 7},
            model="judge-1",
            entity="e1",
            unit="u1",
            session="s1",
            run="r1",
            variant="b",
            traceparent=traceparent,
        )
        r = seen[1]
        assert {k: r.headers[k] for k in ("x-bobr-entity", "x-bobr-unit", "x-bobr-session", "x-bobr-run")} == {
            "x-bobr-entity": "e1",
            "x-bobr-unit": "u1",
            "x-bobr-session": "s1",
            "x-bobr-run": "r1",
        }
        assert r.headers["x-bobr-variant"] == "b"
        assert r.headers["traceparent"] == traceparent
        assert body_of(r) == {
            "items": ITEMS[:1],
            "questions": QUESTIONS[:1],
            "allow_abstain": True,
            "context": "Firms in the EU.",
            "extra": {"seed": 7},
            "model": "judge-1",
        }
        assert client._state.queue == [{"id": "r1"}]  # pyright: ignore[reportPrivateUsage]


def test_evaluate_reads_typed_answers() -> None:
    answer = copy.deepcopy(EVALUATION)
    answer["verdicts"][0]["answers"][0]["novel"] = {"added": "later"}  # a field the SDK does not know
    answer["verdicts"].append(
        {
            "item": "c2",
            "answers": [
                {"question": "q", "kind": "rank", "score": "2", "probability": True, "abstained": "yes"},
                "not an answer",
            ],
        }
    )
    seen: list[httpx.Request] = []
    with make(answering(200, answer, seen, HEADERS)) as client:
        e = client.evaluate("leads.check", ITEMS, QUESTIONS)
    assert e.id == "0193a1b2-0000-7000-8000-000000000001"
    assert e.usage == {"units": 600, "unit_kind": "vendor_unit"}
    assert (e.call_id, e.vendor, e.model, e.variant) == (HEADERS["X-Bobr-Call-Id"], "fake-w", "judge-1", "default")
    assert e.cost_usd == pytest.approx(0.012)
    assert e.fell_back is False
    assert e.via == "gateway"

    assert [v.item for v in e.verdicts] == ["c1", "c2"]
    b2b, size, intent, abstained = e.verdicts[0].answers
    assert b2b == bobr.EvalAnswer(question="b2b", kind="boolean", boolean=True, probability=0.91)
    assert (size.kind, size.choice, size.confidence) == ("choice", "mid", 0.8)
    assert size.probabilities is not None and size.probabilities["mid"] == 0.8
    assert size.boolean is None and size.score is None
    assert (intent.kind, intent.score, intent.level) == ("score", 1.2, "medium")
    assert intent.probabilities == {"low": 0.1, "medium": 0.6, "high": 0.3}
    assert abstained.abstained is True
    assert abstained.boolean is None and abstained.probability is None and abstained.reason == ""

    # A kind added later is kept as sent; a field of the wrong JSON type reads as missing.
    (rank,) = e.verdicts[1].answers
    assert rank == bobr.EvalAnswer(question="q", kind="rank")


def test_ocr_sends_mistral_json() -> None:
    seen: list[httpx.Request] = []
    with make(answering(200, OCR, seen, HEADERS)) as client:
        client.ocr("doc.read", DOCUMENT, pages=[0, 1])
        client.ocr(
            "doc.read",
            {"type": "image_url", "image_url": "data:image/png;base64,iVBORw0KGgo="},
            model="ocr-x",
            include_image_base64=True,
            tenant="t1",
        )
    assert len(seen) == 2
    r = seen[0]
    assert (r.method, str(r.url)) == ("POST", f"{URL}/v1/ocr")
    assert r.headers["authorization"] == "Bearer k"
    assert r.headers["x-bobr-operation"] == "doc.read"
    assert "x-bobr-tenant" not in r.headers
    assert body_of(r) == {"document": DOCUMENT, "pages": [0, 1]}
    r = seen[1]
    assert r.headers["x-bobr-tenant"] == "t1"
    assert body_of(r) == {
        "document": {"type": "image_url", "image_url": "data:image/png;base64,iVBORw0KGgo="},
        "include_image_base64": True,
        "model": "ocr-x",
    }


def test_ocr_reads_pages() -> None:
    seen: list[httpx.Request] = []
    headers = {**HEADERS, "X-Bobr-Vendor": "fake-mi", "X-Bobr-Model": "ocr-x", "X-Bobr-Cost": "0.003"}
    with make(answering(200, OCR, seen, headers)) as client:
        o = client.ocr("doc.read", DOCUMENT)
    assert [(p.index, p.markdown) for p in o.pages] == [(0, "# Page 1"), (1, "# Page 2"), (2, "# Page 3")]
    assert o.pages[0].images == ({"id": "img-0.jpeg", "top_left_x": 0},)
    assert o.pages[0].dimensions == {"dpi": 200, "height": 2200, "width": 1700}
    assert o.usage_info == {"pages_processed": 3, "doc_size_bytes": 1234}
    assert o.pages_processed == 3
    assert (o.vendor, o.model, o.cost_usd, o.fell_back, o.via) == ("fake-mi", "ocr-x", 0.003, False, "gateway")
    assert o.call_id == HEADERS["X-Bobr-Call-Id"]

    # A page without images or dimensions, and no usage_info: empty values, never an error.
    seen.clear()
    with make(answering(200, {"pages": [{"index": 0, "markdown": "x"}]}, seen)) as client:
        o = client.ocr("doc.read", DOCUMENT)
    assert o.pages == (bobr.OcrPage(index=0, markdown="x"),)
    assert (o.usage_info, o.pages_processed, o.call_id, o.cost_usd) == ({}, 0, "", None)


def down(seen: list[httpx.Request], *, refuse: bool) -> Handler:
    """bobr answers resolve with CONFIG, then refuses every other request (or answers it 503 as a proxy would);
    any other host is the vendor."""

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        if request.url.host != "bobr.test":
            return httpx.Response(200, json={"choices": []})
        if request.url.path == "/admin/v1/resolve":
            return httpx.Response(200, json={**CONFIG, "operation": request.url.params["operation"]})
        if refuse:
            raise httpx.ConnectError("connection refused", request=request)
        return httpx.Response(503, text="gateway unavailable")

    return handler


@pytest.mark.parametrize("refuse", [True, False])
def test_gateway_down_never_falls_back(refuse: bool) -> None:
    seen: list[httpx.Request] = []
    with make(down(seen, refuse=refuse), vendor_keys={"fake-a": "sk-fake-a"}) as client:
        client.resolve("leads.check")
        client.resolve("doc.read")
        seen.clear()
        with pytest.raises(bobr.GatewayUnreachable) as ev:
            client.evaluate("leads.check", ITEMS, QUESTIONS)
        with pytest.raises(bobr.GatewayUnreachable) as oc:
            client.ocr("doc.read", DOCUMENT)
        for e in (ev.value, oc.value):
            assert (e.code, e.status, e.call_id, e.retryable, e.retry_after_ms) == (
                "gateway_unreachable",
                0,
                "",
                False,
                0,
            )
            assert "never falls back" in e.message
        assert [(r.method, str(r.url)) for r in seen] == [
            ("POST", f"{URL}/v1/evaluations"),
            ("POST", f"{URL}/v1/ocr"),
        ]
        assert client._state.queue == []  # pyright: ignore[reportPrivateUsage]


def test_errors_and_bad_bodies() -> None:
    seen: list[httpx.Request] = []
    error = {"error": {"code": "invalid", "message": "items[0].id is empty"}}
    with make(answering(400, error, seen, {"X-Bobr-Call-Id": "c9"})) as client, pytest.raises(bobr.InvalidRequest) as e:
        client.evaluate("leads.check", ITEMS, QUESTIONS)
    assert (e.value.code, e.value.message, e.value.status, e.value.call_id) == (
        "invalid",
        "items[0].id is empty",
        400,
        "c9",
    )
    assert len(seen) == 1

    # /v1/ocr answers in the OpenAI format; R4 reads it the same way.
    seen.clear()
    limited = {"error": {"message": "slow down", "type": "rate_limit", "code": "rate_limit"}}
    retry = {"Retry-After": "2", "X-Bobr-Call-Id": "c8", "x-should-retry": "true"}
    with make(answering(429, limited, seen, retry)) as client, pytest.raises(bobr.RateLimited) as r:
        client.ocr("doc.read", DOCUMENT)
    assert (r.value.code, r.value.retry_after_ms, r.value.retryable) == ("rate_limit", 2000, True)
    assert len(seen) == 1

    # bobr's own 502 carries a call id: an error, never the gateway down.
    seen.clear()
    with make(answering(502, {"error": {"code": "bad_output"}}, seen, {"X-Bobr-Call-Id": "c7"})) as client:
        with pytest.raises(bobr.UpstreamError) as u:
            client.evaluate("leads.check", ITEMS, QUESTIONS)
        assert (u.value.code, u.value.status) == ("bad_output", 502)
    assert len(seen) == 1

    for status_body, call in (
        ({**EVALUATION, "verdicts": "c1"}, "evaluate"),
        ({k: v for k, v in EVALUATION.items() if k != "verdicts"}, "evaluate"),
        ([EVALUATION], "evaluate"),
        (b"not json", "evaluate"),
        ({**OCR, "pages": {"0": "x"}}, "ocr"),
        (b"", "ocr"),
    ):
        seen.clear()
        with make(answering(200, status_body, seen, HEADERS)) as client, pytest.raises(bobr.BadResponse) as b:
            if call == "evaluate":
                client.evaluate("leads.check", ITEMS, QUESTIONS)
            else:
                client.ocr("doc.read", DOCUMENT)
        assert (b.value.code, b.value.status, b.value.call_id) == ("bad_response", 200, HEADERS["X-Bobr-Call-Id"])
        assert len(seen) == 1


def test_timeout_is_not_down() -> None:
    """A timeout is an error, never the gateway down (R5, R6)."""
    gen = media.evaluate(new_state(URL, "k", None, None, 60.0, 300.0, None), CallRequest("leads.check", []), [], [])
    assert isinstance(next(gen), HTTPRequest)
    with pytest.raises(bobr.Timeout):
        gen.send(NoAnswer(timeout=True, detail="ReadTimeout"))
    gen = media.ocr(new_state(URL, "k", None, None, 60.0, 300.0, None), CallRequest("doc.read", []), DOCUMENT)
    next(gen)
    with pytest.raises(bobr.GatewayUnreachable):
        gen.send(HTTPResponse(504, {}, b"upstream timed out"))


def test_call_fields_need_no_chat_reader(monkeypatch: pytest.MonkeyPatch) -> None:
    """The call fields come from R2's header reader alone, never from the chat completion reader."""

    def not_a_chat(body: Any) -> Any:
        raise AssertionError("the chat reader read an evaluation")

    monkeypatch.setattr(core_call, "read_completion", not_a_chat)
    seen: list[httpx.Request] = []
    with make(answering(200, EVALUATION, seen, HEADERS)) as client:
        e = client.evaluate("leads.check", ITEMS, QUESTIONS)
    assert (e.call_id, e.vendor, e.model, e.variant, e.fell_back) == (
        HEADERS["X-Bobr-Call-Id"],
        "fake-w",
        "judge-1",
        "default",
        False,
    )
    assert e.cost_usd == pytest.approx(0.012)


def test_nan_is_refused_before_sending() -> None:
    seen: list[httpx.Request] = []
    with make(answering(200, EVALUATION, seen, HEADERS)) as client:
        for items, extra in (([{"id": "c1", "json": {"score": float("nan")}}], None), (ITEMS, {"t": float("inf")})):
            with pytest.raises(ValueError):
                client.evaluate("leads.check", items, QUESTIONS, extra=extra)
    assert seen == []


def test_async_evaluate_and_ocr() -> None:
    sync_seen: list[httpx.Request] = []
    async_seen: list[httpx.Request] = []

    def answer(seen: list[httpx.Request]) -> Handler:
        def handler(request: httpx.Request) -> httpx.Response:
            seen.append(request)
            if request.url.path == "/v1/ocr":
                return httpx.Response(200, json=OCR, headers=HEADERS)
            return httpx.Response(200, json=EVALUATION, headers=HEADERS)

        return handler

    options: dict[str, Any] = {"tenant": "t1", "run": "r1", "model": "judge-1"}
    with make(answer(sync_seen)) as client:
        want_e = client.evaluate("leads.check", ITEMS, QUESTIONS, context="c", **options)
        want_o = client.ocr("doc.read", DOCUMENT, pages=[2], **options)

    async def body() -> tuple[bobr.EvalResult, bobr.OcrResult]:
        async with make_async(answer(async_seen)) as client:
            e = await client.evaluate("leads.check", ITEMS, QUESTIONS, context="c", **options)
            o = await client.ocr("doc.read", DOCUMENT, pages=[2], **options)
            return e, o

    got_e, got_o = asyncio.run(body())
    assert (got_e, got_o) == (want_e, want_o)
    assert len(async_seen) == len(sync_seen) == 2
    for a, s in zip(async_seen, sync_seen, strict=True):
        assert (a.method, str(a.url), a.content) == (s.method, str(s.url), s.content)
        assert {k: v for k, v in a.headers.items() if k.startswith("x-bobr")} == {
            k: v for k, v in s.headers.items() if k.startswith("x-bobr")
        }

    def refused(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("connection refused", request=request)

    async def down_body() -> None:
        async with make_async(refused) as client:
            with pytest.raises(bobr.GatewayUnreachable):
                await client.evaluate("leads.check", ITEMS, QUESTIONS)
            with pytest.raises(bobr.GatewayUnreachable):
                await client.ocr("doc.read", DOCUMENT)

    asyncio.run(down_body())


def test_exports() -> None:
    for name in ("EvalAnswer", "EvalVerdict", "EvalResult", "OcrPage", "OcrResult"):
        assert name in bobr.__all__
        assert getattr(bobr, name).__module__ == "bobr._types"
