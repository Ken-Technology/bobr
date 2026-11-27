# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Batch jobs (R19): the core generators of bobr's job routes, the pages of an add, and the delays of a wait.

A job has no fallback: it needs bobr to track its vendor batches, so when bobr is down (R5) every generator raises
gateway_unreachable with status 0, sends nothing to a vendor and queues no ledger row. Each request is sent once
(R13). Jobs and results are bobr's JSON as sent: a state or lane the SDK does not know stays a string (R14).
"""

from __future__ import annotations

import contextlib
import json
import math
from collections.abc import Callable, Generator, Sequence
from typing import Any, cast
from urllib.parse import quote, urlencode

from bobr._core import call
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import BadResponse, GatewayUnreachable, InvalidOption
from bobr._types import BatchAdded, BatchJob, BatchRow, BatchRowResult

MAX_PAGE_ROWS = 10_000
"""The most rows one add request holds, and the default page_rows."""

MAX_PAGE_BYTES = 32 * 1024 * 1024 - 64
"""The most JSON bytes of an add request's rows: bobr's 32 MiB body limit, less the envelope."""

MAX_RESULTS = 1_000
"""The most results one page holds, and the default limit."""

ENDED = ("completed", "canceled")
"""The job states wait() stops at."""


def encode(value: Any) -> bytes:
    """value as a JSON body, encoded as the SDK's other bodies are."""
    return json.dumps(value, separators=(",", ":")).encode()


def pages(rows: Sequence[BatchRow], page_rows: int, encode: Callable[[Any], bytes]) -> list[list[BatchRow]]:
    """rows cut in order into pages of at most page_rows rows and MAX_PAGE_BYTES bytes.

    A row counts its encoded length plus one for the comma, and a new page starts before a row that would pass
    either limit. A row bigger than a page goes alone, and bobr's answer decides. Raises InvalidOption (a ValueError)
    when page_rows is not from 1 to 10,000.
    """
    if not 1 <= page_rows <= MAX_PAGE_ROWS:
        raise InvalidOption("invalid", f"page_rows must be from 1 to {MAX_PAGE_ROWS}")
    out: list[list[BatchRow]] = []
    page: list[BatchRow] = []
    size = 0
    for row in rows:
        n = len(encode(row)) + 1
        if page and (len(page) >= page_rows or size + n > MAX_PAGE_BYTES):
            out.append(page)
            page, size = [], 0
        page.append(row)
        size += n
    if page:
        out.append(page)
    return out


def next_delay(previous: float | None, first: float, maximum: float) -> float:
    """The seconds wait() sleeps before its next read: first, then twice the previous delay, never above maximum.

    Raises InvalidOption (a ValueError) when first or maximum is not a finite number above 0, so a wait always
    backs off.
    """
    if not (0 < first < math.inf and 0 < maximum < math.inf):  # NaN fails too
        raise InvalidOption("invalid", "first_delay and max_delay must be finite numbers of seconds above 0")
    return min(first if previous is None else previous * 2, maximum)


def check_limit(limit: int) -> None:
    """Raise InvalidOption (a ValueError) when a results page limit is not from 1 to 1,000."""
    if not 1 <= limit <= MAX_RESULTS:
        raise InvalidOption("invalid", f"limit must be from 1 to {MAX_RESULTS}")


def spec(operation: str, **fields: Any) -> dict[str, Any]:
    """A job spec on the wire: operation, then each field that is not None, in snake_case as given.

    Raises InvalidOption (a ValueError) when lanes is a string: it is a list of lane names, and a string would go
    out as its letters.
    """
    if isinstance(fields.get("lanes"), str):
        raise InvalidOption("invalid", "lanes is a list of lane names, such as ['sync', 'flex']")
    out: dict[str, Any] = {"operation": operation}
    for name, value in fields.items():
        if value is not None:
            out[name] = list(value) if name == "lanes" else value
    return out


def _path(job_id: str, action: str = "") -> str:
    """A job's route: the id is one path segment."""
    return f"/v1/batch/jobs/{quote(job_id, safe='')}" + (f"/{action}" if action else "")


def _request(
    state: State,
    method: str,
    path: str,
    body: dict[str, Any] | None = None,
    query: Sequence[tuple[str, str]] = (),
    *,
    job: bool = False,
) -> Generator[Effect, Any, dict[str, Any]]:
    """One request to a job route with the bobr key, sent once (R13); returns bobr's JSON object.

    No answer, or an answer R5 counts as the gateway down, raises gateway_unreachable with status 0: there is no
    fallback. A timeout raises timeout (R6). Any status but 200 and 201 raises R4's error, and a success that is
    not a JSON object, or with job not a batch job (a non-empty string id and a string state), raises bad_response
    with the answer's status and call id.
    """
    headers = {"Authorization": f"Bearer {state.key}", "Accept": "application/json"}
    if body is not None:
        headers["Content-Type"] = "application/json"
    url = state.url + path + (f"?{urlencode(query)}" if query else "")
    answer: object = yield HTTPRequest(method, url, headers, encode(body) if body is not None else None)
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if call.gateway_down(answer):
        why = answer.detail if isinstance(answer, NoAnswer) else f"answered {answer.status} with no X-Bobr-Call-Id"
        raise GatewayUnreachable("gateway_unreachable", f"bobr at {state.url} is down ({why})")
    if isinstance(answer, NoAnswer) or answer.status not in (200, 201):
        raise call.read_error(answer)
    try:
        parsed: object = json.loads(answer.body)
    except (ValueError, RecursionError):  # UnicodeDecodeError is a ValueError
        parsed = None
    if not isinstance(parsed, dict) or (job and not _is_job(cast(dict[str, Any], parsed))):
        call_id = answer.headers.get("x-bobr-call-id", "")
        what = "a batch job" if job else "a JSON object"
        raise BadResponse("bad_response", f"bobr's answer is not {what}", status=answer.status, call_id=call_id)
    return cast(dict[str, Any], parsed)


def _is_job(answer: dict[str, Any]) -> bool:
    """Whether answer is a job: it holds a non-empty string id and a string state."""
    job_id: object = answer.get("id")
    return isinstance(job_id, str) and bool(job_id) and isinstance(answer.get("state"), str)


def _job(state: State, method: str, path: str, body: dict[str, Any] | None = None) -> Generator[Effect, Any, BatchJob]:
    """One request to a job route whose answer is a job (_request with job)."""
    return cast(BatchJob, (yield from _request(state, method, path, body, job=True)))


def _count(value: object) -> int:
    """A count bobr answered; 0 when it is not a whole number."""
    return value if isinstance(value, int) and not isinstance(value, bool) else 0


def create(state: State, job_spec: dict[str, Any]) -> Generator[Effect, Any, BatchJob]:
    """POST /v1/batch/jobs with {"spec": job_spec} and no rows: the draft job."""
    return (yield from _job(state, "POST", "/v1/batch/jobs", {"spec": job_spec}))


def add_pages(state: State, job_id: str, cut: Sequence[Sequence[BatchRow]]) -> Generator[Effect, Any, BatchAdded]:
    """POST /v1/batch/jobs/{id}/rows with each page, in order; added and skipped summed. The first failure raises."""
    added = skipped = 0
    for page in cut:
        out = yield from _request(state, "POST", _path(job_id, "rows"), {"rows": list(page)})
        added += _count(out.get("added"))
        skipped += _count(out.get("skipped"))
    return BatchAdded(added=added, skipped=skipped)


def add(
    state: State, job_id: str, rows: Sequence[BatchRow], *, page_rows: int = MAX_PAGE_ROWS
) -> Generator[Effect, Any, BatchAdded]:
    """Add rows to a job in pages (pages()), all of them, summed. A bad page_rows raises before anything is sent."""
    cut = pages(rows, page_rows, encode)
    return (yield from add_pages(state, job_id, cut))


def start(state: State, job_id: str) -> Generator[Effect, Any, BatchJob]:
    """POST /v1/batch/jobs/{id}/start."""
    return (yield from _job(state, "POST", _path(job_id, "start")))


def close(state: State, job_id: str) -> Generator[Effect, Any, BatchJob]:
    """POST /v1/batch/jobs/{id}/close: an open job takes no more rows, and runs the ones it has."""
    return (yield from _job(state, "POST", _path(job_id, "close")))


def cancel(state: State, job_id: str, reason: str | None = None) -> Generator[Effect, Any, BatchJob]:
    """POST /v1/batch/jobs/{id}/cancel with {"reason"} when one is given, else {}."""
    body = {"reason": reason} if reason is not None else {}
    return (yield from _job(state, "POST", _path(job_id, "cancel"), body))


def get(state: State, job_id: str) -> Generator[Effect, Any, BatchJob]:
    """GET /v1/batch/jobs/{id}."""
    return (yield from _job(state, "GET", _path(job_id)))


def results_page(
    state: State, job_id: str, *, row_state: str | None = None, limit: int = MAX_RESULTS, after: str | None = None
) -> Generator[Effect, Any, tuple[list[BatchRowResult], str]]:
    """GET /v1/batch/jobs/{id}/results: one page of results in bobr's order, and its next_cursor ("" on the last)."""
    check_limit(limit)
    query = [("limit", str(limit))]
    if row_state:
        query.append(("state", row_state))
    if after:
        query.append(("after", after))
    page = yield from _request(state, "GET", _path(job_id, "results"), query=query)
    found: object = page.get("results")
    entries = cast(list[object], found) if isinstance(found, list) else []
    cursor: object = page.get("next_cursor")
    rows = [cast(BatchRowResult, r) for r in entries if isinstance(r, dict)]
    return rows, cursor if isinstance(cursor, str) else ""


def plan(state: State, job_spec: dict[str, Any], rows: Sequence[BatchRow]) -> Generator[Effect, Any, dict[str, Any]]:
    """POST /v1/batch/plan with {"spec", "rows"}: bobr's BatchPlan as it came. bobr stores nothing."""
    return (yield from _request(state, "POST", "/v1/batch/plan", {"spec": job_spec, "rows": list(rows)}))


def _cancel_quietly(state: State, job_id: str, reason: str) -> Generator[Effect, Any, None]:
    """Cancel the job once and ignore how that ends."""
    with contextlib.suppress(Exception):
        yield from cancel(state, job_id, reason)


def submit(
    state: State, job_spec: dict[str, Any], rows: Sequence[BatchRow], *, page_rows: int = MAX_PAGE_ROWS
) -> Generator[Effect, Any, tuple[BatchJob, BatchAdded]]:
    """Create the job with no rows, add the rows in pages, in order, and start it: the start's job, and the sums.

    The rows are cut first, so a bad page_rows or a row that is not JSON raises before anything is sent. When the
    create fails nothing else is sent. When an add or the start fails, the job is cancelled once with the reason
    "submit failed", and the first error is raised.
    """
    cut = pages(rows, page_rows, encode)
    draft_id = (yield from create(state, job_spec)).get("id", "")  # _job checked it
    try:
        added = yield from add_pages(state, draft_id, cut)
        job = yield from start(state, draft_id)
    except Exception:
        yield from _cancel_quietly(state, draft_id, "submit failed")
        raise
    return job, added


def open_job(state: State, job_spec: dict[str, Any]) -> Generator[Effect, Any, BatchJob]:
    """Create an open job (job_spec holds "open": true) and start it. When the start fails, the draft is cancelled
    once with the reason "open failed", and the start's error is raised."""
    draft_id = (yield from create(state, job_spec)).get("id", "")  # _job checked it
    try:
        return (yield from start(state, draft_id))
    except Exception:
        yield from _cancel_quietly(state, draft_id, "open failed")
        raise
