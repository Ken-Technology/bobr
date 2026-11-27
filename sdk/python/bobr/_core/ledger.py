# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Report, the ledger queue and flush (R11), and the queue file's content (R12)."""

from __future__ import annotations

import json
import math
import re
from collections.abc import Generator, Sequence
from datetime import datetime, timezone
from typing import Any, cast

from bobr._core import call, ids
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, Spawn, WriteFile
from bobr._core.state import State
from bobr._types import CallRow, ReportResult, Resolved, Usage

MAX_QUEUE = 1000
"""The most rows the queue holds; a row past that drops the oldest (R11)."""

BATCH_SIZE = 100
"""The most rows one post of the queue sends (R11)."""

USAGE_COUNTS = (
    "input_tokens",
    "cache_read_tokens",
    "cache_write_tokens",
    "cache_write_long_tokens",
    "reasoning_tokens",
    "output_tokens",
)
"""The six token counts a direct call's row carries (R10, R11)."""

_TRACEPARENT = re.compile(r"00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}")
_BAD_ROW = re.compile(r"calls\[([0-9]+)\]:")


def _trace_ids(traceparent: str | None) -> tuple[str, str] | None:
    """The trace id and span id of a valid version 00 traceparent, else None (R11)."""
    m = _TRACEPARENT.fullmatch(traceparent or "")
    if m and m[1] != "0" * 32 and m[2] != "0" * 16:
        return m[1], m[2]
    return None


def trace_id(traceparent: str | None, call_id: str) -> str:
    """R11: the trace id of a valid traceparent, else the call id without dashes."""
    ids = _trace_ids(traceparent)
    return ids[0] if ids else call_id.replace("-", "")


def parent_span_id(traceparent: str | None) -> str:
    """The span id of a valid version 00 traceparent, else "" (R11)."""
    ids = _trace_ids(traceparent)
    return ids[1] if ids else ""


def error_kind(status: int, code: str) -> str:
    """R11: the error_kind of a failed direct call."""
    if status == 429:
        return "rate_limit"
    if status in (401, 403):
        return "auth"
    if status == 404:
        return "unavailable"
    if status == 400 and code == "context_length_exceeded":
        return "context_length"
    if 400 <= status < 500:
        return "bad_request"
    return "server_error"  # a 5xx, or 0: no answer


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
    ok = status == 200
    model_name = _str(resolved.get("model_name"))
    row = CallRow(
        id=call_id,
        call_id=call_id,
        attempt=1,
        started_at=_rfc3339(started_at_ms),
        operation=req.operation,
        group=_str(resolved.get("group")),
        variant=_str(resolved.get("variant")),
        type="chat",
        model=model_name,
        model_version=_whole(resolved.get("model_version")),
        vendor=vendor,
        vendor_model=vendor_model or model_name,
        status="ok" if ok else "error",
        # The usage and the cost of a failed call are nothing, whatever was passed in (R11).
        usage=cast(Usage, {k: max(0, _whole(usage.get(k))) if ok else 0 for k in USAGE_COUNTS}),
        cost_usd=cost_usd if ok and math.isfinite(cost_usd) else 0.0,
        cost_source=cost_source if ok and math.isfinite(cost_usd) else "none",
        latency_ms=max(0, latency_ms),
        cache_status="off",
        tenant=req.tenant or "",
        entity=req.entity or "",
        unit_key=req.unit or "",
        config_hash=_str(resolved.get("config_hash")),
        external_id=call_id,
        trusted=False,
        source="ingest",
        trace_id=trace_id(req.traceparent, call_id),
    )
    if ok:
        row["finish_reason"] = finish_reason
    else:
        row["error_kind"] = error_kind(status, error_code)
        row["http_status"] = status
    if req.run:
        row["run"] = req.run
    if req.variant:
        row["variant_forced"] = True
    parent = parent_span_id(req.traceparent)
    if parent:
        row["parent_span_id"] = parent
    if req.session:
        row["session_id"] = req.session
    return row


def enqueue(state: State, row: CallRow) -> Generator[Effect, Any, None]:
    """R11: queue a row, and with a config path write the queue file before it returns (R12)."""
    with state.lock:
        state.queue.append(row)
        if len(state.queue) > MAX_QUEUE:
            del state.queue[: len(state.queue) - MAX_QUEUE]  # the oldest go
        snapshot = list(state.queue) if state.config_path else []
        seq = _next_seq(state)
    yield from _save(state, snapshot, seq)


def post_after_success(state: State) -> Generator[Effect, Any, None]:
    """Spawn R11's post of the queue unless it is empty or a post is in flight."""
    with state.lock:
        if not state.queue or state.posting:
            return
        state.posting = True
    try:
        yield Spawn(_post_in_background(state))
    except BaseException as e:
        # The post may not have started, so it may never clear the flag: clear it here, or no later
        # success would post again.
        with state.lock:
            state.posting = False
        if not isinstance(e, Exception):
            raise


def _post_in_background(state: State) -> Generator[Effect, Any, None]:
    """The spawned post: post the queue, then clear the in-flight flag post_after_success set."""
    try:
        yield from post_queue(state)
    finally:
        with state.lock:
            state.posting = False


def post_queue(state: State) -> Generator[Effect, Any, None]:
    """R11's posting of the queue, oldest first. Never raises."""
    try:
        while True:
            with state.lock:
                batch = state.queue[:BATCH_SIZE]
            if not batch:
                return
            request = HTTPRequest("POST", f"{state.url}/v1/ledger/calls", _headers(state), _calls_body(batch))
            try:
                answer = yield request
            except Exception:  # the loop could not send it: as no answer
                return
            done = _rows_done(answer, batch)
            if not done:
                return  # a 5xx, a 429, another status or no answer: the rest stay queued
            # Rows past the limit may have dropped some of the batch meanwhile, and a flush may have posted
            # them too, so the rows leave by identity.
            gone = {id(r) for r in done}
            with state.lock:
                before = len(state.queue)
                state.queue[:] = [r for r in state.queue if id(r) not in gone]
                changed = len(state.queue) != before
                snapshot = list(state.queue)
                seq = _next_seq(state)
            if changed:
                yield from _save(state, snapshot, seq)
    except Exception:  # a call never fails for its bookkeeping (R11)
        return


def flush(state: State) -> Generator[Effect, Any, int]:
    """Post the queue, and return how many rows are still queued."""
    # Even with a post in flight: rows leave by identity, and bobr stores a row sent twice once.
    yield from post_queue(state)
    with state.lock:
        return len(state.queue)


def report(state: State, rows: list[CallRow]) -> Generator[Effect, Any, ReportResult]:
    """R11: post rows to /v1/ledger/calls."""
    for row in rows:  # in place, so the caller sending a row again stores it once
        row_id = row.get("id") or ids.uuid7()
        row["id"] = row_id
        if not row.get("call_id"):
            row["call_id"] = row_id
        if not row.get("external_id"):
            row["external_id"] = row_id
    answer = yield HTTPRequest("POST", f"{state.url}/v1/ledger/calls", _headers(state), _calls_body(rows))
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)  # R4's error; with no answer gateway_unreachable, or timeout (R6)
    out = _obj(_json(answer.body))
    return ReportResult(inserted=_whole(out.get("inserted")), skipped=_whole(out.get("skipped")))


def queue_path(config_path: str) -> str:
    """The queue file of a config path (R12)."""
    return config_path + ".queue"


def queue_bytes(rows: Sequence[CallRow]) -> bytes:
    """R12's queue file content."""
    return json.dumps(list(rows), separators=(",", ":")).encode()


def rows_from_bytes(data: bytes | None) -> list[CallRow]:
    """R12's queue file read back; [] for a missing or invalid file."""
    try:
        if data is None:
            return []
        value: object = json.loads(data, parse_constant=_no_constant)
        if not isinstance(value, list):
            return []
        rows = [cast(CallRow, r) for r in cast(list[object], value) if isinstance(r, dict)]
        return rows[-MAX_QUEUE:]  # the newest
    except Exception:  # never raises: an invalid file is ignored (R12)
        return []


def _next_seq(state: State) -> int:
    """The seq of a queue snapshot taken now. Call it under state.lock, with the snapshot."""
    state.file_seq += 1
    return state.file_seq


def _save(state: State, snapshot: list[CallRow], seq: int) -> Generator[Effect, Any, None]:
    """With a config path, write the queue file (R12): the snapshot seq, unless a later one is already on disk.
    A failed write is ignored."""
    if not state.config_path:
        return
    try:
        yield WriteFile(queue_path(state.config_path), queue_bytes(snapshot), seq)
    except Exception:
        return


def _rows_done(answer: object, batch: list[CallRow]) -> list[CallRow]:
    """The rows of batch one post's answer takes out of the queue: [] to stop the posting.

    A 200 takes the batch. A 400 takes the row its message "calls[N]: ..." names, else the whole batch:
    sending them again cannot succeed. Anything else takes nothing.
    """
    if not isinstance(answer, HTTPResponse):
        return []
    if answer.status == 200:
        return batch
    if answer.status != 400:
        return []
    message = _obj(_obj(_json(answer.body)).get("error")).get("message")
    m = _BAD_ROW.match(message) if isinstance(message, str) else None
    n = int(m[1]) if m and len(m[1]) < 10 else -1
    return [batch[n]] if 0 <= n < len(batch) else batch


def _headers(state: State) -> dict[str, str]:
    return {
        "Authorization": f"Bearer {state.key}",
        "Content-Type": "application/json",
        "Accept": "application/json",
    }


def _calls_body(rows: Sequence[CallRow]) -> bytes:
    return json.dumps({"calls": list(rows)}, separators=(",", ":")).encode()


def _rfc3339(ms: int) -> str:
    """Unix milliseconds as RFC 3339 in UTC with milliseconds: 2026-11-24T10:00:00.123Z."""
    at = datetime.fromtimestamp(ms // 1000, tz=timezone.utc)
    return f"{at:%Y-%m-%dT%H:%M:%S}.{ms % 1000:03d}Z"


def _str(value: object) -> str:
    return value if isinstance(value, str) else ""


def _whole(value: object) -> int:
    """value when it is a whole number, else 0."""
    if isinstance(value, bool):
        return 0
    if isinstance(value, int):
        return value
    if isinstance(value, float) and value.is_integer():
        return int(value)
    return 0


def _obj(value: object) -> dict[str, Any]:
    return cast(dict[str, Any], value) if isinstance(value, dict) else {}


def _json(body: bytes) -> object:
    try:
        return json.loads(body)
    except (ValueError, RecursionError):
        return None


def _no_constant(name: str) -> object:
    """json's hook for NaN and Infinity, which are not JSON: the file is invalid."""
    raise ValueError(f"{name} is not JSON")
