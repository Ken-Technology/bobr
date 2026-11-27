# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Batch jobs (R19): client.batch on both clients, with httpx.MockTransport in place of the network and the
wait's sleep replaced by a recorder."""

from __future__ import annotations

import asyncio
import json
import subprocess
import sys
from collections.abc import Callable
from typing import Any
from urllib.parse import parse_qsl

import httpx
import pytest

import bobr
from bobr import _batch
from bobr._core import batch as core_batch
from bobr._errors import InvalidOption

URL = "http://bobr.test"
JOB = "/v1/batch/jobs/j1"


def row(custom_id: str) -> bobr.BatchRow:
    return {"custom_id": custom_id, "request": {"messages": [{"role": "user", "content": "Say hi"}]}}


ROWS = [row(f"r{i}") for i in range(1, 6)]


class Bobr:
    """bobr's job routes at bobr.test and a vendor at any other host: what each saw, and what bobr answers.

    answers maps "<method> <path>" to the answers of that route, in order; the last one repeats.
    """

    def __init__(self) -> None:
        self.up = True
        self.seen: list[httpx.Request] = []
        self.answers: dict[str, list[httpx.Response]] = {}

    def handler(self, request: httpx.Request) -> httpx.Response:
        request.read()
        self.seen.append(request)
        if request.url.host != "bobr.test":
            return httpx.Response(200, json={"choices": []})
        if not self.up:
            raise httpx.ConnectError("refused", request=request)
        route = f"{request.method} {request.url.path}"
        queue = self.answers.get(route)
        if queue:
            return queue.pop(0) if len(queue) > 1 else queue[0]
        return self.default(request, route)

    def default(self, request: httpx.Request, route: str) -> httpx.Response:
        if route == "POST /v1/batch/jobs":
            return httpx.Response(201, json={"id": "j1", "state": "draft", "spec": body(request)["spec"]})
        if route == f"POST {JOB}/rows":
            return httpx.Response(200, json={"added": len(body(request)["rows"]), "skipped": 0})
        if route == f"POST {JOB}/start":
            return httpx.Response(200, json={"id": "j1", "state": "running"})
        if route == f"POST {JOB}/close":
            return httpx.Response(200, json={"id": "j1", "state": "running", "open": False})
        if route == f"POST {JOB}/cancel":
            return httpx.Response(200, json={"id": "j1", "state": "canceling"})
        if route == f"GET {JOB}":
            return httpx.Response(200, json={"id": "j1", "state": "running"})
        if route == f"GET {JOB}/results":
            return httpx.Response(200, json={"results": []})
        if route == "POST /v1/batch/plan":
            return httpx.Response(200, json={"rows": len(body(request)["rows"]), "est_usd": 0.5})
        if route == "GET /admin/v1/resolve":
            resolved = {
                "operation": "support.reply",
                "model_name": "small-1",
                "model": {"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1"}]}]},
                "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://fake-a.test/v1"}},
            }
            return httpx.Response(200, json=resolved)
        return httpx.Response(404, json={"error": {"code": "not_found", "message": "no route"}})

    def routes(self) -> list[str]:
        """The method and path of each request bobr saw, in order."""
        return [f"{r.method} {r.url.path}" for r in self.seen if r.url.host == "bobr.test"]

    def to(self, route: str) -> list[httpx.Request]:
        return [r for r in self.seen if r.url.host == "bobr.test" and f"{r.method} {r.url.path}" == route]

    def vendors(self) -> list[httpx.Request]:
        return [r for r in self.seen if r.url.host != "bobr.test"]


def client(world: Bobr, **kw: Any) -> bobr.Client:
    args: dict[str, Any] = {"url": URL, "key": "k", "transport": httpx.MockTransport(world.handler)}
    args.update(kw)
    return bobr.Client(**args)


def async_client(world: Bobr) -> bobr.AsyncClient:
    return bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(world.handler))


def body(request: httpx.Request) -> Any:
    return json.loads(request.content)


def query(request: httpx.Request) -> dict[str, str]:
    return dict(parse_qsl(request.url.query.decode()))


def ok(answer: dict[str, Any], status: int = 200) -> httpx.Response:
    return httpx.Response(status, json=answer)


def refused(code: str, status: int) -> httpx.Response:
    """bobr's own error answer: it carries X-Bobr-Call-Id."""
    error = {"error": {"code": code, "message": f"{code} here"}}
    return httpx.Response(status, json=error, headers={"X-Bobr-Call-Id": "b1"})


@pytest.fixture
def sleeps(monkeypatch: pytest.MonkeyPatch) -> list[float]:
    """The delays wait() sleeps, recorded in place of sleeping, for both clients."""
    seen: list[float] = []

    async def async_record(delay: float) -> None:
        seen.append(delay)

    monkeypatch.setattr(_batch, "sleep", seen.append)
    monkeypatch.setattr(_batch, "async_sleep", async_record)
    return seen


# ---- submit and its pages ----


def test_submit_pages_by_rows() -> None:
    world = Bobr()
    world.answers[f"POST {JOB}/rows"] = [
        ok({"added": 2, "skipped": 0}),
        ok({"added": 1, "skipped": 1}),
        ok({"added": 1, "skipped": 0}),
    ]
    c = client(world)
    job = c.batch.submit("support.reply", ROWS, within="4h", page_rows=2)
    c.close()
    assert world.routes() == [
        "POST /v1/batch/jobs",
        f"POST {JOB}/rows",
        f"POST {JOB}/rows",
        f"POST {JOB}/rows",
        f"POST {JOB}/start",
    ]
    create, *adds, start = world.seen
    assert body(create) == {"spec": {"operation": "support.reply", "within": "4h"}}
    assert [[r.get("custom_id") for r in body(a)["rows"]] for a in adds] == [["r1", "r2"], ["r3", "r4"], ["r5"]]
    assert body(adds[0])["rows"][0] == ROWS[0]  # sent as given
    for r in world.seen:
        assert r.headers["Authorization"] == "Bearer k"
        assert r.headers["Accept"] == "application/json"
    assert create.headers["Content-Type"] == "application/json"
    assert start.content == b""
    assert (job.id, job.added, job.skipped) == ("j1", 4, 1)
    assert job.job == {"id": "j1", "state": "running"}


def test_pages_by_bytes(monkeypatch: pytest.MonkeyPatch) -> None:
    def encode(value: Any) -> bytes:
        return json.dumps(value, separators=(",", ":")).encode()

    small: list[bobr.BatchRow] = [{"custom_id": c} for c in "abc"]  # 17 bytes each, 18 with the comma
    big: bobr.BatchRow = {"custom_id": "x" * 100}
    rows: list[bobr.BatchRow] = [*small, big, {"custom_id": "d"}]
    monkeypatch.setattr(core_batch, "MAX_PAGE_BYTES", 40)
    got = core_batch.pages(rows, 10_000, encode)
    assert got == [[rows[0], rows[1]], [rows[2]], [big], [rows[4]]]
    monkeypatch.setattr(core_batch, "MAX_PAGE_BYTES", 36)  # two rows end exactly on the limit
    assert core_batch.pages(small, 10_000, encode) == [small[:2], small[2:]]
    assert core_batch.pages(small, 1, encode) == [[r] for r in small]
    assert core_batch.pages([], 10, encode) == []
    for bad in (0, -1, 10_001):
        with pytest.raises(ValueError):
            core_batch.pages(small, bad, encode)


def test_page_limits_are_bobrs() -> None:
    assert core_batch.MAX_PAGE_BYTES == 32 * 1024 * 1024 - 64  # bobr's 32 MiB body, less the envelope
    rows: list[bobr.BatchRow] = [{"custom_id": str(i)} for i in range(10_001)]
    got = core_batch.pages(rows, core_batch.MAX_PAGE_ROWS, core_batch.encode)
    assert [len(page) for page in got] == [10_000, 1]


def test_page_rows_checked_before_anything_is_sent() -> None:
    world = Bobr()
    c = client(world)
    for bad in (0, 10_001):
        with pytest.raises(ValueError):
            c.batch.submit("support.reply", ROWS, page_rows=bad)
    job = c.batch.get("j1")
    with pytest.raises(ValueError):
        job.add(ROWS, page_rows=0)
    c.close()
    assert world.routes() == [f"GET {JOB}"]


def test_spec_is_snake_case() -> None:
    world = Bobr()
    c = client(world)
    c.batch.submit("support.reply", ROWS[:1], within="4h", max_cost_usd=2.5, max_concurrency=4)
    c.batch.submit(
        "support.reply",
        ROWS[:1],
        deadline="2026-12-01T00:00:00Z",
        lanes=["flex", "batch"],
        escalate="auto",
        confidence=0.9,
    )
    c.batch.submit("support.reply", ROWS[:1], escalate="never")
    live = c.batch.open("support.reply", within="1h", min_chunk_rows=1000, max_wait_s=60)
    sent = len(world.seen)
    with pytest.raises(InvalidOption, match="lanes") as caught:  # never ["s", "y", "n", "c"]
        c.batch.submit("support.reply", ROWS[:1], lanes="sync")
    assert (caught.value.code, caught.value.status) == ("invalid", 0)
    assert len(world.seen) == sent
    c.close()
    specs = [body(r)["spec"] for r in world.to("POST /v1/batch/jobs")]
    assert specs == [
        {"operation": "support.reply", "within": "4h", "max_cost_usd": 2.5, "max_concurrency": 4},
        {
            "operation": "support.reply",
            "deadline": "2026-12-01T00:00:00Z",
            "lanes": ["flex", "batch"],
            "escalate": "auto",
            "confidence": 0.9,
        },
        {"operation": "support.reply", "escalate": "never"},
        {"operation": "support.reply", "within": "1h", "open": True, "min_chunk_rows": 1000, "max_wait_s": 60},
    ]
    assert world.routes()[-2:] == ["POST /v1/batch/jobs", f"POST {JOB}/start"]  # open: no rows
    assert (live.id, live.job.get("state"), live.added, live.skipped) == ("j1", "running", 0, 0)


def test_open_add_close() -> None:
    world = Bobr()
    world.answers[f"POST {JOB}/rows"] = [ok({"added": 2, "skipped": 1})]
    c = client(world)
    live = c.batch.open("support.reply", within="1h")
    assert live.add([row("a"), row("b"), row("a")]) == bobr.BatchAdded(added=2, skipped=1)
    assert live.close() == {"id": "j1", "state": "running", "open": False}
    assert live.job == {"id": "j1", "state": "running", "open": False}
    c.close()
    assert world.routes() == ["POST /v1/batch/jobs", f"POST {JOB}/start", f"POST {JOB}/rows", f"POST {JOB}/close"]
    assert world.to(f"POST {JOB}/close")[0].content == b""


def test_open_failure_cancels_once() -> None:
    world = Bobr()
    world.answers[f"POST {JOB}/start"] = [refused("budget_exceeded", 409)]
    c = client(world)
    with pytest.raises(bobr.APIError) as caught:
        c.batch.open("support.reply", within="1h")
    c.close()
    assert (caught.value.code, caught.value.status) == ("budget_exceeded", 409)
    assert world.routes() == ["POST /v1/batch/jobs", f"POST {JOB}/start", f"POST {JOB}/cancel"]
    assert body(world.to(f"POST {JOB}/cancel")[0]) == {"reason": "open failed"}


def test_submit_failure_cancels_once() -> None:
    world = Bobr()
    world.answers[f"POST {JOB}/rows"] = [ok({"added": 2, "skipped": 0}), refused("invalid", 400)]
    c = client(world)
    with pytest.raises(bobr.InvalidRequest) as caught:
        c.batch.submit("support.reply", ROWS, page_rows=2)
    assert (caught.value.code, caught.value.status, caught.value.call_id) == ("invalid", 400, "b1")
    assert world.routes() == ["POST /v1/batch/jobs", f"POST {JOB}/rows", f"POST {JOB}/rows", f"POST {JOB}/cancel"]
    assert body(world.to(f"POST {JOB}/cancel")[0]) == {"reason": "submit failed"}

    # The cancel refused too: the add's error is still the one raised.
    world.seen.clear()
    world.answers[f"POST {JOB}/rows"] = [ok({"added": 2, "skipped": 0}), refused("invalid", 413)]
    world.answers[f"POST {JOB}/cancel"] = [refused("conflict", 409)]
    with pytest.raises(bobr.APIError) as caught:
        c.batch.submit("support.reply", ROWS, page_rows=2)
    assert (caught.value.code, caught.value.status) == ("invalid", 413)
    assert len(world.to(f"POST {JOB}/cancel")) == 1

    # The start failed: one cancel, and the start's error.
    world.seen.clear()
    world.answers.pop(f"POST {JOB}/rows")
    world.answers.pop(f"POST {JOB}/cancel")
    world.answers[f"POST {JOB}/start"] = [refused("budget_exceeded", 409)]
    with pytest.raises(bobr.APIError) as caught:
        c.batch.submit("support.reply", ROWS)
    assert caught.value.code == "budget_exceeded"
    assert world.routes() == ["POST /v1/batch/jobs", f"POST {JOB}/rows", f"POST {JOB}/start", f"POST {JOB}/cancel"]
    c.close()


def test_create_failure_sends_nothing_else() -> None:
    world = Bobr()
    world.answers["POST /v1/batch/jobs"] = [refused("conflict", 409)]
    c = client(world)
    with pytest.raises(bobr.APIError) as caught:
        c.batch.submit("support.reply", ROWS)
    c.close()
    assert (caught.value.code, caught.value.status) == ("conflict", 409)
    assert world.routes() == ["POST /v1/batch/jobs"]


def test_answers_must_be_json_objects_and_jobs() -> None:
    world = Bobr()
    c = client(world)
    world.answers["POST /v1/batch/plan"] = [httpx.Response(200, text="[1]")]
    with pytest.raises(bobr.BadResponse):
        c.batch.plan("support.reply", ROWS)
    world.answers[f"GET {JOB}"] = [ok({"state": "running"})]  # no id
    with pytest.raises(bobr.BadResponse):
        c.batch.get("j1")
    world.answers["POST /v1/batch/jobs"] = [httpx.Response(201, json={"id": "j1"}, headers={"X-Bobr-Call-Id": "b2"})]
    with pytest.raises(bobr.BadResponse) as bad:  # no state: the answer's own status and call id
        c.batch.open("support.reply")
    assert (bad.value.message, bad.value.status, bad.value.call_id) == ("bobr's answer is not a batch job", 201, "b2")
    world.answers.pop("POST /v1/batch/jobs")
    world.answers[f"GET {JOB}"] = [ok({"id": "j1", "state": "running"}, status=202)]  # only 200 and 201 succeed
    with pytest.raises(bobr.APIError) as caught:
        c.batch.get("j1")
    assert (caught.value.code, caught.value.status) == ("http_202", 202)
    world.answers[f"GET {JOB}"] = [refused("not_found", 404)]
    with pytest.raises(bobr.InvalidRequest) as caught:
        c.batch.get("j1")
    assert caught.value.code == "not_found"
    c.close()


def test_plan_and_get() -> None:
    world = Bobr()
    world.answers["GET /v1/batch/jobs/j/1 x"] = [ok({"id": "j/1 x", "state": "draft"})]  # the path decoded
    c = client(world)
    assert c.batch.plan("support.reply", ROWS[:2], within="4h", lanes=["sync"]) == {"rows": 2, "est_usd": 0.5}
    job = c.batch.get("j/1 x")
    c.close()
    (plan,) = world.to("POST /v1/batch/plan")
    assert body(plan) == {"spec": {"operation": "support.reply", "within": "4h", "lanes": ["sync"]}, "rows": ROWS[:2]}
    assert world.seen[-1].url.raw_path == b"/v1/batch/jobs/j%2F1%20x"  # an id is one path segment
    assert (job.id, job.job.get("state"), job.added, job.skipped) == ("j/1 x", "draft", 0, 0)


# ---- wait, results, cancel ----


def test_wait_doubles_to_the_cap(sleeps: list[float]) -> None:
    world = Bobr()
    c = client(world)
    job = c.batch.get("j1")
    world.seen.clear()
    world.answers[f"GET {JOB}"] = [ok({"id": "j1", "state": "running"})] * 5 + [ok({"id": "j1", "state": "completed"})]
    done = job.wait(first_delay=1.0, max_delay=4.0)
    assert sleeps == [1, 2, 4, 4, 4, 4]
    assert done == {"id": "j1", "state": "completed"}
    assert job.job == done
    assert world.routes() == [f"GET {JOB}"] * 6
    sleeps.clear()
    world.answers[f"GET {JOB}"] = [ok({"id": "j1", "state": "canceled"})]
    assert job.wait().get("state") == "canceled"
    assert sleeps == [1.0]
    for first, cap in ((0, 30.0), (1.0, 0), (float("nan"), 30.0), (1.0, float("inf"))):
        with pytest.raises(ValueError):
            job.wait(first_delay=first, max_delay=cap)
    c.close()


def test_next_delay() -> None:
    assert core_batch.next_delay(None, 1.0, 30.0) == 1.0
    assert core_batch.next_delay(1.0, 1.0, 30.0) == 2.0
    assert core_batch.next_delay(16.0, 1.0, 30.0) == 30.0
    assert core_batch.next_delay(None, 50.0, 30.0) == 30.0


def test_wait_raises_a_failed_read(sleeps: list[float]) -> None:
    world = Bobr()
    c = client(world)
    job = c.batch.get("j1")
    world.answers[f"GET {JOB}"] = [ok({"id": "j1", "state": "running"}), refused("not_found", 404)]
    with pytest.raises(bobr.InvalidRequest):
        job.wait()
    assert sleeps == [1.0, 2.0]  # read once after each, never retried
    c.close()


def test_results_follow_the_cursor() -> None:
    world = Bobr()
    first = {"results": [{"custom_id": "r1", "state": "succeeded"}, {"custom_id": "r2"}], "next_cursor": "c1"}
    world.answers[f"GET {JOB}/results"] = [ok(first), ok({"results": [{"custom_id": "r3", "state": "failed"}]})]
    c = client(world)
    job = c.batch.get("j1")
    got = [r.get("custom_id") for r in job.results()]
    assert got == ["r1", "r2", "r3"]
    one, two = world.to(f"GET {JOB}/results")
    assert query(one) == {"limit": "1000"}
    assert query(two) == {"limit": "1000", "after": "c1"}

    world.seen.clear()
    world.answers[f"GET {JOB}/results"] = [ok({"results": [{"custom_id": "r3"}], "next_cursor": ""})]
    assert len(list(job.results(state="failed", limit=2))) == 1  # an empty next_cursor ends the read
    (three,) = world.to(f"GET {JOB}/results")
    assert query(three) == {"limit": "2", "state": "failed"}

    world.seen.clear()
    for bad in (0, 1001):
        with pytest.raises(ValueError):
            job.results(limit=bad)
    assert world.seen == []
    c.close()


def test_unknown_states_are_kept(sleeps: list[float]) -> None:
    world = Bobr()
    world.answers[f"GET {JOB}"] = [ok({"id": "j1", "state": "paused"})] * 2 + [ok({"id": "j1", "state": "completed"})]
    world.answers[f"GET {JOB}/results"] = [ok({"results": [{"custom_id": "r1", "state": "parked", "lane": "slow"}]})]
    c = client(world)
    job = c.batch.get("j1")
    assert job.job.get("state") == "paused"
    assert job.wait().get("state") == "completed"  # paused is not an end: it polls on
    assert len(sleeps) == 2
    (result,) = job.results()
    assert (result.get("state"), result.get("lane")) == ("parked", "slow")
    c.close()


def test_cancel_body() -> None:
    world = Bobr()
    c = client(world)
    job = c.batch.get("j1")
    assert job.cancel() == {"id": "j1", "state": "canceling"}
    assert job.job.get("state") == "canceling"
    job.cancel("done")
    c.close()
    assert [body(r) for r in world.to(f"POST {JOB}/cancel")] == [{}, {"reason": "done"}]


# ---- no fallback ----


def test_gateway_down_never_falls_back() -> None:
    world = Bobr()
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    c.resolve("support.reply")  # a cached config: a call would fall back on it
    job = c.batch.get("j1")
    methods: list[Callable[[], object]] = [
        lambda: c.batch.submit("support.reply", ROWS, within="4h"),
        lambda: c.batch.open("support.reply"),
        lambda: c.batch.plan("support.reply", ROWS),
        lambda: c.batch.get("j1"),
        lambda: job.add(ROWS),
        lambda: job.close(),
        lambda: job.cancel("x"),
        lambda: job.refresh(),
        lambda: list(job.results()),
    ]
    world.seen.clear()
    world.up = False
    for method in methods:
        with pytest.raises(bobr.GatewayUnreachable) as caught:
            method()
        assert (caught.value.code, caught.value.status) == ("gateway_unreachable", 0)
    assert c.flush() == 0
    world.up = True
    world.answers = {r: [httpx.Response(503, text="gateway unavailable")] for r in world.routes()}  # a proxy
    for method in methods:
        with pytest.raises(bobr.GatewayUnreachable) as caught:
            method()
        assert (caught.value.code, caught.value.status) == ("gateway_unreachable", 0)
    assert c.flush() == 0
    assert world.vendors() == []
    assert len(world.routes()) == 2 * len(methods)  # each sent once, never a cancel after a create that failed
    # bobr's own 503 is R4's error, never the gateway down.
    world.answers["POST /v1/batch/jobs"] = [refused("unavailable", 503)]
    with pytest.raises(bobr.UpstreamError):
        c.batch.submit("support.reply", ROWS)
    c.close()


def test_timeout_is_not_the_gateway_down() -> None:
    world = Bobr()
    adds = [0]
    handle = world.handler

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == f"{JOB}/rows":
            adds[0] += 1
            if adds[0] == 2:
                world.seen.append(request)
                raise httpx.ReadTimeout("timed out", request=request)
        return handle(request)

    c = bobr.Client(url=URL, key="k", vendor_keys={"fake-a": "sk-a"}, transport=httpx.MockTransport(handler))
    with pytest.raises(bobr.Timeout) as caught:
        c.batch.submit("support.reply", ROWS, page_rows=2)
    c.close()
    assert (caught.value.code, caught.value.status) == ("timeout", 0)
    assert world.routes() == ["POST /v1/batch/jobs", f"POST {JOB}/rows", f"POST {JOB}/rows", f"POST {JOB}/cancel"]
    assert body(world.to(f"POST {JOB}/cancel")[0]) == {"reason": "submit failed"}
    assert world.vendors() == []


# ---- the async client ----


def test_async_batch(sleeps: list[float]) -> None:
    world = Bobr()
    first = {"results": [{"custom_id": "r1"}, {"custom_id": "r2"}], "next_cursor": "c1"}
    world.answers[f"GET {JOB}/results"] = [ok(first), ok({"results": [{"custom_id": "r3"}]})]
    world.answers[f"GET {JOB}"] = [ok({"id": "j1", "state": "running"}), ok({"id": "j1", "state": "completed"})]

    async def go() -> list[str | None]:
        c = async_client(world)
        assert isinstance(c.batch, bobr.AsyncBatch)
        job = await c.batch.submit("support.reply", ROWS, within="4h", page_rows=2)
        assert isinstance(job, bobr.AsyncBatchJobHandle)
        assert (job.id, job.added, job.skipped, job.job.get("state")) == ("j1", 5, 0, "running")
        assert (await job.wait(first_delay=0.5)).get("state") == "completed"
        got = [r.get("custom_id") async for r in job.results()]
        with pytest.raises(ValueError):
            job.results(limit=0)
        live = await c.batch.open("support.reply", within="1h")
        assert await live.add(ROWS[:1]) == bobr.BatchAdded(added=1, skipped=0)
        await live.close()
        await live.cancel()
        assert (await live.refresh()).get("state") == "completed"  # the last answer of the route repeats
        assert await c.batch.plan("support.reply", ROWS[:1]) == {"rows": 1, "est_usd": 0.5}
        assert (await c.batch.get("j1")).id == "j1"
        await c.close()
        return got

    assert asyncio.run(go()) == ["r1", "r2", "r3"]
    assert sleeps == [0.5, 1.0]
    assert world.routes()[:5] == [
        "POST /v1/batch/jobs",
        f"POST {JOB}/rows",
        f"POST {JOB}/rows",
        f"POST {JOB}/rows",
        f"POST {JOB}/start",
    ]
    assert [len(body(r)["rows"]) for r in world.to(f"POST {JOB}/rows")[:3]] == [2, 2, 1]
    assert [query(r).get("after") for r in world.to(f"GET {JOB}/results")] == [None, "c1"]


def test_async_gateway_down() -> None:
    world = Bobr()
    world.up = False

    async def go() -> None:
        c = async_client(world)
        with pytest.raises(bobr.GatewayUnreachable) as caught:
            await c.batch.submit("support.reply", ROWS)
        assert caught.value.status == 0
        await c.close()

    asyncio.run(go())
    assert world.routes() == ["POST /v1/batch/jobs"]


# ---- the surface and the driver ----


def test_exports() -> None:
    for name in (
        "Batch",
        "AsyncBatch",
        "BatchJobHandle",
        "AsyncBatchJobHandle",
        "BatchAdded",
        "BatchRow",
        "BatchJob",
        "BatchRowResult",
    ):
        assert name in bobr.__all__, name
        assert hasattr(bobr, name), name
    c = bobr.Client(url=URL, key="sk-secret")
    assert isinstance(c.batch, bobr.Batch)
    assert "sk-secret" not in repr(c.batch)
    c.close()


@pytest.mark.parametrize("flags", [[], ["--async"], ["--via", "openai"], ["--async", "--via", "openai"]])
def test_driver_lists_batch_and_needs_bobr(flags: list[str]) -> None:
    lines = [
        {"op": "config", "url": "http://127.0.0.1:1", "key": "k", "vendor_keys": {"fake-a": "sk-a"}},
        {"op": "batch_submit", "operation": "support.reply", "rows": [row("r1")], "page_rows": 2},
        {"op": "batch_show", "job_id": "j1"},
        {"op": "batch_results", "job_id": "j1", "limit": 2},
    ]
    stdin = "".join(json.dumps(m) + "\n" for m in lines)
    proc = subprocess.run(
        [sys.executable, "-m", "bobr._driver", *flags],
        input=stdin,
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )
    assert proc.returncode == 0, proc.stderr
    config, *answers = [json.loads(line) for line in proc.stdout.splitlines()]
    assert config["ok"] is True
    assert "batch" in config["features"]
    assert len(answers) == 3
    for a in answers:
        assert a["ok"] is False
        assert (a["error"]["code"], a["error"]["status"]) == ("gateway_unreachable", 0)
