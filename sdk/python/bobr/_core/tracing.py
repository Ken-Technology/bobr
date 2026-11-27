# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The tracing helpers of R21: trace, span, tool, retrieval and @observe open OpenTelemetry spans through the app's
own OpenTelemetry setup, with the bobr.* and gen_ai.* attributes bobr reads, so the app's OTLP exporter (pointed at
bobr with otlp_config) sends a trace bobr stores.

opentelemetry is not a dependency of the SDK: it is imported once, lazily, as for the trace context (R15). Without
it, or with no OpenTelemetry SDK registered, the helpers run the function and record nothing. Tracing never raises
into the app: an attribute that cannot be written is left out. The session a trace sets lives in a context variable,
so a call inside the trace sends it with or without OpenTelemetry.
"""

from __future__ import annotations

import contextlib
import functools
import inspect
import json
import traceback
from collections.abc import Awaitable, Callable, Mapping, Sequence
from contextvars import ContextVar, Token
from dataclasses import dataclass, field
from typing import TYPE_CHECKING, Any, Literal, ParamSpec, TypeVar, cast, overload

from bobr._core.trace import _otel  # pyright: ignore[reportPrivateUsage]

if TYPE_CHECKING:
    from bobr._async_client import AsyncClient
    from bobr._client import Client

T = TypeVar("T")
P = ParamSpec("P")
R = TypeVar("R")

SpanType = Literal[
    "span", "generation", "embedding", "agent", "tool", "retriever", "chain", "evaluator", "guardrail", "event"
]
"""The kind of work a span records, written as bobr.span.type."""

MAX_VALUE = 1_048_576
"""The most bytes of UTF-8 an attribute value keeps: 1 MiB, cut at a character boundary."""


@dataclass(frozen=True)
class OtlpConfig:
    """The endpoint and headers for the app's own OTLP exporter: bobr's /otlp/v1/traces with the client's key. Its
    repr leaves the headers out: they hold the key."""

    url: str
    headers: Mapping[str, str] = field(repr=False)


@dataclass(frozen=True)
class _Scope:
    session: str  # the session of the nearest enclosing trace that set one; "" with none
    sensitive: bool  # a helper here or above was sensitive


_scope: ContextVar[_Scope | None] = ContextVar("bobr_trace_scope", default=None)


def current_session() -> str:
    """The session of the nearest enclosing trace that set one, "" with none. A read of a context variable."""
    scope = _scope.get()
    return scope.session if scope is not None else ""


def _cut(s: str) -> str:
    """s cut to at most 1 MiB of UTF-8, at a character boundary. A lone surrogate becomes U+FFFD first: an
    exporter cannot encode it."""
    try:
        b = s.encode("utf-8")
    except UnicodeEncodeError:
        s = s.encode("utf-16", "surrogatepass").decode("utf-16", "replace")
        b = s.encode("utf-8")
    return s if len(b) <= MAX_VALUE else b[:MAX_VALUE].decode("utf-8", "ignore")


def _value(v: object) -> str | None:
    """An attribute value: None stays None, a str as it is, anything else its compact JSON, then cut at 1 MiB.
    None when it cannot be encoded."""
    if v is None:
        return None
    try:
        s = v if isinstance(v, str) else json.dumps(v, separators=(",", ":"), ensure_ascii=False, default=str)
        return _cut(s)
    except Exception:
        return None


def _set(span: Any, key: str, v: object) -> None:
    """Write one attribute when it has a value and the span records; one that cannot be written is left out. A span
    that records nothing (no SDK, or sampled out) writes nothing, so the value is never encoded."""
    try:
        if not span.is_recording():
            return
    except Exception:
        return
    value = _value(v)
    if value is None:
        return
    with contextlib.suppress(Exception):
        span.set_attribute(key, value)


class _Step:
    """One helper's span: its name, its attributes, the text it may record (left out when sensitive), and once
    entered, the span, the context it is current in and the scope below it."""

    name: str
    attrs: Mapping[str, object]
    text: Mapping[str, object]
    session: str
    sensitive: bool
    span: Any

    def __init__(
        self,
        name: str,
        attrs: Mapping[str, object],
        text: Mapping[str, object],
        *,
        session: str | None = None,
        sensitive: bool = False,
    ) -> None:
        self.name = name
        self.attrs = attrs
        self.text = text
        self.session = session or ""
        self.sensitive = sensitive
        self.span = None
        self._scope: _Scope | None = None
        self._scope_token: Token[_Scope | None] | None = None
        self._current: Any = None  # the use_span context manager that makes the span current

    def enter(self) -> None:
        """Set the scope, then start the span as a child of the active one and make it current."""
        parent = _scope.get()
        self.sensitive = self.sensitive or (parent is not None and parent.sensitive)
        self._scope = _Scope(self.session or (parent.session if parent is not None else ""), self.sensitive)
        self._scope_token = _scope.set(self._scope)
        otel = _otel()
        if otel is None:
            return
        try:
            attrs: dict[str, Any] = {}
            for k, v in self.attrs.items():
                value = v if k == "bobr.tags" else _value(v)  # the tags as given, every other value as text
                if value is not None:
                    attrs[k] = value
            if self.sensitive:
                attrs["bobr.sensitive"] = True
            self.span = otel.get_tracer("bobr").start_span(self.name, kind=otel.SpanKind.INTERNAL, attributes=attrs)
            self._attach(otel)
        except Exception:
            return
        if not self.sensitive:
            for k, v in self.text.items():
                _set(self.span, k, v)

    def _attach(self, otel: Any) -> None:
        self._current = otel.use_span(
            self.span, end_on_exit=False, record_exception=False, set_status_on_exception=False
        )
        self._current.__enter__()

    def write(self, key: str, v: object) -> None:
        """Write a text attribute, unless the span is sensitive."""
        if self.span is not None and not self.sensitive:
            _set(self.span, key, v)

    def fail(self, e: BaseException) -> None:
        """Record e: status ERROR with its message and an exception event with its type, message and stack trace;
        when sensitive, no message and the type only. Like OpenTelemetry's use_span, only an Exception is an error:
        a cancelled task, a closed generator or an exit is not."""
        if self.span is None or not isinstance(e, Exception):
            return
        otel = _otel()
        try:
            event: dict[str, str] = {"exception.type": e.__class__.__qualname__}
            if self.sensitive:
                self.span.set_status(otel.Status(otel.StatusCode.ERROR))
            else:
                message = _cut(str(e))
                self.span.set_status(otel.Status(otel.StatusCode.ERROR, message))
                event["exception.message"] = message
                event["exception.stacktrace"] = _cut("".join(traceback.format_exception(type(e), e, e.__traceback__)))
            self.span.add_event("exception", event)
        except Exception:
            pass

    def detach(self) -> None:
        """Leave the span's context without ending the span: the async path re-enters it when awaited."""
        try:
            if self._current is not None:
                self._current.__exit__(None, None, None)
                self._current = None
        except Exception:
            pass
        self._reset()

    def reattach(self) -> None:
        """Make the scope and the span current again, inside the coroutine the async path returns."""
        if self._scope is not None:
            self._scope_token = _scope.set(self._scope)
        otel = _otel()
        if self.span is not None and otel is not None:
            with contextlib.suppress(Exception):
                self._attach(otel)

    def exit(self) -> None:
        """Leave the span's context, end the span, and restore the scope above it."""
        self.detach()
        try:
            if self.span is not None:
                self.span.end()
        except Exception:
            pass

    def _reset(self) -> None:
        try:
            if self._scope_token is not None:
                _scope.reset(self._scope_token)
        except Exception:
            pass
        self._scope_token = None


class TraceHandle:
    """A span opened by trace() or span(); a context manager for `with` and `async with`."""

    def __init__(self, step: _Step) -> None:
        self._step = step

    @property
    def trace_id(self) -> str:
        """The trace id in 32 lowercase hex digits; "" when nothing is recorded (no OpenTelemetry, or no SDK)."""
        return self._ids()[0]

    @property
    def span_id(self) -> str:
        """The span id in 16 lowercase hex digits; "" when nothing is recorded (no OpenTelemetry, or no SDK)."""
        return self._ids()[1]

    def output(self, value: object) -> None:
        """Set bobr.output; None writes nothing, and a sensitive span records none."""
        self._step.write("bobr.output", value)

    def _ids(self) -> tuple[str, str]:
        try:
            ctx = self._step.span.get_span_context()
            if ctx.is_valid:
                return format(ctx.trace_id, "032x"), format(ctx.span_id, "016x")
        except Exception:
            pass
        return "", ""

    def __enter__(self) -> TraceHandle:
        self._step.enter()
        return self

    def __exit__(self, exc_type: type[BaseException] | None, exc: BaseException | None, tb: object) -> None:
        if exc is not None:
            self._step.fail(exc)
        self._step.exit()

    async def __aenter__(self) -> TraceHandle:
        return self.__enter__()

    async def __aexit__(self, exc_type: type[BaseException] | None, exc: BaseException | None, tb: object) -> None:
        self.__exit__(exc_type, exc, tb)


def trace(
    name: str,
    *,
    type: SpanType = "agent",
    session: str | None = None,
    user: str | None = None,
    tags: Sequence[str] | None = None,
    metadata: Mapping[str, str] | None = None,
    environment: str | None = None,
    release: str | None = None,
    input: object = None,
    sensitive: bool = False,
) -> TraceHandle:
    """Open the root of an agent's trace, or a child of the active span. Every call inside it that sets no session
    sends this one."""
    attrs: dict[str, object] = {
        "bobr.span.type": type,
        "bobr.trace.name": name,
        "bobr.session": session,
        "bobr.user": user,
        "bobr.environment": environment,
        "bobr.release": release,
    }
    if tags is not None and not isinstance(tags, str):  # a str is not a sequence of tags: left out
        attrs["bobr.tags"] = [_cut(t) for t in cast(Sequence[object], tags) if isinstance(t, str)]  # others left out
    for k, v in (metadata or {}).items():
        attrs[f"bobr.metadata.{k}"] = v
    step = _Step(name, attrs, {"bobr.input": input}, session=session, sensitive=sensitive)
    return TraceHandle(step)


def span(name: str, *, type: SpanType = "span", input: object = None, sensitive: bool = False) -> TraceHandle:
    """Open one step of the work, a child of the active span."""
    return TraceHandle(_Step(name, {"bobr.span.type": type}, {"bobr.input": input}, sensitive=sensitive))


def _run(step: _Step, fn: Callable[[], Any], result: Callable[[_Step, Any], None]) -> Any:
    """Run fn inside the step's span and record its result. When fn returns an awaitable, the span stays open
    until it finishes: the answer is an awaitable that makes the span current again while it awaits."""
    step.enter()
    try:
        out = fn()
    except BaseException as e:
        step.fail(e)
        step.exit()
        raise
    if inspect.isawaitable(out):
        step.detach()
        return _finish(step, out, result)
    try:
        result(step, out)
    finally:
        step.exit()
    return out


async def _finish(step: _Step, pending: Awaitable[Any], result: Callable[[_Step, Any], None]) -> Any:
    step.reattach()
    try:
        out = await pending
    except BaseException as e:
        step.fail(e)
        raise
    else:
        result(step, out)
        return out
    finally:
        step.exit()


def _tool_result(step: _Step, out: object) -> None:
    step.write("gen_ai.tool.call.result", out)


def _documents(out: object) -> list[dict[str, object]] | None:
    """The found documents as [{id, score}], when out is a list or tuple whose every item is a mapping with a str id
    and a numeric score; else None."""
    if not isinstance(out, (list, tuple)):
        return None
    docs: list[dict[str, object]] = []
    for item in cast(Sequence[object], out):
        if not isinstance(item, Mapping):
            return None
        d = cast(Mapping[str, object], item)
        doc_id, score = d.get("id"), d.get("score")
        if not isinstance(doc_id, str) or not isinstance(score, (int, float)) or isinstance(score, bool):
            return None
        docs.append({"id": doc_id, "score": score})
    return docs


def _retrieval_result(step: _Step, out: object) -> None:
    try:
        docs = _documents(out)
    except Exception:  # a mapping whose get raises: tracing never raises into the app
        docs = None
    if docs is not None:
        step.write("gen_ai.retrieval.documents", docs)
    else:
        step.write("bobr.output", out)


@overload
def tool(name: str, args: object, fn: Callable[[], Awaitable[T]], *, sensitive: bool = False) -> Awaitable[T]: ...
@overload
def tool(name: str, args: object, fn: Callable[[], T], *, sensitive: bool = False) -> T: ...
def tool(name: str, args: object, fn: Callable[[], Any], *, sensitive: bool = False) -> Any:
    """Record one tool call, its arguments and its result: fn's return value, unless it is None."""
    attrs = {"bobr.span.type": "tool", "gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": name}
    step = _Step(f"execute_tool {name}", attrs, {"gen_ai.tool.call.arguments": args}, sensitive=sensitive)
    return _run(step, fn, _tool_result)


@overload
def retrieval(
    query: str, fn: Callable[[], Awaitable[T]], *, source: str | None = None, sensitive: bool = False
) -> Awaitable[T]: ...
@overload
def retrieval(query: str, fn: Callable[[], T], *, source: str | None = None, sensitive: bool = False) -> T: ...
def retrieval(query: str, fn: Callable[[], Any], *, source: str | None = None, sensitive: bool = False) -> Any:
    """Record one search: its query, and the documents it found ({id, score} each), else its result as output."""
    attrs = {"bobr.span.type": "retriever", "gen_ai.operation.name": "retrieval", "gen_ai.data_source.id": source}
    name = f"retrieval {source}" if source else "retrieval"
    step = _Step(name, attrs, {"gen_ai.retrieval.query.text": query}, sensitive=sensitive)
    return _run(step, fn, _retrieval_result)


def observe(
    type: SpanType = "span", *, name: str | None = None, sensitive: bool = False
) -> Callable[[Callable[P, R]], Callable[P, R]]:
    """A decorator that records each call of a plain or async function as a span (a tool span for type="tool"),
    its arguments by parameter name as the input and its return value as the output. A first parameter named self
    or cls is left out."""

    def wrap(f: Callable[P, R]) -> Callable[P, R]:
        label = name or getattr(f, "__name__", "span")
        try:
            sig: inspect.Signature | None = inspect.signature(f)
        except Exception:
            sig = None

        def arguments(a: tuple[object, ...], k: dict[str, object]) -> dict[str, object] | None:
            if sig is None:
                return None
            try:
                bound = sig.bind(*a, **k)
                bound.apply_defaults()
                out = dict(bound.arguments)
                first = next(iter(sig.parameters), None)
                if first in ("self", "cls"):
                    out.pop(first, None)
                return out
            except Exception:  # arguments the function refuses: it raises that itself
                return None

        if inspect.iscoroutinefunction(f):
            call = cast(Callable[..., Awaitable[Any]], f)

            @functools.wraps(f)
            async def run_async(*a: Any, **k: Any) -> Any:
                args = arguments(a, k)
                if type == "tool":
                    return await tool(label, args, lambda: call(*a, **k), sensitive=sensitive)
                async with span(label, type=type, input=args, sensitive=sensitive) as h:
                    out = await call(*a, **k)
                    h.output(out)
                    return out

            return cast(Callable[P, R], run_async)

        @functools.wraps(f)
        def run(*a: P.args, **k: P.kwargs) -> R:
            args = arguments(a, k)
            if type == "tool":
                return tool(label, args, lambda: f(*a, **k), sensitive=sensitive)
            with span(label, type=type, input=args, sensitive=sensitive) as h:
                out = f(*a, **k)
                h.output(out)
                return out

        return run

    return wrap


def otlp_config(client: Client | AsyncClient) -> OtlpConfig:
    """The endpoint and header for the app's own OTLP exporter: <url>/otlp/v1/traces with the client's key in
    Authorization. The key goes in that header, never in a span."""
    return OtlpConfig(url=client.url.rstrip("/") + "/otlp/v1/traces", headers={"Authorization": f"Bearer {client.key}"})
