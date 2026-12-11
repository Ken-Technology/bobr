# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""An app's feedback on its calls: outcome() (R16) and score() (R20).

Each posts one item, once (R13), and fails as report() fails: gateway_unreachable or timeout with no answer, and
R4's error for any other answer than 200. The clients turn any failure into the result's error with not_stored(),
so neither ever raises into the app. The app retries with the same external_id, which bobr stores once.
"""

from __future__ import annotations

import json
import logging
import math
import re
from collections.abc import Generator
from datetime import datetime, timezone
from typing import Any, Literal, cast
from urllib.parse import quote, urlencode

from bobr._core import call
from bobr._core.effects import HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import BadResponse, Error
from bobr._types import OutcomeResult, Score, ScoreResult

_log = logging.getLogger("bobr")

# The code of a failure that is not an SDK error, and the warning line, for each: the TypeScript SDK's.
_OWN_CODE = {"outcome": "client_error", "score": "local"}
_WARNING = {"outcome": "bobr: outcome not stored: %s (status %s)", "score": "bobr: score failed: %s (%s)"}
_LOG_CODE = re.compile(r"[a-z0-9_.-]{1,64}")


def _log_code(error: Error) -> str:
    """An error's code for a warning line: the code when it looks like one of bobr's (1 to 64 of a-z, 0-9, '_', '.'
    and '-'), else http_<status>. The code comes from the answer's body, so one from a proxy or the wrong server
    cannot write a line of its own into the app's log. The error itself keeps the code as sent."""
    return error.code if _LOG_CODE.fullmatch(error.code) else f"http_{error.status}"


def not_stored(what: Literal["outcome", "score"], e: Exception) -> Error:
    """The error to keep for a failed outcome or score: e when it is an SDK error, else one with the SDK's own code,
    e's text as the message and status 0. Logs one warning line on the logger bobr, naming the code and status
    and nothing of the outcome or score."""
    error = e if isinstance(e, Error) else Error(_OWN_CODE[what], str(e) or type(e).__name__)
    _log.warning(_WARNING[what], _log_code(error), error.status)
    return error


def _number(value: object) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool)


def _at(at: str | datetime | None) -> str | None:
    """A datetime in UTC as 2026-11-24T10:03:00.000Z (a naive one is taken as UTC); a string as given."""
    if not isinstance(at, datetime):
        return at
    if at.tzinfo is None:
        at = at.replace(tzinfo=timezone.utc)
    return at.astimezone(timezone.utc).replace(tzinfo=None).isoformat(timespec="milliseconds") + "Z"


def _post(state: State, path: str, payload: dict[str, Any]) -> Generator[HTTPRequest, HTTPResponse | NoAnswer, Any]:
    """POST payload to path once, with the key; the parsed JSON of a 200 answer, or None when its body is not JSON.
    Fails as report() fails."""
    headers = {"Authorization": f"Bearer {state.key}", "Content-Type": "application/json", "Accept": "application/json"}
    data = json.dumps(payload, separators=(",", ":"), allow_nan=False).encode()
    answer = yield HTTPRequest("POST", f"{state.url}{path}", headers, data)
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)  # R4's error; with no answer gateway_unreachable, or timeout (R6)
    try:
        return json.loads(answer.body)
    except (ValueError, RecursionError):
        return None  # the caller fails it as bad_response, as for any 200 that is not its answer


def _count(value: object) -> int:
    """A count bobr sent, as an int; 0 when it is missing or not a number."""
    if not _number(value) or not math.isfinite(cast(float, value)):
        return 0
    return int(cast(float, value))


def outcome(
    state: State,
    name: str,
    *,
    unit: str | None = None,
    tenant: str | None = None,
    entity: str | None = None,
    call_id: str | None = None,
    value: float | None = None,
    at: str | datetime | None = None,
    external_id: str | None = None,
) -> Generator[HTTPRequest, HTTPResponse | NoAnswer, OutcomeResult]:
    """R16: post one outcome to /v1/outcomes, every field that is None or "" left out."""
    if _number(value) and not math.isfinite(cast(float, value)):
        raise Error("client_error", "value must be a finite number")  # JSON has no NaN or Infinity
    fields: dict[str, Any] = {
        "name": name,
        "unit": unit,
        "tenant": tenant,
        "entity": entity,
        "call_id": call_id,
        "value": value if _number(value) else None,
        "at": _at(at),
        "external_id": external_id,
    }
    item = {k: v for k, v in fields.items() if v is not None and v != ""}
    out: object = yield from _post(state, "/v1/outcomes", {"outcomes": [item]})
    # A 200 that is not a JSON object is the wrong server, or a proxy's page: a failure, never zero counts.
    if not isinstance(out, dict):
        raise BadResponse("bad_response", "bobr's outcome answer is not a JSON object", status=200)
    counts = cast(dict[str, Any], out)
    return OutcomeResult(_count(counts.get("inserted")), _count(counts.get("duplicates")))


def score(
    state: State,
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
) -> Generator[HTTPRequest, HTTPResponse | NoAnswer, ScoreResult]:
    """R20: post one score to /v1/scores: its targets (a call, or a trace, a span or a session), its name, and each
    other field that is set. bobr refuses a target it does not take with a 400."""
    target: dict[str, Any] = {"call_id": call_id, "trace_id": trace_id, "span_id": span_id, "session_id": session_id}
    fields: dict[str, Any] = {
        "value": value if _number(value) else None,
        "choice": choice,
        "comment": comment,
        "external_id": external_id,
    }
    # R20: a call id given as a string is always sent, "" too; an empty trace, span or session id is left out.
    given = {k: v for k, v in target.items() if v is not None and (k == "call_id" or v != "")}
    item = {**given, "name": name, **{k: v for k, v in fields.items() if v is not None and v != ""}}
    out: object = yield from _post(state, "/v1/scores", {"scores": [item]})
    scores: object = cast(dict[str, Any], out).get("scores") if isinstance(out, dict) else None
    first: object = cast(list[object], scores)[0] if isinstance(scores, list) and scores else None
    if not isinstance(first, dict):
        raise BadResponse("bad_response", "bobr's scores answer holds no score", status=200)
    return ScoreResult(ok=True, score=cast(Score, first))


def delete_score(
    state: State, score_id: str | None = None, *, external_id: str | None = None
) -> Generator[HTTPRequest, HTTPResponse | NoAnswer, ScoreResult]:
    """R20: withdraw one score, once: DELETE /v1/scores?external_id= when external_id is set, else DELETE
    /v1/scores/<score_id>. Any answer but 204 fails as report() fails."""
    if external_id:
        path = "/v1/scores?" + urlencode({"external_id": external_id})
    else:
        path = "/v1/scores/" + quote(score_id or "", safe="")
    headers = {"Authorization": f"Bearer {state.key}", "Accept": "application/json"}
    answer = yield HTTPRequest("DELETE", f"{state.url}{path}", headers)
    if isinstance(answer, NoAnswer) or answer.status != 204:
        raise call.read_error(answer)
    return ScoreResult(ok=True)
