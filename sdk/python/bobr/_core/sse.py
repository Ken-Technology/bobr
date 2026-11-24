# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""A text/event-stream decoder (R3)."""

from __future__ import annotations

MAX_LINE = 16 * 1024 * 1024
"""The longest line the decoder takes, in bytes."""


class SSEDecoder:
    """Splits a text/event-stream body into the payloads of its data: lines (R3)."""

    def feed(self, data: bytes) -> list[str]:
        """The payloads of the lines data completes."""
        raise NotImplementedError

    def end(self) -> list[str]:
        """The payload of a last line with no newline."""
        raise NotImplementedError
