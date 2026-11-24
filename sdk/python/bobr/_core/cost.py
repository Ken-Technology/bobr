# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The cost of a direct call (R9)."""

from __future__ import annotations

from bobr._types import Price, Usage


def cost(price: Price | None, vendor_price: Price | None, usage: Usage) -> tuple[float, str]:
    """R9: the cost in USD and its source."""
    raise NotImplementedError
