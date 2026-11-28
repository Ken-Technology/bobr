# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Resolve and the config cache (R7), and the config file's content (R12)."""

from __future__ import annotations

import contextlib
import json
import math
import time
from collections.abc import Generator, Mapping
from typing import Any, cast
from urllib.parse import urlencode

from bobr._core import call, ledger, tenancy
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, Spawn, WriteFile
from bobr._core.state import CachedConfig, State
from bobr._errors import BadResponse
from bobr._types import PrivacyNeed, Resolved


def _now_ms() -> int:
    """Unix time in milliseconds. A module function, so tests can replace it."""
    return int(time.time() * 1000)


def cache_key(
    operation: str,
    tenant: str | None,
    entity: str | None,
    variant: str | None,
    pick: str | None = None,
    privacy: str = "",
) -> str:
    """R7's cache key: the four values joined by "\\u0000", then the pick and the privacy requirement's header form
    only when either is set. A config file written before picks and privacy holds four-value keys, which still
    read: a call with neither has the same key (R12)."""
    key = "\u0000".join([operation, tenant or "", entity or "", variant or ""])
    return f"{key}\u0000{pick or ''}\u0000{privacy}" if pick or privacy else key


def call_key(req: call.CallRequest) -> str:
    """The cache key of a call's config: its scope, its pick and its privacy requirement."""
    return cache_key(req.operation, req.tenant, req.entity, req.variant, req.pick, tenancy.privacy_header(req.privacy))


def resolve(
    state: State,
    operation: str,
    *,
    model: str | None = None,
    tenant: str | None = None,
    entity: str | None = None,
    variant: str | None = None,
    pick: str | None = None,
    privacy: PrivacyNeed | None = None,
    whole: bool = False,
) -> Generator[Effect, Any, Resolved]:
    """Ask bobr for an operation's config and cache it (R7). With whole, the timeout bounds the request with its
    body, as the background refresh needs: a body that drips never keeps it running."""
    need = tenancy.privacy_header(privacy)  # a bad region raises here, before anything is sent
    pairs = [("operation", operation), ("type", "chat")]
    pairs += [(name, value) for name, value in (("model", model), ("tenant", tenant), ("entity", entity)) if value]
    pairs += [(name, value) for name, value in (("pick", pick), ("privacy", need)) if value]
    # Never a unit: the answer is the config an outage runs, the named variant or the stable one. bobr takes
    # only a lower-case true or false.
    pairs.append(("variant", variant) if variant else ("fallback", "true"))
    headers = {"Authorization": f"Bearer {state.key}", "Accept": "application/json"}
    answer: object = yield HTTPRequest("GET", f"{state.url}/admin/v1/resolve?{urlencode(pairs)}", headers, whole=whole)
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)  # never a fallback: R8 is for calls and streams
    try:
        body: object = json.loads(answer.body)
    except (ValueError, RecursionError):
        body = None
    if not isinstance(body, dict):
        raise BadResponse("bad_response", "bobr's resolve answer is not a JSON object", status=200)
    resolved = cast(Resolved, body)
    with state.lock:
        state.configs[cache_key(operation, tenant, entity, variant, pick, need)] = CachedConfig(
            resolved, at_ms=_now_ms()
        )
        snapshot = dict(state.configs)
    if state.config_path:
        with contextlib.suppress(Exception):  # a failed write never fails a resolve (R12)
            yield WriteFile(state.config_path, configs_bytes(snapshot))
    with contextlib.suppress(Exception):  # nor does a failed post (R11)
        yield from ledger.post_after_success(state)
    return resolved


def maybe_refresh(state: State, req: call.CallRequest) -> Generator[Effect, Any, None]:
    """R7's refresh after a call: start a resolve when the cached config is missing or old."""
    key = call_key(req)
    with state.lock:
        if key in state.resolving:
            return  # at most one resolve per key at a time
        cached = state.configs.get(key)
        if cached is not None and _now_ms() - cached.at_ms <= state.resolve_ttl * 1000:
            return
        state.resolving.add(key)
    try:
        yield Spawn(_refresh(state, req, key))
    except Exception:
        with state.lock:  # it never started, so it never leaves the set itself
            state.resolving.discard(key)
        raise


def _refresh(state: State, req: call.CallRequest, key: str) -> Generator[Effect, Any, None]:
    """The background resolve maybe_refresh starts, bounded as a whole by the timeout, so flush() and close() never
    wait on a body that drips. A failed one keeps the old config."""
    try:
        with contextlib.suppress(Exception):
            yield from resolve(
                state,
                req.operation,
                model=req.model,
                tenant=req.tenant,
                entity=req.entity,
                variant=req.variant,
                pick=req.pick,
                privacy=req.privacy,
                whole=True,
            )
    finally:
        with state.lock:
            state.resolving.discard(key)


def configs_from_bytes(data: bytes | None) -> dict[str, CachedConfig]:
    """R12's config file read back; {} for a missing or invalid file. A key of another form than cache_key's four or
    six values (the three values of an older SDK) is skipped: it never matches a lookup, and would be saved back
    forever."""
    if data is None:
        return {}
    try:
        parsed: object = json.loads(data)
        if not isinstance(parsed, dict):
            return {}
        configs: dict[str, CachedConfig] = {}
        for key, value in cast(dict[str, object], parsed).items():
            if len(key.split("\u0000")) not in (4, 6) or not isinstance(value, dict):
                continue
            entry = cast(dict[str, object], value)
            resolved, at = entry.get("resolved"), entry.get("at")
            if not isinstance(resolved, dict) or isinstance(at, bool) or not isinstance(at, (int, float)):
                continue
            if isinstance(at, float) and not math.isfinite(at):
                continue
            configs[key] = CachedConfig(cast(Resolved, resolved), int(at))
        return configs
    except Exception:  # never raises: an invalid file is ignored (R12)
        return {}


def configs_bytes(configs: Mapping[str, CachedConfig]) -> bytes:
    """R12's config file content: {key: {"resolved": <Resolved>, "at": <ms>}}, the TypeScript SDK's format."""
    return json.dumps({key: {"resolved": c.resolved, "at": c.at_ms} for key, c in configs.items()}).encode()
