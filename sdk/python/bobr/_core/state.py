# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The state a client and its core generators share."""

from __future__ import annotations

import threading
from collections.abc import Mapping
from dataclasses import dataclass, field

from bobr._types import CallRow, Resolved


@dataclass
class CachedConfig:
    """One entry of the config cache (R7): the Resolved JSON and when it was resolved."""

    resolved: Resolved
    at_ms: int  # Unix time in milliseconds; the time-to-live counts from it, and the config file stores it (R12)


@dataclass
class State:
    """What a client and its core generators share. The transport of task 19 shares it too."""

    url: str  # no trailing slash
    key: str = field(repr=False)
    vendor_keys: dict[str, str] = field(repr=False)
    vendor_hosts: dict[str, str]
    timeout: float  # seconds (R6)
    resolve_ttl: float  # seconds (R7)
    config_path: str | None  # R12
    configs: dict[str, CachedConfig] = field(default_factory=dict[str, CachedConfig])  # R7, by resolve.cache_key
    resolving: set[str] = field(default_factory=set[str])  # R7: keys with a resolve in flight
    queue: list[CallRow] = field(default_factory=list[CallRow])  # R11, oldest first
    posting: bool = False  # R11: a post of the queue is in flight
    background: set[object] = field(default_factory=set[object])  # the loop's running background jobs
    lock: threading.Lock = field(default_factory=threading.Lock, repr=False)  # guards every field that changes


def new_state(
    url: str | None,
    key: str | None,
    vendor_keys: Mapping[str, str] | None,
    vendor_hosts: Mapping[str, str] | None,
    timeout: float,
    resolve_ttl: float,
    config_path: str | None,
    environ: Mapping[str, str] | None = None,
) -> State:
    """A State with the defaults of R1 (environ defaults to os.environ). Loads no file."""
    raise NotImplementedError
