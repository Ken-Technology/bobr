# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A call through the gateway (R1, R2, R4, R5, R6), and what runs after it succeeds."""

from __future__ import annotations

from collections.abc import Generator
from dataclasses import dataclass
from typing import Any

from bobr._core.effects import Effect, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import Error
from bobr._types import Message, Result, Usage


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
) -> dict[str, str]:
    """R2's X-Bobr-* and traceparent headers for one call."""
    raise NotImplementedError


def call_headers(state: State, req: CallRequest, *, stream: bool = False) -> dict[str, str]:
    """Every header of a call to bobr: R1 and R2, and R3's Accept with stream."""
    raise NotImplementedError


def call_body(req: CallRequest, *, stream: bool = False) -> bytes:
    """R2's JSON body, with R3's stream keys with stream."""
    raise NotImplementedError


def gateway_down(answer: HTTPResponse | NoAnswer) -> bool:
    """Whether the answer means the gateway is down (R5)."""
    raise NotImplementedError


def read_completion(body: Any) -> tuple[str, str, Usage]:
    """The text, finish_reason and usage of an OpenAI chat completion."""
    raise NotImplementedError


def read_result(resp: HTTPResponse, *, via: str = "gateway") -> Result:
    """R2's reader of a 200 answer."""
    raise NotImplementedError


def read_error(answer: HTTPResponse | NoAnswer) -> Error:
    """R4's reader of an error answer, and timeout or gateway_unreachable for a NoAnswer."""
    raise NotImplementedError


def call(state: State, req: CallRequest) -> Generator[Effect, Any, Result]:
    """The whole call: through the gateway, or directly when it is down (R8)."""
    raise NotImplementedError


def after_success(state: State, req: CallRequest | None) -> Generator[Effect, Any, None]:
    """What runs after a successful answer from bobr: R7's refresh, then R11's post. Never raises."""
    return
    yield


def flush(state: State) -> Generator[Effect, Any, int]:
    """Wait for the background jobs, then post the queue (R11). Returns the rows still queued."""
    raise NotImplementedError
