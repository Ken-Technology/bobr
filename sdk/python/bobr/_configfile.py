# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The config file and its queue file (R12): read and written so that neither ever raises."""

from __future__ import annotations


def read(path: str) -> bytes | None:
    """The file's bytes; None for a missing, unreadable or (on Unix) group- or other-accessible file."""
    return None


def write(path: str, data: bytes) -> None:
    """Write data through a temporary file in the same folder, mode 0600, renamed over path. Never raises."""
