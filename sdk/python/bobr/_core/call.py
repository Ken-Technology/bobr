# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A call through the gateway (R1, R2, R4, R5, R6), and what runs after it succeeds."""

from __future__ import annotations

import contextlib
import http
import json
import math
from collections.abc import Generator, Mapping
from dataclasses import dataclass
from typing import TYPE_CHECKING, Any, cast

from bobr._core import budgets, fallback, ledger, prompts, resolve, tenancy
from bobr._core import cache as response_cache
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, WaitBackground
from bobr._core.state import State
from bobr._core.usage import from_openai
from bobr._errors import FINAL_CODES, BadResponse, Error, GatewayUnreachable, Timeout, api_error
from bobr._types import CacheOptions, Message, PrivacyNeed, Result, Usage

if TYPE_CHECKING:
    from bobr._prompts import Prompt


@dataclass(frozen=True)
class CallRequest:
    """One call's fields, as call(), stream() and the transport take them."""

    operation: str
    messages: list[Message]
    model: str | None = None
    max_tokens: int | None = None
    temperature: float | None = None
    thinking: str | None = None
    tenant: str | None = None
    entity: str | None = None
    unit: str | None = None
    session: str | None = None
    variant: str | None = None
    run: str | None = None
    traceparent: str | None = None
    cache: CacheOptions | None = None  # sent as X-Bobr-Cache-Control; a direct call sends it nowhere
    pick: str | None = None  # X-Bobr-Pick: a model from the operation's allow-list
    privacy: PrivacyNeed | None = None  # X-Bobr-Privacy: what the vendor that serves the call must offer
    variables: Mapping[str, Any] | None = None  # bobr_variables: the values of the bound prompt (P7, P8)
    prompt: Prompt | None = None  # a fetched prompt, sent as X-Bobr-Prompt: <name>@<version> (P7)
    tracestate: str | None = None  # sent as tracestate with a traceparent only (R15)


def scope_headers(
    operation: str,
    *,
    tenant: str | None = None,
    entity: str | None = None,
    unit: str | None = None,
    session: str | None = None,
    variant: str | None = None,
    run: str | None = None,
    traceparent: str | None = None,
    cache: CacheOptions | None = None,
    pick: str | None = None,
    privacy: PrivacyNeed | None = None,
    prompt: Prompt | None = None,
    tracestate: str | None = None,
) -> dict[str, str]:
    """R2's X-Bobr-* and traceparent headers for one call, and tracestate with a traceparent (R15).

    Raises ValueError for a cache option whose max_age_seconds is not a whole number from 0 to 31536000, and for
    a bad privacy region (a bobr.Error with code invalid).
    """
    cache_control = response_cache.cache_control(cache)  # first: a bad option fails before anything is built
    headers = {"X-Bobr-Operation": operation}
    for name, value in (
        ("X-Bobr-Tenant", tenant),
        ("X-Bobr-Entity", entity),
        ("X-Bobr-Unit", unit),
        ("X-Bobr-Session", session),
        ("X-Bobr-Variant", variant),
        ("X-Bobr-Run", run),
        ("traceparent", traceparent),
        ("tracestate", tracestate if traceparent else None),  # never without a traceparent (R15)
        ("X-Bobr-Pick", pick),
        ("X-Bobr-Privacy", tenancy.privacy_header(privacy)),
        ("X-Bobr-Cache-Control", cache_control),
        ("X-Bobr-Prompt", f"{prompt.name}@{prompt.version}" if prompt and not prompt.is_fallback else None),
    ):
        if value:
            headers[name] = value
    return headers


def call_headers(state: State, req: CallRequest, *, stream: bool = False) -> dict[str, str]:
    """Every header of a call to bobr: R1 and R2, and R3's Accept with stream."""
    return {
        "Authorization": f"Bearer {state.key}",
        "Content-Type": "application/json",
        "Accept": "text/event-stream" if stream else "application/json",
        **scope_headers(
            req.operation,
            tenant=req.tenant,
            entity=req.entity,
            unit=req.unit,
            session=req.session,
            variant=req.variant,
            run=req.run,
            traceparent=req.traceparent,
            cache=req.cache,
            pick=req.pick,
            privacy=req.privacy,
            prompt=req.prompt,
            tracestate=req.tracestate,
        ),
    }


def call_body(req: CallRequest, *, stream: bool = False) -> bytes:
    """R2's JSON body, with R3's stream keys with stream."""
    body: dict[str, Any] = {
        "messages": [{"role": m.get("role", ""), "content": m.get("content", "")} for m in req.messages],
    }
    if req.model:
        body["model"] = req.model
    if req.max_tokens is not None and req.max_tokens > 0:  # as the TypeScript SDK: 0 is not a limit
        body["max_tokens"] = req.max_tokens
    if req.temperature is not None:
        body["temperature"] = req.temperature
    if req.thinking:
        body["reasoning_effort"] = "xhigh" if req.thinking == "max" else req.thinking
    if req.variables is not None:  # P7: for the gateway's fill step only, never sent to a vendor
        prompts.check_values(req.variables)  # each a string, a number or a boolean, as on the direct path
        body["bobr_variables"] = dict(req.variables)
    if stream:
        body["stream"] = True
        body["stream_options"] = {"include_usage": True}
    return json.dumps(body, separators=(",", ":"), allow_nan=False).encode()  # NaN is not JSON: raise, send nothing


def gateway_down(answer: HTTPResponse | NoAnswer) -> bool:
    """Whether the answer means the gateway is down (R5)."""
    if isinstance(answer, NoAnswer):
        return not answer.timeout  # a timeout is never down: the gateway may still be calling the vendor
    # A proxy in front of bobr answered, or bobr could not check the key: bobr's own errors carry a call id.
    # A final code is bobr's own error even without one: a fallback would send the prompt to a vendor that does
    # not meet the call's requirement, or on the app's key in place of the tenant's.
    return (
        answer.status in (502, 503, 504)
        and not answer.headers.get("x-bobr-call-id")
        and error_code(answer.body) not in FINAL_CODES
    )


def error_code(body: bytes) -> str:
    """The error.code of an error answer's body; "" when it has none."""
    code: object = _obj(_obj(_json(body)).get("error")).get("code")
    return code if isinstance(code, str) else ""


def _obj(value: object) -> dict[str, Any]:
    """value when it is a JSON object, else {}."""
    return cast(dict[str, Any], value) if isinstance(value, dict) else {}


def _json(body: bytes) -> object:
    """The parsed body; None when it is not JSON."""
    try:
        return json.loads(body)
    except (ValueError, RecursionError):  # UnicodeDecodeError is a ValueError
        return None


def _content_text(content: object) -> str:
    """A message content: a string, or the string text of each part of an array joined."""
    if isinstance(content, str):
        return content
    if not isinstance(content, list):
        return ""
    parts = (_obj(part).get("text") for part in cast(list[object], content))
    return "".join(text for text in parts if isinstance(text, str))


def read_completion(body: Any) -> tuple[str, str, Usage]:
    """The text, finish_reason and usage of an OpenAI chat completion."""
    if not isinstance(body, dict):
        raise BadResponse("bad_response", "the answer is not a chat completion", status=200)
    completion = cast(dict[str, Any], body)
    choices: object = completion.get("choices")
    first: object = cast(list[object], choices)[0] if isinstance(choices, list) and choices else None
    choice = _obj(first)
    finish_reason: object = choice.get("finish_reason")
    return (
        _content_text(_obj(choice.get("message")).get("content")),
        finish_reason if isinstance(finish_reason, str) else "",
        from_openai(completion.get("usage")),
    )


def _cost(value: str | None) -> float | None:
    """X-Bobr-Cost as a float; None when it is absent or not a finite number."""
    if value is None:
        return None
    try:
        cost = float(value)
    except ValueError:
        return None
    return cost if math.isfinite(cost) else None


def header_fields(h: Mapping[str, str]) -> dict[str, Any]:
    """R2: the Result fields an answer's headers (names lower case) give. Every reader of a call's answer uses it:
    a call, a stream and the media calls."""
    return {
        "call_id": h.get("x-bobr-call-id", ""),
        "vendor": h.get("x-bobr-vendor", ""),
        "model": h.get("x-bobr-model", ""),
        "variant": h.get("x-bobr-variant", ""),
        "cost_usd": _cost(h.get("x-bobr-cost")),
        "fell_back": h.get("x-bobr-fell-back", "").strip() == "true",
        "payer": h.get("x-bobr-payer", ""),
        "privacy": h.get("x-bobr-privacy", ""),
        "cache": response_cache.read_cache(h),
        "budget": budgets.parse_budget_header(h.get("x-bobr-budget")),
        "trace_id": h.get("x-bobr-trace-id", ""),
    }


def read_result(resp: HTTPResponse, *, via: str = "gateway") -> Result:
    """R2's reader of a 200 answer."""
    fields = header_fields(resp.headers)
    body = _json(resp.body)
    if not isinstance(body, dict):
        raise BadResponse(
            "bad_response", "bobr's answer is not a chat completion", status=200, call_id=fields["call_id"]
        )
    text, finish_reason, usage = read_completion(body)
    return Result(text=text, finish_reason=finish_reason, usage=usage, via=via, **fields)


def _status_line(status: int) -> str:
    """The status line "<status> <reason phrase>", or "HTTP <status>" for a status http.HTTPStatus does not know."""
    try:
        return f"{status} {http.HTTPStatus(status).phrase}"
    except ValueError:
        return f"HTTP {status}"


def _retry_after_ms(value: str) -> int:
    """R4: Retry-After in whole seconds times 1000; 0 when it is absent or not a whole number (an HTTP date)."""
    value = value.strip()
    if not (value.isascii() and value.isdigit()):
        return 0
    try:
        return int(value) * 1000
    except ValueError:  # more digits than int() reads
        return 0


def read_error(answer: HTTPResponse | NoAnswer) -> Error:
    """R4's reader of an error answer, and timeout or gateway_unreachable for a NoAnswer."""
    if isinstance(answer, NoAnswer):
        if answer.timeout:
            return Timeout("timeout", "bobr did not answer within the timeout", status=0)
        return GatewayUnreachable("gateway_unreachable", f"bobr gave no answer ({answer.detail})")
    h = answer.headers
    err = _obj(_obj(_json(answer.body)).get("error"))
    code: object = err.get("code")
    message: object = err.get("message")
    code = code if isinstance(code, str) and code else f"http_{answer.status}"
    return api_error(
        code,
        message if isinstance(message, str) and message else _status_line(answer.status),
        status=answer.status,
        retry_after_ms=_retry_after_ms(h.get("retry-after", "")),
        call_id=h.get("x-bobr-call-id", ""),
        retryable=code not in FINAL_CODES and h.get("x-should-retry", "").strip() == "true",  # a final code: never
    )


def _http_answer(answer: object) -> HTTPResponse | NoAnswer:
    """The loop's answer to an HTTPRequest."""
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    return answer


def call(state: State, req: CallRequest) -> Generator[Effect, Any, Result]:
    """The whole call: through the gateway, or directly when it is down (R8)."""
    request = HTTPRequest("POST", f"{state.url}/v1/chat/completions", call_headers(state, req), call_body(req))
    answer = _http_answer((yield request))  # sent once, never retried (R13)
    if gateway_down(answer):
        return (yield from fallback.direct_call(state, req))
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise read_error(answer)
    result = read_result(answer)
    yield from after_success(state, req)
    return result


def after_success(state: State, req: CallRequest | None) -> Generator[Effect, Any, None]:
    """What runs after a successful answer from bobr: R7's refresh, then R11's post. Never raises."""
    # A call never fails for its bookkeeping (constraint 12). Each step is guarded on its own, so a
    # refresh that fails still lets the queued rows go out.
    if req is not None:
        with contextlib.suppress(Exception):
            yield from resolve.maybe_refresh(state, req)
    with contextlib.suppress(Exception):
        yield from ledger.post_after_success(state)


def flush(state: State) -> Generator[Effect, Any, int]:
    """Wait for the background jobs, then post the queue (R11). Returns the rows still queued."""
    yield WaitBackground()
    return (yield from ledger.flush(state))
