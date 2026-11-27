# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Tenancy: the pick and privacy options, payer and privacy on the answer, the final codes, the cache key, and the
tenant_keys and picks helpers, with httpx.MockTransport in place of the network."""

# pyright: reportPrivateUsage=false

from __future__ import annotations

import asyncio
import json
import logging
import os
from collections.abc import AsyncIterator, Callable, Iterator
from pathlib import Path
from typing import Any
from urllib.parse import parse_qsl

import httpx
import pytest

import bobr
from bobr._core import resolve
from bobr._core.state import CachedConfig
from bobr._core.tenancy import privacy_header
from bobr._types import Resolved
from bobr.transport import AsyncBobrTransport, BobrTransport

URL = "http://bobr.test"
MESSAGES: list[bobr.Message] = [{"role": "user", "content": "hi"}]
SECRET = "sk-secret-1"

COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}

BOBR_HEADERS = {"X-Bobr-Call-Id": "c1", "X-Bobr-Vendor": "fake-a", "X-Bobr-Model": "small-1"}
SSE = 'data: {"choices":[{"delta":{"content":"hi"}}]}\n\ndata: [DONE]\n\n'


def answer(request: httpx.Request) -> httpx.Response:
    """bobr's 200 answer to a call, or to a stream."""
    if request.headers.get("accept") == "text/event-stream":
        return httpx.Response(200, text=SSE, headers={**BOBR_HEADERS, "Content-Type": "text/event-stream"})
    return httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)


def config(vendor: str, model: str = "small-1") -> Resolved:
    """A resolved config whose first vendor is vendor, at https://<vendor>.test/v1."""
    return {
        "operation": "support.reply",
        "variant": "default",
        "model_name": model,
        "model": {"route": [{"vendors": [{"vendor": vendor, "vendor_model": model}]}]},
        "vendors": {vendor: {"adapter": "openai", "base_url": f"https://{vendor}.test/v1"}},
    }


class World:
    """bobr at bobr.test and the vendors at <name>.test: what each saw, and what bobr answers."""

    def __init__(self) -> None:
        self.up = True
        self.seen: list[httpx.Request] = []
        self.chat: Callable[[httpx.Request], httpx.Response] = answer
        self.admin: Callable[[httpx.Request], httpx.Response] = lambda r: httpx.Response(200, json={"ok": True})
        self.resolved: Callable[[httpx.Request], Resolved] = lambda r: config("fake-a")

    def handler(self, request: httpx.Request) -> httpx.Response:
        request.read()
        self.seen.append(request)
        if request.url.host != "bobr.test":
            return httpx.Response(200, json=COMPLETION)
        if not self.up:
            raise httpx.ConnectError("refused", request=request)
        path = request.url.path
        if path == "/v1/chat/completions":
            return self.chat(request)
        if path == "/admin/v1/resolve":
            return httpx.Response(200, json=self.resolved(request))
        if path == "/v1/ledger/calls":
            return httpx.Response(200, json={"inserted": 0, "skipped": 0})
        return self.admin(request)

    def to(self, host: str, path: str | None = None) -> list[httpx.Request]:
        return [r for r in self.seen if r.url.host == host and (path is None or r.url.path == path)]

    def chats(self) -> list[httpx.Request]:
        return self.to("bobr.test", "/v1/chat/completions")

    def vendors(self) -> list[httpx.Request]:
        return [r for r in self.seen if r.url.host != "bobr.test"]

    def admins(self) -> list[httpx.Request]:
        return [r for r in self.to("bobr.test") if r.url.path.startswith("/admin/v1/") and "resolve" not in r.url.path]


def client(world: World, **kw: Any) -> bobr.Client:
    args: dict[str, Any] = {"url": URL, "key": "k", "transport": httpx.MockTransport(world.handler)}
    args.update(kw)
    return bobr.Client(**args)


def body(request: httpx.Request) -> Any:
    return json.loads(request.content)


def query(request: httpx.Request) -> dict[str, str]:
    return dict(parse_qsl(request.url.query.decode()))


# ---- privacy_header ----


def test_privacy_header_fixed_order() -> None:
    p = bobr.PrivacyNeed(regions=["eu", "uk"], no_training=True, zdr=True)  # pyright: ignore[reportArgumentType]
    assert p.regions == ("eu", "uk")  # a list is kept as a tuple, so the dataclass stays hashable
    assert privacy_header(p) == "zdr, no-training, region=eu, region=uk"
    assert privacy_header(bobr.PrivacyNeed()) == ""
    assert privacy_header(None) == ""
    assert privacy_header(bobr.PrivacyNeed(no_training=True)) == "no-training"
    assert hash(p) == hash(bobr.PrivacyNeed(zdr=True, no_training=True, regions=("eu", "uk")))
    with pytest.raises(TypeError):
        bobr.PrivacyNeed(regions="eu")  # pyright: ignore[reportArgumentType]


@pytest.mark.parametrize(
    "regions",
    [
        [f"r{i}" for i in range(17)],
        ["eu", "us"] + [f"r{i}" for i in range(13)] + ["x"],  # 16 regions and zdr: 17 items
        [""],
        ["eu, us"],
        ["eu=1"],
        ["e u"],
        ["eu\n"],
        ["EU,zdr"],
    ],
)
def test_privacy_header_refuses_bad_input(regions: list[str]) -> None:
    p = bobr.PrivacyNeed(zdr=True, regions=tuple(regions))
    with pytest.raises(ValueError) as caught:
        privacy_header(p)
    err = caught.value
    assert isinstance(err, bobr.Error)  # README R2: an SDK error with code invalid and status 0
    assert (err.code, err.status) == ("invalid", 0)

    world = World()
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    with pytest.raises(ValueError):
        c.call("support.reply", MESSAGES, privacy=p)
    with pytest.raises(ValueError), c.stream("support.reply", MESSAGES, privacy=p) as s:
        list(s)
    with pytest.raises(ValueError):
        c.resolve("support.reply", privacy=p)
    with pytest.raises(ValueError):
        bobr.headers("support.reply", privacy=p)
    c.close()
    assert world.seen == []


def test_privacy_header_sixteen_items_pass() -> None:
    p = bobr.PrivacyNeed(zdr=True, no_training=True, regions=tuple(f"r{i}" for i in range(14)))
    assert len(privacy_header(p).split(", ")) == 16


# ---- the options and the answer fields ----


def test_call_sends_pick_and_privacy() -> None:
    world = World()
    c = client(world)
    c.call("support.reply", MESSAGES, pick="alt-1", privacy=bobr.PrivacyNeed(zdr=True))
    c.call("support.reply", MESSAGES)
    c.call("support.reply", MESSAGES, pick="", privacy=bobr.PrivacyNeed())
    with c.stream("support.reply", MESSAGES, pick="alt-1", privacy=bobr.PrivacyNeed(regions=("eu",))) as s:
        list(s)
    c.close()
    first, second, third, fourth = world.chats()
    assert first.headers["X-Bobr-Pick"] == "alt-1"
    assert first.headers["X-Bobr-Privacy"] == "zdr"
    for r in (second, third):
        assert "X-Bobr-Pick" not in r.headers
        assert "X-Bobr-Privacy" not in r.headers
    assert fourth.headers["X-Bobr-Pick"] == "alt-1"
    assert fourth.headers["X-Bobr-Privacy"] == "region=eu"
    assert "pick" not in body(first)  # headers only: the body stays the same
    assert "privacy" not in body(first)


def test_operation_handle_and_headers_carry_pick_and_privacy() -> None:
    world = World()
    c = client(world)
    op = c.operation("support.reply", pick="alt-1", privacy=bobr.PrivacyNeed(zdr=True))
    op.call(MESSAGES)
    op.call(MESSAGES, pick="alt-2", privacy=bobr.PrivacyNeed(no_training=True))
    c.close()
    first, second = world.chats()
    assert (first.headers["X-Bobr-Pick"], first.headers["X-Bobr-Privacy"]) == ("alt-1", "zdr")
    assert (second.headers["X-Bobr-Pick"], second.headers["X-Bobr-Privacy"]) == ("alt-2", "no-training")

    h = bobr.headers("support.reply", tenant="t1", pick="alt-1", privacy=bobr.PrivacyNeed(zdr=True, regions=("eu",)))
    assert h == {
        "X-Bobr-Operation": "support.reply",
        "X-Bobr-Tenant": "t1",
        "X-Bobr-Pick": "alt-1",
        "X-Bobr-Privacy": "zdr, region=eu",
    }
    assert bobr.headers("support.reply", pick="", privacy=bobr.PrivacyNeed()) == {"X-Bobr-Operation": "support.reply"}


def test_result_reads_payer_and_privacy() -> None:
    world = World()
    c = client(world)
    world.chat = lambda r: httpx.Response(
        200, json=COMPLETION, headers={**BOBR_HEADERS, "X-Bobr-Payer": "tenant", "X-Bobr-Privacy": "zdr, region=eu"}
    )
    r = c.call("support.reply", MESSAGES, privacy=bobr.PrivacyNeed(zdr=True, regions=("eu",)))
    assert (r.payer, r.privacy) == ("tenant", "zdr, region=eu")

    world.chat = lambda r: httpx.Response(
        200, text=SSE, headers={**BOBR_HEADERS, "Content-Type": "text/event-stream", "X-Bobr-Privacy": "zdr"}
    )
    with c.stream("support.reply", MESSAGES, privacy=bobr.PrivacyNeed(zdr=True)) as s:
        list(s)
    assert (s.result.payer, s.result.privacy) == ("", "zdr")  # bobr sends no X-Bobr-Payer on a stream

    world.chat = lambda r: httpx.Response(200, json=COMPLETION, headers=BOBR_HEADERS)
    r = c.call("support.reply", MESSAGES)
    assert (r.payer, r.privacy) == ("", "")
    c.close()


# ---- the final codes ----

FINAL = [
    ("privacy_unmet", 400, bobr.InvalidRequest),
    ("pick_not_allowed", 400, bobr.InvalidRequest),
    ("tenant_key_required", 400, bobr.InvalidRequest),
    ("tenant_key_rejected", 502, bobr.UpstreamError),
]


def test_final_codes_constants() -> None:
    want = {bobr.PRIVACY_UNMET, bobr.PICK_NOT_ALLOWED, bobr.TENANT_KEY_REQUIRED, bobr.TENANT_KEY_REJECTED}
    assert isinstance(bobr.FINAL_CODES, frozenset)
    assert set(bobr.FINAL_CODES) == want
    assert [c for c, _, _ in FINAL] == [
        bobr.PRIVACY_UNMET,
        bobr.PICK_NOT_ALLOWED,
        bobr.TENANT_KEY_REQUIRED,
        bobr.TENANT_KEY_REJECTED,
    ]


@pytest.mark.parametrize("with_call_id", [True, False])
@pytest.mark.parametrize(("code", "status", "cls"), FINAL)
def test_final_codes_never_fall_back(code: str, status: int, cls: type[bobr.Error], with_call_id: bool) -> None:
    world = World()
    headers = {"X-Bobr-Call-Id": "c9", "x-should-retry": "true"} if with_call_id else {"x-should-retry": "true"}
    world.chat = lambda r: httpx.Response(status, json={"error": {"code": code, "message": "no"}}, headers=headers)
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    c.resolve("support.reply")  # a cached config the direct call could use
    for attempt in ("call", "stream"):
        with pytest.raises(cls) as caught:
            if attempt == "call":
                c.call("support.reply", MESSAGES)
            else:
                with c.stream("support.reply", MESSAGES) as s:
                    list(s)
        err = caught.value
        assert (err.code, err.status, err.retryable) == (code, status, False)
        assert err.call_id == ("c9" if with_call_id else "")
    c.close()
    assert len(world.chats()) == 2  # sent once each, never retried
    assert world.vendors() == []


def test_proxy_json_answer_without_a_final_code_falls_back() -> None:
    world = World()
    world.chat = lambda r: httpx.Response(503, json={"error": {"code": "unavailable", "message": "down"}})
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    c.resolve("support.reply")
    assert c.call("support.reply", MESSAGES).via == "direct"
    with c.stream("support.reply", MESSAGES) as s:
        list(s)
    assert s.result.via == "direct"
    c.close()
    assert len(world.vendors()) == 2


REJECTED = json.dumps({"error": {"code": "tenant_key_rejected", "message": "refused"}}).encode()


def test_final_code_through_the_transport_is_not_down() -> None:
    world = World()
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    c.resolve("support.reply")
    # A streamed body, so the transport reads it before it decides the gateway is down.
    gateway = httpx.MockTransport(
        lambda r: httpx.Response(502, headers={"Content-Type": "application/json"}, content=iter([REJECTED]))
    )
    http = httpx.Client(transport=BobrTransport(c, gateway))
    resp = http.post(f"{URL}/v1/chat/completions", json={"messages": MESSAGES}, headers=bobr.headers("support.reply"))
    assert resp.status_code == 502
    assert resp.json()["error"]["code"] == "tenant_key_rejected"
    assert world.vendors() == []
    http.close()
    c.close()


def test_final_code_through_the_async_transport_is_not_down() -> None:
    world = World()

    async def rejected() -> AsyncIterator[bytes]:
        yield REJECTED

    gateway = httpx.MockTransport(
        lambda r: httpx.Response(502, headers={"Content-Type": "application/json"}, content=rejected())
    )

    async def go() -> httpx.Response:
        c = bobr.AsyncClient(
            url=URL, key="k", vendor_keys={"fake-a": "sk-a"}, transport=httpx.MockTransport(world.handler)
        )
        await c.resolve("support.reply")
        http = httpx.AsyncClient(transport=AsyncBobrTransport(c, gateway))
        resp = await http.post(
            f"{URL}/v1/chat/completions", json={"messages": MESSAGES}, headers=bobr.headers("support.reply")
        )
        await http.aclose()
        await c.close()
        return resp

    resp = asyncio.run(go())
    assert resp.status_code == 502
    assert resp.json()["error"]["code"] == "tenant_key_rejected"
    assert world.vendors() == []


def test_stream_reads_at_most_64_kib_of_a_proxy_status() -> None:
    pulled = 0

    def huge() -> Iterator[bytes]:  # a JSON body with a final code, far longer than any of bobr's errors
        nonlocal pulled
        head = b'{"error":{"code":"tenant_key_rejected","message":"'
        pad = b"x" * 1024
        for part in (head, *([pad] * 1024), b'"}}'):
            pulled += 1
            yield part

    world = World()
    world.chat = lambda r: httpx.Response(502, headers={"Content-Type": "application/json"}, content=huge())
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    c.resolve("support.reply")
    with c.stream("support.reply", MESSAGES) as s:
        list(s)
    c.close()
    assert pulled <= 66  # 64 KiB and the head, never the whole body
    assert s.result.via == "direct"  # cut, the body holds no final code: a proxy's status, so the gateway is down
    assert len(world.vendors()) == 1


# ---- the cache key ----


def test_cache_key_holds_pick_and_privacy() -> None:
    assert resolve.cache_key("op", "t", "e", "v") == "op\u0000t\u0000e\u0000v"  # unchanged without either
    assert resolve.cache_key("op", "t", "e", "v", "alt-1", "") == "op\u0000t\u0000e\u0000v\u0000alt-1\u0000"
    assert resolve.cache_key("op", None, None, None, None, "zdr") == "op\u0000\u0000\u0000\u0000\u0000zdr"

    world = World()
    world.resolved = lambda r: config("fake-z") if query(r).get("privacy") == "zdr" else config("fake-a")
    c = client(world, vendor_keys={"fake-a": "sk-a", "fake-z": "sk-z"})
    c.resolve("support.reply")
    c.resolve("support.reply", privacy=bobr.PrivacyNeed(zdr=True))
    c.resolve("support.reply", pick="alt-1", tenant="t1")
    resolves = world.to("bobr.test", "/admin/v1/resolve")
    assert "privacy" not in query(resolves[0])
    assert query(resolves[1])["privacy"] == "zdr"
    assert query(resolves[2])["pick"] == "alt-1"
    assert len(c._state.configs) == 3

    world.up = False
    r = c.call("support.reply", MESSAGES, privacy=bobr.PrivacyNeed(zdr=True))
    assert (r.via, r.vendor, r.payer, r.privacy) == ("direct", "fake-z", "", "")
    r = c.call("support.reply", MESSAGES)
    assert (r.via, r.vendor) == ("direct", "fake-a")
    with pytest.raises(bobr.GatewayUnreachable) as caught:
        c.call("support.reply", MESSAGES, privacy=bobr.PrivacyNeed(no_training=True))
    assert "no config is cached" in caught.value.message
    assert 'privacy "no-training"' in caught.value.message
    with pytest.raises(bobr.GatewayUnreachable):
        c.call("support.reply", MESSAGES, pick="alt-2")
    c.close()
    assert [r.url.host for r in world.vendors()] == ["fake-z.test", "fake-a.test"]


def test_refresh_resolves_with_pick_and_privacy() -> None:
    world = World()
    c = client(world)
    c.call("support.reply", MESSAGES, tenant="t1", pick="alt-1", privacy=bobr.PrivacyNeed(zdr=True, regions=("eu",)))
    c.flush()
    (refresh,) = world.to("bobr.test", "/admin/v1/resolve")
    q = query(refresh)
    assert (q["tenant"], q["pick"], q["privacy"]) == ("t1", "alt-1", "zdr, region=eu")
    key = resolve.cache_key("support.reply", "t1", None, None, "alt-1", "zdr, region=eu")
    assert set(c._state.configs) == {key}
    c.close()


def test_old_config_file_entries_still_read(tmp_path: Path) -> None:
    path = tmp_path / "bobr-config.json"
    old_key = "support.reply\u0000\u0000\u0000"  # written before pick and privacy were in the key
    path.write_text(json.dumps({old_key: {"resolved": config("fake-a"), "at": 1}}))
    os.chmod(path, 0o600)
    world = World()
    world.up = False
    c = client(world, vendor_keys={"fake-a": "sk-a"}, config_path=str(path))
    assert list(c._state.configs) == [old_key]
    r = c.call("support.reply", MESSAGES)
    assert (r.via, r.vendor) == ("direct", "fake-a")
    with pytest.raises(bobr.GatewayUnreachable):
        c.call("support.reply", MESSAGES, privacy=bobr.PrivacyNeed(zdr=True))  # never served by the old entry
    c.close()
    assert len(world.vendors()) == 1


def test_transport_reads_pick_and_privacy_headers() -> None:
    world = World()
    c = client(world, vendor_keys={"fake-a": "sk-a", "fake-z": "sk-z"})
    c._state.configs[resolve.cache_key("support.reply", None, None, None)] = CachedConfig(config("fake-a"), 1)
    zdr_key = resolve.cache_key("support.reply", None, None, None, "alt-1", "zdr, region=eu")
    c._state.configs[zdr_key] = CachedConfig(config("fake-z", "alt-1"), 1)
    refused = httpx.MockTransport(lambda r: (_ for _ in ()).throw(httpx.ConnectError("refused", request=r)))
    http = httpx.Client(transport=BobrTransport(c, refused))
    headers = bobr.headers("support.reply", pick="alt-1", privacy=bobr.PrivacyNeed(zdr=True, regions=("eu",)))
    lower = {k.lower(): v for k, v in headers.items()}  # names in any case
    resp = http.post(f"{URL}/v1/chat/completions", json={"messages": MESSAGES}, headers=lower)
    assert resp.status_code == 200
    assert resp.headers["X-Bobr-Vendor"] == "fake-z"
    with pytest.raises(bobr.GatewayUnreachable):
        http.post(
            f"{URL}/v1/chat/completions",
            json={"messages": MESSAGES},
            headers={**headers, "X-Bobr-Privacy": "zdr, sovereign"},  # an item this SDK cannot read
        )
    http.close()
    c.close()
    assert [r.url.host for r in world.vendors()] == ["fake-z.test"]


# ---- the admin helpers ----


def test_tenant_keys_set_sends_the_key_once_and_hides_it(caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.DEBUG)
    world = World()
    answer = {"tenant_key": {"id": "k1", "tenant": "acme", "vendor": "fake-k", "hint": "et-1"}, "change": {"id": 3}}
    world.admin = lambda r: httpx.Response(200, json=answer)
    c = client(world, key="bobr-key")
    got = c.tenant_keys.set("acme", "fake-k", SECRET, verify=False)
    assert got == answer
    (put,) = world.admins()
    assert (put.method, str(put.url)) == ("PUT", f"{URL}/admin/v1/tenants/acme/keys/fake-k")
    assert put.headers["Authorization"] == "Bearer bobr-key"
    assert body(put) == {"key": SECRET, "verify": False}
    assert "X-Bobr-Reason" not in put.headers

    privacy = bobr.PrivacyNeed(zdr=True, no_training=True, regions=("eu-west-1",))
    evidence = "the account's zero-retention addendum"
    c.tenant_keys.set(
        "acme", "fake-k", SECRET, mode="exclusive", privacy=privacy, evidence=evidence, dry_run=True, reason="onboard"
    )
    put = world.admins()[-1]
    assert body(put) == {
        "key": SECRET,
        "verify": True,
        "mode": "exclusive",
        "privacy": {"zdr": "account", "no_training": "account", "regions": ["eu-west-1"], "evidence": evidence},
    }
    assert query(put) == {"dry_run": "true"}
    assert put.headers["X-Bobr-Reason"] == "onboard"
    c.tenant_keys.set("acme", "fake-k", SECRET, evidence=evidence)  # bobr refuses evidence with no claim, not the SDK
    assert body(world.admins()[-1])["privacy"] == {"evidence": evidence}

    # bobr never echoes a key; a proxy in front of it might. The key stays out of the error either way.
    world.admin = lambda r: httpx.Response(403, json={"error": {"code": "forbidden", "message": f"bad {SECRET}"}})
    with pytest.raises(bobr.AuthError) as caught:
        c.tenant_keys.set("acme", "fake-k", SECRET)
    assert caught.value.code == "forbidden"
    assert SECRET not in str(caught.value)
    assert SECRET not in repr(caught.value)
    assert SECRET not in caught.value.message
    assert caught.value.__cause__ is None and caught.value.__context__ is None
    assert SECRET not in repr(c)
    assert SECRET not in repr(c.tenant_keys)
    assert SECRET not in repr(c.picks)
    c.close()
    assert SECRET not in caplog.text
    assert len(world.admins()) == 4


def test_tenant_keys_list_and_revoke() -> None:
    world = World()
    keys = [{"id": "k1", "tenant": "acme", "vendor": "fake-k", "hint": "et-1", "health": {"calls_30d": 2}}]
    world.admin = lambda r: httpx.Response(200, json={"keys": keys, "next_cursor": ""})
    c = client(world)
    assert c.tenant_keys.list("acme") == keys
    world.admin = lambda r: httpx.Response(200, json={"tenant_key": keys[0], "change": None})
    assert c.tenant_keys.revoke("acme", "fake-k", dry_run=True, reason="gone") == {
        "tenant_key": keys[0],
        "change": None,
    }
    c.tenant_keys.revoke("a/b", "fake k")
    world.admin = lambda r: httpx.Response(200, json={"keys": [], "next_cursor": ""})
    assert c.tenant_keys.list("a/b") == []
    c.close()
    get, delete, delete2, get2 = world.admins()
    assert (get.method, str(get.url)) == ("GET", f"{URL}/admin/v1/tenants/acme/keys")
    assert (delete.method, str(delete.url)) == ("DELETE", f"{URL}/admin/v1/tenants/acme/keys/fake-k?dry_run=true")
    assert delete.headers["X-Bobr-Reason"] == "gone"
    assert delete.content == b""
    assert delete2.url.raw_path == b"/admin/v1/tenants/a%2Fb/keys/fake%20k"
    assert "X-Bobr-Reason" not in delete2.headers
    assert get2.url.raw_path == b"/admin/v1/tenants/a%2Fb/keys"


def test_writes_carry_on_behalf_of() -> None:
    world = World()
    world.admin = lambda r: httpx.Response(200, json={"tenant_key": {"id": "k1"}, "change": None})
    c = client(world)
    who = "ana@example.com"
    c.tenant_keys.set("acme", "fake-k", SECRET, reason="r", on_behalf_of=who)
    c.tenant_keys.set_mode("acme", "fake-k", "exclusive", reason="r", on_behalf_of=who)
    c.tenant_keys.revoke("acme", "fake-k", reason="r", on_behalf_of=who)
    c.picks.set("alt-1", group="support", reason="r", on_behalf_of=who)
    c.picks.delete(group="support", reason="r", on_behalf_of=who)
    c.picks.delete(group="support", reason="r")
    c.close()
    sent = [r.headers.get("X-Bobr-On-Behalf-Of") for r in world.admins()]
    assert sent == [who] * 5 + [None]

    async def go() -> None:
        a = bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(world.handler))
        await a.tenant_keys.set("acme", "fake-k", SECRET, reason="r", on_behalf_of=who)
        await a.tenant_keys.set_mode("acme", "fake-k", "fallback", reason="r", on_behalf_of=who)
        await a.tenant_keys.revoke("acme", "fake-k", reason="r", on_behalf_of=who)
        await a.picks.set("alt-1", group="support", reason="r", on_behalf_of=who)
        await a.picks.delete(group="support", reason="r", on_behalf_of=who)
        await a.close()

    world.seen.clear()
    asyncio.run(go())
    assert [r.headers.get("X-Bobr-On-Behalf-Of") for r in world.admins()] == [who] * 5


def test_lists_read_every_page() -> None:
    world = World()
    pages = {
        "": {"keys": [{"id": "k1"}], "next_cursor": "c1"},
        "c1": {"keys": [{"id": "k2"}], "next_cursor": "c2"},
        "c2": {"keys": [{"id": "k3"}], "next_cursor": ""},
    }
    world.admin = lambda r: httpx.Response(200, json=pages[query(r).get("cursor", "")])
    c = client(world)
    assert c.tenant_keys.list(vendor="fake-k") == [{"id": "k1"}, {"id": "k2"}, {"id": "k3"}]
    got = [(r.url.path, query(r)) for r in world.admins()]
    assert got == [
        ("/admin/v1/tenant-keys", {"vendor": "fake-k"}),  # no tenant: every tenant's keys
        ("/admin/v1/tenant-keys", {"vendor": "fake-k", "cursor": "c1"}),
        ("/admin/v1/tenant-keys", {"vendor": "fake-k", "cursor": "c2"}),
    ]
    world.seen.clear()
    world.admin = lambda r: httpx.Response(200, json={"picks": [{"model": "alt-1"}], "next_cursor": "same"})
    assert c.picks.list(group="support") == [{"model": "alt-1"}] * 2  # a cursor that comes back again ends it
    assert [query(r) for r in world.admins()] == [{"group": "support"}, {"group": "support", "cursor": "same"}]

    async def go() -> list[Any]:
        a = bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(world.handler))
        world.admin = lambda r: httpx.Response(200, json=pages[query(r).get("cursor", "")])
        keys = await a.tenant_keys.list("acme")
        await a.close()
        return keys

    world.seen.clear()
    assert asyncio.run(go()) == [{"id": "k1"}, {"id": "k2"}, {"id": "k3"}]
    assert {r.url.path for r in world.admins()} == {"/admin/v1/tenants/acme/keys"}
    c.close()


def test_picks_helpers() -> None:
    world = World()
    pick = {"operation": "support.pickable", "tenant": "t2", "model": "alt-1"}
    world.admin = lambda r: httpx.Response(200, json={"pick": pick, "change": {"id": 1}})
    c = client(world)
    assert c.picks.set("alt-1", operation="support.pickable", tenant="t2") == {"pick": pick, "change": {"id": 1}}
    c.picks.delete(group="support", tenant="t2", dry_run=True, reason="reset")
    world.admin = lambda r: httpx.Response(200, json={"picks": [pick], "next_cursor": ""})
    assert c.picks.list(tenant="t2", operation="support.pickable") == [pick]
    bads: list[dict[str, Any]] = [{}, {"operation": "a", "group": "b"}, {"operation": "", "group": ""}]
    for bad in bads:
        with pytest.raises(ValueError):
            c.picks.set("alt-1", **bad)
        with pytest.raises(ValueError):
            c.picks.delete(**bad)
    c.close()
    put, delete, get = world.admins()
    assert (put.method, str(put.url)) == ("PUT", f"{URL}/admin/v1/picks")
    assert body(put) == {"operation": "support.pickable", "tenant": "t2", "model": "alt-1"}
    assert "X-Bobr-Reason" not in put.headers
    assert (delete.method, str(delete.url)) == ("DELETE", f"{URL}/admin/v1/picks?group=support&tenant=t2&dry_run=true")
    assert delete.headers["X-Bobr-Reason"] == "reset"
    assert (get.method, str(get.url)) == ("GET", f"{URL}/admin/v1/picks?tenant=t2&operation=support.pickable")


def test_helpers_raise_bobr_errors() -> None:
    world = World()
    world.admin = lambda r: httpx.Response(
        404, json={"error": {"code": "not_found", "message": "no key"}}, headers={"X-Bobr-Call-Id": "a1"}
    )
    c = client(world)
    with pytest.raises(bobr.InvalidRequest) as caught:
        c.tenant_keys.revoke("acme", "fake-k")
    assert (caught.value.code, caught.value.status, caught.value.call_id) == ("not_found", 404, "a1")
    world.admin = lambda r: httpx.Response(200, text="[1]")
    with pytest.raises(bobr.BadResponse):
        c.picks.list()
    c.close()


def test_helpers_need_bobr() -> None:
    world = World()
    c = client(world, vendor_keys={"fake-a": "sk-a"})
    c.resolve("support.reply")
    helpers: list[Callable[[], object]] = [
        lambda: c.tenant_keys.set("acme", "fake-k", SECRET),
        lambda: c.tenant_keys.list("acme"),
        lambda: c.tenant_keys.revoke("acme", "fake-k"),
        lambda: c.picks.set("alt-1", group="support"),
        lambda: c.picks.list(),
        lambda: c.picks.delete(operation="support.pickable", entity="e1"),
    ]
    world.up = False
    for helper in helpers:
        with pytest.raises(bobr.GatewayUnreachable) as caught:
            helper()
        assert SECRET not in str(caught.value)
    world.up = True
    world.admin = lambda r: httpx.Response(503, text="gateway unavailable")  # a proxy: no X-Bobr-Call-Id
    for helper in helpers:
        with pytest.raises(bobr.GatewayUnreachable):
            helper()
    c.close()
    assert world.vendors() == []
    assert len(world.admins()) == 12  # each helper sent once in each round


def test_async_helpers() -> None:
    world = World()
    keys_answer = {"tenant_key": {"id": "k1"}, "change": None}

    def admin(r: httpx.Request) -> httpx.Response:
        if r.method == "GET" and r.url.path == "/admin/v1/picks":
            return httpx.Response(200, json={"picks": [{"model": "alt-1"}], "next_cursor": ""})
        if r.method == "GET":
            return httpx.Response(200, json={"keys": [{"id": "k1", "hint": "et-1"}], "next_cursor": ""})
        return httpx.Response(200, json=keys_answer)

    world.admin = admin

    async def go() -> None:
        c = bobr.AsyncClient(url=URL, key="k", transport=httpx.MockTransport(world.handler))
        assert SECRET not in repr(c.tenant_keys)
        privacy = bobr.PrivacyNeed(zdr=True)
        got = await c.tenant_keys.set(
            "acme", "fake-k", SECRET, verify=False, mode="exclusive", privacy=privacy, evidence="addendum"
        )
        assert got == keys_answer
        assert await c.tenant_keys.list("acme") == [{"id": "k1", "hint": "et-1"}]
        assert await c.picks.list(group="support") == [{"model": "alt-1"}]
        assert await c.picks.set("alt-1", group="support", entity="e1") == keys_answer
        assert await c.picks.delete(group="support", entity="e1") == keys_answer
        assert await c.tenant_keys.revoke("acme", "fake-k") == keys_answer
        with pytest.raises(ValueError):
            await c.picks.set("alt-1")
        r = await c.call("support.reply", MESSAGES, pick="alt-1", privacy=bobr.PrivacyNeed(zdr=True))
        assert r.via == "gateway"
        await c.close()

    asyncio.run(go())
    put = world.admins()[0]
    assert (put.method, str(put.url)) == ("PUT", f"{URL}/admin/v1/tenants/acme/keys/fake-k")
    assert body(put) == {
        "key": SECRET,
        "verify": False,
        "mode": "exclusive",
        "privacy": {"zdr": "account", "evidence": "addendum"},
    }
    get = world.admins()[2]
    assert (get.method, str(get.url)) == ("GET", f"{URL}/admin/v1/picks?group=support")
    (chat,) = world.chats()
    assert (chat.headers["X-Bobr-Pick"], chat.headers["X-Bobr-Privacy"]) == ("alt-1", "zdr")
