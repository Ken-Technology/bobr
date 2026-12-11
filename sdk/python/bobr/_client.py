# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The sync client: it runs the core generators with httpx.Client."""

from __future__ import annotations

import contextlib
import os
import threading
import time
from collections.abc import Generator, Iterator, Mapping, Sequence
from datetime import datetime
from typing import Any, TypeVar, cast

import httpx

from bobr import _configfile, _prompts
from bobr._batch import Batch
from bobr._core import budgets, feedback, ledger, media, resolve, trace, tracing
from bobr._core import call as core
from bobr._core import stream as core_stream
from bobr._core.call import CallRequest
from bobr._core.effects import (
    Answer,
    CloseBody,
    Effect,
    HTTPRequest,
    HTTPResponse,
    NoAnswer,
    ReadBody,
    Spawn,
    TextEvent,
    WaitBackground,
    WriteFile,
)
from bobr._core.state import State, new_state
from bobr._core.tracing import OtlpConfig
from bobr._prompts import Prompt, Prompts
from bobr._tenancy import Picks, TenantKeys
from bobr._types import (
    BudgetCheck,
    CacheOptions,
    CallRow,
    EvalResult,
    Message,
    OcrResult,
    OutcomeResult,
    PrivacyNeed,
    ReportResult,
    Resolved,
    Result,
    ScoreResult,
)

T = TypeVar("T")


def _load_files(state: State) -> None:
    """With a config path, load the config file and its queue file once, as the client is built (R12)."""
    if state.config_path:
        state.configs = resolve.configs_from_bytes(_configfile.read(state.config_path))
        state.queue = ledger.rows_from_bytes(_configfile.read(ledger.queue_path(state.config_path)))


def _messages(messages: Sequence[Message]) -> list[Message]:
    """The caller's messages copied into new dicts, each with only its role and content."""
    return [Message(role=m.get("role", ""), content=m.get("content", "")) for m in messages]


def _response(resp: httpx.Response, body: bytes) -> HTTPResponse:
    """An httpx answer as an HTTPResponse: header names lower case, a repeated header with its last value."""
    headers: dict[str, str] = {}
    for name, value in resp.headers.multi_items():
        headers[name.lower()] = value
    return HTTPResponse(resp.status_code, headers, body)


def _no_answer(e: httpx.TransportError) -> NoAnswer:
    """A transport error as a NoAnswer: a timeout (R6), or anything else (R5). Only the class name is kept."""
    return NoAnswer(timeout=isinstance(e, httpx.TimeoutException), detail=type(e).__name__)


# What httpx raises for a request it will not send as given: a header value that is not ASCII, one h11
# refuses (white space around it, a line break in it), or a URL with no http or https. The request never
# went out, so it is never a NoAnswer: that would read as a gateway that is down and call the vendor (R5).
_UNSENDABLE = (UnicodeEncodeError, httpx.LocalProtocolError, httpx.UnsupportedProtocol)


def _request(http: httpx.Client | httpx.AsyncClient, effect: HTTPRequest) -> httpx.Request:
    """effect as an httpx request, each header value without the white space around it, as fetch sends it in
    the TypeScript SDK: an empty key then reaches bobr as "Bearer" and comes back 401."""
    headers = {name: value.strip(" \t\r\n") for name, value in effect.headers.items()}
    return http.build_request(effect.method, effect.url, headers=headers, content=effect.body)


def _unsendable(name: str) -> ValueError:
    """The error for a request httpx would not send. It holds only the class name of httpx's error, whose
    message holds the header value (a key, maybe). Raise it after the except clause, so it chains nothing."""
    return ValueError(f"the request could not be sent as given ({name})")


def _no_body_timeout(resp: httpx.Response) -> None:
    """R6: lift the read timeout for the body of an event stream (a 200 text/event-stream) whose headers have
    arrived. Any other body, an error's included, keeps it, so one that stalls ends as a timeout.

    httpcore takes the body's read timeout from request.extensions["timeout"] when the first body read
    starts, and httpx hands it that same dict, so the timeout still bounded the wait for the headers.
    """
    if resp.status_code != 200 or not resp.headers.get("content-type", "").startswith("text/event-stream"):
        return
    timeout: object = resp.request.extensions.get("timeout")
    if isinstance(timeout, dict):
        cast(dict[str, float | None], timeout)["read"] = None


def _read_by(resp: httpx.Response, deadline: float) -> bytes:
    """resp's whole body, or httpx.ReadTimeout once time.monotonic() passes deadline. The read timeout bounds each
    read, so a body that drips ends too, at most one read past the deadline."""
    parts: list[bytes] = []
    for chunk in resp.iter_bytes():
        parts.append(chunk)
        if time.monotonic() > deadline:
            raise httpx.ReadTimeout("the timeout passed before the whole body came", request=resp.request)
    return b"".join(parts)


def _write_file(state: State, effect: WriteFile) -> None:
    """Write a WriteFile, unless it is a snapshot older than the one last written to its path. The check and the
    write hold state.file_lock, so two racing snapshots never leave the older one on disk."""
    with state.file_lock:
        if effect.seq and effect.seq < state.files_written.get(effect.path, 0):
            return
        _configfile.write(effect.path, effect.data)
        if effect.seq:
            state.files_written[effect.path] = effect.seq


def _body_broke(e: Exception) -> NoAnswer:
    """A body that broke after the headers (a reset, or bytes httpx cannot decode) as a NoAnswer, with the
    error's text: what the connection or the decoder said, which holds no URL, header or key."""
    return NoAnswer(timeout=isinstance(e, httpx.TimeoutException), detail=type(e).__name__, text=str(e))


def _not_here(effect: Effect) -> RuntimeError:
    """The error for an effect only a Stream handles."""
    return RuntimeError(f"{type(effect).__name__} is handled by a stream, not by the client's loop")


def _bind(bound: Mapping[str, Any], given: Mapping[str, Any]) -> dict[str, Any]:
    """An operation's options for one call: each given one that is not None, else the bound one."""
    return {name: value if value is not None else bound.get(name) for name, value in given.items()}


class Client:
    """A bobr client (R1 to R14)."""

    url: str  # no trailing slash
    key: str
    tenant_keys: TenantKeys  # a tenant's own vendor keys: set, set_mode, list, revoke
    picks: Picks  # stored picks: set, list, delete
    prompts: Prompts  # get and preload prompts (P1 to P5)
    batch: Batch  # batch jobs (R19): submit, open, plan and get
    _state: State
    _http: httpx.Client

    def __init__(
        self,
        url: str | None = None,
        key: str | None = None,
        vendor_keys: Mapping[str, str] | None = None,
        vendor_hosts: Mapping[str, str] | None = None,
        timeout: float = 60.0,
        resolve_ttl: float = 300.0,
        config_path: str | None = None,
        cache_dir: str | os.PathLike[str] | None = None,
        prompt_ttl: float = 60.0,
        *,
        transport: httpx.BaseTransport | None = None,
    ) -> None:
        self._state = new_state(url, key, vendor_keys, vendor_hosts, timeout, resolve_ttl, config_path)
        self.url = self._state.url
        self.key = self._state.key
        _load_files(self._state)
        _prompts.setup(self._state, cache_dir, prompt_ttl)  # P4: the disk copies, loaded once
        self.prompts = Prompts(self)
        self.tenant_keys = TenantKeys(self)
        self.picks = Picks(self)
        self.batch = Batch(self)
        # One timeout bounds connect, write, pool and each read, so it bounds the wait for the headers (R6).
        self._http = httpx.Client(transport=transport, timeout=httpx.Timeout(self._state.timeout))

    def call(
        self,
        operation: str,
        messages: Sequence[Message],
        *,
        model: str | None = None,
        max_tokens: int | None = None,
        temperature: float | None = None,
        thinking: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        variant: str | None = None,
        run: str | None = None,
        traceparent: str | None = None,
        tracestate: str | None = None,
        cache: CacheOptions | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
        variables: Mapping[str, Any] | None = None,
        prompt: Prompt | None = None,
    ) -> Result:
        """Call an operation through the gateway (R2), or directly while it is down (R8)."""
        req = CallRequest(
            operation,
            _messages(messages),
            model=model,
            max_tokens=max_tokens,
            temperature=temperature,
            thinking=thinking,
            tenant=tenant,
            entity=entity,
            unit=unit,
            session=session or tracing.current_session() or None,  # R21: the nearest trace's session
            variant=variant,
            run=run,
            traceparent=traceparent,
            tracestate=tracestate,
            cache=cache,
            pick=pick,
            privacy=privacy,
            variables=variables,
            prompt=prompt,
        )
        return self._run(core.call(self._state, trace.with_trace(req)))  # R15: the active span, read here

    def stream(
        self,
        operation: str,
        messages: Sequence[Message],
        *,
        model: str | None = None,
        max_tokens: int | None = None,
        temperature: float | None = None,
        thinking: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        variant: str | None = None,
        run: str | None = None,
        traceparent: str | None = None,
        tracestate: str | None = None,
        cache: CacheOptions | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
        variables: Mapping[str, Any] | None = None,
        prompt: Prompt | None = None,
    ) -> Stream:
        """Stream a call (R3): iterate the Stream for its text."""
        req = CallRequest(
            operation,
            _messages(messages),
            model=model,
            max_tokens=max_tokens,
            temperature=temperature,
            thinking=thinking,
            tenant=tenant,
            entity=entity,
            unit=unit,
            session=session or tracing.current_session() or None,  # R21: the nearest trace's session
            variant=variant,
            run=run,
            traceparent=traceparent,
            tracestate=tracestate,
            cache=cache,
            pick=pick,
            privacy=privacy,
            variables=variables,
            prompt=prompt,
        )
        return Stream(self, trace.with_trace(req))  # R15: the span active when the stream is made

    def resolve(
        self,
        operation: str,
        *,
        model: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        variant: str | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
    ) -> Resolved:
        """The config a call of operation runs with while the gateway is down (R7)."""
        gen = resolve.resolve(
            self._state,
            operation,
            model=model,
            tenant=tenant,
            entity=entity,
            variant=variant,
            pick=pick,
            privacy=privacy,
        )
        return self._run(gen)

    def report(self, rows: list[CallRow]) -> ReportResult:
        """Post ledger rows of calls made elsewhere (R11)."""
        return self._run(ledger.report(self._state, rows))

    def flush(self) -> int:
        """Wait for background work, post the queued rows, and return how many are still queued (R11)."""
        return self._run(core.flush(self._state))

    def outcome(
        self,
        name: str,
        *,
        unit: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        call_id: str | None = None,
        value: float | None = None,
        at: str | datetime | None = None,
        external_id: str | None = None,
    ) -> OutcomeResult:
        """Post one business result for a unit, a tenant, an entity or a call (R16), once.

        Never raises: a failure is the result's error, with both counts 0, and one warning on the logger bobr.
        Retry with the same external_id: bobr stores it once.
        """
        try:
            return self._run(
                feedback.outcome(
                    self._state,
                    name,
                    unit=unit,
                    tenant=tenant,
                    entity=entity,
                    call_id=call_id,
                    value=value,
                    at=at,
                    external_id=external_id,
                )
            )
        except Exception as e:
            return OutcomeResult(0, 0, feedback.not_stored("outcome", e))

    def score(
        self,
        call_id: str | None = None,
        *,
        name: str,
        value: float | None = None,
        choice: str | None = None,
        comment: str | None = None,
        external_id: str | None = None,
        trace_id: str | None = None,
        span_id: str | None = None,
        session_id: str | None = None,
    ) -> ScoreResult:
        """Post one score (R20), once: on a call, or on a trace, a span or a session (trace_id, span_id,
        session_id); a value or a choice, and a comment the SDK never logs.

        Never raises: a failure, a target bobr refuses among them, is the result's error, and one warning on the
        logger bobr. A repeat with the same external_id replaces the score.
        """
        try:
            gen = feedback.score(
                self._state,
                call_id,
                name=name,
                value=value,
                choice=choice,
                comment=comment,
                external_id=external_id,
                trace_id=trace_id,
                span_id=span_id,
                session_id=session_id,
            )
            return self._run(gen)
        except Exception as e:
            return ScoreResult(ok=False, error=feedback.not_stored("score", e))

    def delete_score(self, score_id: str | None = None, *, external_id: str | None = None) -> ScoreResult:
        """Withdraw a score the app posted (R20), once: by bobr's id, or by the external_id it was posted with,
        such as when a person clears a rating.

        Never raises: a failure, not_found for a score bobr does not hold, is the result's error, and one warning on
        the logger bobr. A withdrawn score's result is ok with no score.
        """
        try:
            return self._run(feedback.delete_score(self._state, score_id, external_id=external_id))
        except Exception as e:
            return ScoreResult(ok=False, error=feedback.not_stored("score", e))

    def otlp_config(self) -> OtlpConfig:
        """The endpoint and header for the app's own OTLP exporter: <url>/otlp/v1/traces with this client's key."""
        return tracing.otlp_config(self)

    def evaluate(
        self,
        operation: str,
        items: Sequence[Mapping[str, Any]],
        questions: Sequence[Mapping[str, Any]],
        *,
        allow_abstain: bool = False,
        context: str | None = None,
        extra: Mapping[str, Any] | None = None,
        model: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        run: str | None = None,
        variant: str | None = None,
        traceparent: str | None = None,
    ) -> EvalResult:
        """Judge items against questions through the gateway (R18). Never a direct call: with the gateway down it
        raises GatewayUnreachable."""
        scope = CallRequest(
            operation,
            [],
            model=model,
            tenant=tenant,
            entity=entity,
            unit=unit,
            session=session,
            run=run,
            variant=variant,
            traceparent=traceparent,
        )
        gen = media.evaluate(
            self._state, scope, items, questions, allow_abstain=allow_abstain, context=context, extra=extra
        )
        return self._run(gen)

    def ocr(
        self,
        operation: str,
        document: Mapping[str, Any],
        *,
        model: str | None = None,
        pages: Sequence[int] | None = None,
        include_image_base64: bool | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        run: str | None = None,
        variant: str | None = None,
        traceparent: str | None = None,
    ) -> OcrResult:
        """Read a document or an image as markdown pages through the gateway (R18), in Mistral's JSON. Never a direct
        call: with the gateway down it raises GatewayUnreachable."""
        scope = CallRequest(
            operation,
            [],
            model=model,
            tenant=tenant,
            entity=entity,
            unit=unit,
            session=session,
            run=run,
            variant=variant,
            traceparent=traceparent,
        )
        gen = media.ocr(self._state, scope, document, pages=pages, include_image_base64=include_image_base64)
        return self._run(gen)

    def check_budgets(self, operation: str, *, tenant: str | None = None, entity: str | None = None) -> BudgetCheck:
        """How bobr's budgets would treat one call of operation now (R17), as bobr answers it.

        Sent once (R13). It never falls back, since a check needs bobr, and posts no queued rows.
        """
        return self._run(budgets.check_budgets(self._state, operation, tenant=tenant, entity=entity))

    def operation(
        self,
        operation: str,
        *,
        model: str | None = None,
        max_tokens: int | None = None,
        temperature: float | None = None,
        thinking: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        variant: str | None = None,
        run: str | None = None,
        traceparent: str | None = None,
        tracestate: str | None = None,
        cache: CacheOptions | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
        variables: Mapping[str, Any] | None = None,
        prompt: Prompt | None = None,
    ) -> Operation:
        """An operation with these options bound."""
        return Operation(
            self,
            operation,
            model=model,
            max_tokens=max_tokens,
            temperature=temperature,
            thinking=thinking,
            tenant=tenant,
            entity=entity,
            unit=unit,
            session=session,
            variant=variant,
            run=run,
            traceparent=traceparent,
            tracestate=tracestate,
            cache=cache,
            pick=pick,
            privacy=privacy,
            variables=variables,
            prompt=prompt,
        )

    def http_client(self) -> httpx.Client:
        """An httpx.Client whose chat completions go through bobr, for the OpenAI client.

        Each call returns a new httpx.Client over this client's config cache, config file and ledger queue.
        The official client sets the timeout of each request: build it with max_retries=0 (R13).
        """
        from bobr.transport import BobrTransport  # here: the transport imports this module

        return httpx.Client(transport=BobrTransport(self))

    def close(self) -> None:
        """Wait for the background jobs, then close the HTTP connections."""
        self._perform(WaitBackground())
        self._http.close()

    def __enter__(self) -> Client:
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()

    def __repr__(self) -> str:
        return f"Client(url={self.url!r})"  # never the key, a vendor key or a header

    def _run(self, gen: Generator[Effect, Any, T]) -> T:
        """Run a core generator to its end, performing each effect it yields."""
        try:
            effect = next(gen)
            while True:
                try:
                    answer = self._perform(effect)
                except Exception as e:
                    # The effect failed: the generator sees the error where it yielded, and may handle it.
                    effect = gen.throw(e)
                else:
                    effect = gen.send(answer)
        except StopIteration as stop:
            return stop.value
        finally:
            gen.close()

    def _perform(self, effect: Effect) -> Answer:
        """Perform one effect and return its answer."""
        if isinstance(effect, HTTPRequest):
            if effect.stream:
                raise _not_here(effect)
            return self._send(effect)
        if isinstance(effect, Spawn):
            thread = threading.Thread(target=self._background, args=(effect.gen,), daemon=True)
            with self._state.lock:  # held across start, so WaitBackground never sees a thread not yet started
                self._state.background.add(thread)
                thread.start()
            return None
        if isinstance(effect, WaitBackground):
            me = threading.current_thread()  # a background job that waits does not wait for itself
            while True:
                with self._state.lock:
                    running = [
                        t
                        for t in self._state.background
                        if isinstance(t, threading.Thread) and t is not me and t.is_alive()
                    ]
                if not running:
                    return None
                for thread in running:
                    thread.join()
        if isinstance(effect, WriteFile):
            _write_file(self._state, effect)
            return None
        raise _not_here(effect)  # ReadBody, CloseBody or TextEvent

    def _send(self, effect: HTTPRequest) -> HTTPResponse | NoAnswer:
        """Send one request and read its whole body; with effect.whole, within the timeout."""
        deadline = time.monotonic() + self._state.timeout
        try:
            resp = self._http.send(_request(self._http, effect), stream=True)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            return _no_answer(e)
        else:
            try:
                body = _read_by(resp, deadline) if effect.whole else resp.read()
            except httpx.RequestError:
                # The headers came, so bobr answered: a body that broke, stalled or cannot be decoded after
                # them is an empty body, never a gateway that is down, so the call is not sent a second time
                # (R5, R13), and the error keeps the answer's status and call id.
                body = b""
            finally:
                resp.close()
            return _response(resp, body)
        raise _unsendable(refused)

    def _background(self, gen: Generator[Effect, Any, Any]) -> None:
        """A background job's thread: run gen, drop its result and errors, then leave state.background."""
        try:
            with contextlib.suppress(Exception):
                self._run(gen)
        finally:
            with self._state.lock:
                self._state.background.discard(threading.current_thread())


class Stream:
    """A streamed call. Iterate it for the text events; result holds the Result after the end."""

    def __init__(self, client: Client, req: CallRequest) -> None:
        self._client = client
        self._gen = core_stream.stream(client._state, req)  # pyright: ignore[reportPrivateUsage]
        self._events = self._drive()
        self._response: httpx.Response | None = None
        self._chunks: Iterator[bytes] | None = None
        self._result: Result | None = None

    def __enter__(self) -> Stream:
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()

    def __iter__(self) -> Iterator[str]:
        return self._events  # one run: the first next sends the request, a second iteration gives nothing

    @property
    def result(self) -> Result:
        """The call's Result, once the text has ended."""
        if self._result is None:
            raise RuntimeError("the stream has not ended")
        return self._result

    def close(self) -> None:
        """Stop reading and close the response."""
        self._events.close()  # runs _drive's finally when it started
        self._close_response()
        self._gen.close()

    def _drive(self) -> Generator[str, None, None]:
        """Run the core generator: each TextEvent goes to the reader, every other effect is performed."""
        gen = self._gen
        try:
            effect = next(gen)
            while True:
                if isinstance(effect, TextEvent):
                    yield effect.text
                    effect = gen.send(None)
                    continue
                try:
                    answer = self._perform(effect)
                except Exception as e:
                    effect = gen.throw(e)
                else:
                    effect = gen.send(answer)
        except StopIteration as stop:
            self._result = stop.value
        finally:
            self._close_response()
            gen.close()

    def _perform(self, effect: Effect) -> Answer:
        """Perform the effects of the open body here, and every other one with the client."""
        if isinstance(effect, HTTPRequest) and effect.stream:
            return self._open(effect)
        if isinstance(effect, ReadBody):
            return self._read()
        if isinstance(effect, CloseBody):
            self._close_response()
            return None
        return self._client._perform(effect)  # pyright: ignore[reportPrivateUsage]

    def _open(self, effect: HTTPRequest) -> HTTPResponse | NoAnswer:
        """Send the request and keep its body open. The client's timeout bounds the wait for the headers."""
        http = self._client._http  # pyright: ignore[reportPrivateUsage]
        try:
            resp = http.send(_request(http, effect), stream=True)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            return _no_answer(e)
        else:
            _no_body_timeout(resp)  # before the first read: the body has no timeout (R6)
            self._close_response()
            self._response, self._chunks = resp, resp.iter_bytes()
            return _response(resp, b"")
        raise _unsendable(refused)

    def _read(self) -> bytes | NoAnswer:
        """The next bytes of the open body; b"" at its end."""
        if self._chunks is None:
            return b""
        try:
            for chunk in self._chunks:
                if chunk:
                    return chunk
        except httpx.RequestError as e:
            return _body_broke(e)
        return b""

    def _close_response(self) -> None:
        """Close the open response, if any."""
        resp, self._response, self._chunks = self._response, None, None
        if resp is not None:
            with contextlib.suppress(httpx.HTTPError):
                resp.close()


class Operation:
    """An operation with bound options: op.call(messages, ...), op.stream(messages, ...).

    A given option wins over a bound one.
    """

    def __init__(
        self,
        client: Client,
        operation: str,
        *,
        model: str | None = None,
        max_tokens: int | None = None,
        temperature: float | None = None,
        thinking: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        variant: str | None = None,
        run: str | None = None,
        traceparent: str | None = None,
        tracestate: str | None = None,
        cache: CacheOptions | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
        variables: Mapping[str, Any] | None = None,
        prompt: Prompt | None = None,
    ) -> None:
        self._client = client
        self._operation = operation
        self._options: dict[str, Any] = {
            "model": model,
            "max_tokens": max_tokens,
            "temperature": temperature,
            "thinking": thinking,
            "tenant": tenant,
            "entity": entity,
            "unit": unit,
            "session": session,
            "variant": variant,
            "run": run,
            "traceparent": traceparent,
            "tracestate": tracestate,
            "cache": cache,
            "pick": pick,
            "privacy": privacy,
            "variables": variables,
            "prompt": prompt,
        }

    def call(
        self,
        messages: Sequence[Message],
        *,
        model: str | None = None,
        max_tokens: int | None = None,
        temperature: float | None = None,
        thinking: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        variant: str | None = None,
        run: str | None = None,
        traceparent: str | None = None,
        tracestate: str | None = None,
        cache: CacheOptions | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
        variables: Mapping[str, Any] | None = None,
        prompt: Prompt | None = None,
    ) -> Result:
        """Call the operation with the bound options."""
        return self._client.call(
            self._operation,
            messages,
            **_bind(
                self._options,
                {
                    "model": model,
                    "max_tokens": max_tokens,
                    "temperature": temperature,
                    "thinking": thinking,
                    "tenant": tenant,
                    "entity": entity,
                    "unit": unit,
                    "session": session,
                    "variant": variant,
                    "run": run,
                    "traceparent": traceparent,
                    "tracestate": tracestate,
                    "cache": cache,
                    "pick": pick,
                    "privacy": privacy,
                    "variables": variables,
                    "prompt": prompt,
                },
            ),
        )

    def stream(
        self,
        messages: Sequence[Message],
        *,
        model: str | None = None,
        max_tokens: int | None = None,
        temperature: float | None = None,
        thinking: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        unit: str | None = None,
        session: str | None = None,
        variant: str | None = None,
        run: str | None = None,
        traceparent: str | None = None,
        tracestate: str | None = None,
        cache: CacheOptions | None = None,
        pick: str | None = None,
        privacy: PrivacyNeed | None = None,
        variables: Mapping[str, Any] | None = None,
        prompt: Prompt | None = None,
    ) -> Stream:
        """Stream the operation with the bound options."""
        return self._client.stream(
            self._operation,
            messages,
            **_bind(
                self._options,
                {
                    "model": model,
                    "max_tokens": max_tokens,
                    "temperature": temperature,
                    "thinking": thinking,
                    "tenant": tenant,
                    "entity": entity,
                    "unit": unit,
                    "session": session,
                    "variant": variant,
                    "run": run,
                    "traceparent": traceparent,
                    "tracestate": tracestate,
                    "cache": cache,
                    "pick": pick,
                    "privacy": privacy,
                    "variables": variables,
                    "prompt": prompt,
                },
            ),
        )
