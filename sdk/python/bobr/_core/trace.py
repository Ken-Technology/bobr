# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The trace context of R15: a call or stream whose caller set no traceparent takes it, and tracestate, from the
OpenTelemetry span active when it starts.

opentelemetry is not a dependency of the SDK: it is imported once, lazily, and without it a call simply carries no
trace context.
"""

from __future__ import annotations

import dataclasses
import re
from typing import Any

from bobr._core import call

MAX_TRACESTATE = 512
"""The most bytes of a span's trace state that travel: the W3C limit."""

_PRINTABLE = re.compile(r"[\x20-\x7e]*")

_NOT_LOADED: Any = object()
_otel_trace: Any = _NOT_LOADED  # the opentelemetry.trace module once imported; None when it cannot be


def _otel() -> Any:
    """The opentelemetry.trace module, imported on the first use; None when it cannot be. Never retried."""
    global _otel_trace
    if _otel_trace is _NOT_LOADED:
        try:
            import opentelemetry.trace as otel_trace
        except Exception:  # not installed, or a broken install: the call goes on with no trace context
            otel_trace = None
        _otel_trace = otel_trace
    return _otel_trace


def active_context() -> tuple[str, str]:
    """The traceparent and tracestate of the active OpenTelemetry span, or ("", "") when opentelemetry
    cannot be imported, no span is active, or its context is not valid.

    The trace state comes along only when it is not empty, printable ASCII and at most 512 bytes; else it is "".
    Never raises.
    """
    otel = _otel()
    if otel is None:
        return "", ""
    try:
        sc = otel.get_current_span().get_span_context()
        trace_id, span_id, flags = int(sc.trace_id), int(sc.span_id), int(sc.trace_flags)
        if not (sc.is_valid and 0 < trace_id < 1 << 128 and 0 < span_id < 1 << 64):
            return "", ""
        state = sc.trace_state.to_header() if sc.trace_state is not None else ""
    except Exception:
        return "", ""
    if not (isinstance(state, str) and len(state) <= MAX_TRACESTATE and _PRINTABLE.fullmatch(state)):
        state = ""
    return f"00-{trace_id:032x}-{span_id:016x}-{flags & 0xFF:02x}", state


def with_trace(req: call.CallRequest) -> call.CallRequest:
    """The request every step of a call uses (R15). A caller's traceparent wins: req goes as given, with the
    caller's tracestate. Otherwise a copy with the active span's pair, or with none: a tracestate never goes
    without a traceparent."""
    if req.traceparent:
        return req
    traceparent, tracestate = active_context()
    return dataclasses.replace(req, traceparent=traceparent or None, tracestate=tracestate or None)
