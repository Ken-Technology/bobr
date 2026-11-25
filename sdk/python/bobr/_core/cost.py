# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The cost of a direct call (R9)."""

from __future__ import annotations

import math
from collections.abc import Mapping
from typing import cast

from bobr._types import Price, Usage

_FIELDS = ("input", "cache_read", "cache_write", "cache_write_long", "reasoning", "output", "per_unit")
"""The price fields R9 reads."""

_CLASSES = (
    "input_tokens",
    "cache_read_tokens",
    "cache_write_tokens",
    "cache_write_long_tokens",
    "reasoning_tokens",
    "output_tokens",
)
"""The six usage classes R9 bills."""


def _number(m: Mapping[str, object] | None, name: str) -> float:
    """m[name] when it is a finite number; 0 when it is missing, not a number, a bool, NaN or infinite."""
    value = m.get(name) if m is not None else None
    if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value):
        return 0.0
    return float(value)


def cost(price: Price | None, vendor_price: Price | None, usage: Usage) -> tuple[float, str]:
    """R9: the cost in USD and its source."""
    # The route vendor's price replaces the model's whole price, field by field absent included.
    chosen = vendor_price if isinstance(vendor_price, dict) else price
    prices = cast("Mapping[str, object] | None", chosen if isinstance(chosen, dict) else None)
    counts = cast("Mapping[str, object]", usage)

    def p(name: str) -> float:
        return _number(prices, name)

    n_input, n_read, n_write, n_long, n_reasoning, n_output = (_number(counts, name) for name in _CLASSES)
    if n_input + n_read + n_write + n_long + n_reasoning + n_output == 0 or all(p(f) == 0 for f in _FIELDS):
        return 0.0, "none"
    if all(f == "per_unit" or p(f) == 0 for f in _FIELDS):
        return 0.0, "estimate"  # only a unit price: a direct call counts no units

    source = "price_table"

    def rate(own: float, fallback: float, n: float, cache: bool) -> float:
        """The class's own rate, or fallback when that is 0. A cache class with tokens that falls back, or
        any class with tokens and no rate, makes the cost an estimate."""
        nonlocal source
        if own == 0 and n != 0 and cache:
            source = "estimate"
        r = fallback if own == 0 else own
        if r == 0 and n != 0:
            source = "estimate"
        return r

    write_rate = rate(p("cache_write"), p("input"), n_write, True)
    total = (
        n_input * rate(p("input"), 0, n_input, False)
        + n_read * rate(p("cache_read"), p("input"), n_read, True)
        + n_write * write_rate
        + n_long * rate(p("cache_write_long"), write_rate, n_long, True)
        + n_reasoning * rate(p("reasoning"), p("output"), n_reasoning, False)
        + n_output * rate(p("output"), 0, n_output, False)
    )
    # Half up, as Math.round in the TypeScript SDK (a cost is never below 0); round() rounds half to even.
    return math.floor(total / 1e6 * 1e9 + 0.5) / 1e9, source
