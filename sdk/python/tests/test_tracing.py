# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The tracing helpers (R21): trace, span, tool, retrieval and @observe open spans through the app's own
OpenTelemetry setup, calls inside a trace send its session, and score() targets a trace. With the real
OpenTelemetry SDK and an in-memory exporter; calls go through httpx.MockTransport."""

# The tests clear the SDK's cached import of opentelemetry.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import asyncio
import inspect
import json
import sys
from collections.abc import Callable, Iterator, Mapping
from typing import Any, cast

import httpx
import pytest
from opentelemetry import trace as otel
from opentelemetry.sdk.trace import ReadableSpan, TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
from opentelemetry.sdk.trace.sampling import ALWAYS_OFF
from opentelemetry.trace import NoOpTracerProvider, SpanKind, StatusCode

import bobr
from bobr._core import trace as core_trace

URL = "http://bobr.test"
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "Where is order 1234?"}]
COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Today."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}
CHUNKS = (
    b'data: {"choices":[{"index":0,"delta":{"content":"Today."},"finish_reason":"stop"}]}\n\n'
    b'data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5}}\n\n'
    b"data: [DONE]\n\n"
)
TEXT_KEYS = ("bobr.input", "bobr.output", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result")

# One exporter for the module. The global provider is set once per process: when another module set an SDK
# provider first, the exporter joins it.
EXPORTER = InMemorySpanExporter()
_provider = otel.get_tracer_provider()
if isinstance(_provider, TracerProvider):
    _provider.add_span_processor(SimpleSpanProcessor(EXPORTER))
else:
    _provider = TracerProvider()
    _provider.add_span_processor(SimpleSpanProcessor(EXPORTER))
    otel.set_tracer_provider(_provider)


@pytest.fixture(autouse=True)
def clean() -> Iterator[None]:
    EXPORTER.clear()
    yield


def spans() -> list[ReadableSpan]:
    return list(EXPORTER.get_finished_spans())


def named(name: str) -> ReadableSpan:
    found = [s for s in spans() if s.name == name]
    assert len(found) == 1, f"{len(found)} spans named {name!r}: {[s.name for s in spans()]}"
    return found[0]


def attrs(s: ReadableSpan) -> dict[str, Any]:
    return dict(s.attributes or {})


def ids(s: ReadableSpan) -> tuple[str, str]:
    ctx = s.get_span_context()
    assert ctx is not None
    return format(ctx.trace_id, "032x"), format(ctx.span_id, "016x")


def parent_id(s: ReadableSpan) -> str:
    return format(s.parent.span_id, "016x") if s.parent is not None else ""


def traceparent(s: ReadableSpan) -> str:
    """The traceparent a call inside s sends: its ids and its own flags (03 with the SDK's random trace ids)."""
    ctx = s.get_span_context()
    assert ctx is not None
    return f"00-{ctx.trace_id:032x}-{ctx.span_id:016x}-{int(ctx.trace_flags):02x}"


def gateway(seen: list[httpx.Request]) -> Callable[[httpx.Request], httpx.Response]:
    """bobr answering every chat call, and a stream when it asks for one; seen gets the chat calls only."""

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path != "/v1/chat/completions":
            return httpx.Response(404, json={"error": {"code": "not_found", "message": "no"}})
        seen.append(request)
        headers = {"X-Bobr-Call-Id": "c1"}
        if json.loads(request.content).get("stream"):
            return httpx.Response(200, headers={**headers, "Content-Type": "text/event-stream"}, content=CHUNKS)
        return httpx.Response(200, headers=headers, json=COMPLETION)

    return handler


def client(handler: Callable[[httpx.Request], httpx.Response]) -> bobr.Client:
    return bobr.Client(url=URL, key="k", transport=httpx.MockTransport(handler))


def async_client(handler: Callable[[httpx.Request], httpx.Response]) -> bobr.AsyncClient:
    return bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(handler))


def test_trace_and_tool_record_their_spans() -> None:
    with bobr.trace(
        "support-bot",
        session="sess-42",
        user="user-7",
        tags=["vip"],
        metadata={"plan": "pro"},
        input="Where is order 1234?",
    ) as t:
        order = bobr.tool("lookup_order", {"order_id": "1234"}, lambda: {"status": "shipped"})
        t.output("Order 1234 ships today.")
    assert order == {"status": "shipped"}

    root, tool = named("support-bot"), named("execute_tool lookup_order")
    assert attrs(root) == {
        "bobr.span.type": "agent",
        "bobr.trace.name": "support-bot",
        "bobr.session": "sess-42",
        "bobr.user": "user-7",
        "bobr.tags": ("vip",),
        "bobr.metadata.plan": "pro",
        "bobr.input": "Where is order 1234?",
        "bobr.output": "Order 1234 ships today.",
    }
    assert attrs(tool) == {
        "bobr.span.type": "tool",
        "gen_ai.operation.name": "execute_tool",
        "gen_ai.tool.name": "lookup_order",
        "gen_ai.tool.call.arguments": '{"order_id":"1234"}',
        "gen_ai.tool.call.result": '{"status":"shipped"}',
    }
    assert root.parent is None and parent_id(tool) == ids(root)[1] and ids(tool)[0] == ids(root)[0]
    for s in (root, tool):
        assert s.kind == SpanKind.INTERNAL
        assert s.instrumentation_scope is not None and s.instrumentation_scope.name == "bobr"
    assert (t.trace_id, t.span_id) == ids(root)
    assert len(t.trace_id) == 32 and len(t.span_id) == 16

    # A tool whose function returns None records no result.
    bobr.tool("notify", {"to": "user-7"}, lambda: None)
    assert "gen_ai.tool.call.result" not in attrs(named("execute_tool notify"))


def test_a_str_for_tags_is_left_out_and_metadata_is_text() -> None:
    metadata = cast(Mapping[str, str], {"plan": "pro", "beta": True, "tiers": ["a", "b"], "seats": 3})
    with bobr.trace("support-bot", tags="vip", metadata=metadata):
        pass
    a = attrs(named("support-bot"))
    assert "bobr.tags" not in a  # a str is not a sequence of tags: never ("v", "i", "p")
    assert (a["bobr.metadata.plan"], a["bobr.metadata.beta"]) == ("pro", "true")
    assert (a["bobr.metadata.tiers"], a["bobr.metadata.seats"]) == ('["a","b"]', "3")


def test_span_and_retrieval_set_their_types() -> None:
    with bobr.span("plan", type="chain", input={"goal": "refund"}) as s:
        s.output("two steps")
    plan = named("plan")
    assert attrs(plan) == {"bobr.span.type": "chain", "bobr.input": '{"goal":"refund"}', "bobr.output": "two steps"}
    with bobr.span("step"):
        pass
    assert attrs(named("step")) == {"bobr.span.type": "span"}

    found = [{"id": "doc-1", "score": 0.82, "text": "Orders ship in two days."}]
    assert bobr.retrieval("shipping policy", lambda: found, source="kb") is found
    assert attrs(named("retrieval kb")) == {
        "bobr.span.type": "retriever",
        "gen_ai.operation.name": "retrieval",
        "gen_ai.retrieval.query.text": "shipping policy",
        "gen_ai.data_source.id": "kb",
        "gen_ai.retrieval.documents": '[{"id":"doc-1","score":0.82}]',
    }

    bobr.retrieval("returns", lambda: "Returns take 30 days.")
    bobr.retrieval("refunds", lambda: [{"id": "doc-2"}], source="no-score")
    bobr.retrieval("exchanges", lambda: [{"id": "doc-3", "score": True}], source="bool-score")
    plain = attrs(named("retrieval"))
    assert plain["bobr.output"] == "Returns take 30 days." and "gen_ai.data_source.id" not in plain
    assert attrs(named("retrieval no-score"))["bobr.output"] == '[{"id":"doc-2"}]'
    assert attrs(named("retrieval bool-score"))["bobr.output"] == '[{"id":"doc-3","score":true}]'
    for name in ("retrieval", "retrieval no-score", "retrieval bool-score"):
        assert "gen_ai.retrieval.documents" not in attrs(named(name))

    # A mapping that cannot be read is no document, and its error never reaches the app.
    odd = [Unreadable()]
    assert bobr.retrieval("odd", lambda: odd, source="unreadable") is odd
    assert "gen_ai.retrieval.documents" not in attrs(named("retrieval unreadable"))
    assert "Unreadable" in attrs(named("retrieval unreadable"))["bobr.output"]


class Unreadable(Mapping[str, object]):
    """A mapping whose every read raises, get included."""

    def __getitem__(self, key: str) -> object:
        raise RuntimeError("unreadable")

    def __iter__(self) -> Iterator[str]:
        return iter(())

    def __len__(self) -> int:
        return 0


def test_an_error_is_recorded_and_raised_again() -> None:
    err = ValueError("refund not allowed")

    def refuse() -> None:
        raise err

    with pytest.raises(ValueError) as caught:
        bobr.tool("refund", {"order_id": "1234"}, refuse)
    assert caught.value is err

    s = named("execute_tool refund")
    assert s.status.status_code == StatusCode.ERROR and s.status.description == "refund not allowed"
    events = [e for e in s.events if e.name == "exception"]
    assert len(events) == 1
    event = dict(events[0].attributes or {})
    assert set(event) == {"exception.type", "exception.message", "exception.stacktrace"}
    assert event["exception.type"] == "ValueError" and event["exception.message"] == "refund not allowed"
    assert "refuse" in str(event["exception.stacktrace"]) and "ValueError: refund not allowed" in str(
        event["exception.stacktrace"]
    )

    # The same through a with block: recorded on the span, raised unchanged.
    with pytest.raises(ValueError) as caught, bobr.span("plan"):
        raise err
    assert caught.value is err and named("plan").status.description == "refund not allowed"

    # Only an Exception is an error, as in OpenTelemetry's use_span: a cancelled task is not.
    def cancel() -> None:
        raise asyncio.CancelledError

    with pytest.raises(asyncio.CancelledError), bobr.span("cancelled"):
        raise asyncio.CancelledError
    with pytest.raises(asyncio.CancelledError):
        bobr.tool("wait", None, cancel)
    for name in ("cancelled", "execute_tool wait"):
        assert named(name).status.status_code == StatusCode.UNSET and list(named(name).events) == []


def test_sensitive_records_no_text() -> None:
    def fail() -> None:
        raise ValueError("7731")

    with (
        pytest.raises(ValueError),
        bobr.trace(
            "support-bot",
            session="sess-42",
            tags=["vip"],
            metadata={"plan": "pro"},
            input="secret 7731",
            sensitive=True,
        ) as t,
    ):
        t.output("answer 7731")
        bobr.retrieval("order 7731", lambda: [{"id": "doc-7731", "score": 1.0}])
        with bobr.span("plan", input="plan 7731") as s:  # sensitive too: it is under a sensitive trace
            s.output("done 7731")
        bobr.tool("lookup_order", {"order_id": "7731"}, fail)

    root, tool = named("support-bot"), named("execute_tool lookup_order")
    assert len(spans()) == 4
    for sp in spans():
        a = attrs(sp)
        assert a["bobr.sensitive"] is True
        assert not any(k in a for k in (*TEXT_KEYS, "gen_ai.retrieval.query.text", "gen_ai.retrieval.documents"))
    assert attrs(root)["bobr.tags"] == ("vip",) and attrs(root)["bobr.metadata.plan"] == "pro"
    assert attrs(root)["bobr.session"] == "sess-42" and attrs(tool)["gen_ai.tool.name"] == "lookup_order"
    for sp in (tool, root):  # the error went through both
        assert sp.status.status_code == StatusCode.ERROR and sp.status.description is None
        assert [(e.name, dict(e.attributes or {})) for e in sp.events] == [
            ("exception", {"exception.type": "ValueError"})
        ]

    def values(sp: ReadableSpan) -> list[str]:
        out = [str(v) for v in attrs(sp).values()]
        out += [str(v) for e in sp.events for v in (e.attributes or {}).values()]
        return [*out, str(sp.status.description)]

    assert not [v for sp in spans() for v in values(sp) if "7731" in v]


def test_values_are_cut_at_1_mib() -> None:
    whole = "a" * 1_048_572 + "\U0001f600"  # 1,048,576 bytes: kept whole
    with bobr.span("whole", input=whole):
        pass
    assert attrs(named("whole"))["bobr.input"] == whole

    big = "a" * 1_048_575 + "\U0001f600"  # 1,048,579 bytes: the last character does not fit
    with bobr.span("big", input=big):
        pass
    value = attrs(named("big"))["bobr.input"]
    assert len(value.encode("utf-8")) <= 1_048_576 and value == "a" * 1_048_575

    with bobr.span("dict", input={"order_id": "1234", "note": "déjà vu", "at": 3}):
        pass
    assert attrs(named("dict"))["bobr.input"] == '{"order_id":"1234","note":"déjà vu","at":3}'


def test_a_span_that_records_nothing_encodes_no_value(monkeypatch: pytest.MonkeyPatch) -> None:
    encoded: list[str] = []

    class Probe:
        """A value whose JSON is its str: encoded counts each encoding."""

        def __str__(self) -> str:
            encoded.append("probe")
            return "probe"

    def run() -> None:
        with bobr.trace("support-bot", input=Probe()) as t:
            bobr.tool("lookup_order", Probe(), lambda: Probe())
            bobr.retrieval("shipping policy", lambda: Probe())
            with bobr.span("plan", input=Probe()) as s:
                s.output(Probe())
            t.output(Probe())

    # With the API but no SDK, and with a sampler that drops every span: nothing is encoded.
    for provider in (NoOpTracerProvider(), TracerProvider(sampler=ALWAYS_OFF)):
        monkeypatch.setattr(otel, "get_tracer_provider", lambda p=provider: p)
        run()
    assert encoded == [] and spans() == []

    monkeypatch.undo()
    run()  # recorded: the trace's input and output, the tool's arguments and result, the found text, the span's two
    assert len(encoded) == 7 and len(spans()) == 4


def test_a_call_inside_a_trace_sends_its_session() -> None:
    seen: list[httpx.Request] = []
    c = client(gateway(seen))
    with bobr.trace("support-bot", session="sess-42") as t:
        c.call("support.reply", MESSAGES)
        c.call("support.reply", MESSAGES, session="mine")
        c.operation("support.reply").call(MESSAGES)
        with c.stream("support.reply", MESSAGES) as s:
            assert list(s) == ["Today."]
        with bobr.span("plan") as p:  # the nearest trace's session, the inner span's traceparent
            c.call("support.reply", MESSAGES)
        headers = bobr.headers("support.reply")
        own = bobr.headers("support.reply", session="mine")
    c.call("support.reply", MESSAGES)
    outside = bobr.headers("support.reply")
    c.close()

    assert [q.headers.get("x-bobr-session") for q in seen] == ["sess-42", "mine", "sess-42", "sess-42", "sess-42", None]
    root = traceparent(named("support-bot"))
    assert root.startswith(f"00-{t.trace_id}-{t.span_id}-")
    assert [q.headers.get("traceparent") for q in seen[:4]] == [root] * 4
    assert seen[4].headers["traceparent"] == traceparent(named("plan")) and p.span_id in traceparent(named("plan"))
    assert "traceparent" not in seen[5].headers
    assert headers["X-Bobr-Session"] == "sess-42" and headers["traceparent"] == root
    assert own["X-Bobr-Session"] == "mine"
    assert "X-Bobr-Session" not in outside and "traceparent" not in outside


def test_async_forms_keep_the_span_open() -> None:
    seen: list[httpx.Request] = []
    while_running: dict[str, Any] = {}

    async def slow() -> dict[str, str]:
        await asyncio.sleep(0)
        while_running["span"] = otel.get_current_span().get_span_context().span_id
        while_running["finished"] = [s.name for s in spans()]
        await asyncio.sleep(0)
        return {"status": "shipped"}

    async def run() -> tuple[bobr.TraceHandle, dict[str, str], int, int]:
        ac = async_client(gateway(seen))
        async with bobr.trace("support-bot", session="sess-42") as t:
            pending = bobr.tool("lookup_order", {"order_id": "1234"}, lambda: slow())
            before = otel.get_current_span().get_span_context().span_id  # the root again until it is awaited
            order = await pending
            after = otel.get_current_span().get_span_context().span_id
            await ac.call("support.reply", MESSAGES)
            async with ac.stream("support.reply", MESSAGES) as s:
                assert [x async for x in s] == ["Today."]
            await ac.operation("support.reply").call(MESSAGES)
            async with bobr.span("plan"):
                pass
        await ac.close()
        return t, order, before, after

    t, order, before, after = asyncio.run(run())
    root, tool = named("support-bot"), named("execute_tool lookup_order")
    assert order == {"status": "shipped"}
    assert format(while_running["span"], "016x") == ids(tool)[1]
    assert while_running["finished"] == []  # the tool span was still open
    assert parent_id(tool) == ids(root)[1] == t.span_id
    assert format(before, "016x") == format(after, "016x") == t.span_id
    assert attrs(tool)["gen_ai.tool.call.result"] == '{"status":"shipped"}'
    assert parent_id(named("plan")) == t.span_id
    assert [q.headers.get("x-bobr-session") for q in seen] == ["sess-42"] * 3  # call, stream and operation
    assert [q.headers.get("traceparent") for q in seen] == [traceparent(root)] * 3
    assert json.loads(seen[1].content).get("stream") is True

    async def failing() -> None:
        await asyncio.sleep(0)
        raise ValueError("lookup failed")

    async def run_failing() -> None:
        await bobr.tool("lookup_order", {"order_id": "9"}, failing)

    with pytest.raises(ValueError, match="lookup failed"):
        asyncio.run(run_failing())
    assert sum(s.status.status_code == StatusCode.ERROR for s in spans()) == 1


class Planner:
    @bobr.observe()
    async def plan(self, goal: str) -> str:
        await asyncio.sleep(0)
        return f"steps for {goal}"


@bobr.observe(type="tool")
def lookup_order(order_id: str, region: str = "eu") -> dict[str, str]:
    return {"order_id": order_id, "status": "shipped"}


@bobr.observe(type="tool", name="search")
async def search_kb(query: str) -> list[str]:
    await asyncio.sleep(0)
    return ["doc-1"]


def test_observe_wraps_sync_and_async_functions() -> None:
    assert lookup_order("1234") == {"order_id": "1234", "status": "shipped"}
    assert attrs(named("execute_tool lookup_order")) == {
        "bobr.span.type": "tool",
        "gen_ai.operation.name": "execute_tool",
        "gen_ai.tool.name": "lookup_order",
        "gen_ai.tool.call.arguments": '{"order_id":"1234","region":"eu"}',
        "gen_ai.tool.call.result": '{"order_id":"1234","status":"shipped"}',
    }

    assert asyncio.run(Planner().plan("refund")) == "steps for refund"
    assert attrs(named("plan")) == {
        "bobr.span.type": "span",
        "bobr.input": '{"goal":"refund"}',
        "bobr.output": "steps for refund",
    }

    assert asyncio.run(search_kb("shipping")) == ["doc-1"]
    assert attrs(named("execute_tool search"))["gen_ai.tool.call.result"] == '["doc-1"]'

    assert lookup_order.__name__ == "lookup_order" and Planner.plan.__name__ == "plan"
    assert inspect.iscoroutinefunction(Planner.plan) and inspect.iscoroutinefunction(search_kb)
    assert not inspect.iscoroutinefunction(lookup_order)


def test_without_opentelemetry_runs_the_function(monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[httpx.Request] = []
    c = client(gateway(seen))

    def run() -> tuple[bobr.TraceHandle, object, object]:
        with bobr.trace("support-bot", session="sess-42", input="Where is order 1234?") as t:
            order = bobr.tool("lookup_order", {"order_id": "1234"}, lambda: {"status": "shipped"})
            docs = bobr.retrieval("shipping policy", lambda: [{"id": "doc-1", "score": 0.82}])
            c.call("support.reply", MESSAGES)
            t.output("Order 1234 ships today.")
        return t, order, docs

    # With the API but no SDK registered: a span with an invalid context, so no ids and no traceparent.
    monkeypatch.setattr(otel, "get_tracer_provider", NoOpTracerProvider)
    t, order, docs = run()
    assert (t.trace_id, t.span_id) == ("", "") and order == {"status": "shipped"} and docs
    monkeypatch.undo()

    # Without opentelemetry at all.
    monkeypatch.setitem(sys.modules, "opentelemetry", None)
    monkeypatch.setitem(sys.modules, "opentelemetry.trace", None)
    monkeypatch.setattr(core_trace, "_otel_trace", core_trace._NOT_LOADED)
    t, order, docs = run()
    assert (t.trace_id, t.span_id) == ("", "") and order == {"status": "shipped"} and docs

    async def slow() -> str:
        await asyncio.sleep(0)
        return "shipped"

    async def run_async() -> str:
        async with bobr.trace("support-bot"):
            return await bobr.tool("lookup_order", {"order_id": "1234"}, slow)

    assert asyncio.run(run_async()) == "shipped"
    assert lookup_order("1234")["status"] == "shipped"
    c.close()

    assert spans() == []
    assert [q.headers.get("x-bobr-session") for q in seen] == ["sess-42", "sess-42"]
    assert all("traceparent" not in q.headers for q in seen)


def test_otlp_config_names_the_endpoint_and_key() -> None:
    want = bobr.OtlpConfig(url="http://bobr.test/otlp/v1/traces", headers={"Authorization": "Bearer k"})
    c = client(gateway([]))
    ac = async_client(gateway([]))
    assert c.otlp_config() == want and bobr.otlp_config(c) == want
    assert repr(c.otlp_config()) == "OtlpConfig(url='http://bobr.test/otlp/v1/traces')"  # never the key
    assert ac.otlp_config() == want and bobr.otlp_config(ac) == want
    slash = bobr.Client(url="http://bobr.test/", key="k", transport=httpx.MockTransport(gateway([])))
    assert slash.otlp_config().url == want.url
    c.close()
    slash.close()
    asyncio.run(ac.close())


def test_score_takes_a_trace_target() -> None:
    stored: dict[str, Any] = {"id": "s1", "name": "n", "source": "feedback", "value": 1}
    seen: list[httpx.Request] = []

    def ok(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return httpx.Response(200, json={"scores": [stored]})

    c = client(ok)
    trace_id, span_id = "4bf92f3577b34da6a3ce929d0e0e4736", "00f067aa0ba902b7"
    r = c.score(trace_id=trace_id, span_id=span_id, name="n", value=1)
    assert r.ok and r.score == stored
    c.score(session_id="sess-42", name="n", value=1)
    c.score("c1", name="n", value=1)
    c.score("", name="n", value=1)  # R20: a call id given as a string is always sent
    c.score(trace_id="", session_id="sess-42", name="n", value=1)  # an empty trace id is not
    assert [json.loads(q.content)["scores"] for q in seen] == [
        [{"trace_id": trace_id, "span_id": span_id, "name": "n", "value": 1}],
        [{"session_id": "sess-42", "name": "n", "value": 1}],
        [{"call_id": "c1", "name": "n", "value": 1}],
        [{"call_id": "", "name": "n", "value": 1}],
        [{"session_id": "sess-42", "name": "n", "value": 1}],
    ]

    def refused(request: httpx.Request) -> httpx.Response:
        return httpx.Response(400, json={"error": {"code": "invalid", "message": "no such trace"}})

    r = client(refused).score(trace_id="0" * 32, name="n", value=1)
    assert r.ok is False and r.error is not None and (r.error.code, r.error.status) == ("invalid", 400)

    async def run() -> tuple[bobr.ScoreResult, bobr.ScoreResult]:
        ac = async_client(ok)
        bad = async_client(refused)
        out = await ac.score(trace_id=trace_id, name="n", value=1), await bad.score(session_id="x", name="n", value=1)
        await ac.close()
        await bad.close()
        return out

    good, bad = asyncio.run(run())
    assert good.ok and json.loads(seen[-1].content)["scores"] == [{"trace_id": trace_id, "name": "n", "value": 1}]
    assert bad.error is not None and bad.error.status == 400
