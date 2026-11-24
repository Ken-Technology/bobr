# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The direct call to an operation's first vendor while the gateway is down (R8, R9)."""

from __future__ import annotations

from collections.abc import Generator
from typing import Any

from bobr._core import call
from bobr._core.effects import Effect
from bobr._core.state import State
from bobr._errors import GatewayUnreachable
from bobr._types import Result


def direct_call(state: State, req: call.CallRequest) -> Generator[Effect, Any, Result]:
    """R8 and R9: plan, send, cost, queue the row."""
    raise GatewayUnreachable("gateway_unreachable", "the gateway is down, and the direct call is not built yet")
    yield
