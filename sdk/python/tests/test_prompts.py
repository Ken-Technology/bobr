# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Prompts (P1 to P6): the render vectors every SDK shares, the values, and client.prompts with its memory
cache, background refresh, fallback, disk copy and preload, through both clients with httpx.MockTransport."""

from __future__ import annotations

import asyncio
import hashlib
import json
import os
import re
import stat
import threading
from collections.abc import Generator
from pathlib import Path
from typing import Any, cast
from urllib.parse import parse_qs, unquote

import httpx
import pytest

import bobr
from bobr._core import prompts
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, Spawn
from bobr._core.state import CachedPrompt, new_state
from bobr._types import ResolvedPrompt

URL = "http://bobr.test"
VECTORS = Path(__file__).resolve().parents[3] / "sdk" / "testcases" / "prompts" / "render.json"
NAME = "support/reply-system"
TEXT = "You answer for {{product}}. The customer is {{customer_name}}."


def load_vectors() -> list[dict[str, Any]]:
    return cast(list[dict[str, Any]], json.loads(VECTORS.read_text())["cases"])


def version(n: int, text: str = TEXT, name: str = NAME) -> ResolvedPrompt:
    return ResolvedPrompt(
        name=name,
        version=n,
        label="production",
        type="text",
        text=text,
        messages=[],
        variables=[{"name": "customer_name"}, {"name": "product"}],
        hash=f"h{n}",
    )


class Bobr:
    """A fake bobr: the prompt at each label, the requests it saw, and refuse or status to break it."""

    def __init__(self) -> None:
        self.prompts: dict[str, ResolvedPrompt] = {NAME: version(1)}
        self.seen: list[httpx.Request] = []
        self.refuse = False
        self.status = 0  # answer every request with this status, when set
        self.hold: threading.Event | None = None  # block each refresh until set

    def handle(self, request: httpx.Request) -> httpx.Response:
        self.seen.append(request)
        if self.refuse:
            raise httpx.ConnectError("refused", request=request)
        if self.status:
            return httpx.Response(self.status, json={"error": {"code": "not_found", "message": "no such prompt"}})
        if request.headers.get("if-none-match") and self.hold is not None:
            self.hold.wait(5)
        path = request.url.raw_path.decode().split("?")[0]
        if path == "/v1/prompts":
            return httpx.Response(200, json={"prompts": list(self.prompts.values())})
        p = self.prompts.get(unquote(path.removeprefix("/v1/prompts/")))
        if p is None:
            return httpx.Response(404, json={"error": {"code": "not_found", "message": "no such prompt"}})
        etag = f'"{p.get("hash")}"'
        if request.headers.get("if-none-match") == etag:
            return httpx.Response(304, headers={"ETag": etag})
        return httpx.Response(200, json=p, headers={"ETag": etag})

    def client(self, **kw: Any) -> bobr.Client:
        return bobr.Client(url=URL, key="k", transport=httpx.MockTransport(self.handle), **kw)

    def gets(self) -> list[httpx.Request]:
        return [r for r in self.seen if r.url.path.startswith("/v1/prompts/")]


# ---- The template language ----


@pytest.mark.parametrize("vector", load_vectors(), ids=lambda v: str(v["name"]))
def test_render_vectors(vector: dict[str, Any]) -> None:
    template = cast(str, vector["template"])
    declared = vector.get("declared")
    if declared is None:  # as the runner: every variable the template uses, required
        declared = [{"name": n} for n in dict.fromkeys(re.findall(r"\{\{ *([A-Za-z0-9_]+) *\}\}", template))]
    if "output" in vector:
        assert prompts.render_template(template, declared, vector["variables"]) == vector["output"]
        return
    with pytest.raises(bobr.Error) as e:
        prompts.render_template(template, declared, vector["variables"])
    assert (e.value.code, e.value.status) == ("invalid", 0)
    if vector["error"]["code"] == "missing_variable":
        assert e.value.message == "missing variables: " + ", ".join(vector["error"]["names"])


def test_values_are_not_rescanned() -> None:
    assert prompts.render_template("{{ a }}{{b}}", [], {"a": "{{b}}", "b": "x"}) == "{{b}}x"


def test_json_values() -> None:
    cases = [(True, "true"), (False, "false"), (3, "3"), (1.0, "1"), (0.1, "0.1"), (1e21, "1e+21"), (1e-7, "1e-7")]
    cases += [(-0.5, "-0.5"), (-0.0, "0"), (1.5e300, "1.5e+300"), (123456789012345680000.0, "123456789012345680000")]
    cases += [(0.000001, "0.000001"), (1e16, "10000000000000000"), (2.5e-8, "2.5e-8")]
    for value, text in cases:
        assert prompts.json_value(value) == text, value
    bad_values: list[object] = [None, {}, [], float("nan"), float("inf")]
    for bad in bad_values:
        with pytest.raises(bobr.Error) as e:
            prompts.json_value(bad)
        assert e.value.code == "invalid"


def test_missing_required_names_all() -> None:
    p = bobr.Prompt("t", 1, "h", False, raw=ResolvedPrompt(type="text", text="{{a}} {{b}}", variables=[]))
    with pytest.raises(bobr.Error) as e:
        p.render()
    assert (e.value.code, e.value.status, e.value.message) == ("invalid", 0, "missing variables: a, b")
    chat = ResolvedPrompt(
        type="chat",
        messages=[{"role": "system", "content": "For {{product}}."}, {"placeholder": "messages"}],
        variables=[{"name": "tone", "required": False, "default": "calm"}],
    )
    out = bobr.Prompt("c", 1, "h", False, type="chat", raw=chat).render({"product": 3})
    assert out == [{"role": "system", "content": "For 3."}]


# ---- The cache ----


def test_get_caches_then_revalidates() -> None:
    world = Bobr()
    with world.client() as client:
        p = client.prompts.get(NAME)
        assert (p.name, p.version, p.label, p.hash, p.is_fallback, p.type) == (
            NAME,
            1,
            "production",
            "h1",
            False,
            "text",
        )
        assert p.text == TEXT and p.variables == version(1).get("variables") and p.messages == []
        client.prompts.get(NAME)
        assert len(world.gets()) == 1  # fresh: no request
        first = world.gets()[0]
        assert first.url.raw_path.decode() == "/v1/prompts/support%2Freply-system?label=production"
        assert first.headers["authorization"] == "Bearer k" and "if-none-match" not in first.headers

    world = Bobr()
    with world.client(prompt_ttl=0) as client:
        client.prompts.get(NAME)
        assert client.prompts.get(NAME).version == 1  # stale: returned at once, refreshed in the background
        client.flush()
        assert len(world.gets()) == 2 and world.gets()[1].headers["if-none-match"] == '"h1"'  # a 304
        world.prompts[NAME] = version(2, "You reply.")
        assert client.prompts.get(NAME).version == 1
        client.flush()
        p = client.prompts.get(NAME)
        assert (p.version, p.text) == (2, "You reply.")
        assert client.prompts.get(NAME, version=2).label == ""
        assert world.gets()[-1].url.params["version"] == "2"


def run(gen: Generator[Effect, Any, Any], spawned: list[Spawn]) -> Any:
    """Run a core generator: every request is answered 200 with version 1, each Spawn is kept and not run."""
    answer: Any = None
    try:
        while True:
            effect = gen.send(answer)
            if isinstance(effect, Spawn):
                spawned.append(effect)
            answer = HTTPResponse(200, {}, json.dumps(version(1)).encode()) if isinstance(effect, HTTPRequest) else None
    except StopIteration as stop:
        return stop.value


def test_one_refresh_per_key() -> None:
    state = new_state(URL, "k", None, None, 60.0, 300.0, None)
    for key in (f"{NAME}@production", f"{NAME}@staging", f"{NAME}@productions"):
        state.prompts[key] = CachedPrompt(version(1), '"h1"', 0)  # stale
    spawned: list[Spawn] = []
    run(prompts.get(state, NAME), spawned)
    run(prompts.get(state, NAME), spawned)
    assert len(spawned) == 1 and state.prompt_refreshing == {f"{NAME}@production"}
    run(prompts.get(state, NAME, label="staging"), spawned)
    assert len(spawned) == 2
    run(spawned[0].gen, [])  # the refresh ends: the key may refresh again
    assert state.prompt_refreshing == {f"{NAME}@staging"}

    world = Bobr()  # through the client: the second stale get finds the first refresh in flight
    world.hold = threading.Event()
    with world.client(prompt_ttl=0) as client:
        client.prompts.get(NAME)
        client.prompts.get(NAME)
        client.prompts.get(NAME)
        world.hold.set()
        client.flush()
        assert len(world.gets()) == 2


def test_stale_served_while_bobr_is_down() -> None:
    world = Bobr()
    with world.client(prompt_ttl=0) as client:
        client.prompts.get(NAME)
        world.refuse = True
        p = client.prompts.get(NAME, fallback="Default.")
        assert (p.version, p.is_fallback, p.text) == (1, False, TEXT)
        client.flush()
        assert client.prompts.get(NAME).version == 1


def test_cold_cache_fallback() -> None:
    world = Bobr()
    world.refuse = True
    with world.client() as client:
        p = client.prompts.get(NAME, fallback="Hi {{name}}")
        assert (p.is_fallback, p.version, p.hash, p.label, p.type) == (True, 0, "", "production", "text")
        assert p.variables == [{"name": "name"}]
        assert p.render({"name": "Ana"}) == "Hi Ana"
        chat = client.prompts.get(NAME, fallback=[{"role": "system", "content": "Be brief."}])
        assert (chat.type, chat.messages, chat.variables) == ("chat", [{"role": "system", "content": "Be brief."}], [])
        with pytest.raises(bobr.GatewayUnreachable) as e:
            client.prompts.get(NAME)
        assert (e.value.code, e.value.status) == ("gateway_unreachable", 0)
        world.refuse, world.status = False, 503  # a proxy's 503 without X-Bobr-Call-Id: down
        assert client.prompts.get(NAME, fallback="Hi").is_fallback
        world.status = 404
        with pytest.raises(bobr.InvalidRequest) as e2:
            client.prompts.get(NAME, fallback="Hi")
        assert (e2.value.code, e2.value.status) == ("not_found", 404)
        with pytest.raises(ValueError):
            client.prompts.get(NAME, label="production", version=1)
    assert len(world.gets()) == 5  # no fallback was stored, and label with version was not sent


def test_disk_copy_survives_restart(tmp_path: Path) -> None:
    folder = tmp_path / "prompts"
    world = Bobr()
    with world.client(cache_dir=folder) as client:
        client.prompts.get(NAME)
    path = folder / (hashlib.sha256(f"{NAME}@production".encode()).hexdigest() + ".json")
    saved = json.loads(path.read_text())
    assert (saved["key"], saved["etag"], saved["prompt"]) == (f"{NAME}@production", '"h1"', version(1))
    assert saved["fetched_at"].endswith("Z")
    if os.name == "posix":
        assert stat.S_IMODE(path.stat().st_mode) == 0o600 and stat.S_IMODE(folder.stat().st_mode) == 0o700
    (folder / "bad.json").write_text("{not json")
    world.refuse = True
    with world.client(cache_dir=str(folder), prompt_ttl=0) as client:
        p = client.prompts.get(NAME)
        assert (p.version, p.is_fallback, p.text) == (1, False, TEXT)
        client.flush()  # the refresh of a disk copy gets no answer, and keeps it
    with world.client() as client, pytest.raises(bobr.GatewayUnreachable):
        client.prompts.get(NAME)  # no cache_dir: nothing cached
    if os.name == "posix":
        path.chmod(0o644)  # another user may read it: ignored
        with world.client(cache_dir=folder) as client, pytest.raises(bobr.GatewayUnreachable):
            client.prompts.get(NAME)


def test_preload_fills_every_key(tmp_path: Path) -> None:
    world = Bobr()
    world.prompts["support/tone"] = version(1, "Be brief.", "support/tone")
    with world.client(cache_dir=tmp_path) as client:
        assert client.prompts.preload(label="production") == 2
        assert [r.url.raw_path.decode() for r in world.seen] == ["/v1/prompts?label=production"]
        world.refuse = True
        assert client.prompts.get("support/tone").text == "Be brief."
        assert client.prompts.get(NAME).version == 1
        assert len(world.seen) == 1
        with pytest.raises(bobr.GatewayUnreachable):
            client.prompts.preload()
    files = [json.loads(f.read_text()) for f in tmp_path.glob("*.json")]
    # Each is stored under the ETag bobr sends for it alone: 16 hex of SHA-256 of "<version> <hash>", quoted.
    assert [f["etag"] for f in files] == ['"' + hashlib.sha256(b"1 h1").hexdigest()[:16] + '"'] * 2
    world.refuse, world.status = False, 403
    with world.client() as client, pytest.raises(bobr.AuthError):
        client.prompts.preload()


def test_async_get_and_preload(tmp_path: Path) -> None:
    async def main() -> None:
        world = Bobr()
        world.prompts["support/tone"] = version(1, "Be brief.", "support/tone")
        transport = httpx.MockTransport(world.handle)
        async with bobr.AsyncClient(url=URL, key="k", transport=transport, prompt_ttl=0, cache_dir=tmp_path) as c:
            assert (await c.prompts.get(NAME)).version == 1
            world.prompts[NAME] = version(2, "You reply.")
            assert (await c.prompts.get(NAME)).version == 1  # stale, refreshed by a task
            await c.flush()
            assert (await c.prompts.get(NAME)).text == "You reply."
            assert await c.prompts.preload() == 2
            world.refuse = True
            p = await c.prompts.get("support/missing", fallback="Hi {{x}}")
            assert p.is_fallback and p.render({"x": 1}) == "Hi 1"
            await c.flush()
        queries = [parse_qs(r.url.query.decode()) for r in world.seen]
        assert queries[0] == {"label": ["production"]} and world.seen[1].headers["if-none-match"] == '"h1"'

    asyncio.run(main())
