# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The async client: it runs the same core generators with httpx.AsyncClient."""

# The sync client's private helpers are this client's too.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import asyncio
import contextlib
from collections.abc import AsyncIterator, Generator, Mapping, Sequence
from typing import Any, TypeVar, cast

import httpx

from bobr import _configfile
from bobr._client import (
    _UNSENDABLE,
    _bind,
    _load_files,
    _messages,
    _no_answer,
    _not_here,
    _request,
    _response,
    _unsendable,
)
from bobr._core import call as core
from bobr._core import ledger, resolve
from bobr._core.call import CallRequest
from bobr._core.effects import Answer, Effect, HTTPRequest, HTTPResponse, NoAnswer, Spawn, WaitBackground, WriteFile
from bobr._core.state import State, new_state
from bobr._types import CallRow, Message, ReportResult, Resolved, Result

T = TypeVar("T")


class AsyncClient:
    """An async bobr client (R1 to R14)."""

    url: str  # no trailing slash
    key: str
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
        *,
        transport: httpx.AsyncBaseTransport | None = None,
    ) -> None:
        self._state = new_state(url, key, vendor_keys, vendor_hosts, timeout, resolve_ttl, config_path)
        self.url = self._state.url
        self.key = self._state.key
        _load_files(self._state)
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
            session=session,
            variant=variant,
            run=run,
            traceparent=traceparent,
        )
        return await self._run(core.call(self._state, req))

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
    ) -> AsyncStream:
        """Stream a call (R3): iterate the Stream for its text."""
        raise NotImplementedError

    async def resolve(
        self,
        operation: str,
        *,
        model: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        variant: str | None = None,
    ) -> Resolved:
        """The config a call of operation runs with while the gateway is down (R7)."""
        gen = resolve.resolve(self._state, operation, model=model, tenant=tenant, entity=entity, variant=variant)
        return await self._run(gen)

    async def report(self, rows: list[CallRow]) -> ReportResult:
        """Post ledger rows of calls made elsewhere (R11)."""
        return await self._run(ledger.report(self._state, rows))

    async def flush(self) -> int:
        """Wait for background work, post the queued rows, and return how many are still queued (R11)."""
        return await self._run(core.flush(self._state))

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
        )

    def http_client(self) -> httpx.AsyncClient:
        """An httpx.AsyncClient whose chat completions go through bobr, for the OpenAI client."""
        raise NotImplementedError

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
            await asyncio.to_thread(_configfile.write, effect.path, effect.data)
            return None
        raise _not_here(effect)  # ReadBody, CloseBody or TextEvent

    async def _send(self, effect: HTTPRequest) -> HTTPResponse | NoAnswer:
        """Send one request and read its whole body."""
        try:
            resp = await self._http.send(_request(self._http, effect), stream=True)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            return _no_answer(e)
        else:
            try:
                body = await resp.aread()
            except httpx.RequestError:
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
        raise NotImplementedError

    async def __aenter__(self) -> AsyncStream:
        raise NotImplementedError

    async def __aexit__(self, *exc: object) -> None:
        raise NotImplementedError

    def __aiter__(self) -> AsyncIterator[str]:
        raise NotImplementedError

    @property
    def result(self) -> Result:
        """The call's Result, once the text has ended."""
        raise NotImplementedError

    async def aclose(self) -> None:
        """Stop reading and close the response."""
        raise NotImplementedError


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
                },
            ),
        )
