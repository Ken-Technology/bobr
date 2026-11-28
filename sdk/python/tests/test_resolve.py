# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Resolve and the config cache (R7), and the config file and its content (R12), with no network."""

from __future__ import annotations

import json
import os
import stat
from collections.abc import Generator, Iterator
from pathlib import Path
from typing import Any, cast
from urllib.parse import parse_qsl, urlsplit

import pytest

from bobr import _configfile
from bobr._core import call, fallback, ledger, resolve
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, Spawn, WriteFile
from bobr._core.state import CachedConfig, State, new_state
from bobr._errors import AuthError, BadResponse, GatewayUnreachable, Timeout, UpstreamError
from bobr._types import Resolved

NOW = 1_800_000_000_000

RESOLVED = cast(
    Resolved,
    {
        "operation": "support.reply",
        "variant": "default",
        "model_name": "small-1",
        "model": {"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1"}]}]},
        "vendors": {"fake-a": {"adapter": "openai", "base_url": "https://vendor.test/v1"}},
        "added_later": {"kept": True},  # a key this SDK does not know (R14)
    },
)


def state(**kw: Any) -> State:
    args: dict[str, Any] = {
        "url": "http://bobr.test",
        "key": "k",
        "vendor_keys": None,
        "vendor_hosts": None,
        "timeout": 60.0,
        "resolve_ttl": 300.0,
        "config_path": None,
        "environ": {},
    }
    args.update(kw)
    return new_state(**args)


def req(**kw: Any) -> call.CallRequest:
    return call.CallRequest("support.reply", [{"role": "user", "content": "hi"}], **kw)


def ok(body: Any = RESOLVED) -> HTTPResponse:
    return HTTPResponse(200, {}, json.dumps(body).encode())


def query(effect: Effect) -> list[tuple[str, str]]:
    assert isinstance(effect, HTTPRequest)
    return parse_qsl(urlsplit(effect.url).query, keep_blank_values=True)


def finish(gen: Generator[Effect, Any, Any], value: Any) -> Any:
    """Send value into gen and return what it returns; fail when it yields again."""
    with pytest.raises(StopIteration) as stop:
        gen.send(value)
    return stop.value.value


def finish_throw(gen: Generator[Effect, Any, Any], error: Exception) -> Any:
    """Throw error into gen and return what it returns; fail when it yields again."""
    with pytest.raises(StopIteration) as stop:
        gen.throw(error)
    return stop.value.value


@pytest.fixture
def posts(monkeypatch: pytest.MonkeyPatch) -> list[State]:
    """Replace the ledger post and the clock with recorders; return the posts."""
    seen: list[State] = []

    def post_after_success(st: State) -> Generator[Effect, Any, None]:
        seen.append(st)
        return
        yield

    monkeypatch.setattr(ledger, "post_after_success", post_after_success)
    monkeypatch.setattr(resolve, "_now_ms", lambda: NOW)
    return seen


@pytest.fixture
def umask_022() -> Iterator[None]:
    old = os.umask(0o022)
    try:
        yield
    finally:
        os.umask(old)


def test_cache_key_exact() -> None:
    key = resolve.cache_key
    assert key("support.reply", None, None, None) != key("support.rep", None, None, None)
    assert key("support.reply", "t1", None, None) != key("support.reply", "t12", None, None)
    assert key("support.reply", "t1", None, None) != key("support.reply", None, "t1", None)
    assert key("support.reply", None, None, None) == key("support.reply", "", "", "")
    assert key("support.reply", None, None, "cand") != key("support.reply", None, None, None)
    assert key("support.reply", "t1", "e1", "cand") == "support.reply\u0000t1\u0000e1\u0000cand"


def test_resolve_query() -> None:
    st = state()
    effect = next(resolve.resolve(st, "support.reply", model="small-1", tenant="t1", entity="e1"))
    assert effect == HTTPRequest(
        "GET",
        "http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&model=small-1&tenant=t1&entity=e1"
        "&fallback=true",
        {"Authorization": "Bearer k", "Accept": "application/json"},
    )
    assert isinstance(effect, HTTPRequest) and effect.body is None and not effect.stream

    effect = next(resolve.resolve(st, "support.reply", tenant="a b&c", variant="cand"))
    assert query(effect) == [("operation", "support.reply"), ("type", "chat"), ("tenant", "a b&c"), ("variant", "cand")]

    effect = next(resolve.resolve(st, "support.reply", model="", tenant="", entity="", variant=""))
    assert query(effect) == [("operation", "support.reply"), ("type", "chat"), ("fallback", "true")]
    assert isinstance(effect, HTTPRequest) and "unit" not in effect.url and "True" not in effect.url


def test_resolve_stores_writes_and_posts(posts: list[State]) -> None:
    st = state(config_path="/x/c.json")
    gen = resolve.resolve(st, "support.reply", tenant="t1")
    next(gen)
    effect = gen.send(ok())
    key = resolve.cache_key("support.reply", "t1", None, None)
    assert st.configs == {key: CachedConfig(RESOLVED, NOW)}
    assert effect == WriteFile("/x/c.json", resolve.configs_bytes({key: CachedConfig(RESOLVED, NOW)}))
    assert posts == []  # the file is written first
    resolved = finish(gen, None)
    assert resolved == RESOLVED  # as bobr sent it, the unknown key kept
    assert posts == [st]

    st = state()  # no config path: no file
    gen = resolve.resolve(st, "support.reply")
    next(gen)
    assert finish(gen, ok()) == RESOLVED
    assert list(st.configs.values()) == [CachedConfig(RESOLVED, NOW)]
    assert posts[1] is st


def test_resolve_errors(posts: list[State], monkeypatch: pytest.MonkeyPatch) -> None:
    direct: list[call.CallRequest] = []

    def direct_call(st: State, r: call.CallRequest) -> Generator[Effect, Any, Any]:
        direct.append(r)
        return None
        yield

    monkeypatch.setattr(fallback, "direct_call", direct_call)
    cases: list[tuple[HTTPResponse | NoAnswer, type[Exception]]] = [
        (HTTPResponse(401, {}, b'{"error": {"code": "unauthorized", "message": "no"}}'), AuthError),
        (NoAnswer(timeout=False, detail="ConnectError"), GatewayUnreachable),
        (NoAnswer(timeout=True, detail="ReadTimeout"), Timeout),
        (HTTPResponse(200, {}, b"[]"), BadResponse),
        (HTTPResponse(200, {}, b"not json"), BadResponse),
        (HTTPResponse(503, {}, b"gateway unavailable"), UpstreamError),  # down, but resolve never falls back
    ]
    for answer, cls in cases:
        st = state(config_path="/x/c.json")
        gen = resolve.resolve(st, "support.reply")
        next(gen)
        with pytest.raises(cls) as e:
            gen.send(answer)
        if isinstance(e.value, BadResponse):
            assert (e.value.code, e.value.status) == ("bad_response", 200)
        assert st.configs == {}
    assert posts == [] and direct == []


def test_resolve_post_failure_ignored(monkeypatch: pytest.MonkeyPatch) -> None:
    def post_after_success(st: State) -> Generator[Effect, Any, None]:
        raise RuntimeError("post broke")
        yield

    monkeypatch.setattr(ledger, "post_after_success", post_after_success)
    st = state()
    gen = resolve.resolve(st, "support.reply")
    next(gen)
    assert finish(gen, ok()) == RESOLVED
    assert len(st.configs) == 1


def test_resolve_write_failure_ignored(posts: list[State]) -> None:
    st = state(config_path="/x/c.json")
    gen = resolve.resolve(st, "support.reply")
    next(gen)
    assert isinstance(gen.send(ok()), WriteFile)
    assert finish_throw(gen, OSError("disk full")) == RESOLVED  # the loop's write failed: the resolve still returns
    assert posts == [st]


def test_maybe_refresh(posts: list[State]) -> None:
    r = req(model="small-1", variant="cand", unit="u1", tenant="t1")
    key = resolve.cache_key("support.reply", "t1", None, "cand")
    st = state(resolve_ttl=300.0)

    # No config: one Spawn, and the key is in flight.
    effects = list(resolve.maybe_refresh(st, r))
    assert len(effects) == 1 and isinstance(effects[0], Spawn)
    assert st.resolving == {key}
    # In flight: nothing more.
    assert list(resolve.maybe_refresh(st, r)) == []

    # The spawned resolve: the call's model and variant, no unit; a 200 stores the config and leaves the set.
    spawned = effects[0].gen
    effect = next(spawned)
    assert query(effect) == [
        ("operation", "support.reply"),
        ("type", "chat"),
        ("model", "small-1"),
        ("tenant", "t1"),
        ("variant", "cand"),
    ]
    # The timeout bounds the refresh as a whole, its body included, so flush() and close() never wait on a body
    # that drips (the loop's whole, as for P2's prompt refresh). A resolve the app awaits keeps R6's header bound.
    assert isinstance(effect, HTTPRequest) and effect.whole
    assert finish(spawned, ok()) is None
    assert st.configs == {key: CachedConfig(RESOLVED, NOW)}
    assert st.resolving == set()

    # Fresh (exactly the time-to-live old): nothing.
    st.configs[key] = CachedConfig(RESOLVED, NOW - 300_000)
    assert list(resolve.maybe_refresh(st, r)) == []
    # Older than the time-to-live: one Spawn. A 500 keeps the old config, raises nothing and leaves the set.
    old = CachedConfig({"operation": "old"}, NOW - 300_001)
    st.configs[key] = old
    effects = list(resolve.maybe_refresh(st, r))
    assert len(effects) == 1 and isinstance(effects[0], Spawn)
    spawned = effects[0].gen
    next(spawned)
    assert finish(spawned, HTTPResponse(500, {}, b"")) is None
    assert st.configs == {key: old}
    assert st.resolving == set()

    # A Spawn the loop could not start leaves the set too, so a later call tries again.
    gen = resolve.maybe_refresh(st, r)
    assert isinstance(next(gen), Spawn)
    with pytest.raises(RuntimeError):
        gen.throw(RuntimeError("no thread"))
    assert st.resolving == set()


def test_configs_round_trip() -> None:
    configs = {
        resolve.cache_key("support.reply", "t1", "e1", "cand"): CachedConfig(RESOLVED, NOW),
        resolve.cache_key("support.rep", None, None, None): CachedConfig({"operation": "support.rep"}, 1),
    }
    data = resolve.configs_bytes(configs)
    assert resolve.configs_from_bytes(data) == configs
    parsed = json.loads(data)
    assert parsed["support.reply\u0000t1\u0000e1\u0000cand"] == {"resolved": RESOLVED, "at": NOW}
    assert parsed["support.rep\u0000\u0000\u0000"] == {"resolved": {"operation": "support.rep"}, "at": 1}


def test_configs_from_bad_bytes() -> None:
    for data in (None, b"", b"not json", b"[]", b"5", b"\xff\xfe\x00", b"[" * 100_000):
        assert resolve.configs_from_bytes(data) == {}
    good: Resolved = {"operation": "x"}

    def key(name: str) -> str:
        return resolve.cache_key(name, None, None, None)

    entries: dict[str, object] = {
        key("no resolved"): {"at": 1},
        key("resolved a list"): {"resolved": [], "at": 1},
        key("at true"): {"resolved": good, "at": True},
        key("at a string"): {"resolved": good, "at": "1"},
        key("at missing"): {"resolved": good},
        key("not an object"): 5,
        key("ok"): {"resolved": good, "at": 7},
        key("float at"): {"resolved": good, "at": 7.9},
    }
    assert resolve.configs_from_bytes(json.dumps(entries).encode()) == {
        key("ok"): CachedConfig(good, 7),
        key("float at"): CachedConfig(good, 7),
    }
    assert resolve.configs_from_bytes(b'{"nan": {"resolved": {}, "at": NaN}}') == {}


def test_configs_from_bytes_keeps_only_cache_keys() -> None:
    """A key of four or six values is cache_key's; any other form (an older SDK's three values) never matches a
    lookup, so it is skipped rather than saved back forever. This is the TypeScript SDK's load."""
    entry = {"resolved": {"operation": "x"}, "at": 7}
    four = resolve.cache_key("support.reply", "t1", None, None)
    six = resolve.cache_key("support.reply", "t1", None, None, pick="alt-1")
    others = ["support.reply", "support.reply\u0000t1\u0000", "a\u0000b\u0000c\u0000d\u0000e", "a\u0000" * 6]
    data = json.dumps({k: entry for k in [four, six, *others]}).encode()
    assert set(resolve.configs_from_bytes(data)) == {four, six}


@pytest.mark.usefixtures("umask_022")
def test_configfile_write_read(tmp_path: Path) -> None:
    path = str(tmp_path / "c.json")
    _configfile.write(path, b"one")
    if os.name == "posix":
        assert stat.S_IMODE(os.stat(path).st_mode) == 0o600
    assert _configfile.read(path) == b"one"
    _configfile.write(path, b"two" * 100_000)
    assert _configfile.read(path) == b"two" * 100_000
    assert sorted(p.name for p in tmp_path.iterdir()) == ["c.json"]  # no *.tmp left
    assert _configfile.read(str(tmp_path / "missing.json")) is None
    assert _configfile.read("bad\x00path") is None


@pytest.mark.skipif(os.name != "posix", reason="Unix file modes")
def test_configfile_refuses_open_modes(tmp_path: Path) -> None:
    path = str(tmp_path / "c.json")
    _configfile.write(path, b"x")
    for mode in (0o640, 0o604, 0o610, 0o620, 0o601):
        os.chmod(path, mode)
        assert _configfile.read(path) is None, oct(mode)
    os.chmod(path, 0o600)
    assert _configfile.read(path) == b"x"
    folder = tmp_path / "folder"
    folder.mkdir(mode=0o700)
    assert _configfile.read(str(folder)) is None
    fifo = str(tmp_path / "fifo")
    os.mkfifo(fifo, 0o600)
    assert _configfile.read(fifo) is None  # neither read nor waited on


def test_configfile_write_never_raises(tmp_path: Path) -> None:
    _configfile.write(str(tmp_path / "missing" / "c.json"), b"x")
    _configfile.write("bad\x00path", b"x")
    assert not (tmp_path / "missing").exists()
    folder = tmp_path / "folder"
    folder.mkdir()
    _configfile.write(str(folder), b"x")  # the rename onto a folder fails: the temporary file goes
    assert list(folder.iterdir()) == []
    assert sorted(p.name for p in tmp_path.iterdir()) == ["folder"]
