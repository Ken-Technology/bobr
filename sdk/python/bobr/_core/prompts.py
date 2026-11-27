# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Prompts (P1 to P8): the template language every bobr SDK shares, the fill step a direct call copies, and the
core of client.prompts with its memory cache, background refresh, disk copy and fallback. Values are never
logged, never put in an error message and never scanned again."""

from __future__ import annotations

import contextlib
import hashlib
import json
import math
import os
import re
import time
from collections.abc import Callable, Generator, Mapping, Sequence
from datetime import datetime
from decimal import Decimal
from typing import Any, cast
from urllib.parse import quote, urlencode

from bobr._core import call, ledger
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer, Spawn, WaitBackground, WriteFile
from bobr._core.state import CachedPrompt, State
from bobr._errors import BadResponse, GatewayUnreachable, InvalidOption
from bobr._types import PromptMessage, PromptVariable, ResolvedPrompt

_VARIABLE = re.compile(r"\{\{ *([A-Za-z0-9_]+) *\}\}")
"""A variable: "{{", spaces (U+0020 only), a name, spaces, "}}". Anything else is text; bobr expands includes."""


def _now_ms() -> int:
    """Unix time in milliseconds. A module function, so tests can replace it."""
    return int(time.time() * 1000)


def _str(value: object) -> str:
    return value if isinstance(value, str) else ""


def _obj(value: object) -> dict[str, Any]:
    return cast(dict[str, Any], value) if isinstance(value, dict) else {}


def _float_text(f: float) -> str:
    """A finite float as JavaScript and Go's encoding/json write it: 1.0 is 1, 1e21 is 1e+21, 1e-7 is 1e-7."""
    if f == 0:
        return "0"  # -0 too
    t = Decimal(repr(abs(f))).normalize().as_tuple()  # repr: the shortest digits that read back as f
    digits = "".join(map(str, t.digits))
    k, n = len(digits), int(t.exponent) + len(digits)  # |f| is 0.<digits> times 10**n
    if k <= n <= 21:
        text = digits + "0" * (n - k)
    elif 0 < n <= 21:
        text = f"{digits[:n]}.{digits[n:]}"
    elif -6 < n <= 0:
        text = "0." + "0" * -n + digits
    else:
        text = digits[0] + ("." + digits[1:] if k > 1 else "") + f"e{'+' if n > 0 else '-'}{abs(n - 1)}"
    return ("-" if f < 0 else "") + text


def _text(value: object) -> str | None:
    """A value as a template inserts it (rule 4); None for one that is not a string, a number or a boolean."""
    if isinstance(value, str):
        return value
    if isinstance(value, bool):  # before int: a bool is an int
        return "true" if value else "false"
    if isinstance(value, int):  # as a float64, as the gateway reads it: 10**30 is 1e+30
        try:
            value = float(value)
        except OverflowError:  # past a float64: the gateway refuses it too
            return None
    if isinstance(value, float) and math.isfinite(value):
        return _float_text(value)
    return None


def json_value(value: Any) -> str:
    """One variable's value as text (rule 4). None, a dict, a list, NaN, an infinity or a whole number past a float64
    raises bobr.Error invalid."""
    text = _text(value)
    if text is None:
        raise InvalidOption("invalid", "a variable's value must be a string, a number or a boolean")
    return text


def check_values(values: Mapping[str, Any]) -> dict[str, str]:
    """Each value as text (rule 4). Raises bobr.Error invalid naming, sorted, every value that is not a string, a
    finite number or a boolean (P7): the gateway path checks bobr_variables with it too."""
    given: dict[str, str] = {}
    bad: list[str] = []
    for name, value in values.items():
        text = _text(value)
        if text is None:
            bad.append(name)
        else:
            given[name] = text
    if bad:
        raise InvalidOption("invalid", f"variables {', '.join(sorted(bad))} must be strings, numbers or booleans")
    return given


def _filler(declared: object, templates: Sequence[str], values: Mapping[str, Any]) -> Callable[[str], str]:
    """Check values against the declared variables and the templates (P6), and return what fills one template.

    Every bad value is one error, names sorted; then every missing variable is one error, the declared ones in
    their order, then the undeclared ones in order of first use.
    """
    given = check_values(values)
    defaults: dict[str, str] = {}  # what a variable that is not given becomes
    missing: dict[str, None] = {}  # an ordered set
    for v in cast(list[object], declared) if isinstance(declared, list) else []:
        name: object = _obj(v).get("name")
        if not isinstance(name, str) or name in defaults:
            continue
        defaults[name] = _str(_obj(v).get("default"))
        if name not in given and not defaults[name] and _obj(v).get("required") is not False:
            missing[name] = None
    for template in templates:
        for m in _VARIABLE.finditer(template):
            if m[1] not in given and m[1] not in defaults:
                missing[m[1]] = None
    if missing:
        raise InvalidOption("invalid", "missing variables: " + ", ".join(missing))
    # One pass with a function as the replacement: an inserted value is never scanned again.
    return lambda template: _VARIABLE.sub(lambda m: given.get(m[1], defaults.get(m[1], "")), template)


def render_template(template: str, declared: Sequence[Mapping[str, Any]], values: Mapping[str, Any]) -> str:
    """Render one template with the declared variables and the values (P6)."""
    return _filler(list(declared), [template], values)(template)


def _entries(prompt: Mapping[str, Any]) -> list[dict[str, Any]]:
    """A chat prompt's messages, placeholders included."""
    messages: object = prompt.get("messages")
    return (
        [cast(dict[str, Any], m) for m in cast(list[object], messages) if isinstance(m, dict)]
        if isinstance(messages, list)
        else []
    )


def _templates(prompt: Mapping[str, Any]) -> list[str]:
    """What a prompt renders: a text prompt's text, or each chat message's content but the placeholders."""
    kind: object = prompt.get("type")
    if kind == "text":
        return [_str(prompt.get("text"))]
    if kind == "chat":
        return [_str(m.get("content")) for m in _entries(prompt) if not m.get("placeholder")]
    raise InvalidOption("invalid", f"prompt {_str(prompt.get('name'))} has unknown type {json.dumps(kind)}")


def render_prompt(prompt: ResolvedPrompt, values: Mapping[str, Any]) -> str | list[dict[str, Any]]:
    """Render a prompt (P6): a text prompt's text, or a chat prompt's messages without its placeholders."""
    p = cast(Mapping[str, Any], prompt)
    fill = _filler(p.get("variables"), _templates(p), values)
    if p.get("type") == "text":
        return fill(_str(p.get("text")))
    return [
        {"role": _str(m.get("role")), "content": fill(_str(m.get("content")))}
        for m in _entries(p)
        if not m.get("placeholder")
    ]


def fill_messages(
    prompt: ResolvedPrompt, values: Mapping[str, Any], messages: Sequence[Mapping[str, Any]]
) -> list[dict[str, Any]]:
    """The gateway's fill step, for a direct call (P8): the messages sent for a bound prompt.

    A text prompt is one system message first, then the caller's messages. A chat prompt's system messages go
    first, then the caller's leading system and developer messages, then the prompt's other messages, its
    placeholder messages holding the rest of the caller's (after the prompt's when it has none); every other
    placeholder is dropped.
    """
    p = cast(Mapping[str, Any], prompt)
    fill = _filler(p.get("variables"), _templates(p), values)
    mine = [dict(m) for m in messages]
    if p.get("type") == "text":
        return [{"role": "system", "content": fill(_str(p.get("text")))}, *mine]
    lead = 0
    while lead < len(mine) and mine[lead].get("role") in ("system", "developer"):
        lead += 1
    system: list[dict[str, Any]] = []
    rest: list[dict[str, Any]] = []
    placed = False
    for m in _entries(p):
        if m.get("placeholder") == "messages":
            rest += mine[lead:]
            placed = True
        elif m.get("placeholder"):
            continue  # another placeholder: nothing fills it
        elif m.get("role") == "system":
            system.append({"role": "system", "content": fill(_str(m.get("content")))})
        else:
            rest.append({"role": _str(m.get("role")), "content": fill(_str(m.get("content")))})
    if not placed:
        rest += mine[lead:]
    return [*system, *mine[:lead], *rest]


def fallback_prompt(name: str, label: str, fallback: str | Sequence[Mapping[str, Any]]) -> ResolvedPrompt:
    """P5's fallback as a prompt: version 0, hash "", and every variable it uses, each required."""
    chat = not isinstance(fallback, str)
    messages = (
        [PromptMessage(role=_str(m.get("role")), content=_str(m.get("content"))) for m in fallback] if chat else []
    )
    text = fallback if isinstance(fallback, str) else ""
    used = [m.get("content", "") for m in messages] if chat else [text]
    names = dict.fromkeys(m[1] for t in used for m in _VARIABLE.finditer(t))
    variables = [PromptVariable(name=n) for n in names]
    kind = "chat" if chat else "text"
    return ResolvedPrompt(
        name=name, version=0, label=label, type=kind, text=text, messages=messages, variables=variables, hash=""
    )


def prompt_key(name: str, label: str, version: int | None) -> str:
    """P2's key: <name>@<label>, or <name>@v<N> for a version."""
    return f"{name}@v{version}" if version is not None else f"{name}@{label}"


def disk_path(cache_dir: str, key: str) -> str:
    """P4's file of a key: the lowercase hex SHA-256 of the key, .json."""
    return os.path.join(cache_dir, hashlib.sha256(key.encode()).hexdigest() + ".json")


def _is_prompt(value: object) -> bool:
    """Whether value is a prompt: a JSON object with its name, version and hash."""
    p = _obj(value)
    version: object = p.get("version")
    return (
        isinstance(p.get("name"), str)
        and isinstance(version, int)
        and not isinstance(version, bool)
        and (isinstance(p.get("hash"), str))
    )


def _read_prompt(body: bytes) -> ResolvedPrompt | None:
    try:
        parsed: object = json.loads(body)
    except (ValueError, RecursionError):
        return None
    return cast(ResolvedPrompt, parsed) if _is_prompt(parsed) else None


def disk_entry(data: bytes | None) -> tuple[str, CachedPrompt] | None:
    """P4: a cache file read back as its key and entry; None for a missing or invalid file. A copy fetched
    later than now is stale."""
    try:
        f = _obj(json.loads(data)) if data is not None else {}
        key, etag, fetched, prompt = f.get("key"), f.get("etag"), f.get("fetched_at"), f.get("prompt")
        if not (isinstance(key, str) and key and isinstance(fetched, str) and _is_prompt(prompt)):
            return None
        at = int(datetime.fromisoformat(fetched.replace("Z", "+00:00")).timestamp() * 1000)
    except Exception:  # never raises: an invalid file is ignored
        return None
    return key, CachedPrompt(cast(ResolvedPrompt, prompt), _str(etag), 0 if at > _now_ms() else at)


def _headers(state: State) -> dict[str, str]:
    return {"Authorization": f"Bearer {state.key}", "Accept": "application/json"}


def get(
    state: State,
    name: str,
    *,
    label: str | None = None,
    version: int | None = None,
    fallback: str | Sequence[Mapping[str, Any]] | None = None,
) -> Generator[Effect, Any, tuple[ResolvedPrompt, bool]]:
    """P1, P2 and P5: the prompt at a label (default production) or a version, and whether it is the fallback.

    A copy younger than the time-to-live sends nothing; an older one is returned at once while one background
    refresh runs. With nothing cached it fetches and waits. While bobr is down (R5) it returns the fallback, else
    raises gateway_unreachable. Any other error answer raises, fallback or not.
    """
    if label and version is not None:
        raise InvalidOption("invalid", f"prompt {name}: set label or version, not both")
    asked_version = cast(object, version)  # checked: a caller may pass any value
    if asked_version is not None and (
        isinstance(asked_version, bool) or not isinstance(asked_version, int) or asked_version < 1
    ):
        raise InvalidOption("invalid", f"prompt {name}: version must be a whole number, 1 or more")
    asked = "" if version is not None else label or "production"
    key = prompt_key(name, asked, version)
    query = urlencode({"version": version} if version is not None else {"label": asked})
    url = f"{state.url}/v1/prompts/{quote(name, safe='')}?{query}"
    with state.lock:
        entry = state.prompts.get(key)
    if entry is not None:
        if _now_ms() - entry.at_ms >= state.prompt_ttl * 1000:
            with contextlib.suppress(Exception):  # a refresh never fails a get
                yield from _start_refresh(state, key, url, entry.etag)
        return entry.prompt, False
    answer = yield HTTPRequest("GET", url, _headers(state))
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if call.gateway_down(answer):
        if fallback is None:
            raise GatewayUnreachable(
                "gateway_unreachable", f"bobr at {state.url} is down, and no copy of {key} is cached"
            )
        return fallback_prompt(name, asked, fallback), True
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)
    prompt = _read_prompt(answer.body)
    if prompt is None:
        raise BadResponse("bad_response", f"bobr's answer for prompt {key} is not a prompt", status=200)
    yield from _store(state, key, prompt, answer.headers.get("etag", ""))
    return prompt, False


def etag(prompt: ResolvedPrompt) -> str:
    """The ETag bobr's GET /v1/prompts/{name} sends with prompt, which a preload stores it under (P3): the first 16
    hex characters of the SHA-256 of "<version> <hash>", quoted."""
    tag = hashlib.sha256(f"{prompt.get('version', 0)} {prompt.get('hash', '')}".encode()).hexdigest()[:16]
    return f'"{tag}"'


def preload(state: State, label: str = "production") -> Generator[Effect, Any, int]:
    """P3: every prompt at a label in one request, each stored under <name>@<label> with the ETag bobr sends for it
    alone (etag). Returns how many it stored. A failure raises by R4 and stores nothing."""
    label = label or "production"
    answer = yield HTTPRequest("GET", f"{state.url}/v1/prompts?{urlencode({'label': label})}", _headers(state))
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)
    try:
        items: object = _obj(json.loads(answer.body)).get("prompts")
    except (ValueError, RecursionError):
        items = None
    if not isinstance(items, list) or not all(_is_prompt(p) for p in cast(list[object], items)):
        raise BadResponse("bad_response", "bobr's answer is not a list of prompts", status=200)
    prompts = cast(list[ResolvedPrompt], items)
    for p in prompts:
        yield from _store(state, f"{p.get('name', '')}@{label}", p, etag(p))
    return len(prompts)


def idle() -> Generator[Effect, Any, None]:
    """Wait until no background job of the client runs: every prompt refresh in flight is done (P2)."""
    yield WaitBackground()


def _start_refresh(state: State, key: str, url: str, etag: str) -> Generator[Effect, Any, None]:
    """P2: start the background refresh of key unless one is in flight."""
    with state.lock:
        if key in state.prompt_refreshing:
            return
        state.prompt_refreshing.add(key)
    try:
        yield Spawn(_refresh(state, key, url, etag))
    except Exception:
        with state.lock:  # it never started, so it never leaves the set itself
            state.prompt_refreshing.discard(key)
        raise


def _refresh(state: State, key: str, url: str, etag: str) -> Generator[Effect, Any, None]:
    """One GET with If-None-Match: a 304 restarts the copy's time-to-live, a 200 replaces it and its disk copy,
    and anything else keeps it."""
    try:
        headers = {**_headers(state), "If-None-Match": etag} if etag else _headers(state)
        answer: object = yield HTTPRequest("GET", url, headers, whole=True)  # the timeout bounds it whole (P2)
        if isinstance(answer, HTTPResponse) and answer.status == 200:
            prompt = _read_prompt(answer.body)
            if prompt is not None:
                yield from _store(state, key, prompt, answer.headers.get("etag", ""))
        elif isinstance(answer, HTTPResponse) and answer.status == 304:
            with state.lock:
                entry = state.prompts.get(key)
                if entry is not None:
                    entry.at_ms = _now_ms()
    finally:
        with state.lock:
            state.prompt_refreshing.discard(key)


def _store(state: State, key: str, prompt: ResolvedPrompt, etag: str) -> Generator[Effect, Any, None]:
    """Keep a prompt from a 200 answer in memory and, with a cache folder, on disk (P4). A failed write is
    ignored."""
    at = _now_ms()
    with state.lock:
        state.prompts[key] = CachedPrompt(prompt, etag, at)
    if state.cache_dir:
        when = ledger._rfc3339(at)  # pyright: ignore[reportPrivateUsage]
        data = json.dumps({"key": key, "etag": etag, "fetched_at": when, "prompt": prompt}).encode()
        with contextlib.suppress(Exception):
            yield WriteFile(disk_path(state.cache_dir, key), data)
