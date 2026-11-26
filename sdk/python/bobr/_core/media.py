# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Evaluation and OCR (R18): one POST through the gateway each, read into typed answers.

Neither ever falls back: direct fallback (R8) is chat only, so with the gateway down (R5) each raises
gateway_unreachable, sends nothing to a vendor and queues no row. Neither starts R7's refresh or R11's post.
"""

from __future__ import annotations

import json
import math
from collections.abc import Generator, Mapping, Sequence
from typing import Any, cast

from bobr._core import call
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import BadResponse, GatewayUnreachable
from bobr._types import EvalAnswer, EvalResult, EvalVerdict, OcrPage, OcrResult, Usage


def evaluate(
    state: State,
    scope: call.CallRequest,
    items: Sequence[Mapping[str, Any]],
    questions: Sequence[Mapping[str, Any]],
    *,
    allow_abstain: bool = False,
    context: str | None = None,
    extra: Mapping[str, Any] | None = None,
) -> Generator[Effect, Any, EvalResult]:
    """POST /v1/evaluations. scope holds the operation, the model and R2's scope; its messages are not used."""
    body: dict[str, Any] = {
        "items": [dict(item) for item in items],
        "questions": [dict(question) for question in questions],
        "allow_abstain": allow_abstain,
    }
    if context:
        body["context"] = context
    if extra is not None:
        body["extra"] = dict(extra)
    resp, json_body = yield from _post(state, scope, "/v1/evaluations", body, "an evaluation")
    verdicts = _objects(json_body.get("verdicts"))
    if verdicts is None:
        raise _bad(resp, "the verdicts of bobr's evaluation are not a list")
    return EvalResult(
        id=_text(json_body.get("id")),
        verdicts=tuple(
            EvalVerdict(item=_text(v.get("item")), answers=tuple(_answer(a) for a in _objects(v.get("answers")) or ()))
            for v in verdicts
        ),
        usage=cast(Usage, _object(json_body.get("usage")) or {}),
        **_call_fields(resp),
    )


def ocr(
    state: State,
    scope: call.CallRequest,
    document: Mapping[str, Any],
    *,
    pages: Sequence[int] | None = None,
    include_image_base64: bool | None = None,
) -> Generator[Effect, Any, OcrResult]:
    """POST /v1/ocr in Mistral's JSON. scope holds the operation, the model and R2's scope."""
    body: dict[str, Any] = {"document": dict(document)}
    if pages:  # none or empty: every page
        body["pages"] = list(pages)
    if include_image_base64 is not None:
        body["include_image_base64"] = include_image_base64
    resp, json_body = yield from _post(state, scope, "/v1/ocr", body, "an OCR answer")
    pages_read = _objects(json_body.get("pages"))
    if pages_read is None:
        raise _bad(resp, "the pages of bobr's OCR answer are not a list")
    usage_info = _object(json_body.get("usage_info")) or {}
    return OcrResult(
        pages=tuple(_page(p) for p in pages_read),
        usage_info=usage_info,
        pages_processed=_int(usage_info.get("pages_processed")),
        **_call_fields(resp),
    )


def _post(
    state: State, scope: call.CallRequest, path: str, body: dict[str, Any], what: str
) -> Generator[Effect, Any, tuple[HTTPResponse, dict[str, Any]]]:
    """Send body once (R13) with R2's headers, and return the 200 answer and its JSON object."""
    if scope.model:
        body["model"] = scope.model
    data = json.dumps(body, separators=(",", ":")).encode()
    answer: object = yield HTTPRequest("POST", f"{state.url}{path}", call.call_headers(state, scope), data)
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if call.gateway_down(answer):
        if isinstance(answer, NoAnswer):
            message = f"bobr gave no answer ({answer.detail}), and {what} never falls back to a vendor"
        else:
            message = f"bobr answered {answer.status} with no X-Bobr-Call-Id, and {what} never falls back to a vendor"
        raise GatewayUnreachable("gateway_unreachable", message)
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)  # R4; a timeout is `timeout`
    try:
        parsed: object = json.loads(answer.body)
    except (ValueError, RecursionError):  # UnicodeDecodeError is a ValueError
        parsed = None
    json_body = _object(parsed)
    if json_body is None:
        raise _bad(answer, f"bobr's answer is not {what}")
    return answer, json_body


def _call_fields(resp: HTTPResponse) -> dict[str, Any]:
    """The call fields of a 200 answer's headers, read by R2's reader itself: it reads the headers alone when
    the body is an empty object, so these fields read exactly as a chat call's do."""
    r = call.read_result(HTTPResponse(200, resp.headers, b"{}"))
    return {
        "call_id": r.call_id,
        "vendor": r.vendor,
        "model": r.model,
        "variant": r.variant,
        "cost_usd": r.cost_usd,
        "fell_back": r.fell_back,
    }


def _bad(resp: HTTPResponse, message: str) -> BadResponse:
    return BadResponse("bad_response", message, status=200, call_id=resp.headers.get("x-bobr-call-id", ""))


def _answer(a: dict[str, Any]) -> EvalAnswer:
    """One answer: each field taken only when it has the right JSON type, so a missing or odd one is None."""
    boolean: object = a.get("boolean")
    probabilities = _object(a.get("probabilities"))
    return EvalAnswer(
        question=_text(a.get("question")),
        kind=_text(a.get("kind")),
        boolean=boolean if isinstance(boolean, bool) else None,
        probability=_number(a.get("probability")),
        choice=_string(a.get("choice")),
        probabilities=None
        if probabilities is None
        else {k: n for k, v in probabilities.items() if (n := _number(v)) is not None},
        confidence=_number(a.get("confidence")),
        score=_number(a.get("score")),
        level=_string(a.get("level")),
        abstained=a.get("abstained") is True,
        reason=_text(a.get("reason")),
    )


def _page(p: dict[str, Any]) -> OcrPage:
    return OcrPage(
        index=_int(p.get("index")),
        markdown=_text(p.get("markdown")),
        images=tuple(_objects(p.get("images")) or ()),
        dimensions=_object(p.get("dimensions")),
    )


def _object(value: object) -> dict[str, Any] | None:
    """value when it is a JSON object, else None."""
    return cast(dict[str, Any], value) if isinstance(value, dict) else None


def _objects(value: object) -> list[dict[str, Any]] | None:
    """The JSON objects of a list, any other element skipped; None when value is not a list."""
    if not isinstance(value, list):
        return None
    return [cast(dict[str, Any], v) for v in cast(list[object], value) if isinstance(v, dict)]


def _string(value: object) -> str | None:
    return value if isinstance(value, str) else None


def _text(value: object) -> str:
    return value if isinstance(value, str) else ""


def _number(value: object) -> float | None:
    """A finite JSON number as a float; None for anything else (a bool included)."""
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        return None
    try:
        number = float(value)
    except OverflowError:  # an int too large for a float
        return None
    return number if math.isfinite(number) else None


def _int(value: object) -> int:
    number = _number(value)
    return int(number) if number is not None else 0
