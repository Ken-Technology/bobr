# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""client.tenant_keys and client.picks: the admin helpers for tenants' own vendor keys and stored picks.

Each method sends one request to bobr's admin API with the bobr key: never retried (R13), never sent to a vendor,
and with no fallback, since there is nothing to fall back on. A tenant key goes only in the body of the one request
that sets it: the SDK keeps no copy, and it never appears in a repr, a log line or an error. Every write takes
on_behalf_of, sent as X-Bobr-On-Behalf-Of: who the write acts for, kept in bobr's audit with its reason.
"""

# The helpers run their client's core loop on its state.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import builtins
from typing import TYPE_CHECKING, Any

from bobr._core import tenancy
from bobr._types import Pick, PrivacyNeed, TenantKey

if TYPE_CHECKING:
    from bobr._async_client import AsyncClient
    from bobr._client import Client


class TenantKeys:
    """client.tenant_keys: store, list and revoke a tenant's own vendor key."""

    def __init__(self, client: Client) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"TenantKeys(url={self._client.url!r})"  # never a key

    def set(
        self,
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
    ) -> dict[str, Any]:
        """Store the tenant's key for vendor (PUT /admin/v1/tenants/{tenant}/keys/{vendor}).

        verify: bobr checks the key with the vendor first. privacy: the tenant's claims for its account at the
        vendor, each holding account-wide. evidence: why the account has them; bobr refuses a zdr or no_training
        claim without it. mode: fallback or exclusive; None keeps the replaced key's mode, and a first key gets
        fallback. dry_run: bobr checks and verifies, and stores nothing. reason: sent as X-Bobr-Reason; bobr refuses
        a write without one. Returns bobr's answer: the TenantKey without the key, and the change.
        """
        c = self._client
        gen = tenancy.tenant_keys_set(
            c._state,
            tenant,
            vendor,
            key,
            verify=verify,
            privacy=privacy,
            evidence=evidence,
            mode=mode,
            dry_run=dry_run,
            reason=reason,
            on_behalf_of=on_behalf_of,
        )
        return c._run(gen)

    def set_mode(
        self,
        tenant: str,
        vendor: str,
        mode: str,
        *,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Change the live key's mode in place, fallback or exclusive (PATCH /admin/v1/tenants/{tenant}/keys/{vendor}).

        The key itself stays. reason: sent as X-Bobr-Reason; bobr refuses a write without one. Returns bobr's answer:
        the TenantKey without the key, and the change (None when the key already had that mode). Raises ValueError
        for another mode, before anything is sent.
        """
        c = self._client
        gen = tenancy.tenant_keys_set_mode(
            c._state, tenant, vendor, mode, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of
        )
        return c._run(gen)

    def list(self, tenant: str | None = None, *, vendor: str | None = None) -> builtins.list[TenantKey]:
        """Every live key with its health: the tenant's (GET /admin/v1/tenants/{tenant}/keys), or with no tenant every
        tenant's (GET /admin/v1/tenant-keys); vendor keeps one vendor's. Pages are read by next_cursor."""
        return self._client._run(tenancy.tenant_keys_list(self._client._state, tenant, vendor=vendor))

    def revoke(
        self,
        tenant: str,
        vendor: str,
        *,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Revoke the tenant's live key for vendor (DELETE /admin/v1/tenants/{tenant}/keys/{vendor}).

        reason: sent as X-Bobr-Reason; bobr refuses a write without one.
        """
        c = self._client
        gen = tenancy.tenant_keys_revoke(
            c._state, tenant, vendor, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of
        )
        return c._run(gen)


class Picks:
    """client.picks: store, list and delete a pick, a model from an operation's or a group's allow-list for a
    tenant, an entity or both. A stored pick never fails a call: one that is no longer allowed is ignored."""

    def __init__(self, client: Client) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"Picks(url={self._client.url!r})"

    def set(
        self,
        model: str,
        *,
        operation: str | None = None,
        group: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Store a pick, an upsert (PUT /admin/v1/picks). Exactly one of operation and group, else ValueError.

        reason: sent as X-Bobr-Reason; bobr refuses a write without one.
        """
        c = self._client
        gen = tenancy.picks_set(
            c._state,
            model,
            operation=operation,
            group=group,
            tenant=tenant,
            entity=entity,
            dry_run=dry_run,
            reason=reason,
            on_behalf_of=on_behalf_of,
        )
        return c._run(gen)

    def list(
        self,
        *,
        operation: str | None = None,
        group: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
    ) -> builtins.list[Pick]:
        """Every stored pick that matches (GET /admin/v1/picks). Pages are read by next_cursor."""
        c = self._client
        return c._run(tenancy.picks_list(c._state, operation=operation, group=group, tenant=tenant, entity=entity))

    def delete(
        self,
        *,
        operation: str | None = None,
        group: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Delete a stored pick (DELETE /admin/v1/picks). Exactly one of operation and group, else ValueError.

        reason: sent as X-Bobr-Reason; bobr refuses a write without one.
        """
        c = self._client
        gen = tenancy.picks_delete(
            c._state,
            operation=operation,
            group=group,
            tenant=tenant,
            entity=entity,
            dry_run=dry_run,
            reason=reason,
            on_behalf_of=on_behalf_of,
        )
        return c._run(gen)


class AsyncTenantKeys:
    """AsyncClient.tenant_keys: TenantKeys, awaited."""

    def __init__(self, client: AsyncClient) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"AsyncTenantKeys(url={self._client.url!r})"  # never a key

    async def set(
        self,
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
    ) -> dict[str, Any]:
        """Store the tenant's key for vendor: TenantKeys.set, awaited."""
        c = self._client
        gen = tenancy.tenant_keys_set(
            c._state,
            tenant,
            vendor,
            key,
            verify=verify,
            privacy=privacy,
            evidence=evidence,
            mode=mode,
            dry_run=dry_run,
            reason=reason,
            on_behalf_of=on_behalf_of,
        )
        return await c._run(gen)

    async def set_mode(
        self,
        tenant: str,
        vendor: str,
        mode: str,
        *,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Change the live key's mode in place: TenantKeys.set_mode, awaited."""
        c = self._client
        gen = tenancy.tenant_keys_set_mode(
            c._state, tenant, vendor, mode, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of
        )
        return await c._run(gen)

    async def list(self, tenant: str | None = None, *, vendor: str | None = None) -> builtins.list[TenantKey]:
        """Every live key: TenantKeys.list, awaited."""
        return await self._client._run(tenancy.tenant_keys_list(self._client._state, tenant, vendor=vendor))

    async def revoke(
        self,
        tenant: str,
        vendor: str,
        *,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Revoke the tenant's live key for vendor: TenantKeys.revoke, awaited."""
        c = self._client
        gen = tenancy.tenant_keys_revoke(
            c._state, tenant, vendor, dry_run=dry_run, reason=reason, on_behalf_of=on_behalf_of
        )
        return await c._run(gen)


class AsyncPicks:
    """AsyncClient.picks: Picks, awaited."""

    def __init__(self, client: AsyncClient) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"AsyncPicks(url={self._client.url!r})"

    async def set(
        self,
        model: str,
        *,
        operation: str | None = None,
        group: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Store a pick: Picks.set, awaited."""
        c = self._client
        gen = tenancy.picks_set(
            c._state,
            model,
            operation=operation,
            group=group,
            tenant=tenant,
            entity=entity,
            dry_run=dry_run,
            reason=reason,
            on_behalf_of=on_behalf_of,
        )
        return await c._run(gen)

    async def list(
        self,
        *,
        operation: str | None = None,
        group: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
    ) -> builtins.list[Pick]:
        """Every stored pick that matches: Picks.list, awaited."""
        c = self._client
        return await c._run(
            tenancy.picks_list(c._state, operation=operation, group=group, tenant=tenant, entity=entity)
        )

    async def delete(
        self,
        *,
        operation: str | None = None,
        group: str | None = None,
        tenant: str | None = None,
        entity: str | None = None,
        dry_run: bool = False,
        reason: str | None = None,
        on_behalf_of: str | None = None,
    ) -> dict[str, Any]:
        """Delete a stored pick: Picks.delete, awaited."""
        c = self._client
        gen = tenancy.picks_delete(
            c._state,
            operation=operation,
            group=group,
            tenant=tenant,
            entity=entity,
            dry_run=dry_run,
            reason=reason,
            on_behalf_of=on_behalf_of,
        )
        return await c._run(gen)
