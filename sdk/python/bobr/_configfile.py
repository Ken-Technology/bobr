# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The config file and its queue file (R12): read and written so that neither ever raises."""

from __future__ import annotations

import contextlib
import os
import stat

from bobr._core import ids

# O_NONBLOCK: a FIFO planted at the path would otherwise hang the open, and with it the client's
# constructor. It changes nothing for a regular file. O_BINARY: Windows only.
_READ_FLAGS: int = os.O_RDONLY | getattr(os, "O_NONBLOCK", 0) | getattr(os, "O_BINARY", 0)
_WRITE_FLAGS: int = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0)


def read(path: str) -> bytes | None:
    """The file's bytes; None for a missing, unreadable or (on Unix) group- or other-accessible file."""
    try:
        fd = os.open(path, _READ_FLAGS)
    except (OSError, ValueError):  # ValueError: a NUL byte in the path
        return None
    try:
        # The open descriptor is checked, not the path, so the file checked is the file read.
        st = os.fstat(fd)
        if not stat.S_ISREG(st.st_mode):
            return None
        # Another local user who may write the file could plant a base_url there that receives a vendor key,
        # or rows the client would post under its key. The SDK writes it 0600.
        if os.name == "posix" and st.st_mode & 0o077:
            return None
        chunks: list[bytes] = []
        while chunk := os.read(fd, 1 << 16):
            chunks.append(chunk)
        return b"".join(chunks)
    except (OSError, ValueError):
        return None
    finally:
        os.close(fd)


def write(path: str, data: bytes) -> None:
    """Write data through a temporary file in the same folder, mode 0600, renamed over path. Never raises.

    Two writes of the same path may finish in either order (two background resolves at the same moment): the
    last rename wins, and the file may miss one entry until the next write. The in-memory cache is always right.
    """
    tmp = f"{path}.{ids.uuid7()}.tmp"
    created = False
    try:
        fd = os.open(tmp, _WRITE_FLAGS, 0o600)
        created = True
        try:
            view = memoryview(data)
            while view:
                view = view[os.write(fd, view) :]
        finally:
            os.close(fd)
        os.replace(tmp, path)
    except (OSError, ValueError):
        if created:
            with contextlib.suppress(OSError, ValueError):
                os.remove(tmp)
