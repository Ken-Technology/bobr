# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""httpx transports that send an OpenAI client's chat completions through bobr, and every other request as it came."""

from __future__ import annotations

from typing import TYPE_CHECKING

import httpx

if TYPE_CHECKING:
    from bobr._async_client import AsyncClient
    from bobr._client import Client


class BobrTransport(httpx.BaseTransport):
    """Sends chat completions through a Client, with its fallback, and passes every other request to inner."""

    def __init__(self, client: Client, inner: httpx.BaseTransport | None = None) -> None:
        self._client = client
        self._inner = inner

    def handle_request(self, request: httpx.Request) -> httpx.Response:
        """Answer one request."""
        raise NotImplementedError


class AsyncBobrTransport(httpx.AsyncBaseTransport):
    """Sends chat completions through an AsyncClient, with its fallback, and passes every other request to inner."""

    def __init__(self, client: AsyncClient, inner: httpx.AsyncBaseTransport | None = None) -> None:
        self._client = client
        self._inner = inner

    async def handle_async_request(self, request: httpx.Request) -> httpx.Response:
        """Answer one request."""
        raise NotImplementedError
