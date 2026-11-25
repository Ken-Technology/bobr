# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""bobr.headers(): R2's X-Bobr-* and traceparent headers, for a request sent another way."""

from __future__ import annotations

import bobr

TRACEPARENT = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"


def test_headers_all_fields() -> None:
    h = bobr.headers(
        "op",
        tenant="t1",
        entity="e1",
        unit="u1",
        session="s1",
        variant="cand",
        run="r1",
        traceparent=TRACEPARENT,
    )
    assert h == {
        "X-Bobr-Operation": "op",
        "X-Bobr-Tenant": "t1",
        "X-Bobr-Entity": "e1",
        "X-Bobr-Unit": "u1",
        "X-Bobr-Session": "s1",
        "X-Bobr-Variant": "cand",
        "X-Bobr-Run": "r1",
        "traceparent": TRACEPARENT,
    }
    assert list(h) == [  # R2's order
        "X-Bobr-Operation",
        "X-Bobr-Tenant",
        "X-Bobr-Entity",
        "X-Bobr-Unit",
        "X-Bobr-Session",
        "X-Bobr-Variant",
        "X-Bobr-Run",
        "traceparent",
    ]


def test_headers_unset_left_out() -> None:
    assert bobr.headers("op", tenant="", entity=None) == {"X-Bobr-Operation": "op"}
