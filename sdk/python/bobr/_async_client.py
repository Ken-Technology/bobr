# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The async client: it runs the same core generators with httpx.AsyncClient."""

from __future__ import annotations

from collections.abc import AsyncIterator, Generator, Mapping, Sequence
from typing import Any, TypeVar

import httpx

from bobr._core.call import CallRequest
from bobr._core.effects import Answer, Effect
from bobr._core.state import State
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
        raise NotImplementedError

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
        raise NotImplementedError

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
        raise NotImplementedError

    async def report(self, rows: list[CallRow]) -> ReportResult:
        """Post ledger rows of calls made elsewhere (R11)."""
        raise NotImplementedError

    async def flush(self) -> int:
        """Wait for background work, post the queued rows, and return how many are still queued (R11)."""
        raise NotImplementedError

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
        raise NotImplementedError

    def http_client(self) -> httpx.AsyncClient:
        """An httpx.AsyncClient whose chat completions go through bobr, for the OpenAI client."""
        raise NotImplementedError

    async def close(self) -> None:
        """Close the HTTP connections."""
        raise NotImplementedError

    async def __aenter__(self) -> AsyncClient:
        raise NotImplementedError

    async def __aexit__(self, *exc: object) -> None:
        raise NotImplementedError

    def __repr__(self) -> str:
        raise NotImplementedError

    async def _run(self, gen: Generator[Effect, Any, T]) -> T:
        """Run a core generator to its end, performing each effect it yields."""
        raise NotImplementedError

    async def _perform(self, effect: Effect) -> Answer:
        """Perform one effect and return its answer."""
        raise NotImplementedError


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
        raise NotImplementedError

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
        raise NotImplementedError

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
        raise NotImplementedError
