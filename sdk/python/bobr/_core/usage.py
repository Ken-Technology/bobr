# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Usage read from an OpenAI usage object (R10)."""

from __future__ import annotations

from typing import Any, cast

from bobr._types import Usage


def _count(value: object, *path: str) -> int:
    """The int at path; 0 when a step is missing or the value is not an int (a float, a str, None, a bool)."""
    for key in path:
        value = cast(dict[str, object], value).get(key) if isinstance(value, dict) else None
    return value if isinstance(value, int) and not isinstance(value, bool) else 0


def from_openai(usage: Any) -> Usage:
    """R10: the six disjoint counts of an OpenAI usage object, none below 0. Anything but a dict gives zeros."""
    cache_read = max(0, _count(usage, "prompt_tokens_details", "cached_tokens"))
    cache_write = max(0, _count(usage, "prompt_tokens_details", "cache_write_tokens"))
    reasoning = max(0, _count(usage, "completion_tokens_details", "reasoning_tokens"))
    return Usage(
        input_tokens=max(0, _count(usage, "prompt_tokens") - cache_read - cache_write),
        cache_read_tokens=cache_read,
        cache_write_tokens=cache_write,
        cache_write_long_tokens=0,  # the OpenAI shape has no field for it: the gateway counts them in cache writes
        reasoning_tokens=reasoning,
        output_tokens=max(0, _count(usage, "completion_tokens") - reasoning),
    )
