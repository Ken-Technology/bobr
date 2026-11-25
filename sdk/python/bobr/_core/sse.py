# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A text/event-stream decoder (R3)."""

from __future__ import annotations

import re

from bobr._errors import StreamError

MAX_LINE = 16 * 1024 * 1024
"""The longest line the decoder takes, in bytes."""

_EOL = re.compile(rb"\r\n|\r|\n")
"""A line ending: \\r\\n, a lone \\r or \\n."""


class SSEDecoder:
    """Splits a text/event-stream body into the payloads of its data: lines (R3)."""

    def __init__(self) -> None:
        self._line = bytearray()  # the unfinished last line, as bytes, so a character split across feeds decodes whole
        self._after_cr = False  # the last feed ended in a \r: a \n at the start of the next one belongs to it

    def feed(self, data: bytes) -> list[str]:
        """The payloads of the lines data completes."""
        out: list[str] = []
        pos = 1 if self._after_cr and data[:1] == b"\n" else 0
        self._after_cr = False
        while pos < len(data):
            m = _EOL.search(data, pos)
            if m is None:  # the line goes on in the next feed
                self._line += data[pos:]
                _check(len(self._line))
                break
            _check(len(self._line) + m.start() - pos)
            line = bytes(self._line) + data[pos : m.start()] if self._line else data[pos : m.start()]
            self._line.clear()
            _payload(line, out)
            pos = m.end()
            # A \r ends its line at once, so a chunk goes out without waiting for the next feed.
            self._after_cr = m.group() == b"\r" and pos == len(data)
        return out

    def end(self) -> list[str]:
        """The payload of a last line with no newline."""
        out: list[str] = []
        line, self._line = bytes(self._line), bytearray()
        self._after_cr = False
        _payload(line, out)
        return out


def _check(size: int) -> None:
    """Raise stream_error when a line of size bytes is longer than MAX_LINE."""
    if size > MAX_LINE:
        raise StreamError("stream_error", "an event line is longer than 16 MiB", status=200)


def _payload(line: bytes, out: list[str]) -> None:
    """Append the payload of line to out when it is a data: line, with one leading space dropped."""
    if line.startswith(b"data:"):
        data = line[5:]
        out.append((data[1:] if data.startswith(b" ") else data).decode("utf-8", "replace"))
