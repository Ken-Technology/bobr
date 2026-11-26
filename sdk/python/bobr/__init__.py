# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The Python SDK for bobr, a self-hosted control plane for AI calls."""

from __future__ import annotations

from bobr._async_client import AsyncClient, AsyncOperation, AsyncStream
from bobr._batch import AsyncBatch, AsyncBatchJobHandle, Batch, BatchJobHandle
from bobr._client import Client, Operation, Stream
from bobr._core.call import scope_headers as _scope_headers
from bobr._core.trace import active_context as _active_context
from bobr._core.tracing import (
    OtlpConfig,
    SpanType,
    TraceHandle,
    observe,
    otlp_config,
    retrieval,
    span,
    tool,
    trace,
)
from bobr._core.tracing import current_session as _current_session
from bobr._errors import (
    FINAL_CODES,
    PICK_NOT_ALLOWED,
    PRIVACY_UNMET,
    TENANT_KEY_REJECTED,
    TENANT_KEY_REQUIRED,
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
from bobr._prompts import AsyncPrompts, Prompt, Prompts
from bobr._types import (
    BatchAdded,
    BatchJob,
    BatchRow,
    BatchRowResult,
    BudgetCheck,
    BudgetCheckBucket,
    BudgetMark,
    CacheOptions,
    CacheResult,
    CallRow,
    EvalAnswer,
    EvalResult,
    EvalVerdict,
    LedgerWriteResult,
    Message,
    ModelSpec,
    OcrPage,
    OcrResult,
    OutcomeResult,
    Pick,
    Price,
    PrivacyNeed,
    PromptMessage,
    PromptVariable,
    ReportResult,
    Resolved,
    ResolvedPrompt,
    Result,
    RouteVendor,
    Score,
    ScoreResult,
    Settings,
    TenantKey,
    Tier,
    Usage,
    VendorEndpoint,
)

__version__ = "0.1.0"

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
    "CacheOptions",
    "CacheResult",
    "BudgetMark",
    "BudgetCheck",
    "BudgetCheckBucket",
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
    "PrivacyNeed",
    "TenantKey",
    "Pick",
    "PRIVACY_UNMET",
    "PICK_NOT_ALLOWED",
    "TENANT_KEY_REQUIRED",
    "TENANT_KEY_REJECTED",
    "FINAL_CODES",
    "Prompt",
    "Prompts",
    "AsyncPrompts",
    "ResolvedPrompt",
    "PromptMessage",
    "PromptVariable",
    "Batch",
    "AsyncBatch",
    "BatchJobHandle",
    "AsyncBatchJobHandle",
    "BatchAdded",
    "BatchRow",
    "BatchJob",
    "BatchRowResult",
    "EvalAnswer",
    "EvalVerdict",
    "EvalResult",
    "OcrPage",
    "OcrResult",
    "OutcomeResult",
    "ScoreResult",
    "Score",
    "trace",
    "span",
    "tool",
    "retrieval",
    "observe",
    "otlp_config",
    "OtlpConfig",
    "TraceHandle",
    "SpanType",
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
    tracestate: str | None = None,
    cache: CacheOptions | None = None,
    pick: str | None = None,
    privacy: PrivacyNeed | None = None,
    prompt: Prompt | None = None,
) -> dict[str, str]:
    """R2's X-Bobr-* and traceparent headers as a dict, for a request sent another way.

    X-Bobr-Operation first, then each of the others that is set (None and "" are not), and
    X-Bobr-Cache-Control when cache sets a directive. The native client sends the same headers: both come from
    the core's scope_headers. Raises ValueError for a cache max_age_seconds that is not a whole number from 0
    to 31536000, and for a bad privacy region (a bobr.Error with code invalid). With prompt, a fetched prompt that
    is not a fallback, it adds X-Bobr-Prompt: <name>@<version> (P7).

    With no traceparent, traceparent and tracestate come from the active OpenTelemetry span, as a call takes them
    (R15); a tracestate never goes without a traceparent. With no session, the session of the nearest enclosing
    trace() that set one (R21).
    """
    if not traceparent:
        traceparent, tracestate = _active_context()
    return _scope_headers(
        operation,
        tenant=tenant,
        entity=entity,
        unit=unit,
        session=session or _current_session() or None,
        variant=variant,
        run=run,
        traceparent=traceparent,
        tracestate=tracestate,
        cache=cache,
        pick=pick,
        privacy=privacy,
        prompt=prompt,
    )
