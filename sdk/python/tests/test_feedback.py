# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""score() and outcome() (R16, R20): one POST each, sent once, never raised into the app, through both clients
with httpx.MockTransport."""

from __future__ import annotations

import asyncio
import json
import logging
from collections.abc import Callable
from datetime import datetime, timedelta, timezone
from typing import Any

import httpx
import pytest

import bobr

URL = "http://bobr.test"
KEY = "bobr_k1"

Handler = Callable[[httpx.Request], httpx.Response]


def ok(body: Any) -> Handler:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=body)

    return handler


def refused(request: httpx.Request) -> httpx.Response:
    raise httpx.ConnectError("connection refused", request=request)


def recorder(handler: Handler, seen: list[httpx.Request]) -> Handler:
    def record(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return handler(request)

    return record


def client(handler: Handler) -> bobr.Client:
    return bobr.Client(url=URL, key=KEY, transport=httpx.MockTransport(handler))


def async_client(handler: Handler) -> bobr.AsyncClient:
    return bobr.AsyncClient(url=URL, key=KEY, transport=httpx.MockTransport(handler))


def body(request: httpx.Request) -> Any:
    return json.loads(request.content)


def warnings(caplog: pytest.LogCaptureFixture) -> list[str]:
    return [r.getMessage() for r in caplog.records if r.name == "bobr" and r.levelno == logging.WARNING]


STORED_SCORE: bobr.Score = {
    "id": "s1",
    "call_id": "c1",
    "name": "user_rating",
    "source": "feedback",
    "state": "scored",
    "value": 1,
    "comment": "Helpful",
    "external_id": "fb-1",
    "created_at": "2026-11-24T10:03:00Z",
}


def test_outcome_posts_one_outcome_in_snake_case() -> None:
    seen: list[httpx.Request] = []
    c = client(recorder(ok({"inserted": 1, "duplicates": 0}), seen))
    at = datetime(2026, 11, 24, 10, 3, tzinfo=timezone.utc)
    r = c.outcome("reply", unit="u0042", value=0, at=at, external_id="reply-8812")
    assert r == bobr.OutcomeResult(1, 0, None)
    assert [(q.method, str(q.url)) for q in seen] == [("POST", f"{URL}/v1/outcomes")]
    q = seen[0]
    assert q.headers["authorization"] == f"Bearer {KEY}"
    assert q.headers["content-type"] == "application/json"
    assert q.content == (
        b'{"outcomes":[{"name":"reply","unit":"u0042","value":0,'
        b'"at":"2026-11-24T10:03:00.000Z","external_id":"reply-8812"}]}'
    )


def test_outcome_leaves_out_empty_fields() -> None:
    seen: list[httpx.Request] = []
    c = client(recorder(ok({"inserted": 1, "duplicates": 0}), seen))
    c.outcome("reply", call_id="c1", tenant="")
    assert body(seen[0]) == {"outcomes": [{"name": "reply", "call_id": "c1"}]}


def test_outcome_writes_at_in_utc_with_milliseconds() -> None:
    seen: list[httpx.Request] = []
    c = client(recorder(ok({"inserted": 1, "duplicates": 0}), seen))
    c.outcome("reply", unit="u1", at=datetime(2026, 11, 24, 10, 3, 0, 123456))  # naive: taken as UTC
    c.outcome("reply", unit="u1", at=datetime(2026, 11, 24, 12, 3, tzinfo=timezone(timedelta(hours=2))))
    c.outcome("reply", unit="u1", at="2026-11-24T10:03:00Z")  # a string goes as given
    assert [body(q)["outcomes"][0]["at"] for q in seen] == [
        "2026-11-24T10:03:00.123Z",
        "2026-11-24T10:03:00.000Z",
        "2026-11-24T10:03:00Z",
    ]


def test_outcome_reads_the_counts_as_ints() -> None:
    assert client(ok({"inserted": 2.0, "duplicates": "1"})).outcome("reply", unit="u1") == bobr.OutcomeResult(2, 0)
    assert client(ok({})).outcome("reply", unit="u1") == bobr.OutcomeResult(0, 0)


@pytest.mark.parametrize("answer", [b"[1, 2]", b"null", b"5", b"not json", b"<html>gateway</html>"])
def test_outcome_answer_that_is_not_an_object_is_bad_response(answer: bytes, caplog: pytest.LogCaptureFixture) -> None:
    """A 200 that is not a JSON object is the wrong server or a proxy's page: bad_response, never zero counts."""
    caplog.set_level(logging.WARNING, logger="bobr")
    r = client(lambda q: httpx.Response(200, content=answer)).outcome("reply", unit="u0042")
    assert (r.inserted, r.duplicates) == (0, 0)
    assert r.error is not None and (r.error.code, r.error.status) == ("bad_response", 200)
    assert warnings(caplog) == ["bobr: outcome not stored: bad_response (status 200)"]


def test_warning_logs_only_a_code_that_looks_like_bobrs(caplog: pytest.LogCaptureFixture) -> None:
    """The code comes from the answer's body: one that is not 1 to 64 of a-z, 0-9, '_', '.' and '-' is logged as
    http_<status>, so it cannot write a line of its own. The error keeps the code as sent."""
    caplog.set_level(logging.WARNING, logger="bobr")
    forged = "x\nbobr: forged line"

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(502, json={"error": {"code": forged, "message": "no"}})

    o = client(handler).outcome("reply", unit="u0042")
    s = client(handler).score("c1", name="user_rating", value=1)
    long = client(lambda q: httpx.Response(500, json={"error": {"code": "a" * 65}})).outcome("reply", unit="u1")
    assert o.error is not None and o.error.code == forged
    assert s.error is not None and s.error.code == forged
    assert long.error is not None and long.error.code == "a" * 65
    assert warnings(caplog) == [
        "bobr: outcome not stored: http_502 (status 502)",
        "bobr: score failed: http_502 (502)",
        "bobr: outcome not stored: http_500 (status 500)",
    ]


def test_outcome_never_raises_when_bobr_is_unreachable(caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.WARNING, logger="bobr")
    r = client(refused).outcome("reply", unit="u0042", value=1, external_id="reply-8812")
    assert (r.inserted, r.duplicates) == (0, 0)
    assert r.error is not None and r.error.code == "gateway_unreachable" and r.error.status == 0
    lines = warnings(caplog)
    assert lines == ["bobr: outcome not stored: gateway_unreachable (status 0)"]
    assert all("u0042" not in line and "reply" not in line for line in lines)


def test_outcome_returns_bobrs_error() -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        error = {"error": {"code": "internal", "message": "the store failed"}}
        return httpx.Response(500, json=error, headers={"X-Bobr-Call-Id": "req-1"})

    r = client(handler).outcome("reply", unit="u0042")
    assert (r.inserted, r.duplicates) == (0, 0)
    assert r.error is not None
    assert (r.error.code, r.error.status, r.error.call_id) == ("internal", 500, "req-1")


def test_outcome_sends_once() -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            500, json={"error": {"code": "internal", "message": "no"}}, headers={"X-Bobr-Call-Id": "r"}
        )

    client(recorder(handler, seen)).outcome("reply", unit="u0042")
    assert len(seen) == 1


def test_outcome_proxy_answer_is_an_error_not_a_retry() -> None:
    seen: list[httpx.Request] = []
    handler = recorder(lambda q: httpx.Response(503, text="gateway unavailable"), seen)
    r = client(handler).outcome("reply", unit="u0042")
    assert r.error is not None and r.error.status == 503
    assert len(seen) == 1


def test_outcome_wraps_any_other_failure(caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.WARNING, logger="bobr")

    def broken(request: httpx.Request) -> httpx.Response:
        raise RuntimeError("the transport broke")

    r = client(broken).outcome("reply", unit="u0042")
    assert (r.inserted, r.duplicates) == (0, 0)
    assert r.error is not None and r.error.code == "client_error" and r.error.status == 0
    assert warnings(caplog) == ["bobr: outcome not stored: client_error (status 0)"]


def test_outcome_refuses_a_value_that_is_not_finite() -> None:
    seen: list[httpx.Request] = []
    r = client(recorder(ok({}), seen)).outcome("reply", unit="u0042", value=float("nan"))
    assert r.error is not None and r.error.code == "client_error"
    assert seen == []


def test_score_posts_and_never_raises(caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.WARNING, logger="bobr")
    seen: list[httpx.Request] = []
    c = client(recorder(ok({"scores": [STORED_SCORE]}), seen))
    r = c.score("c1", name="user_rating", value=1, comment="Helpful", external_id="fb-1")
    assert r == bobr.ScoreResult(ok=True, score=STORED_SCORE)
    assert [(q.method, str(q.url)) for q in seen] == [("POST", f"{URL}/v1/scores")]
    assert seen[0].headers["authorization"] == f"Bearer {KEY}"
    assert seen[0].headers["content-type"] == "application/json"
    assert body(seen[0]) == {
        "scores": [{"call_id": "c1", "name": "user_rating", "value": 1, "comment": "Helpful", "external_id": "fb-1"}]
    }
    assert warnings(caplog) == []

    r = client(refused).score("c1", name="user_rating", value=1, comment="Helpful", external_id="fb-1")
    assert r.ok is False and r.score is None
    assert r.error is not None and r.error.code == "gateway_unreachable" and r.error.status == 0
    lines = warnings(caplog)
    assert lines == ["bobr: score failed: gateway_unreachable (0)"]
    assert all("fb-1" not in line and "Helpful" not in line and "user_rating" not in line for line in lines)


def test_score_sends_value_0_and_a_choice() -> None:
    seen: list[httpx.Request] = []
    c = client(recorder(ok({"scores": [STORED_SCORE]}), seen))
    c.score("c1", name="user_rating", value=0)
    c.score("c1", name="tone", choice="warm", comment="")
    assert [body(q)["scores"] for q in seen] == [
        [{"call_id": "c1", "name": "user_rating", "value": 0}],
        [{"call_id": "c1", "name": "tone", "choice": "warm"}],
    ]


def test_score_returns_bobrs_error_and_an_answer_with_no_score() -> None:
    def invalid(request: httpx.Request) -> httpx.Response:
        error = {"error": {"code": "invalid", "message": "set value or choice"}}
        return httpx.Response(400, json=error, headers={"X-Bobr-Call-Id": "req-2"})

    r = client(invalid).score("c1", name="user_rating")
    assert r.ok is False and r.error is not None and (r.error.code, r.error.status) == ("invalid", 400)

    r = client(ok({"scores": []})).score("c1", name="user_rating", value=1)
    assert r.error is not None and (r.error.code, r.error.status) == ("bad_response", 200)

    r = client(lambda q: httpx.Response(200, content=b"<html>")).score("c1", name="user_rating", value=1)
    assert r.error is not None and (r.error.code, r.error.status) == ("bad_response", 200)


def test_async_outcome_and_score(caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.WARNING, logger="bobr")
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/scores":
            return httpx.Response(200, json={"scores": [STORED_SCORE]})
        return httpx.Response(200, json={"inserted": 1, "duplicates": 0})

    async def run() -> None:
        c = async_client(recorder(handler, seen))
        at = datetime(2026, 11, 24, 10, 3, tzinfo=timezone.utc)
        assert await c.outcome("reply", unit="u0042", value=0, at=at, external_id="reply-8812") == bobr.OutcomeResult(
            1, 0
        )
        r = await c.score("c1", name="user_rating", value=1, comment="Helpful", external_id="fb-1")
        assert r == bobr.ScoreResult(ok=True, score=STORED_SCORE)
        await c.close()

        down = async_client(refused)
        o = await down.outcome("reply", unit="u0042")
        assert (o.inserted, o.duplicates) == (0, 0) and o.error is not None and o.error.code == "gateway_unreachable"
        s = await down.score("c1", name="user_rating", value=1, comment="Helpful")
        assert s.ok is False and s.error is not None and s.error.code == "gateway_unreachable"
        await down.close()

    asyncio.run(run())
    assert [body(q) for q in seen] == [
        {
            "outcomes": [
                {
                    "name": "reply",
                    "unit": "u0042",
                    "value": 0,
                    "at": "2026-11-24T10:03:00.000Z",
                    "external_id": "reply-8812",
                }
            ]
        },
        {"scores": [{"call_id": "c1", "name": "user_rating", "value": 1, "comment": "Helpful", "external_id": "fb-1"}]},
    ]
    assert warnings(caplog) == [
        "bobr: outcome not stored: gateway_unreachable (status 0)",
        "bobr: score failed: gateway_unreachable (0)",
    ]


def test_async_outcome_lets_cancel_through() -> None:
    class Forever(httpx.AsyncBaseTransport):
        def __init__(self) -> None:
            self.started = asyncio.Event()

        async def handle_async_request(self, request: httpx.Request) -> httpx.Response:
            self.started.set()
            await asyncio.Event().wait()  # never set
            raise AssertionError("unreachable")

    async def run() -> None:
        transport = Forever()
        c = bobr.AsyncClient(url=URL, key=KEY, transport=transport)
        task = asyncio.create_task(c.outcome("reply", unit="u0042"))
        await transport.started.wait()
        task.cancel()
        with pytest.raises(asyncio.CancelledError):
            await task
        await c.close()

    asyncio.run(run())


def test_delete_score_by_id_or_external_id_and_never_raises(caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.WARNING, logger="bobr")
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.params.get("external_id") == "gone":
            return httpx.Response(404, json={"error": {"code": "not_found", "message": "no such score"}})
        return httpx.Response(204)

    c = client(recorder(handler, seen))
    assert c.delete_score("s1") == bobr.ScoreResult(ok=True)
    assert c.delete_score(external_id="fb 1&x") == bobr.ScoreResult(ok=True)
    assert [(q.method, str(q.url), q.content) for q in seen] == [
        ("DELETE", f"{URL}/v1/scores/s1", b""),
        ("DELETE", f"{URL}/v1/scores?external_id=fb+1%26x", b""),
    ]
    assert seen[0].headers["authorization"] == f"Bearer {KEY}"
    r = c.delete_score(external_id="gone")
    assert r.ok is False and r.error is not None and (r.error.code, r.error.status) == ("not_found", 404)

    async def run() -> bobr.ScoreResult:
        down = async_client(refused)
        try:
            return await down.delete_score(external_id="fb-1")
        finally:
            await down.close()

    r = asyncio.run(run())
    assert r.ok is False and r.error is not None and r.error.code == "gateway_unreachable"
    assert warnings(caplog) == ["bobr: score failed: not_found (404)", "bobr: score failed: gateway_unreachable (0)"]
