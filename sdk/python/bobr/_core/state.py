# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The state a client and its core generators share."""

from __future__ import annotations

import os
import threading
from collections.abc import Mapping
from dataclasses import dataclass, field
from urllib.parse import urlsplit

from bobr._types import CallRow, Resolved, ResolvedPrompt


@dataclass
class CachedConfig:
    """One entry of the config cache (R7): the Resolved JSON and when it was resolved."""

    resolved: Resolved
    at_ms: int  # Unix time in milliseconds; the time-to-live counts from it, and the config file stores it (R12)


@dataclass
class CachedPrompt:
    """One entry of the prompt cache (P2): bobr's prompt, its ETag, and when it was fetched or revalidated."""

    prompt: ResolvedPrompt
    etag: str  # "" when bobr sent none
    at_ms: int  # Unix time in milliseconds; 0 for a disk copy fetched in the future, which is stale (P4)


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
    prompt_ttl: float = 60.0  # seconds (P2)
    cache_dir: str | None = None  # the prompt cache folder (P4)
    prompts: dict[str, CachedPrompt] = field(default_factory=dict[str, CachedPrompt])  # P2, by prompts.prompt_key
    prompt_refreshing: set[str] = field(default_factory=set[str])  # P2: keys with a refresh in flight
    file_seq: int = 0  # the seq of the newest file snapshot taken (WriteFile.seq)
    files_written: dict[str, int] = field(default_factory=dict[str, int])  # the seq last written to each path
    file_lock: threading.Lock = field(default_factory=threading.Lock, repr=False)  # held across a write and its check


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
    """A State with the defaults of R1 (environ defaults to os.environ). Loads no file.

    Raises ValueError when timeout or resolve_ttl is not above 0, or when the URL is not an absolute http or
    https URL: every request to it would fail before it went out.
    """
    env = os.environ if environ is None else environ
    if not timeout > 0:  # also catches NaN
        raise ValueError("timeout must be above 0 seconds")
    if not resolve_ttl > 0:
        raise ValueError("resolve_ttl must be above 0 seconds")
    base = (url or env.get("BOBR_URL") or "http://127.0.0.1:8080").rstrip("/")
    parts = urlsplit(base)
    if parts.scheme not in ("http", "https") or not parts.hostname:  # the message never holds the URL
        raise ValueError("bobr's URL must be an absolute http or https URL, like http://127.0.0.1:8080")
    return State(
        url=base,
        key=key if key is not None else env.get("BOBR_KEY", ""),
        vendor_keys=dict(vendor_keys or {}),
        vendor_hosts=dict(vendor_hosts or {}),
        timeout=timeout,
        resolve_ttl=resolve_ttl,
        config_path=config_path,
    )
