# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The async client: it runs the same core generators with httpx.AsyncClient."""

# The sync client's private helpers are this client's too.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import asyncio
import contextlib
import os
from collections.abc import AsyncGenerator, AsyncIterator, Generator, Mapping, Sequence
from datetime import datetime
from typing import Any, TypeVar, cast

import httpx

from bobr import _prompts
from bobr._batch import AsyncBatch
from bobr._client import (
    _UNSENDABLE,
    _bind,
    _body_broke,
    _load_files,
    _messages,
    _no_answer,
    _no_body_timeout,
    _not_here,
    _request,
    _response,
    _unsendable,
    _write_file,
)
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
from bobr._prompts import AsyncPrompts, Prompt
from bobr._tenancy import AsyncPicks, AsyncTenantKeys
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


class AsyncClient:
    """An async bobr client (R1 to R14)."""

    url: str  # no trailing slash
    key: str
    tenant_keys: AsyncTenantKeys  # a tenant's own vendor keys: set, set_mode, list, revoke
    picks: AsyncPicks  # stored picks: set, list, delete
    prompts: AsyncPrompts  # get and preload prompts (P1 to P5)
    batch: AsyncBatch  # batch jobs (R19): submit, open, plan and get
    _state: State
    _http: httpx.AsyncClient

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
        transport: httpx.AsyncBaseTransport | None = None,
    ) -> None:
        self._state = new_state(url, key, vendor_keys, vendor_hosts, timeout, resolve_ttl, config_path)
        self.url = self._state.url
        self.key = self._state.key
        _load_files(self._state)
        _prompts.setup(self._state, cache_dir, prompt_ttl)  # P4: the disk copies, loaded once
        self.prompts = AsyncPrompts(self)
        self.tenant_keys = AsyncTenantKeys(self)
        self.picks = AsyncPicks(self)
        self.batch = AsyncBatch(self)
        # One timeout bounds connect, write, pool and each read, so it bounds the wait for the headers (R6).
        self._http = httpx.AsyncClient(transport=transport, timeout=httpx.Timeout(self._state.timeout))

    async def call(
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
        return await self._run(core.call(self._state, trace.with_trace(req)))  # R15: the active span, read here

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
    ) -> AsyncStream:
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
        return AsyncStream(self, trace.with_trace(req))  # R15: the span active when the stream is made

    async def resolve(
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
        return await self._run(gen)

    async def report(self, rows: list[CallRow]) -> ReportResult:
        """Post ledger rows of calls made elsewhere (R11)."""
        return await self._run(ledger.report(self._state, rows))

    async def flush(self) -> int:
        """Wait for background work, post the queued rows, and return how many are still queued (R11)."""
        return await self._run(core.flush(self._state))

    async def outcome(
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
            return await self._run(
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

    async def score(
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
            return await self._run(gen)
        except Exception as e:
            return ScoreResult(ok=False, error=feedback.not_stored("score", e))

    async def delete_score(self, score_id: str | None = None, *, external_id: str | None = None) -> ScoreResult:
        """Withdraw a score the app posted (R20), once, as Client.delete_score. Never raises."""
        try:
            return await self._run(feedback.delete_score(self._state, score_id, external_id=external_id))
        except Exception as e:
            return ScoreResult(ok=False, error=feedback.not_stored("score", e))

    def otlp_config(self) -> OtlpConfig:
        """The endpoint and header for the app's own OTLP exporter: <url>/otlp/v1/traces with this client's key."""
        return tracing.otlp_config(self)

    async def evaluate(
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
        return await self._run(gen)

    async def ocr(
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
        return await self._run(gen)

    async def check_budgets(
        self, operation: str, *, tenant: str | None = None, entity: str | None = None
    ) -> BudgetCheck:
        """How bobr's budgets would treat one call of operation now (R17), as bobr answers it.

        Sent once (R13). It never falls back, since a check needs bobr, and posts no queued rows.
        """
        return await self._run(budgets.check_budgets(self._state, operation, tenant=tenant, entity=entity))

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
    ) -> AsyncOperation:
        """An operation with these options bound."""
        return AsyncOperation(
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

    def http_client(self) -> httpx.AsyncClient:
        """An httpx.AsyncClient whose chat completions go through bobr, for the AsyncOpenAI client.

        Each call returns a new httpx.AsyncClient over this client's config cache, config file and ledger
        queue. The official client sets the timeout of each request: build it with max_retries=0 (R13).
        """
        from bobr.transport import AsyncBobrTransport  # here: the transport imports the sync client

        return httpx.AsyncClient(transport=AsyncBobrTransport(self))

    async def close(self) -> None:
        """Wait for the background jobs, then close the HTTP connections."""
        await self._perform(WaitBackground())
        await self._http.aclose()

    async def __aenter__(self) -> AsyncClient:
        return self

    async def __aexit__(self, *exc: object) -> None:
        await self.close()

    def __repr__(self) -> str:
        return f"AsyncClient(url={self.url!r})"  # never the key, a vendor key or a header

    async def _run(self, gen: Generator[Effect, Any, T]) -> T:
        """Run a core generator to its end, performing each effect it yields."""
        try:
            effect = next(gen)
            while True:
                try:
                    answer = await self._perform(effect)
                except Exception as e:
                    # The effect failed: the generator sees the error where it yielded, and may handle it.
                    effect = gen.throw(e)
                else:
                    effect = gen.send(answer)
        except StopIteration as stop:
            return stop.value
        finally:
            gen.close()

    async def _perform(self, effect: Effect) -> Answer:
        """Perform one effect and return its answer."""
        if isinstance(effect, HTTPRequest):
            if effect.stream:
                raise _not_here(effect)
            return await self._send(effect)
        if isinstance(effect, Spawn):
            task = asyncio.get_running_loop().create_task(self._background(effect.gen))
            with self._state.lock:  # the set keeps the task alive until it ends
                self._state.background.add(task)
            task.add_done_callback(self._forget)
            return None
        if isinstance(effect, WaitBackground):
            me = asyncio.current_task()  # a background job that waits does not wait for itself
            while True:
                running: list[asyncio.Task[Any]] = []
                with self._state.lock:
                    for t in self._state.background:
                        if isinstance(t, asyncio.Task) and t is not me and not t.done():
                            running.append(cast("asyncio.Task[Any]", t))
                if not running:
                    return None
                await asyncio.wait(running)
        if isinstance(effect, WriteFile):
            await asyncio.to_thread(_write_file, self._state, effect)
            return None
        raise _not_here(effect)  # ReadBody, CloseBody or TextEvent

    async def _send(self, effect: HTTPRequest) -> HTTPResponse | NoAnswer:
        """Send one request and read its whole body; with effect.whole, within the timeout."""
        loop = asyncio.get_running_loop()
        deadline = loop.time() + self._state.timeout
        try:
            resp = await self._http.send(_request(self._http, effect), stream=True)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            return _no_answer(e)
        else:
            try:
                if effect.whole:
                    body = await asyncio.wait_for(resp.aread(), deadline - loop.time())
                else:
                    body = await resp.aread()
            except (httpx.RequestError, asyncio.TimeoutError):
                # The headers came, so bobr answered: a body that broke, stalled or cannot be decoded after
                # them is an empty body, never a gateway that is down, so the call is not sent a second time
                # (R5, R13), and the error keeps the answer's status and call id.
                body = b""
            finally:
                await resp.aclose()
            return _response(resp, body)
        raise _unsendable(refused)

    async def _background(self, gen: Generator[Effect, Any, Any]) -> None:
        """A background job's task: run gen and drop its result and errors."""
        with contextlib.suppress(Exception):
            await self._run(gen)

    def _forget(self, task: asyncio.Task[None]) -> None:
        """A background task's done callback: it leaves state.background."""
        with self._state.lock:
            self._state.background.discard(task)


class AsyncStream:
    """A streamed call. Iterate it with async for, for the text events; result holds the Result after the end."""

    def __init__(self, client: AsyncClient, req: CallRequest) -> None:
        self._client = client
        self._gen = core_stream.stream(client._state, req)  # nothing is sent until the first anext
        self._events = self._drive()
        self._response: httpx.Response | None = None
        self._chunks: AsyncIterator[bytes] | None = None
        self._result: Result | None = None

    async def __aenter__(self) -> AsyncStream:
        return self

    async def __aexit__(self, *exc: object) -> None:
        await self.aclose()

    def __aiter__(self) -> AsyncIterator[str]:
        return self._events

    @property
    def result(self) -> Result:
        """The call's Result, once the text has ended."""
        if self._result is None:
            raise RuntimeError("the stream has not ended")
        return self._result

    async def aclose(self) -> None:
        """Stop reading and close the response."""
        await self._events.aclose()  # runs _drive's finally when it started
        await self._close_response()
        self._gen.close()

    async def _drive(self) -> AsyncGenerator[str, None]:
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
                    answer = await self._perform(effect)
                except Exception as e:
                    effect = gen.throw(e)
                else:
                    effect = gen.send(answer)
        except StopIteration as stop:
            self._result = stop.value
        finally:
            await self._close_response()
            gen.close()

    async def _perform(self, effect: Effect) -> Answer:
        """Perform the effects of the open body here, and every other one with the client."""
        if isinstance(effect, HTTPRequest) and effect.stream:
            return await self._open(effect)
        if isinstance(effect, ReadBody):
            return await self._read()
        if isinstance(effect, CloseBody):
            await self._close_response()
            return None
        return await self._client._perform(effect)

    async def _open(self, effect: HTTPRequest) -> HTTPResponse | NoAnswer:
        """Send the request and keep its body open. The client's timeout bounds the wait for the headers."""
        http = self._client._http
        try:
            resp = await http.send(_request(http, effect), stream=True)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            return _no_answer(e)
        else:
            _no_body_timeout(resp)  # before the first read: the body has no timeout (R6)
            await self._close_response()
            self._response, self._chunks = resp, resp.aiter_bytes()
            return _response(resp, b"")
        raise _unsendable(refused)

    async def _read(self) -> bytes | NoAnswer:
        """The next bytes of the open body; b"" at its end."""
        if self._chunks is None:
            return b""
        try:
            async for chunk in self._chunks:
                if chunk:
                    return chunk
        except httpx.RequestError as e:
            return _body_broke(e)
        return b""

    async def _close_response(self) -> None:
        """Close the open response, if any."""
        resp, self._response, self._chunks = self._response, None, None
        if resp is not None:
            with contextlib.suppress(httpx.HTTPError):
                await resp.aclose()


class AsyncOperation:
    """An operation with bound options: await op.call(messages, ...), op.stream(messages, ...).

    A given option wins over a bound one.
    """

    def __init__(
        self,
        client: AsyncClient,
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

    async def call(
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
        return await self._client.call(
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
    ) -> AsyncStream:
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
