# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Tenancy: the header form of a call's privacy requirement, and the admin helpers for tenant keys and stored picks."""

from __future__ import annotations

import json
import re
from collections.abc import Generator, Sequence
from typing import Any, cast
from urllib.parse import quote, urlencode

from bobr._core import call
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import BadResponse, Error, GatewayUnreachable, InvalidOption
from bobr._types import Pick, PrivacyNeed, TenantKey

MAX_PRIVACY_ITEMS = 16
"""The most items an X-Bobr-Privacy header holds; bobr refuses more."""

# A region the SDK sends: 1 to 64 characters of a-z, 0-9 and -, starting with a letter or digit (R2). A comma or =
# in a label would change the header's meaning; bobr checks the rest.
_REGION = re.compile(r"[a-z0-9][a-z0-9-]{0,63}")


def privacy_header(privacy: PrivacyNeed | None) -> str:
    """X-Bobr-Privacy: zdr, no-training, then region=<label> for each region in the order given, joined by ", ".

    "" for None or a requirement with nothing set. Raises InvalidOption (a ValueError, code invalid) for a bad
    region or more than 16 items, before anything is sent.
    """
    if privacy is None:
        return ""
    items: list[str] = []
    if privacy.zdr:
        items.append("zdr")
    if privacy.no_training:
        items.append("no-training")
    for region in privacy.regions:
        if not isinstance(region, str) or not _REGION.fullmatch(region):  # pyright: ignore[reportUnnecessaryIsInstance]
            label = json.dumps(region, ensure_ascii=False, default=str)
            raise InvalidOption("invalid", f"privacy region {label} must be lowercase letters, digits and dashes")
        items.append(f"region={region}")
    if len(items) > MAX_PRIVACY_ITEMS:
        raise InvalidOption("invalid", f"a privacy requirement holds at most {MAX_PRIVACY_ITEMS} items")
    return ", ".join(items)


def privacy_from_header(value: str) -> PrivacyNeed | None:
    """The PrivacyNeed an X-Bobr-Privacy header holds; None for "". Raises InvalidOption for an item it cannot read, so
    a requirement this SDK does not know is never dropped."""
    zdr = no_training = False
    regions: list[str] = []
    for item in (part.strip() for part in value.split(",")):
        if item == "zdr":
            zdr = True
        elif item == "no-training":
            no_training = True
        elif item.startswith("region="):
            regions.append(item.removeprefix("region="))
        elif item:
            raise InvalidOption(
                "invalid", f"X-Bobr-Privacy holds the item {json.dumps(item)}, which this SDK cannot read"
            )
    if not (zdr or no_training or regions):
        return None
    privacy = PrivacyNeed(zdr=zdr, no_training=no_training, regions=tuple(regions))
    privacy_header(privacy)  # the same checks as a requirement given to call()
    return privacy


def _scope(operation: str | None, group: str | None) -> list[tuple[str, str]]:
    """The operation or group a pick names. Raises InvalidOption unless exactly one is set."""
    if bool(operation) == bool(group):
        raise InvalidOption("invalid", "set exactly one of operation and group")
    return [("operation", operation)] if operation else [("group", cast(str, group))]


def _admin(
    state: State,
    method: str,
    path: str,
    *,
    query: Sequence[tuple[str, str | None]] = (),
    body: dict[str, Any] | None = None,
    dry_run: bool = False,
    reason: str | None = None,
    on_behalf_of: str | None = None,
) -> Generator[Effect, Any, dict[str, Any]]:
    """One request to bobr's admin API with the bobr key: sent once (R13), never to a vendor, never queued or cached.

    Returns bobr's JSON object. No answer, or an answer R5 counts as the gateway down, raises gateway_unreachable;
    another answer that is not a success raises R4's error.
    """
    pairs = [(name, value) for name, value in query if value]
    if dry_run:
        pairs.append(("dry_run", "true"))
    url = state.url + path + (f"?{urlencode(pairs)}" if pairs else "")
    headers = {"Authorization": f"Bearer {state.key}", "Accept": "application/json"}
    if body is not None:
        headers["Content-Type"] = "application/json"
    if reason:
        headers["X-Bobr-Reason"] = reason
    if on_behalf_of:  # who the write acts for, kept in bobr's audit
        headers["X-Bobr-On-Behalf-Of"] = on_behalf_of
    data = json.dumps(body, separators=(",", ":")).encode() if body is not None else None
    answer: object = yield HTTPRequest(method, url, headers, data)
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if call.gateway_down(answer):  # the helpers need bobr: there is nothing to fall back on
        why = answer.detail if isinstance(answer, NoAnswer) else f"answered {answer.status} with no X-Bobr-Call-Id"
        raise GatewayUnreachable("gateway_unreachable", f"bobr at {state.url} is down ({why})")
    if isinstance(answer, NoAnswer) or not 200 <= answer.status < 300:
        raise call.read_error(answer)
    try:
        parsed: object = json.loads(answer.body)
    except (ValueError, RecursionError):
        parsed = None
    if not isinstance(parsed, dict):
        raise BadResponse("bad_response", "bobr's answer is not a JSON object", status=answer.status)
    return cast(dict[str, Any], parsed)


def _entries(answer: dict[str, Any], field: str) -> list[dict[str, Any]]:
    """The list at field of one page of a list answer."""
    entries: object = answer.get(field)
    if not isinstance(entries, list):
        raise BadResponse("bad_response", f"bobr's answer has no {field} list", status=200)
    return [cast(dict[str, Any], e) for e in cast(list[object], entries) if isinstance(e, dict)]


def _every(
    state: State, path: str, query: Sequence[tuple[str, str | None]], field: str
) -> Generator[Effect, Any, list[dict[str, Any]]]:
    """Every entry of a list route: each page one GET, the next asked by the page's next_cursor until it is ""."""
    out: list[dict[str, Any]] = []
    cursor = ""
    while True:
        answer = yield from _admin(state, "GET", path, query=[*query, ("cursor", cursor)])
        out += _entries(answer, field)
        after: object = answer.get("next_cursor")
        if not isinstance(after, str) or not after or after == cursor:  # the same cursor again would never end
            return out
        cursor = after


def _keys_path(tenant: str, vendor: str | None = None) -> str:
    path = f"/admin/v1/tenants/{quote(tenant, safe='')}/keys"  # a tenant may hold / or spaces
    return path if vendor is None else f"{path}/{quote(vendor, safe='')}"


def tenant_keys_set(
    state: State,
    tenant: str,
    vendor: str,
    key: str,
    *,
    verify: bool = True,
    privacy: PrivacyNeed | None = None,
    evidence: str | None = None,
    mode: str | None = None,
    dry_run: bool = False,
    reason: str | None = None,
    on_behalf_of: str | None = None,
) -> Generator[Effect, Any, dict[str, Any]]:
    """PUT /admin/v1/tenants/{tenant}/keys/{vendor}: store the tenant's own key for a vendor.

    The key goes only in this request's body: the SDK keeps no copy and never puts it in an error.
    """
    body: dict[str, Any] = {"key": key, "verify": verify}
    if mode:  # none keeps the replaced key's mode; a first key gets fallback
        body["mode"] = mode
    if privacy is not None or evidence:  # the tenant's claims for its account (VendorPrivacy), each account-wide
        p = privacy if privacy is not None else PrivacyNeed()
        claims: dict[str, Any] = {}
        if p.zdr:
            claims["zdr"] = "account"
        if p.no_training:
            claims["no_training"] = "account"
        if p.regions:
            claims["regions"] = list(p.regions)
        if evidence:  # why the account has its claims: bobr refuses a zdr or no_training claim without it
            claims["evidence"] = evidence
        body["privacy"] = claims
    try:
        path = _keys_path(tenant, vendor)
        return (
            yield from _admin(state, "PUT", path, body=body, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of)
        )
    except Error as e:
        if not key or key not in e.message:
            raise
        # bobr never echoes a key; a proxy in front of it might.
        safe = e.message.replace(key, "<the key>")
        out = type(e)(
            e.code, safe, status=e.status, retry_after_ms=e.retry_after_ms, call_id=e.call_id, retryable=e.retryable
        )
    raise out


KEY_MODES = ("fallback", "exclusive")
"""The modes a tenant key takes: fallback (the app's key serves the tenant when its own fails) or exclusive."""


def tenant_keys_set_mode(
    state: State,
    tenant: str,
    vendor: str,
    mode: str,
    *,
    dry_run: bool = False,
    reason: str | None = None,
    on_behalf_of: str | None = None,
) -> Generator[Effect, Any, dict[str, Any]]:
    """PATCH /admin/v1/tenants/{tenant}/keys/{vendor}: change the live key's mode in place; the key itself stays.

    Raises InvalidOption for a mode other than fallback or exclusive, before anything is sent.
    """
    if mode not in KEY_MODES:
        raise InvalidOption("invalid", "mode must be fallback or exclusive")
    body = {"mode": mode}
    path = _keys_path(tenant, vendor)
    return (
        yield from _admin(state, "PATCH", path, body=body, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of)
    )


def tenant_keys_list(
    state: State, tenant: str | None = None, *, vendor: str | None = None
) -> Generator[Effect, Any, list[TenantKey]]:
    """GET /admin/v1/tenants/{tenant}/keys, or with no tenant GET /admin/v1/tenant-keys: every live key, the tenant's
    or every tenant's, of one vendor or all, with its health and never the key. Each page is one request."""
    path = _keys_path(tenant) if tenant else "/admin/v1/tenant-keys"
    return cast(list[TenantKey], (yield from _every(state, path, [("vendor", vendor)], "keys")))


def tenant_keys_revoke(
    state: State,
    tenant: str,
    vendor: str,
    *,
    dry_run: bool = False,
    reason: str | None = None,
    on_behalf_of: str | None = None,
) -> Generator[Effect, Any, dict[str, Any]]:
    """DELETE /admin/v1/tenants/{tenant}/keys/{vendor}: revoke the tenant's live key for a vendor."""
    path = _keys_path(tenant, vendor)
    return (yield from _admin(state, "DELETE", path, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of))


def picks_set(
    state: State,
    model: str,
    *,
    operation: str | None = None,
    group: str | None = None,
    tenant: str | None = None,
    entity: str | None = None,
    dry_run: bool = False,
    reason: str | None = None,
    on_behalf_of: str | None = None,
) -> Generator[Effect, Any, dict[str, Any]]:
    """PUT /admin/v1/picks: store a pick (an upsert) for a tenant, an entity or both, on an operation or a group."""
    fields = [*_scope(operation, group), ("tenant", tenant), ("entity", entity), ("model", model)]
    body: dict[str, Any] = {name: value for name, value in fields if value}
    return (
        yield from _admin(
            state, "PUT", "/admin/v1/picks", body=body, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of
        )
    )


def picks_list(
    state: State,
    *,
    operation: str | None = None,
    group: str | None = None,
    tenant: str | None = None,
    entity: str | None = None,
) -> Generator[Effect, Any, list[Pick]]:
    """GET /admin/v1/picks: every stored pick that matches. Each page is one request."""
    query = [("tenant", tenant), ("entity", entity), ("operation", operation), ("group", group)]
    return cast(list[Pick], (yield from _every(state, "/admin/v1/picks", query, "picks")))


def picks_delete(
    state: State,
    *,
    operation: str | None = None,
    group: str | None = None,
    tenant: str | None = None,
    entity: str | None = None,
    dry_run: bool = False,
    reason: str | None = None,
    on_behalf_of: str | None = None,
) -> Generator[Effect, Any, dict[str, Any]]:
    """DELETE /admin/v1/picks: delete one stored pick, named in the query."""
    query = [*_scope(operation, group), ("tenant", tenant), ("entity", entity)]
    return (
        yield from _admin(
            state, "DELETE", "/admin/v1/picks", query=query, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of
        )
    )
