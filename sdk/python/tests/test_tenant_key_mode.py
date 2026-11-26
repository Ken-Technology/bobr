# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""tenant_keys.set_mode: the PATCH that changes a tenant key's mode in place, with httpx.MockTransport in place of
the network."""

from __future__ import annotations

import asyncio
import json

import httpx
import pytest

import bobr

URL = "http://bobr.test"
WRITE = {"tenant_key": {"id": "k1", "tenant": "acme", "vendor": "fake-k", "mode": "exclusive"}, "change": {"id": 7}}


class Bobr:
    """bobr at bobr.test: every request it saw, and its answer to each."""

    def __init__(self, answer: httpx.Response | None = None) -> None:
        self.seen: list[httpx.Request] = []
        self.answer = answer or httpx.Response(200, json=WRITE)
        self.up = True

    def handler(self, request: httpx.Request) -> httpx.Response:
        request.read()
        self.seen.append(request)
        if not self.up:
            raise httpx.ConnectError("refused", request=request)
        return self.answer


def test_set_mode_sends_one_patch() -> None:
    world = Bobr()
    c = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(world.handler))
    assert c.tenant_keys.set_mode("acme", "fake-k", "exclusive", reason="acme pays its own way") == WRITE
    c.tenant_keys.set_mode("a/b", "fake k", "fallback", dry_run=True)
    c.close()
    patch, patch2 = world.seen
    assert (patch.method, str(patch.url)) == ("PATCH", f"{URL}/admin/v1/tenants/acme/keys/fake-k")
    assert json.loads(patch.content) == {"mode": "exclusive"}
    assert patch.headers["Authorization"] == "Bearer k"
    assert patch.headers["Content-Type"] == "application/json"
    assert patch.headers["X-Bobr-Reason"] == "acme pays its own way"
    assert patch2.url.raw_path == b"/admin/v1/tenants/a%2Fb/keys/fake%20k?dry_run=true"
    assert json.loads(patch2.content) == {"mode": "fallback"}
    assert "X-Bobr-Reason" not in patch2.headers


@pytest.mark.parametrize("mode", ["", "Exclusive", "shared"])
def test_set_mode_refuses_another_mode_before_sending(mode: str) -> None:
    world = Bobr()
    c = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(world.handler))
    with pytest.raises(ValueError, match="mode must be fallback or exclusive") as caught:
        c.tenant_keys.set_mode("acme", "fake-k", mode)
    assert isinstance(caught.value, bobr.Error)
    assert caught.value.code == "invalid"
    c.close()
    assert world.seen == []


def test_set_mode_errors() -> None:
    world = Bobr(httpx.Response(404, json={"error": {"code": "not_found", "message": "no live key"}}))
    c = bobr.Client(url=URL, key="k", transport=httpx.MockTransport(world.handler))
    with pytest.raises(bobr.InvalidRequest) as caught:
        c.tenant_keys.set_mode("acme", "fake-k", "fallback")
    assert (caught.value.code, caught.value.status) == ("not_found", 404)
    world.up = False
    with pytest.raises(bobr.GatewayUnreachable):
        c.tenant_keys.set_mode("acme", "fake-k", "fallback")
    c.close()
    assert len(world.seen) == 2  # each sent once, never retried


def test_async_set_mode() -> None:
    world = Bobr()

    async def go() -> None:
        c = bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(world.handler))
        assert await c.tenant_keys.set_mode("acme", "fake-k", "exclusive", reason="r") == WRITE
        with pytest.raises(ValueError):
            await c.tenant_keys.set_mode("acme", "fake-k", "both")
        await c.close()

    asyncio.run(go())
    (patch,) = world.seen
    assert (patch.method, str(patch.url)) == ("PATCH", f"{URL}/admin/v1/tenants/acme/keys/fake-k")
    assert json.loads(patch.content) == {"mode": "exclusive"}
