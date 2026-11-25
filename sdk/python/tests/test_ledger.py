# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Report, the ledger queue, its posting and flush (R11), and the queue file's content (R12)."""

# The tests read keys of rows they know are set.
# pyright: reportTypedDictNotRequiredAccess=false

from __future__ import annotations

import asyncio
import json
import re
import threading
from collections.abc import Callable, Generator
from typing import Any, cast

import httpx
import pytest

import bobr
from bobr._core import call, ledger
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, Spawn, WriteFile
from bobr._core.state import State, new_state
from bobr._errors import AuthError, GatewayUnreachable, Timeout
from bobr._types import CallRow, ReportResult, Resolved, Usage

URL = "http://bobr.test"
LEDGER = f"{URL}/v1/ledger/calls"
UUID7 = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
CALL_ID = "01936f3e-8a00-7000-8000-0000000000aa"
TRACE = "4bf92f3577b34da6a3ce929d0e0e4736"
PARENT = "00f067aa0ba902b7"

COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}

RESOLVED = Resolved(
    operation="support.reply",
    group="support",
    variant="default",
    type="chat",
    model_name="small-1",
    model_version=3,
    config_hash="h-123",
)

USAGE = Usage(
    input_tokens=10,
    cache_read_tokens=2,
    cache_write_tokens=3,
    cache_write_long_tokens=1,
    reasoning_tokens=4,
    output_tokens=5,
)

Answerer = Callable[[HTTPRequest], "HTTPResponse | NoAnswer | Exception"]


def state(**kw: Any) -> State:
    args: dict[str, Any] = {
        "url": URL,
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


def rows(n: int, start: int = 0) -> list[CallRow]:
    return [CallRow(id=f"r{i}", operation="support.reply") for i in range(start, start + n)]


def answer(status: int, body: Any = None) -> HTTPResponse:
    data = body if isinstance(body, bytes) else json.dumps(body if body is not None else {}).encode()
    return HTTPResponse(status, {}, data)


def drive(gen: Generator[Effect, Any, Any], answerer: Answerer | None = None) -> tuple[Any, list[Effect]]:
    """Run gen by hand: each HTTPRequest gets answerer's answer (an Exception is thrown in), any other effect
    None. Returns what gen returns and every effect it yielded."""
    effects: list[Effect] = []
    to_send: Any = None
    to_throw: Exception | None = None
    try:
        while True:
            effect = gen.throw(to_throw) if to_throw is not None else gen.send(to_send)
            effects.append(effect)
            to_send, to_throw = None, None
            if isinstance(effect, HTTPRequest):
                assert answerer is not None, f"unexpected request {effect.url}"
                got = answerer(effect)
                if isinstance(got, Exception):
                    to_throw = got
                else:
                    to_send = got
    except StopIteration as stop:
        return stop.value, effects


def requests(effects: list[Effect]) -> list[HTTPRequest]:
    return [e for e in effects if isinstance(e, HTTPRequest)]


def posted_ids(request: HTTPRequest) -> list[str]:
    assert request.method == "POST"
    assert request.url == LEDGER
    assert request.headers["Authorization"] == "Bearer k"
    assert request.headers["Content-Type"] == "application/json"
    assert request.body is not None
    return [r["id"] for r in json.loads(request.body)["calls"]]


def queue_ids(st: State) -> list[str]:
    return [r.get("id", "") for r in st.queue]


def req(**kw: Any) -> call.CallRequest:
    return call.CallRequest("support.reply", [{"role": "user", "content": "hi"}], **kw)


def row_of(status: int, **kw: Any) -> CallRow:
    """A direct row with the defaults below; kw changes the request's fields."""
    return ledger.direct_row(
        req(**kw),
        RESOLVED,
        call_id=CALL_ID,
        started_at_ms=1_795_514_400_123,  # 2026-11-24T10:00:00.123Z
        latency_ms=812,
        vendor="fake-a",
        vendor_model="small-1-2026",
        status=status,
        finish_reason="stop" if status == 200 else "",
        usage=USAGE,
        cost_usd=0.000022,
        cost_source="price_table",
        error_code="context_length_exceeded" if status == 400 else "",
    )


# The queue.


def test_queue_drops_oldest_past_1000() -> None:
    st = state()
    added = rows(1001)
    for row in added:
        _, effects = drive(ledger.enqueue(st, row))
        assert effects == []  # no config path: no queue file
    assert len(st.queue) == 1000
    assert st.queue[0] is added[1]
    assert st.queue[-1] is added[1000]
    assert all(r is not added[0] for r in st.queue)


def test_queue_is_safe_across_threads() -> None:
    st = state()

    def add(start: int) -> None:
        for row in rows(300, start):
            drive(ledger.enqueue(st, row))

    threads = [threading.Thread(target=add, args=(i * 300,)) for i in range(8)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    assert len(st.queue) == 1000
    assert len({id(r) for r in st.queue}) == 1000


def test_post_removes_rows_by_identity() -> None:
    st = state()
    first = CallRow(id="same")
    drive(ledger.enqueue(st, first))
    gen = ledger.post_queue(st)
    request = next(gen)
    assert isinstance(request, HTTPRequest)
    assert posted_ids(request) == ["same"]
    # While the post is in flight, 1000 rows equal to the posted one push it out of the queue.
    equal = [CallRow(id="same") for _ in range(1000)]
    for row in equal:
        drive(ledger.enqueue(st, row))
    assert all(r is not first for r in st.queue)
    second = gen.send(answer(200))  # the posted row is gone already; the equal rows stay
    assert isinstance(second, HTTPRequest)
    assert len(st.queue) == 1000
    with pytest.raises(StopIteration):
        gen.send(answer(500))
    assert len(st.queue) == 1000


# trace_id and error_kind.


def test_trace_id_from_valid_traceparent() -> None:
    assert ledger.trace_id(f"00-{TRACE}-{PARENT}-01", CALL_ID) == TRACE
    assert ledger.trace_id(f"00-{TRACE}-{PARENT}-00", CALL_ID) == TRACE


def test_trace_id_falls_back_to_call_id() -> None:
    no_dashes = CALL_ID.replace("-", "")
    for traceparent in [
        f"00-{TRACE.upper()}-{PARENT}-01",
        f"00-{TRACE}-{PARENT.upper()}-01",
        f"00-{TRACE}-{PARENT}-0A",
        f"01-{TRACE}-{PARENT}-01",
        f"00-{'0' * 32}-{PARENT}-01",
        f"00-{TRACE}-{'0' * 16}-01",
        f"00-{TRACE[:31]}-{PARENT}-01",
        f"00-{TRACE}-{PARENT[:15]}-01",
        f"00-{TRACE}-{PARENT}-01-extra",
        f"00-{TRACE}-{PARENT}-01\n",
        f" 00-{TRACE}-{PARENT}-01",
        "",
        None,
    ]:
        assert ledger.trace_id(traceparent, CALL_ID) == no_dashes, traceparent


def test_error_kind() -> None:
    cases = [
        (429, "", "rate_limit"),
        (401, "", "auth"),
        (403, "", "auth"),
        (404, "", "unavailable"),
        (400, "context_length_exceeded", "context_length"),
        (400, "invalid_request_error", "bad_request"),
        (400, "", "bad_request"),
        (422, "", "bad_request"),
        (409, "context_length_exceeded", "bad_request"),
        (500, "", "server_error"),
        (503, "", "server_error"),
        (0, "", "server_error"),
    ]
    for status, code, kind in cases:
        assert ledger.error_kind(status, code) == kind, (status, code)


# The direct call's row.


def test_direct_row_ok() -> None:
    row = row_of(200, tenant="acme", entity="user-7", unit="u-1", traceparent=f"00-{TRACE}-{PARENT}-01")
    assert row == {
        "id": CALL_ID,
        "call_id": CALL_ID,
        "attempt": 1,
        "started_at": "2026-11-24T10:00:00.123Z",
        "operation": "support.reply",
        "group": "support",
        "variant": "default",
        "type": "chat",
        "model": "small-1",
        "model_version": 3,
        "vendor": "fake-a",
        "vendor_model": "small-1-2026",
        "status": "ok",
        "finish_reason": "stop",
        "usage": {
            "input_tokens": 10,
            "cache_read_tokens": 2,
            "cache_write_tokens": 3,
            "cache_write_long_tokens": 1,
            "reasoning_tokens": 4,
            "output_tokens": 5,
        },
        "cost_usd": 0.000022,
        "cost_source": "price_table",
        "latency_ms": 812,
        "cache_status": "off",
        "tenant": "acme",
        "entity": "user-7",
        "unit_key": "u-1",
        "config_hash": "h-123",
        "external_id": CALL_ID,
        "trusted": False,
        "source": "ingest",
        "trace_id": TRACE,
        "parent_span_id": PARENT,
    }
    json.dumps(row)  # the row is JSON as it is


def test_direct_row_defaults() -> None:
    row = ledger.direct_row(
        req(),
        Resolved(),
        call_id=CALL_ID,
        started_at_ms=0,
        latency_ms=-5,
        vendor="fake-a",
        vendor_model="",
        status=200,
        finish_reason="length",
        usage=Usage(),
        cost_usd=0.0,
        cost_source="none",
        error_code="",
    )
    assert row["started_at"] == "1970-01-01T00:00:00.000Z"
    assert (row["group"], row["variant"], row["config_hash"], row["model"]) == ("", "", "", "")
    assert row["model_version"] == 0
    assert row["vendor_model"] == ""  # neither the route's vendor model nor a model name
    assert (row["tenant"], row["entity"], row["unit_key"]) == ("", "", "")
    assert row["usage"] == dict.fromkeys(ledger.USAGE_COUNTS, 0)
    assert row["latency_ms"] == 0
    assert row["trace_id"] == CALL_ID.replace("-", "")
    named = ledger.direct_row(
        req(),
        RESOLVED,
        call_id=CALL_ID,
        started_at_ms=0,
        latency_ms=1,
        vendor="fake-a",
        vendor_model="",
        status=200,
        finish_reason="stop",
        usage=Usage(),
        cost_usd=0.0,
        cost_source="none",
        error_code="",
    )
    assert named["vendor_model"] == "small-1"  # the model name, as sent


def test_direct_row_error_costs_nothing() -> None:
    row = row_of(429)
    assert row["status"] == "error"
    assert row["error_kind"] == "rate_limit"
    assert row["http_status"] == 429
    assert "finish_reason" not in row
    assert row["usage"] == dict.fromkeys(ledger.USAGE_COUNTS, 0)
    assert (row["cost_usd"], row["cost_source"]) == (0, "none")
    assert (row["id"], row["call_id"], row["external_id"]) == (CALL_ID, CALL_ID, CALL_ID)
    assert (row["trusted"], row["source"], row["cache_status"]) == (False, "ingest", "off")

    row = row_of(0)
    assert (row["status"], row["error_kind"], row["http_status"]) == ("error", "server_error", 0)
    assert (row["cost_usd"], row["cost_source"]) == (0, "none")
    assert row["usage"] == dict.fromkeys(ledger.USAGE_COUNTS, 0)

    row = row_of(400)
    assert (row["error_kind"], row["http_status"]) == ("context_length", 400)
    row = row_of(503)
    assert (row["error_kind"], row["http_status"]) == ("server_error", 503)


def test_direct_row_cost_not_finite() -> None:
    row = ledger.direct_row(
        req(),
        RESOLVED,
        call_id=CALL_ID,
        started_at_ms=0,
        latency_ms=1,
        vendor="fake-a",
        vendor_model="",
        status=200,
        finish_reason="stop",
        usage=USAGE,
        cost_usd=float("nan"),
        cost_source="price_table",
        error_code="",
    )
    assert (row["cost_usd"], row["cost_source"]) == (0, "none")  # NaN is not JSON: bobr would refuse the post


def test_direct_row_run_and_variant_forced() -> None:
    row = row_of(200, run="eval-1", variant="b")
    assert row["run"] == "eval-1"
    assert row["variant_forced"] is True
    row = row_of(200)
    assert "run" not in row
    assert "variant_forced" not in row
    row = row_of(429, run="eval-1")
    assert row["run"] == "eval-1"
    assert "variant_forced" not in row
    row = row_of(0, variant="b")
    assert "run" not in row
    assert row["variant_forced"] is True


def test_direct_row_parent_span_and_session() -> None:
    row = row_of(200, traceparent=f"00-{TRACE}-{PARENT}-01", session="sess-1")
    assert row["trace_id"] == TRACE
    assert row["parent_span_id"] == PARENT
    assert row["session_id"] == "sess-1"
    row = row_of(429, traceparent=f"00-{TRACE}-{'0' * 16}-01")
    assert "parent_span_id" not in row
    assert "session_id" not in row
    row = row_of(200)
    assert "parent_span_id" not in row
    assert "session_id" not in row


# The posting.


def test_post_batches_oldest_first() -> None:
    st = state()
    st.queue.extend(rows(250))
    _, effects = drive(ledger.post_queue(st), lambda r: answer(200, {"inserted": 1, "skipped": 0}))
    sent = requests(effects)
    assert [len(posted_ids(r)) for r in sent] == [100, 100, 50]
    assert posted_ids(sent[0])[0] == "r0"
    assert posted_ids(sent[1])[0] == "r100"
    assert posted_ids(sent[2]) == [f"r{i}" for i in range(200, 250)]
    assert st.queue == []
    assert not [e for e in effects if isinstance(e, WriteFile)]  # no config path: no queue file


@pytest.mark.parametrize(
    "got",
    [answer(500), answer(429), answer(503), answer(401), answer(404), NoAnswer(timeout=False, detail="ConnectError")],
)
def test_post_stops_and_keeps_rows(got: HTTPResponse | NoAnswer) -> None:
    st = state()
    queued = rows(5)
    st.queue.extend(queued)
    value, effects = drive(ledger.post_queue(st), lambda r: got)
    assert value is None
    assert len(requests(effects)) == 1
    assert st.queue == queued
    assert all(a is b for a, b in zip(st.queue, queued, strict=True))


def test_post_drops_the_row_bobr_names() -> None:
    st = state()
    st.queue.extend(rows(5))
    bad = {"error": {"code": "invalid", "message": "calls[2]: tenant is longer than 256 bytes"}}
    answers = iter([answer(400, bad), answer(200, {"inserted": 4, "skipped": 0})])
    _, effects = drive(ledger.post_queue(st), lambda r: next(answers))
    sent = requests(effects)
    assert [posted_ids(r) for r in sent] == [["r0", "r1", "r2", "r3", "r4"], ["r0", "r1", "r3", "r4"]]
    assert st.queue == []


def test_post_drops_a_batch_on_another_400() -> None:
    for body in [
        {"error": {"code": "invalid", "message": "body is not JSON"}},
        {"error": {"code": "invalid", "message": "calls[100]: tenant is longer than 256 bytes"}},
        {"error": {"code": "invalid", "message": "see calls[1]: tenant"}},
        {"error": {"code": "invalid", "message": "calls[1] tenant"}},
        {"error": "calls[1]: tenant"},
        b"calls[1]: tenant",
    ]:
        st = state()
        st.queue.extend(rows(150))
        answers = iter([answer(400, body), answer(200)])
        _, effects = drive(ledger.post_queue(st), lambda r, answers=answers: next(answers))
        sent = requests(effects)
        assert [len(posted_ids(r)) for r in sent] == [100, 50], body
        assert posted_ids(sent[1])[0] == "r100"
        assert st.queue == []


def test_post_drops_a_named_row_out_of_range_of_a_short_batch() -> None:
    st = state()
    st.queue.extend(rows(3))
    bad = {"error": {"code": "invalid", "message": "calls[3]: tenant"}}  # 3 is not a row of a request of 3
    _, effects = drive(ledger.post_queue(st), lambda r: answer(400, bad))
    assert len(requests(effects)) == 1
    assert st.queue == []


def test_post_never_raises() -> None:
    st = state()
    st.queue.extend(rows(3))
    _, effects = drive(ledger.post_queue(st), lambda r: HTTPResponse(200, {}, b"<html>ok</html>"))
    assert len(requests(effects)) == 1
    assert st.queue == []  # a 200 takes the rows, whatever its body

    st.queue.extend(rows(3))
    value, effects = drive(ledger.post_queue(st), lambda r: RuntimeError("the transport broke"))
    assert value is None
    assert len(requests(effects)) == 1
    assert len(st.queue) == 3

    value, effects = drive(ledger.flush(st), lambda r: RuntimeError("the transport broke"))
    assert value == 3

    st.queue.append(cast(CallRow, {"id": "x", "bad": object()}))  # not JSON: the posting ends quietly
    value, effects = drive(ledger.flush(st), lambda r: answer(200))
    assert value == 4
    assert requests(effects) == []

    def broken(request: httpx.Request) -> httpx.Response:
        raise OSError("the transport broke")

    client = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(broken))
    client._state.queue.extend(rows(2))  # pyright: ignore[reportPrivateUsage]
    assert client.flush() == 2  # the transport raised: no exception reaches the caller
    client.close()


def test_post_after_success_spawns_once() -> None:
    st = state()
    _, effects = drive(ledger.post_after_success(st))
    assert effects == []  # an empty queue: nothing starts
    assert st.posting is False

    st.queue.extend(rows(2))
    _, effects = drive(ledger.post_after_success(st))
    assert len(effects) == 1
    spawn = effects[0]
    assert isinstance(spawn, Spawn)
    assert st.posting is True
    _, again = drive(ledger.post_after_success(st))
    assert again == []  # a post is in flight
    _, posted = drive(spawn.gen, lambda r: answer(200))
    assert len(requests(posted)) == 1
    assert st.queue == []
    assert st.posting is False  # the post cleared its flag

    st.queue.extend(rows(1))
    gen = ledger.post_after_success(st)
    assert isinstance(next(gen), Spawn)
    with pytest.raises(StopIteration):
        gen.throw(RuntimeError("could not start a thread"))  # never raises
    assert st.posting is False  # the flag is cleared, so a later success posts again


def test_post_skips_while_one_is_in_flight() -> None:
    st = state()
    st.queue.extend(rows(3))
    st.posting = True
    _, effects = drive(ledger.post_after_success(st))
    assert effects == []
    value, effects = drive(ledger.flush(st), lambda r: answer(200))
    assert value == 0
    assert len(requests(effects)) == 1
    assert st.posting is True  # flush leaves the other post's flag alone


def ledger_route(status: int, seen: list[list[str]]) -> Callable[[httpx.Request], httpx.Response]:
    """bobr on bobr.test: chat completions answer 200, the ledger route status, anything else 404."""

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":
            return httpx.Response(200, json=COMPLETION, headers={"X-Bobr-Call-Id": "c1"})
        if request.url.path == "/v1/ledger/calls":
            assert request.method == "POST"
            assert request.headers["authorization"] == "Bearer k"
            seen.append([r["id"] for r in json.loads(request.content)["calls"]])
            return httpx.Response(status, json={"inserted": 0, "skipped": 0})
        return httpx.Response(404, json={"error": {"code": "not_found", "message": "no route"}})

    return handler


@pytest.mark.parametrize("status", [200, 500])
def test_post_after_a_successful_call(status: int) -> None:
    seen: list[list[str]] = []
    client = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(ledger_route(status, seen)))
    st: State = client._state  # pyright: ignore[reportPrivateUsage]
    st.queue.extend(rows(3))
    result = client.call("support.reply", [{"role": "user", "content": "hi"}])
    assert result.text == "Hello."
    client.close()  # waits for the background post
    assert seen == [["r0", "r1", "r2"]]
    assert queue_ids(st) == ([] if status == 200 else ["r0", "r1", "r2"])
    assert st.posting is False


@pytest.mark.parametrize("status", [200, 500])
def test_async_post_after_a_successful_call(status: int) -> None:
    async def body() -> None:
        seen: list[list[str]] = []
        client = bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(ledger_route(status, seen)))
        st: State = client._state  # pyright: ignore[reportPrivateUsage]
        st.queue.extend(rows(3))
        result = await client.call("support.reply", [{"role": "user", "content": "hi"}])
        assert result.text == "Hello."
        await client.close()
        assert seen == [["r0", "r1", "r2"]]
        assert queue_ids(st) == ([] if status == 200 else ["r0", "r1", "r2"])
        assert st.posting is False

    asyncio.run(body())


def test_flush_returns_pending() -> None:
    seen: list[list[str]] = []
    client = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(ledger_route(503, seen)))
    assert client.flush() == 0
    assert seen == []  # an empty queue sends nothing
    client._state.queue.extend(rows(150))  # pyright: ignore[reportPrivateUsage]
    assert client.flush() == 150
    assert len(seen) == 1  # the 503 stopped the posting
    client.close()

    seen.clear()
    client = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(ledger_route(200, seen)))
    client._state.queue.extend(rows(150))  # pyright: ignore[reportPrivateUsage]
    assert client.flush() == 0
    assert [len(ids) for ids in seen] == [100, 50]
    client.close()


# report.


def test_report_fills_ids_in_place() -> None:
    st = state()
    bare = CallRow(operation="support.import")
    empty = CallRow(id="", call_id="", external_id="", operation="support.import")
    kept = CallRow(id="i1", call_id="c1", external_id="e1", operation="support.import")
    given = [bare, empty, kept]
    value, effects = drive(ledger.report(st, given), lambda r: answer(200, {"inserted": 3, "skipped": 0}))
    assert value == ReportResult(3, 0)
    for row in (bare, empty):
        assert UUID7.match(row["id"])
        assert row["call_id"] == row["id"]
        assert row["external_id"] == row["id"]
    assert bare["id"] != empty["id"]
    assert (kept["id"], kept["call_id"], kept["external_id"]) == ("i1", "c1", "e1")
    sent = requests(effects)
    assert len(sent) == 1
    assert sent[0].body is not None
    assert json.loads(sent[0].body) == {"calls": [bare, empty, kept]}
    assert posted_ids(sent[0]) == [bare["id"], empty["id"], "i1"]


def test_report_result_and_errors() -> None:
    st = state()
    st.queue.extend(rows(2))
    value, effects = drive(ledger.report(st, rows(1, 10)), lambda r: answer(200, {"inserted": 1, "skipped": 0}))
    assert value == ReportResult(inserted=1, skipped=0)
    assert [posted_ids(r) for r in requests(effects)] == [["r10"]]  # report posts no queued row
    assert queue_ids(st) == ["r0", "r1"]

    for body, want in [
        ({"inserted": 0, "skipped": 1}, ReportResult(0, 1)),
        ({"inserted": "1", "skipped": 1.5}, ReportResult(0, 0)),
        ({"inserted": True, "skipped": None}, ReportResult(0, 0)),
        ({"inserted": 2.0}, ReportResult(2, 0)),
        ([1, 2], ReportResult(0, 0)),
        (b"not json", ReportResult(0, 0)),
    ]:
        value, _ = drive(ledger.report(st, rows(1)), lambda r, body=body: answer(200, body))
        assert value == want, body

    unauthorized = HTTPResponse(
        401,
        {"x-bobr-call-id": "c9", "x-should-retry": "false"},
        json.dumps({"error": {"code": "unauthorized", "message": "bad key"}}).encode(),
    )
    with pytest.raises(AuthError) as auth:
        drive(ledger.report(st, rows(1)), lambda r: unauthorized)
    e = auth.value
    assert (e.code, e.message, e.status, e.call_id, e.retryable) == ("unauthorized", "bad key", 401, "c9", False)

    with pytest.raises(GatewayUnreachable) as down:
        drive(ledger.report(st, rows(1)), lambda r: NoAnswer(timeout=False, detail="ConnectError"))
    assert (down.value.code, down.value.status) == ("gateway_unreachable", 0)
    with pytest.raises(Timeout):
        drive(ledger.report(st, rows(1)), lambda r: NoAnswer(timeout=True, detail="ReadTimeout"))
    assert queue_ids(st) == ["r0", "r1"]


def test_async_report_and_flush() -> None:
    async def body() -> None:
        seen: list[list[str]] = []

        def handler(request: httpx.Request) -> httpx.Response:
            assert request.url.path == "/v1/ledger/calls"
            seen.append([r["id"] for r in json.loads(request.content)["calls"]])
            return httpx.Response(200, json={"inserted": 1, "skipped": 0})

        client = bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(handler))
        st: State = client._state  # pyright: ignore[reportPrivateUsage]
        row = CallRow(operation="support.import")
        assert await client.report([row]) == ReportResult(1, 0)
        assert seen == [[row["id"]]]
        assert row["call_id"] == row["external_id"] == row["id"]
        assert await client.flush() == 0
        assert len(seen) == 1  # an empty queue sends nothing
        st.queue.extend(rows(120))
        assert await client.flush() == 0
        assert [len(ids) for ids in seen[1:]] == [100, 20]
        await client.close()

    asyncio.run(body())


# The queue file (R12).


def test_queue_bytes_round_trip() -> None:
    queued = [row_of(200, run="eval-1"), row_of(429, tenant="acme"), CallRow(id="r1", operation="xé☃")]
    data = ledger.queue_bytes(queued)
    assert data.decode("utf-8")  # UTF-8
    assert isinstance(json.loads(data), list)
    assert ledger.rows_from_bytes(data) == queued
    assert ledger.queue_bytes([]) == b"[]"
    assert ledger.queue_path("/x/c.json") == "/x/c.json.queue"


def test_queue_bytes_ignored_when_bad() -> None:
    for data in [None, b"", b"not json", b'{"id": "r1"}', b'"rows"', b"[", b"\xff\xfe\x00", b"[NaN]", b'[{"a": NaN}]']:
        assert ledger.rows_from_bytes(data) == [], data
    assert ledger.rows_from_bytes(b'[{"id": "r1"}, 1, "x", null, [], {"id": "r2"}]') == [{"id": "r1"}, {"id": "r2"}]
    loaded = ledger.rows_from_bytes(ledger.queue_bytes(rows(1200)))
    assert len(loaded) == 1000
    assert loaded[0] == {"id": "r200", "operation": "support.reply"}
    assert loaded[-1]["id"] == "r1199"
    assert ledger.rows_from_bytes(b"[" * 100_000) == []  # too deep: never raises


def write_files(effects: list[Effect]) -> list[WriteFile]:
    return [e for e in effects if isinstance(e, WriteFile)]


def test_enqueue_writes_the_queue_file() -> None:
    st = state(config_path="/x/c.json")
    first, second = rows(2)
    _, effects = drive(ledger.enqueue(st, first))
    _, effects = drive(ledger.enqueue(st, second))
    assert len(effects) == 1
    written = write_files(effects)[0]
    assert written.path == "/x/c.json.queue"
    assert ledger.rows_from_bytes(written.data) == st.queue == [first, second]

    plain = state()
    _, effects = drive(ledger.enqueue(plain, rows(1)[0]))
    assert effects == []

    # After a post takes rows out, the posting writes what is left.
    st.queue.extend(rows(149, 2))
    answers = iter([answer(200), answer(500)])
    _, effects = drive(ledger.post_queue(st), lambda r: next(answers))
    assert [type(e) for e in effects] == [HTTPRequest, WriteFile, HTTPRequest]
    left = write_files(effects)[0]
    assert left.path == "/x/c.json.queue"
    assert [r.get("id") for r in ledger.rows_from_bytes(left.data)] == [f"r{i}" for i in range(100, 151)]

    # A 400 naming one row writes the queue without it.
    bad = {"error": {"code": "invalid", "message": "calls[0]: tenant"}}
    answers = iter([answer(400, bad), answer(503)])
    _, effects = drive(ledger.post_queue(st), lambda r: next(answers))
    assert [r.get("id") for r in ledger.rows_from_bytes(write_files(effects)[0].data)] == [
        f"r{i}" for i in range(101, 151)
    ]

    # A post that takes nothing out writes nothing.
    _, effects = drive(ledger.post_queue(st), lambda r: answer(500))
    assert write_files(effects) == []


def test_enqueue_never_fails_for_the_file() -> None:
    st = state(config_path="/x/c.json")
    gen = ledger.enqueue(st, rows(1)[0])
    assert isinstance(next(gen), WriteFile)
    with pytest.raises(StopIteration):
        gen.throw(OSError("disk full"))  # a failed write is ignored (R12)
    assert len(st.queue) == 1
