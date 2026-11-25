# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Call and row ids."""

from __future__ import annotations

import os
import time


def uuid7() -> str:
    """A new UUIDv7, lower case, 8-4-4-4-12.

    RFC 9562: 48 bits of Unix milliseconds, version 7, 12 random bits, variant 10, 62 random bits. Two ids
    made within one millisecond may come out in either order: there is no counter.
    """
    ms = (time.time_ns() // 1_000_000) & ((1 << 48) - 1)
    rand = int.from_bytes(os.urandom(10), "big")  # 80 bits, of which 74 are used
    rand_a = (rand >> 62) & 0xFFF
    rand_b = rand & ((1 << 62) - 1)
    value = (ms << 80) | (0x7 << 76) | (rand_a << 64) | (0b10 << 62) | rand_b
    h = f"{value:032x}"
    return f"{h[:8]}-{h[8:12]}-{h[12:16]}-{h[16:20]}-{h[20:]}"
