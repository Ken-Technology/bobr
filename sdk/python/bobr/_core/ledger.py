# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Report, the ledger queue and flush (R11), and the queue file's content (R12)."""

from __future__ import annotations

from collections.abc import Generator, Sequence
from typing import Any

from bobr._core import call
from bobr._core.effects import Effect
from bobr._core.state import State
from bobr._types import CallRow, ReportResult, Resolved, Usage

MAX_QUEUE = 1000
"""The most rows the queue holds; a row past that drops the oldest (R11)."""

BATCH_SIZE = 100
"""The most rows one post of the queue sends (R11)."""


def trace_id(traceparent: str | None, call_id: str) -> str:
    """R11: the trace id of a valid traceparent, else the call id without dashes."""
    raise NotImplementedError


def error_kind(status: int, code: str) -> str:
    """R11: the error_kind of a failed direct call."""
    raise NotImplementedError


def direct_row(
    req: call.CallRequest,
    resolved: Resolved,
    *,
    call_id: str,
    started_at_ms: int,
    latency_ms: int,
    vendor: str,
    vendor_model: str,
    status: int,
    finish_reason: str,
    usage: Usage,
    cost_usd: float,
    cost_source: str,
    error_code: str,
) -> CallRow:
    """R11's row of a direct call. status 200 is ok, 0 no answer."""
    return CallRow()


def enqueue(state: State, row: CallRow) -> Generator[Effect, Any, None]:
    """R11: queue a row, and with a config path write the queue file before it returns (R12)."""
    return
    yield


def post_after_success(state: State) -> Generator[Effect, Any, None]:
    """Spawn R11's post of the queue unless it is empty or a post is in flight."""
    return
    yield


def post_queue(state: State) -> Generator[Effect, Any, None]:
    """R11's posting of the queue, oldest first. Never raises."""
    return
    yield


def flush(state: State) -> Generator[Effect, Any, int]:
    """Post the queue, and return how many rows are still queued."""
    with state.lock:
        return len(state.queue)
    yield


def report(state: State, rows: list[CallRow]) -> Generator[Effect, Any, ReportResult]:
    """R11: post rows to /v1/ledger/calls."""
    raise NotImplementedError


def queue_path(config_path: str) -> str:
    """The queue file of a config path (R12)."""
    return config_path + ".queue"


def queue_bytes(rows: Sequence[CallRow]) -> bytes:
    """R12's queue file content."""
    raise NotImplementedError


def rows_from_bytes(data: bytes | None) -> list[CallRow]:
    """R12's queue file read back; [] for a missing or invalid file."""
    return []
