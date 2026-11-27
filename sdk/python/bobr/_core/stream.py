# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A streamed call (R3)."""

from __future__ import annotations

import json
from collections.abc import Generator
from typing import Any, cast

from bobr._core import budgets, call, fallback, sse, usage
from bobr._core import cache as response_cache
from bobr._core.effects import CloseBody, Effect, HTTPRequest, HTTPResponse, NoAnswer, ReadBody, TextEvent
from bobr._core.state import State
from bobr._errors import StreamError
from bobr._types import Result

MAX_ERROR_BODY = 64 * 1024
"""The most of a proxy status's JSON body a stream reads for its error code: bobr's own errors are far smaller."""


def stream(state: State, req: call.CallRequest) -> Generator[Effect, Any, Result]:
    """Yield a TextEvent as each piece of text arrives, and return the result."""
    request = HTTPRequest(
        "POST",
        state.url + "/v1/chat/completions",
        call.call_headers(state, req, stream=True),
        call.call_body(req, stream=True),
        stream=True,
    )
    answer = _http_answer((yield request))  # sent once, never retried (R13)
    if (
        isinstance(answer, HTTPResponse)
        and call.gateway_down(answer)
        and "json" in answer.headers.get("content-type", "")
    ):
        # R5 reads a JSON body of a proxy's status: one with a final code is bobr's own error, never a fallback.
        # bobr's errors are always JSON, so a proxy's page is let go of unread, and a longer body than any of
        # bobr's errors is cut, so it reads as no final code.
        answer = HTTPResponse(answer.status, answer.headers, (yield from _read_all(MAX_ERROR_BODY)))
    if call.gateway_down(answer):
        if isinstance(answer, HTTPResponse):  # a proxy's 502, 503 or 504: let go of its body first
            yield CloseBody()
        # R8: the same direct call, not streamed; its whole text is one text event.
        result = yield from fallback.direct_call(state, req)
        if result.text:
            yield TextEvent(result.text)
        return result
    if isinstance(answer, NoAnswer):  # a timeout: never a fallback (R5, R6)
        raise call.read_error(answer)
    if answer.status != 200 or not answer.headers.get("content-type", "").startswith("text/event-stream"):
        body = answer.body or (yield from _read_all())
        raise call.read_error(HTTPResponse(answer.status, answer.headers, body))

    h = answer.headers
    call_id = h.get("x-bobr-call-id", "")
    decoder = sse.SSEDecoder()
    parts: list[str] = []
    finish_reason = ""
    counts = usage.from_openai(None)  # six zeros until a chunk carries usage
    while True:
        data = yield ReadBody()
        if isinstance(data, NoAnswer):  # the body broke after the headers
            raise _broke(data, call_id)
        try:
            payloads = decoder.feed(data) if data else decoder.end()
        except StreamError as e:  # a line longer than MAX_LINE: the same error, with the call id
            raise StreamError(e.code, e.message, status=200, call_id=call_id) from None
        done = False
        for payload in payloads:
            if payload == "[DONE]":
                done = True
                break
            chunk = _chunk(payload)
            if chunk is None:  # not JSON, or not a JSON object
                continue
            err: object = chunk.get("error")
            if isinstance(err, dict):
                raise _chunk_error(cast(dict[str, Any], err), call_id)
            choices: object = chunk.get("choices")
            first: object = cast(list[object], choices)[0] if isinstance(choices, list) and choices else None
            choice = _obj(first)
            text: object = _obj(choice.get("delta")).get("content")
            if isinstance(text, str) and text:
                parts.append(text)
                yield TextEvent(text)
            reason: object = choice.get("finish_reason")
            if isinstance(reason, str) and reason:
                finish_reason = reason
            if isinstance(chunk.get("usage"), dict):
                counts = usage.from_openai(chunk["usage"])
        if done:
            break
        if not data:  # the body ended, and its last line was not [DONE]
            raise _ended(call_id)

    yield CloseBody()
    result = Result(
        text="".join(parts),
        finish_reason=finish_reason,
        usage=counts,
        call_id=call_id,
        vendor=h.get("x-bobr-vendor", ""),
        model=h.get("x-bobr-model", ""),
        variant=h.get("x-bobr-variant", ""),
        cost_usd=None,  # bobr sends no cost on a stream
        fell_back=h.get("x-bobr-fell-back", "").strip() == "true",
        via="gateway",
        payer=h.get("x-bobr-payer", ""),  # bobr leaves it out of a stream: its headers go out before any attempt ends
        privacy=h.get("x-bobr-privacy", ""),
        cache=response_cache.read_cache(h),  # the headers the stream started with, as R2 reads them
        budget=budgets.parse_budget_header(h.get("x-bobr-budget")),
        trace_id=h.get("x-bobr-trace-id", ""),
    )
    yield from call.after_success(state, req)
    return result


def _http_answer(answer: object) -> HTTPResponse | NoAnswer:
    """The loop's answer to the streamed HTTPRequest."""
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    return answer


def _read_all(limit: int | None = None) -> Generator[Effect, Any, bytes]:
    """The rest of the open body, then CloseBody. A body that breaks gives what was read; with a limit, a body
    that passes it gives its first limit bytes and is let go of."""
    parts: list[bytes] = []
    size = 0
    while limit is None or size < limit:
        data = yield ReadBody()
        if not isinstance(data, bytes) or not data:  # b"" at its end, or a NoAnswer
            break
        parts.append(data)
        size += len(data)
    yield CloseBody()
    return b"".join(parts)[:limit]


def _obj(value: object) -> dict[str, Any]:
    """value when it is a JSON object, else {}."""
    return cast(dict[str, Any], value) if isinstance(value, dict) else {}


def _chunk(payload: str) -> dict[str, Any] | None:
    """The JSON object of a data: payload; None when it is not one."""
    try:
        value: object = json.loads(payload)
    except (ValueError, RecursionError):
        return None
    return cast(dict[str, Any], value) if isinstance(value, dict) else None


def _chunk_error(err: dict[str, Any], call_id: str) -> StreamError:
    """R3: the error of a chunk with an error object."""
    code: object = err.get("code")
    message: object = err.get("message")
    return StreamError(
        code if isinstance(code, str) and code else "stream_error",
        message if isinstance(message, str) and message else "the stream sent an error",
        status=200,
        call_id=call_id,
    )


def _ended(call_id: str) -> StreamError:
    """R3: the error of a body that ended before [DONE]: the server closed it as if it were whole."""
    return StreamError("stream_error", "the stream ended before data: [DONE]", status=200, call_id=call_id)


def _broke(answer: NoAnswer, call_id: str) -> StreamError:
    """R3: the error of a body whose connection broke before [DONE], with the transport error's type and text."""
    why = f"{answer.detail}: {answer.text}" if answer.text else answer.detail
    return StreamError("stream_error", f"the stream broke before data: [DONE]: {why}", status=200, call_id=call_id)
