# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The response cache's option and result (R2): X-Bobr-Cache-Control out, X-Bobr-Cache and its reason and age in."""

from __future__ import annotations

from collections.abc import Mapping
from typing import cast

from bobr._errors import InvalidOption
from bobr._types import CacheOptions, CacheResult

MAX_AGE_SECONDS = 31536000
"""The largest max-age bobr takes: one year."""


def cache_control(options: CacheOptions | None) -> str:
    """The X-Bobr-Cache-Control value of a call's cache options: no-cache, no-store and max-age=<n>, in that
    order, joined by ", ". "" when nothing is set: then no header goes.

    Raises InvalidOption (a ValueError, code invalid) when max_age_seconds is set and is not a whole number from 0
    to 31536000 (a bool is not one), so a bad option fails before anything is sent instead of being ignored by bobr.
    """
    if options is None:
        return ""
    directives: list[str] = []
    if options.no_cache:
        directives.append("no-cache")
    if options.no_store:
        directives.append("no-store")
    age = cast(object, options.max_age_seconds)  # checked: a caller may pass any value
    if age is not None:
        if isinstance(age, bool) or not isinstance(age, int) or not 0 <= age <= MAX_AGE_SECONDS:
            raise InvalidOption("invalid", f"max_age_seconds must be a whole number from 0 to {MAX_AGE_SECONDS}")
        directives.append(f"max-age={age}")
    return ", ".join(directives)


def read_cache(headers: Mapping[str, str]) -> CacheResult:
    """What the response cache did, from an answer's headers (names lower case): the status trimmed, or "off"
    when it is absent or empty; the reason, or ""; the age when it is a whole number of digits, else None."""
    return CacheResult(
        status=headers.get("x-bobr-cache", "").strip() or "off",
        reason=headers.get("x-bobr-cache-reason", ""),
        age_seconds=_whole(headers.get("x-bobr-cache-age", "")),
    )


def _whole(value: str) -> int | None:
    """value as a whole number of ASCII digits, spaces around it trimmed; None for anything else."""
    value = value.strip()
    if not (value.isascii() and value.isdigit()):
        return None
    try:
        return int(value)
    except ValueError:  # more digits than int() reads
        return None
