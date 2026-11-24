# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Resolve and the config cache (R7), and the config file's content (R12)."""

from __future__ import annotations

from collections.abc import Generator, Mapping
from typing import Any

from bobr._core import call
from bobr._core.effects import Effect
from bobr._core.state import CachedConfig, State
from bobr._types import Resolved


def cache_key(operation: str, tenant: str | None, entity: str | None, variant: str | None) -> str:
    """R7's cache key: the four values joined by "\\u0000"."""
    raise NotImplementedError


def resolve(
    state: State,
    operation: str,
    *,
    model: str | None = None,
    tenant: str | None = None,
    entity: str | None = None,
    variant: str | None = None,
) -> Generator[Effect, Any, Resolved]:
    """Ask bobr for an operation's config and cache it (R7)."""
    raise NotImplementedError


def maybe_refresh(state: State, req: call.CallRequest) -> Generator[Effect, Any, None]:
    """R7's refresh after a call: start a resolve when the cached config is missing or old."""
    return
    yield


def configs_from_bytes(data: bytes | None) -> dict[str, CachedConfig]:
    """R12's config file read back; {} for a missing or invalid file."""
    return {}


def configs_bytes(configs: Mapping[str, CachedConfig]) -> bytes:
    """R12's config file content."""
    raise NotImplementedError
