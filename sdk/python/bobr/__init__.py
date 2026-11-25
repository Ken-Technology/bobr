# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The Python SDK for bobr, a self-hosted control plane for AI calls."""

from __future__ import annotations

from bobr._async_client import AsyncClient, AsyncOperation, AsyncStream
from bobr._client import Client, Operation, Stream
from bobr._core.call import scope_headers as _scope_headers
from bobr._errors import (
    APIError,
    AuthError,
    BadResponse,
    Error,
    GatewayUnreachable,
    InvalidRequest,
    RateLimited,
    StreamError,
    Timeout,
    UpstreamError,
    VendorError,
)
from bobr._types import (
    CallRow,
    LedgerWriteResult,
    Message,
    ModelSpec,
    Price,
    ReportResult,
    Resolved,
    Result,
    RouteVendor,
    Settings,
    Tier,
    Usage,
    VendorEndpoint,
)

__version__ = "0.0.0"

__all__ = [
    "Client",
    "Stream",
    "Operation",
    "AsyncClient",
    "AsyncStream",
    "AsyncOperation",
    "Result",
    "ReportResult",
    "Message",
    "Usage",
    "Price",
    "VendorEndpoint",
    "RouteVendor",
    "Tier",
    "ModelSpec",
    "Settings",
    "Resolved",
    "CallRow",
    "LedgerWriteResult",
    "Error",
    "GatewayUnreachable",
    "VendorError",
    "Timeout",
    "StreamError",
    "BadResponse",
    "APIError",
    "AuthError",
    "RateLimited",
    "InvalidRequest",
    "UpstreamError",
    "headers",
]


def headers(
    operation: str,
    *,
    tenant: str | None = None,
    entity: str | None = None,
    unit: str | None = None,
    session: str | None = None,
    variant: str | None = None,
    run: str | None = None,
    traceparent: str | None = None,
) -> dict[str, str]:
    """R2's X-Bobr-* and traceparent headers as a dict, for a request sent another way.

    X-Bobr-Operation first, then each of the others that is set (None and "" are not). The native client
    sends the same headers: both come from the core's scope_headers.
    """
    return _scope_headers(
        operation,
        tenant=tenant,
        entity=entity,
        unit=unit,
        session=session,
        variant=variant,
        run=run,
        traceparent=traceparent,
    )
