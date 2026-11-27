# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The effects a core generator yields, and the answers the client's loop sends back."""

from __future__ import annotations

from collections.abc import Generator
from dataclasses import dataclass
from typing import Any


@dataclass(frozen=True)
class HTTPRequest:
    """One HTTP request. The loop sends it with the client's timeout (R6)."""

    method: str
    url: str
    headers: dict[str, str]
    body: bytes | None = None
    stream: bool = False  # True: answer with the status and headers, and keep the body open for ReadBody
    whole: bool = False  # True: the timeout bounds the whole request, its body included (P2's refresh)


@dataclass(frozen=True)
class HTTPResponse:
    """An HTTP answer. Header names are lower case; a repeated header keeps its last value."""

    status: int
    headers: dict[str, str]
    body: bytes  # b"" for a streamed request: read it with ReadBody


@dataclass(frozen=True)
class NoAnswer:
    """No HTTP answer: refused, reset, DNS, TLS, or the timeout of R6 passed before the headers came.

    Also the answer to a ReadBody whose body broke after the headers.
    """

    timeout: bool  # True when the timeout passed: error `timeout`, never a fallback (R5, R6)
    detail: str  # the httpx exception's class name; never a URL, a header or a key
    text: str = ""  # the httpx exception's text, for a body that broke after the headers only (R3); else ""


@dataclass(frozen=True)
class ReadBody:
    """Read the next bytes of the open streamed body. Answer: bytes, b"" at its end, or a NoAnswer when it broke."""


@dataclass(frozen=True)
class CloseBody:
    """Close the open streamed body. Answer: None."""


@dataclass(frozen=True)
class TextEvent:
    """Hand one text event to the stream's reader now. Answer: None."""

    text: str


@dataclass(frozen=True)
class Spawn:
    """Run a generator in the background (a thread, or an asyncio task).

    Answer: None. Its result and errors are dropped.
    """

    gen: Generator[Effect, Any, Any]


@dataclass(frozen=True)
class WaitBackground:
    """Wait until no background generator of this client runs, the ones started meanwhile included. Answer: None."""


@dataclass(frozen=True)
class WriteFile:
    """Write data to path with _configfile.write (the async loop in a worker thread). Answer: None. Never fails.

    A write with a seq is a snapshot: the loop skips it when it already wrote a later snapshot (a higher seq) to path,
    so two writers racing never leave the older one on disk.
    """

    path: str
    data: bytes
    seq: int = 0  # State.file_seq when the snapshot was taken; 0 always writes


Effect = HTTPRequest | ReadBody | CloseBody | TextEvent | Spawn | WaitBackground | WriteFile
"""Everything a core generator may yield."""

Answer = HTTPResponse | NoAnswer | bytes | None
"""Everything the loop may send back into a core generator."""
