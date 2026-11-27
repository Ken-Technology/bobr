# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""client.prompts: get and preload prompts, with a memory cache, a disk copy in cache_dir and the fallback (P1 to P5),
and Prompt, what they return."""

# The helpers run their client's core loop on its state.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import contextlib
import os
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from typing import TYPE_CHECKING, Any

from bobr import _configfile
from bobr._core import prompts as core
from bobr._core.state import State
from bobr._types import PromptMessage, PromptVariable, ResolvedPrompt

if TYPE_CHECKING:
    from bobr._async_client import AsyncClient
    from bobr._client import Client


@dataclass(frozen=True)
class Prompt:
    """A prompt fetched from bobr, or the fallback the app gave while bobr was down (is_fallback)."""

    name: str
    version: int  # 0 for a fallback
    hash: str  # "" for a fallback
    is_fallback: bool
    label: str = ""  # the label asked ("production" when neither label nor version was given), "" for a version
    type: str = "text"  # text or chat, kept as a plain string
    # bobr's JSON as sent; for a fallback, the fallback as a ResolvedPrompt. Left out of the hash: a dict has none.
    raw: ResolvedPrompt | None = field(default=None, hash=False)

    @property
    def text(self) -> str:
        """A text prompt's template; "" for chat, or when bobr sent none."""
        return core._str(self.raw.get("text")) if self.raw else ""

    @property
    def messages(self) -> list[PromptMessage]:
        """A chat prompt's messages, placeholders included; [] for text."""
        return self.raw.get("messages") or [] if self.raw else []

    @property
    def variables(self) -> list[PromptVariable]:
        """The variables bobr declares; for a fallback, every variable it uses, each required."""
        return self.raw.get("variables") or [] if self.raw else []

    def render(self, variables: Mapping[str, Any] | None = None) -> str | list[dict[str, Any]]:
        """The text of a text prompt, or the messages of a chat prompt without its placeholders (P6).

        A missing variable or a bad value raises bobr.Error invalid, naming variables, never values.
        """
        return core.render_prompt(self.raw or ResolvedPrompt(type=self.type), variables or {})


def _prompt(raw: ResolvedPrompt, label: str | None, version: int | None, is_fallback: bool) -> Prompt:
    """The Prompt get returns for bobr's JSON, or for the fallback."""
    asked = "" if version is not None else label or "production"
    name, version_, hash_ = raw.get("name", ""), raw.get("version", 0), raw.get("hash", "")
    return Prompt(name, version_, hash_, is_fallback, asked, raw.get("type", ""), raw)


def setup(state: State, cache_dir: str | os.PathLike[str] | None, prompt_ttl: float) -> None:
    """Set the prompt options on state; with a cache folder, create it (0700) and load its *.json files (P4)."""
    if not prompt_ttl >= 0:  # also catches NaN
        raise ValueError("prompt_ttl must be 0 seconds or more")
    state.prompt_ttl = prompt_ttl
    state.cache_dir = os.fspath(cache_dir) if cache_dir else None
    if not state.cache_dir:
        return
    with contextlib.suppress(OSError):
        os.makedirs(state.cache_dir, mode=0o700, exist_ok=True)
    try:
        names = sorted(n for n in os.listdir(state.cache_dir) if n.endswith(".json"))
    except OSError:
        return
    for n in names:
        entry = core.disk_entry(_configfile.read(os.path.join(state.cache_dir, n)))  # skips a file others may touch
        if entry is not None:
            state.prompts[entry[0]] = entry[1]


class Prompts:
    """client.prompts: get a prompt by name and label or version, or preload every prompt at a label."""

    def __init__(self, client: Client) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"Prompts(url={self._client.url!r})"

    def get(
        self,
        name: str,
        *,
        label: str | None = None,
        version: int | None = None,
        fallback: str | Sequence[Mapping[str, Any]] | None = None,
    ) -> Prompt:
        """The prompt at label (default production) or version, from the cache when it holds a copy (P1, P2).

        While bobr is down and nothing is cached it returns fallback (a text, or messages) with is_fallback true,
        and with no fallback raises GatewayUnreachable (P5). Any other error answer raises, fallback or not.
        """
        c = self._client
        raw, is_fallback = c._run(core.get(c._state, name, label=label, version=version, fallback=fallback))
        return _prompt(raw, label, version, is_fallback)

    def preload(self, *, label: str = "production") -> int:
        """Fetch every prompt at label in one request into the cache (P3). Returns how many it stored."""
        return self._client._run(core.preload(self._client._state, label))

    def idle(self) -> None:
        """Wait until every prompt refresh in flight is done (P2). It posts nothing: flush() also posts the ledger
        queue."""
        self._client._run(core.idle())


class AsyncPrompts:
    """The async client.prompts: the same methods, awaited."""

    def __init__(self, client: AsyncClient) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"AsyncPrompts(url={self._client.url!r})"

    async def get(
        self,
        name: str,
        *,
        label: str | None = None,
        version: int | None = None,
        fallback: str | Sequence[Mapping[str, Any]] | None = None,
    ) -> Prompt:
        """Prompts.get, awaited."""
        c = self._client
        raw, is_fallback = await c._run(core.get(c._state, name, label=label, version=version, fallback=fallback))
        return _prompt(raw, label, version, is_fallback)

    async def preload(self, *, label: str = "production") -> int:
        """Prompts.preload, awaited."""
        return await self._client._run(core.preload(self._client._state, label))

    async def idle(self) -> None:
        """Prompts.idle, awaited."""
        await self._client._run(core.idle())
