# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""variables and prompt on a call (P7), and the bound prompt on a direct call (P8), through the clients and the
transport, with httpx.MockTransport for bobr and the vendor."""

from __future__ import annotations

import asyncio
import datetime
import json
from decimal import Decimal
from typing import Any

import httpx
import pytest

import bobr
from bobr._errors import InvalidOption
from bobr.transport import BobrTransport

URL = "http://bobr.test"
VENDOR = "https://vendor.test/v1"
TEXT_PROMPT: dict[str, Any] = {
    "name": "support/reply-system",
    "version": 4,
    "type": "text",
    "text": "Hello {{customer_name}}",
    "variables": [{"name": "customer_name"}],
    "hash": "h4",
}
CHAT_PROMPT: dict[str, Any] = {
    "name": "support/triage",
    "version": 2,
    "type": "chat",
    "messages": [
        {"role": "system", "content": "Sort for {{product}}."},
        {"role": "user", "content": "Ticket:"},
        {"placeholder": "messages"},
        {"placeholder": "notes"},
        {"role": "assistant", "content": "Category:"},
    ],
    "variables": [{"name": "product"}],
    "hash": "h2",
}
COMPLETION: dict[str, Any] = {
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hi."}, "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 12, "completion_tokens": 5},
}


def config(prompt: dict[str, Any] | None, settings: dict[str, Any] | None = None) -> dict[str, Any]:
    resolved: dict[str, Any] = {
        "operation": "support.reply",
        "group": "support",
        "variant": "default",
        "settings": settings or {},
        "model_name": "small-1",
        "model_version": 1,
        "model": {"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1"}]}]},
        "config_hash": "c1",
        "vendors": {"fake-a": {"adapter": "openai", "base_url": VENDOR}},
    }
    return {**resolved, "prompt": prompt} if prompt else resolved


class World:
    """bobr (up or refusing) and the vendor, with every request each saw."""

    def __init__(self, prompt: dict[str, Any] | None = None) -> None:
        self.down = False
        self.prompt = prompt
        self.settings: dict[str, Any] = {}  # the resolved config's settings
        self.bobr: list[httpx.Request] = []
        self.vendor: list[httpx.Request] = []

    def handle(self, request: httpx.Request) -> httpx.Response:
        if request.url.host == "vendor.test":
            self.vendor.append(request)
            return httpx.Response(200, json=COMPLETION)
        self.bobr.append(request)
        if request.url.path == "/admin/v1/resolve":
            return httpx.Response(200, json=config(self.prompt, self.settings))
        if self.down:
            raise httpx.ConnectError("refused", request=request)
        if json.loads(request.content).get("stream"):
            sse = 'data: {"choices":[{"index":0,"delta":{"content":"Hi."},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n'
            return httpx.Response(200, text=sse, headers={"Content-Type": "text/event-stream", "X-Bobr-Call-Id": "c1"})
        return httpx.Response(200, json=COMPLETION, headers={"X-Bobr-Call-Id": "c1"})

    def client(self) -> bobr.Client:
        c = bobr.Client(url=URL, key="k", vendor_keys={"fake-a": "sk-a"}, transport=httpx.MockTransport(self.handle))
        c.resolve("support.reply")
        self.down = True
        return c

    def chat(self) -> httpx.Request:
        """The last chat completion bobr saw: a background resolve may follow it."""
        return [r for r in self.bobr if r.url.path == "/v1/chat/completions"][-1]

    def vendor_body(self) -> dict[str, Any]:
        return json.loads(self.vendor[-1].content)


def test_variables_go_in_the_body() -> None:
    world = World()
    with bobr.Client(url=URL, key="k", transport=httpx.MockTransport(world.handle)) as client:
        client.call("support.reply", [{"role": "user", "content": "Hi"}], variables={"customer_name": "Ana", "n": 2})
        body = json.loads(world.chat().content)
        assert body["bobr_variables"] == {"customer_name": "Ana", "n": 2}
        with client.operation("support.reply", variables={"customer_name": "Bo"}).stream([]) as s:
            list(s)
        assert json.loads(world.chat().content)["bobr_variables"] == {"customer_name": "Bo"}
        client.call("support.reply", [])
        assert "bobr_variables" not in json.loads(world.chat().content)


def test_bad_variables_are_refused_before_sending() -> None:
    """P7 on the gateway path: a value that is not a string, a number or a boolean raises InvalidOption naming its
    variable, as on the direct path, and nothing is sent. NaN is not JSON either."""
    world = World()
    bad_values: list[dict[str, Any]] = [
        {"when": datetime.date(2026, 1, 1)},
        {"price": Decimal("1.5")},
        {"n": float("nan")},
        {"big": 10**400},
        {"none": None},
    ]
    with bobr.Client(url=URL, key="k", transport=httpx.MockTransport(world.handle)) as client:
        for bad in bad_values:
            with pytest.raises(InvalidOption) as e:
                client.call("support.reply", [], variables={"ok": "x", **bad})
            assert (e.value.code, e.value.status) == ("invalid", 0)
            assert e.value.message == f"variables {next(iter(bad))} must be strings, numbers or booleans"
            with pytest.raises(InvalidOption), client.stream("support.reply", [], variables=bad) as s:
                list(s)
        with pytest.raises(ValueError):
            client.call("support.reply", [], temperature=float("nan"))
    assert world.bobr == []


def test_prompt_sends_its_header() -> None:
    world = World()
    p = bobr.Prompt("support/reply-system", 3, "h3", False, label="production")
    with bobr.Client(url=URL, key="k", transport=httpx.MockTransport(world.handle)) as client:
        client.call("support.reply", [{"role": "user", "content": "Hi"}], prompt=p)
        assert world.chat().headers["x-bobr-prompt"] == "support/reply-system@3"
        fallback = bobr.Prompt("support/reply-system", 0, "", True, label="production")
        client.call("support.reply", [], prompt=fallback)
        assert "x-bobr-prompt" not in world.chat().headers
    assert bobr.headers("support.reply", prompt=p)["X-Bobr-Prompt"] == "support/reply-system@3"
    assert "X-Bobr-Prompt" not in bobr.headers("support.reply", prompt=fallback)


def test_direct_call_renders_the_bound_prompt() -> None:
    world = World(TEXT_PROMPT)
    with world.client() as client:
        hi: list[bobr.Message] = [{"role": "system", "content": "Be kind."}, {"role": "user", "content": "Hi"}]
        r = client.call("support.reply", hi, variables={"customer_name": "Ana"})
        assert r.via == "direct"
        body = world.vendor_body()
        assert body["messages"] == [{"role": "system", "content": "Hello Ana"}, *hi]
        assert "bobr_variables" not in world.vendor[-1].content.decode()
        row = client._state.queue[-1]  # pyright: ignore[reportPrivateUsage]
        assert (row.get("prompt_name"), row.get("prompt_version")) == ("support/reply-system", 4)
        with client.stream("support.reply", hi, variables={"customer_name": "Bo"}) as s:
            assert "".join(s) == "Hi."
        assert world.vendor_body()["messages"][0] == {"role": "system", "content": "Hello Bo"}


def test_direct_call_chat_placeholder() -> None:
    world = World(CHAT_PROMPT)
    with world.client() as client:
        mine: list[bobr.Message] = [
            {"role": "developer", "content": "Be polite."},
            {"role": "user", "content": "Charged twice."},
        ]
        client.call("support.reply", mine, variables={"product": "Widget"})
        assert world.vendor_body()["messages"] == [
            {"role": "system", "content": "Sort for Widget."},
            {"role": "developer", "content": "Be polite."},
            {"role": "user", "content": "Ticket:"},
            {"role": "user", "content": "Charged twice."},
            {"role": "assistant", "content": "Category:"},
        ]


def test_direct_call_missing_variable() -> None:
    world = World(TEXT_PROMPT)
    with world.client() as client:
        with pytest.raises(bobr.Error) as e:
            client.call("support.reply", [{"role": "user", "content": "Hi"}])
        assert (e.value.code, e.value.status, e.value.message) == ("invalid", 0, "missing variables: customer_name")
        with pytest.raises(bobr.Error, match="must be strings"):
            client.call("support.reply", [], variables={"customer_name": None})
        assert world.vendor == [] and client._state.queue == []  # pyright: ignore[reportPrivateUsage]

    async def main() -> None:
        world = World(TEXT_PROMPT)
        transport = httpx.MockTransport(world.handle)
        async with bobr.AsyncClient(url=URL, key="k", vendor_keys={"fake-a": "sk-a"}, transport=transport) as c:
            await c.resolve("support.reply")
            world.down = True
            with pytest.raises(bobr.Error, match="missing variables"):
                await c.call("support.reply", [])
            r = await c.call("support.reply", [], variables={"customer_name": "Ana"})
            assert r.via == "direct" and world.vendor_body()["messages"] == [{"role": "system", "content": "Hello Ana"}]

    asyncio.run(main())


@pytest.mark.parametrize(
    ("binding", "ref"),
    [
        ({"name": "support/reply-system", "version": 2}, "support/reply-system@v2"),
        ({"name": "support/reply-system", "label": "staging"}, "support/reply-system@staging"),
        ({"name": "support/reply-system"}, "support/reply-system@production"),
    ],
)
def test_direct_call_unserved_binding(binding: dict[str, Any], ref: str) -> None:
    """A binding the cached config holds no prompt for is one bobr could not serve: not_found, as the gateway
    answers, with nothing sent and no row queued."""
    world = World()
    world.settings = {"prompt": binding}
    with world.client() as client:
        with pytest.raises(bobr.Error) as e:
            client.call("support.reply", [{"role": "user", "content": "Hi"}], variables={"customer_name": "Ana"})
        assert (e.value.code, e.value.status) == ("not_found", 0)
        assert f"binds prompt {ref}, which bobr could not serve" in e.value.message
        with pytest.raises(bobr.Error, match="could not serve"), client.stream("support.reply", []) as s:
            list(s)
        assert world.vendor == [] and client._state.queue == []  # pyright: ignore[reportPrivateUsage]


def test_transport_reads_bobr_variables() -> None:
    world = World(TEXT_PROMPT)
    with world.client() as client:
        http = httpx.Client(transport=BobrTransport(client, httpx.MockTransport(world.handle)))
        headers = {**bobr.headers("support.reply"), "X-Bobr-Prompt": "support/other@7"}
        body = {"messages": [{"role": "user", "content": "Hi"}], "bobr_variables": {"customer_name": "Ana"}}
        resp = http.post(f"{URL}/v1/chat/completions", json=body, headers=headers)
        assert resp.status_code == 200 and resp.headers["bobr-via"] == "direct"
        assert world.vendor_body()["messages"][0] == {"role": "system", "content": "Hello Ana"}
        assert "bobr_variables" not in world.vendor[-1].content.decode()
        bad = {"messages": [], "bobr_variables": ["Ana"]}
        with pytest.raises(bobr.GatewayUnreachable, match="bobr_variables"):
            http.post(f"{URL}/v1/chat/completions", json=bad, headers=headers)
        assert len(world.vendor) == 1

    world = World()  # no bound prompt: variables are dropped, and the fetched prompt names the row
    with world.client() as client:
        http = httpx.Client(transport=BobrTransport(client, httpx.MockTransport(world.handle)))
        http.post(f"{URL}/v1/chat/completions", json=body, headers=headers)
        assert world.vendor_body()["messages"] == body["messages"]
        row = client._state.queue[-1]  # pyright: ignore[reportPrivateUsage]
        assert (row.get("prompt_name"), row.get("prompt_version")) == ("support/other", 7)
