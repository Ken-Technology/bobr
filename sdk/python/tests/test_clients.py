# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The two loops and the client methods, sync and async, with httpx.MockTransport."""

from __future__ import annotations

import asyncio
import inspect
import json
import threading
import time
import traceback
from collections.abc import AsyncIterator, Callable, Generator, Iterator
from typing import Any

import httpx
import pytest

import bobr
from bobr import _configfile
from bobr._core import fallback, ledger, resolve
from bobr._core.effects import Effect, HTTPRequest, ReadBody, Spawn, WaitBackground, WriteFile
from bobr._core.state import CachedConfig, State
from bobr._types import CallRow, ReportResult

URL = "http://bobr.test"
KINDS = ["sync", "async"]
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "hi"}]

Handler = Callable[[httpx.Request], Any]

COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}

BOBR_HEADERS = {
    "X-Bobr-Call-Id": "c1",
    "X-Bobr-Vendor": "fake-a",
    "X-Bobr-Model": "small-1",
    "X-Bobr-Variant": "default",
    "X-Bobr-Cost": "0.000022",
}

DIRECT = bobr.Result(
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


def make(kind: str, handler: Handler, **kw: Any) -> Any:
    """A Client or an AsyncClient on bobr.test whose requests go to handler."""
    args: dict[str, Any] = {"url": URL, "key": "k", "transport": httpx.MockTransport(handler)}
    args.update(kw)
    return bobr.Client(**args) if kind == "sync" else bobr.AsyncClient(**args)


async def go(value: Any) -> Any:
    """Await what the async client returned; the sync client's value as it is."""
    if inspect.isawaitable(value):
        return await value
    return value


def run(coro: Any) -> Any:
    """Run an async test body."""
    return asyncio.run(coro)


def completion(request: httpx.Request) -> httpx.Response:
    return httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)


def record_direct(monkeypatch: pytest.MonkeyPatch) -> list[str]:
    """Replace the direct-call fallback with a recorder that returns DIRECT."""
    calls: list[str] = []

    def direct_call(st: State, r: Any) -> Generator[Effect, Any, bobr.Result]:
        calls.append(r.operation)
        return DIRECT
        yield

    monkeypatch.setattr(fallback, "direct_call", direct_call)
    return calls


@pytest.mark.parametrize("kind", KINDS)
def test_client_call_through_gateway(kind: str) -> None:
    requests: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":  # not R7's resolve after the call
            requests.append(request)
        headers = [*BOBR_HEADERS.items(), ("x-bobr-fell-back", "maybe"), ("X-Bobr-Fell-Back", "true")]
        return httpx.Response(200, json=COMPLETION, headers=headers)

    async def body() -> Any:
        client = make(kind, handler)
        messages = [{"role": "user", "content": "hi", "name": "dropped"}]
        r = await go(client.call("support.reply", messages, model="small-1", tenant="t1", thinking="max"))
        await go(client.close())
        return r

    r = run(body())
    assert len(requests) == 1
    req = requests[0]
    assert (req.method, str(req.url)) == ("POST", "http://bobr.test/v1/chat/completions")
    assert req.headers["authorization"] == "Bearer k"
    assert req.headers["content-type"] == "application/json"
    assert req.headers["accept"] == "application/json"
    assert req.headers["x-bobr-operation"] == "support.reply"
    assert req.headers["x-bobr-tenant"] == "t1"
    assert "x-bobr-entity" not in req.headers
    assert json.loads(req.content) == {
        "messages": [{"role": "user", "content": "hi"}],
        "model": "small-1",
        "reasoning_effort": "xhigh",
    }
    assert r == bobr.Result(
        text="Hello.",
        finish_reason="stop",
        usage={
            "input_tokens": 12,
            "cache_read_tokens": 0,
            "cache_write_tokens": 0,
            "cache_write_long_tokens": 0,
            "reasoning_tokens": 0,
            "output_tokens": 5,
        },
        call_id="c1",
        vendor="fake-a",
        model="small-1",
        variant="default",
        cost_usd=0.000022,
        fell_back=True,  # a repeated header keeps its last value
        via="gateway",
    )


@pytest.mark.parametrize("kind", KINDS)
def test_client_maps_transport_errors(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)

    def refused(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("refused", request=request)

    def slow(request: httpx.Request) -> httpx.Response:
        raise httpx.ReadTimeout("slow", request=request)

    async def body() -> None:
        client = make(kind, refused)
        assert await go(client.call("support.reply", MESSAGES)) is DIRECT
        await go(client.close())
        client = make(kind, slow)
        with pytest.raises(bobr.Timeout) as e:
            await go(client.call("support.reply", MESSAGES))
        assert (e.value.code, e.value.status, e.value.call_id) == ("timeout", 0, "")
        await go(client.close())

    run(body())
    assert calls == ["support.reply"]


@pytest.mark.parametrize("kind", KINDS)
def test_client_unsendable_request_is_not_a_fallback(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)
    seen: list[httpx.Request] = []

    def refused(request: httpx.Request) -> httpx.Response:
        # h11 refuses a header value with a line break, and its message holds the value: here the key.
        raise httpx.LocalProtocolError("Illegal header value b'Bearer sk-secret\\n'", request=request)

    def no_scheme(request: httpx.Request) -> httpx.Response:
        raise httpx.UnsupportedProtocol("Request URL is missing an 'http://' or 'https://' protocol.")

    def record(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return completion(request)

    async def body() -> list[ValueError]:
        errors: list[ValueError] = []
        for handler, options in ((refused, {}), (no_scheme, {}), (record, {"tenant": "café"})):
            client = make(kind, handler)
            with pytest.raises(ValueError) as e:
                await go(client.call("support.reply", MESSAGES, **options))
            errors.append(e.value)
            await go(client.close())
        return errors

    errors = run(body())
    assert calls == []  # the request never went out: never a gateway that is down (R5)
    assert seen == []
    names = ["LocalProtocolError", "UnsupportedProtocol", "UnicodeEncodeError"]
    for error, name in zip(errors, names, strict=True):
        assert type(error) is ValueError
        assert str(error) == f"the request could not be sent as given ({name})"
        assert error.__cause__ is None and error.__context__ is None  # nothing chained holds the key
        text = "".join(traceback.format_exception(type(error), error, error.__traceback__))
        assert "sk-secret" not in text and "café" not in text


@pytest.mark.parametrize("kind", KINDS)
def test_client_strips_header_values(kind: str) -> None:
    requests: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":  # not R7's resolve after the call
            requests.append(request)
        if request.headers["authorization"] == "Bearer":
            error = {"error": {"code": "unauthorized", "message": "the key is not valid"}}
            return httpx.Response(401, json=error)
        return completion(request)

    async def body() -> None:
        client = make(kind, handler, key="")  # no BOBR_KEY: bobr answers 401, never "gateway down"
        with pytest.raises(bobr.AuthError) as e:
            await go(client.call("support.reply", MESSAGES))
        assert (e.value.code, e.value.status) == ("unauthorized", 401)
        await go(client.close())
        client = make(kind, handler, key="sk-abc\n")  # a key read from a file, with its line break
        r = await go(client.call("support.reply", MESSAGES, tenant=" t1 "))
        assert r.via == "gateway"
        await go(client.close())

    run(body())
    assert [r.headers["authorization"] for r in requests] == ["Bearer", "Bearer sk-abc"]
    assert requests[1].headers["x-bobr-tenant"] == "t1"


class BrokenBody(httpx.SyncByteStream, httpx.AsyncByteStream):
    """A body that fails after its first bytes, as a connection reset or a stall after the headers would."""

    def __init__(self, error: type[httpx.TransportError]) -> None:
        self.error = error

    def __iter__(self) -> Iterator[bytes]:
        yield b'{"choices": '
        raise self.error("broken")

    async def __aiter__(self) -> AsyncIterator[bytes]:
        yield b'{"choices": '
        raise self.error("broken")


@pytest.mark.parametrize("kind", KINDS)
@pytest.mark.parametrize("broken", ["reset", "stall", "bad gzip"])
def test_client_body_break_is_not_a_fallback(kind: str, broken: str, monkeypatch: pytest.MonkeyPatch) -> None:
    calls = record_direct(monkeypatch)

    def handler(request: httpx.Request) -> httpx.Response:
        if broken == "bad gzip":  # as a proxy might send it: httpx cannot decode the body
            headers = {**BOBR_HEADERS, "Content-Encoding": "gzip"}
            return httpx.Response(200, headers=headers, stream=httpx.ByteStream(b"not gzip"))
        error = httpx.ReadError if broken == "reset" else httpx.ReadTimeout
        return httpx.Response(200, headers=BOBR_HEADERS, stream=BrokenBody(error))

    async def body() -> None:
        client = make(kind, handler)
        with pytest.raises(bobr.BadResponse) as e:
            await go(client.call("support.reply", MESSAGES))
        assert (e.value.code, e.value.status, e.value.call_id) == ("bad_response", 200, "c1")
        await go(client.close())

    run(body())
    assert calls == []  # bobr answered: the call is never sent a second time


@pytest.mark.parametrize("kind", KINDS)
def test_client_sends_once(kind: str) -> None:
    count = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal count
        count += 1
        error = {"error": {"code": "server_error", "message": "the vendor failed"}}
        return httpx.Response(500, json=error, headers={"X-Bobr-Call-Id": "c1", "x-should-retry": "true"})

    async def body() -> None:
        client = make(kind, handler)
        with pytest.raises(bobr.APIError) as e:
            await go(client.call("support.reply", MESSAGES))
        assert (e.value.code, e.value.status, e.value.call_id, e.value.retryable) == ("server_error", 500, "c1", True)
        await go(client.close())

    run(body())
    assert count == 1


def gate(kind: str) -> tuple[Handler, Callable[[], None]]:
    """A handler that answers only once release() was called, and release itself."""
    if kind == "sync":
        released = threading.Event()

        def handler(request: httpx.Request) -> httpx.Response:
            assert released.wait(5)
            return httpx.Response(200)

        return handler, released.set
    event: list[asyncio.Event] = []  # made on first use, inside the test's event loop

    def ev() -> asyncio.Event:
        if not event:
            event.append(asyncio.Event())
        return event[0]

    async def async_handler(request: httpx.Request) -> httpx.Response:
        await asyncio.wait_for(ev().wait(), 5)
        return httpx.Response(200)

    return async_handler, lambda: ev().set()


def release_later(kind: str, release: Callable[[], None]) -> None:
    """Call release a little later, from a timer thread or the running event loop."""
    if kind == "sync":
        threading.Timer(0.1, release).start()
    else:
        asyncio.get_running_loop().call_later(0.1, release)


@pytest.mark.parametrize("kind", KINDS)
def test_spawn_and_wait_background(kind: str) -> None:
    handler, release = gate(kind)
    seen: list[str] = []

    def b() -> Generator[Effect, Any, None]:
        yield HTTPRequest("GET", f"{URL}/b", {})
        seen.append("b")

    def a() -> Generator[Effect, Any, None]:
        yield HTTPRequest("GET", f"{URL}/a", {})  # waits for the release
        yield Spawn(b())  # a job started while WaitBackground already waits
        seen.append("a")

    def start() -> Generator[Effect, Any, str]:
        yield Spawn(a())
        return "started"

    def wait() -> Generator[Effect, Any, None]:
        yield WaitBackground()

    async def body() -> None:
        client = make(kind, handler)
        t0 = time.monotonic()
        assert await go(client._run(start())) == "started"
        assert time.monotonic() - t0 < 1
        await asyncio.sleep(0.02)
        assert seen == []
        release_later(kind, release)
        await go(client._run(wait()))
        assert sorted(seen) == ["a", "b"]
        with client._state.lock:
            assert not client._state.background
        await go(client.close())

    run(body())


@pytest.mark.parametrize("kind", KINDS)
def test_close_waits_for_background(kind: str) -> None:
    seen: list[str] = []

    def job() -> Generator[Effect, Any, None]:
        yield HTTPRequest("GET", f"{URL}/slow", {})
        seen.append("done")

    def start() -> Generator[Effect, Any, None]:
        yield Spawn(job())

    async def body() -> None:
        handler, release = gate(kind)
        client = make(kind, handler)
        await go(client._run(start()))
        await asyncio.sleep(0.02)
        assert seen == []
        release_later(kind, release)
        await go(client.close())
        assert seen == ["done"]
        assert client._http.is_closed

    run(body())


@pytest.mark.parametrize("kind", KINDS)
def test_background_errors_are_dropped(kind: str) -> None:
    def job() -> Generator[Effect, Any, None]:
        raise RuntimeError("a background job broke")
        yield

    def start() -> Generator[Effect, Any, int]:
        yield Spawn(job())
        yield WaitBackground()
        return 1

    async def body() -> None:
        client = make(kind, completion)
        assert await go(client._run(start())) == 1
        await go(client.close())

    run(body())


@pytest.mark.parametrize("kind", KINDS)
def test_run_passes_errors_unchanged(kind: str) -> None:
    class Boom(Exception):
        pass

    def raises() -> Generator[Effect, Any, None]:
        yield HTTPRequest("GET", f"{URL}/x", {})
        raise Boom("as raised")

    def handles() -> Generator[Effect, Any, str]:
        try:
            yield ReadBody()  # only a Stream handles it: the loop raises RuntimeError at the yield
        except RuntimeError:
            return "handled"
        return "not refused"

    def streamed() -> Generator[Effect, Any, None]:
        yield HTTPRequest("POST", f"{URL}/v1/chat/completions", {}, b"{}", stream=True)

    async def body() -> None:
        client = make(kind, completion)
        with pytest.raises(Boom, match="as raised"):
            await go(client._run(raises()))
        assert await go(client._run(handles())) == "handled"
        with pytest.raises(RuntimeError):
            await go(client._run(streamed()))
        await go(client.close())

    run(body())


@pytest.mark.parametrize("kind", KINDS)
def test_write_file_effect(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[tuple[str, bytes, int]] = []

    def write(path: str, data: bytes) -> None:
        calls.append((path, data, threading.get_ident()))

    monkeypatch.setattr(_configfile, "write", write)

    def gen() -> Generator[Effect, Any, None]:
        answer = yield WriteFile("p", b"x")
        assert answer is None

    async def body() -> None:
        client = make(kind, completion)
        await go(client._run(gen()))
        await go(client.close())

    run(body())
    assert [(path, data) for path, data, _ in calls] == [("p", b"x")]
    if kind == "async":
        assert calls[0][2] != threading.get_ident()  # a worker thread, not the event loop's


@pytest.mark.parametrize("kind", KINDS)
def test_queue_file_never_goes_back(kind: str, tmp_path: Any) -> None:
    """Two direct calls race: A takes its snapshot first, B second, and B's write lands first. A's older snapshot
    must not overwrite B's, or B's row is lost from disk though B wrote before it returned (R12)."""
    config_path = str(tmp_path / "bobr.json")

    def snapshot(client: Any, call_id: str) -> WriteFile:
        gen = ledger.enqueue(client._state, CallRow(id=call_id))
        effect = next(gen)
        assert isinstance(effect, WriteFile)
        return effect

    async def body() -> list[str]:
        client = make(kind, completion, config_path=config_path)
        a = snapshot(client, "a")
        b = snapshot(client, "b")
        await go(client._perform(b))
        await go(client._perform(a))  # the older snapshot, late
        await go(client.close())
        return [r.get("id", "") for r in ledger.rows_from_bytes(_configfile.read(ledger.queue_path(config_path)))]

    assert run(body()) == ["a", "b"]


@pytest.mark.parametrize("kind", KINDS)
def test_client_loads_both_files(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    reads: list[str] = []
    parsed: list[bytes | None] = []
    configs = {"k": CachedConfig(resolved={"operation": "support.reply"}, at_ms=1)}
    rows = [CallRow(id="r1")]

    def read(path: str) -> bytes | None:
        reads.append(path)
        return f"data of {path}".encode()

    def configs_from_bytes(data: bytes | None) -> dict[str, CachedConfig]:
        parsed.append(data)
        return configs

    def rows_from_bytes(data: bytes | None) -> list[CallRow]:
        parsed.append(data)
        return rows

    monkeypatch.setattr(_configfile, "read", read)
    monkeypatch.setattr(resolve, "configs_from_bytes", configs_from_bytes)
    monkeypatch.setattr(ledger, "rows_from_bytes", rows_from_bytes)

    async def body() -> None:
        client = make(kind, completion, config_path="/x/c.json")
        assert reads == ["/x/c.json", "/x/c.json.queue"]
        assert parsed == [b"data of /x/c.json", b"data of /x/c.json.queue"]
        assert client._state.configs is configs
        assert client._state.queue is rows
        await go(client.close())
        client = make(kind, completion)
        assert reads == ["/x/c.json", "/x/c.json.queue"]  # no config path: no file
        await go(client.close())

    run(body())


@pytest.mark.parametrize("kind", KINDS)
def test_flush_waits_then_posts(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[str] = []

    def ledger_flush(st: State) -> Generator[Effect, Any, int]:
        seen.append("ledger.flush")
        return 3
        yield

    monkeypatch.setattr(ledger, "flush", ledger_flush)

    async def body() -> None:
        client = make(kind, completion)
        perform = client._perform
        if kind == "sync":

            def record(effect: Effect) -> Any:
                seen.append(type(effect).__name__)
                return perform(effect)

            monkeypatch.setattr(client, "_perform", record)
        else:

            async def async_record(effect: Effect) -> Any:
                seen.append(type(effect).__name__)
                return await perform(effect)

            monkeypatch.setattr(client, "_perform", async_record)
        assert await go(client.flush()) == 3
        await go(client.close())

    run(body())
    assert seen[:2] == ["WaitBackground", "ledger.flush"]


@pytest.mark.parametrize("kind", KINDS)
def test_resolve_and_report_pass_their_arguments(kind: str, monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[tuple[str, State, Any]] = []
    resolved: bobr.Resolved = {"operation": "support.reply"}
    reported = ReportResult(inserted=2, skipped=1)
    rows = [CallRow(id="r1"), CallRow(id="r2")]

    def fake_resolve(st: State, operation: str, **options: Any) -> Generator[Effect, Any, bobr.Resolved]:
        seen.append(("resolve", st, (operation, options)))
        return resolved
        yield

    def fake_report(st: State, given: list[CallRow]) -> Generator[Effect, Any, ReportResult]:
        seen.append(("report", st, given))
        return reported
        yield

    monkeypatch.setattr(resolve, "resolve", fake_resolve)
    monkeypatch.setattr(ledger, "report", fake_report)

    async def body() -> State:
        client = make(kind, completion)
        r = await go(client.resolve("support.reply", model="m", tenant="t", entity="e", variant="v"))
        assert r is resolved
        assert await go(client.report(rows)) is reported
        await go(client.close())
        return client._state

    state = run(body())
    options = {"model": "m", "tenant": "t", "entity": "e", "variant": "v", "pick": None, "privacy": None}
    assert seen == [("resolve", state, ("support.reply", options)), ("report", state, rows)]


@pytest.mark.parametrize("kind", KINDS)
def test_operation_binds_options(kind: str) -> None:
    requests: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/v1/chat/completions":  # not R7's resolve after the call
            requests.append(request)
        return completion(request)

    async def body() -> None:
        client = make(kind, handler)
        op = client.operation("support.reply", tenant="t1", model="m")
        assert isinstance(op, bobr.Operation if kind == "sync" else bobr.AsyncOperation)
        r = await go(op.call(MESSAGES, model="m2"))
        assert r.via == "gateway"
        await go(client.close())

    run(body())
    assert len(requests) == 1
    assert requests[0].headers["x-bobr-operation"] == "support.reply"
    assert requests[0].headers["x-bobr-tenant"] == "t1"
    assert json.loads(requests[0].content)["model"] == "m2"


@pytest.mark.parametrize("kind", KINDS)
def test_repr_hides_keys(kind: str) -> None:
    async def body() -> None:
        client = make(kind, completion, key="sk-secret", vendor_keys={"v": "vk-secret"})
        text = repr(client)
        assert text == ("Client" if kind == "sync" else "AsyncClient") + "(url='http://bobr.test')"
        assert "sk-secret" not in text and "vk-secret" not in text
        assert "sk-secret" not in str(client) and "vk-secret" not in repr(client._state)
        await go(client.close())

    run(body())


def test_context_managers_close() -> None:
    with bobr.Client(url=URL, key="k", transport=httpx.MockTransport(completion)) as client:
        assert isinstance(client, bobr.Client)
    assert client._http.is_closed  # pyright: ignore[reportPrivateUsage]

    async def body() -> None:
        async with bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(completion)) as client:
            assert isinstance(client, bobr.AsyncClient)
        assert client._http.is_closed  # pyright: ignore[reportPrivateUsage]

    run(body())
