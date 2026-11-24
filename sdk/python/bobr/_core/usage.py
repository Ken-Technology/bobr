# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Usage read from an OpenAI usage object (R10)."""

from __future__ import annotations

from typing import Any

from bobr._types import Usage


def from_openai(usage: Any) -> Usage:
    """R10: the six disjoint counts of an OpenAI usage object."""
    raise NotImplementedError
