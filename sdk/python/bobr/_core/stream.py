# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A streamed call (R3)."""

from __future__ import annotations

from collections.abc import Generator
from typing import Any

from bobr._core import call
from bobr._core.effects import Effect
from bobr._core.state import State
from bobr._types import Result


def stream(state: State, req: call.CallRequest) -> Generator[Effect, Any, Result]:
    """Yield a TextEvent as each piece of text arrives, and return the result."""
    raise NotImplementedError
