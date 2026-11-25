# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The cost of a direct call (R9), and the shared cost cases."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any, cast

import pytest

from bobr._core import cost
from bobr._types import Price, Usage

COST_CASES = Path(__file__).resolve().parents[3] / "testdata" / "cost-cases.json"

# The SDKs price chat only: cases with modality token counts or counted usage are the gateway's.
SKIP_KEYS = ("audio_input_tokens", "image_input_tokens", "audio_output_tokens", "image_output_tokens", "units_counted")


def test_cost_cases_file() -> None:
    if not COST_CASES.exists():
        pytest.skip(f"{COST_CASES} does not exist")
    data = cast(dict[str, Any], json.loads(COST_CASES.read_text()))
    tolerance = float(data["tolerance_usd"])
    ran = 0
    for case in cast(list[dict[str, Any]], data["cases"]):
        usage = cast(Usage, case["usage"])
        if "units" in usage or "vendor_cost_usd" in usage:
            continue  # a direct call counts no units and gets no vendor cost
        if any(cast(dict[str, Any], case["usage"]).get(k) is not None for k in SKIP_KEYS):
            continue
        usd, source = cost.cost(cast(Price, case["price"]), cast("Price | None", case.get("vendor_price")), usage)
        name = case["name"]
        assert abs(usd - float(case["cost_usd"])) <= tolerance, f"{name}: cost {usd}, want {case['cost_usd']}"
        assert source == case["cost_source"], f"{name}: source {source}, want {case['cost_source']}"
        ran += 1
    assert ran > 0


def test_cost_rules() -> None:
    usage: Usage = {"input_tokens": 12, "output_tokens": 5}
    zero: Usage = {
        "input_tokens": 0,
        "cache_read_tokens": 0,
        "cache_write_tokens": 0,
        "cache_write_long_tokens": 0,
        "reasoning_tokens": 0,
        "output_tokens": 0,
    }
    assert cost.cost({"input": 1, "output": 2}, None, zero) == (0, "none")
    assert cost.cost({"input": 0, "output": 0}, None, usage) == (0, "none")
    assert cost.cost(None, None, usage) == (0, "none")
    assert cost.cost({"per_unit": 0.5, "unit_kind": "second"}, None, usage) == (0, "estimate")
    assert cost.cost({"input": 1, "output": 2}, None, usage) == (0.000022, "price_table")

    # Cache reads with no cache_read rate are billed at input, and the cost is an estimate.
    assert cost.cost({"input": 1, "output": 2}, None, {"cache_read_tokens": 10}) == (0.00001, "estimate")
    # Long cache writes with no rate take the cache-write rate.
    assert cost.cost({"input": 1, "cache_write": 3}, None, {"cache_write_long_tokens": 10}) == (0.00003, "estimate")
    assert cost.cost({"input": 1, "cache_write_long": 4}, None, {"cache_write_long_tokens": 10}) == (
        0.00004,
        "price_table",
    )
    # Reasoning with no rate is billed as output, and that is not an estimate.
    assert cost.cost({"output": 2}, None, {"reasoning_tokens": 10}) == (0.00002, "price_table")

    # A route vendor price replaces the model's whole price: the model's output rate is not used.
    usd, source = cost.cost({"input": 1, "output": 2}, {"input": 3}, usage)
    assert (usd, source) == (0.000036, "estimate")
    # A vendor price that is not an object is ignored.
    assert cost.cost({"input": 1, "output": 2}, cast(Price, "x"), usage) == (0.000022, "price_table")

    # A bool, a string, NaN or infinity as a price reads as 0.
    assert cost.cost(cast(Price, {"input": True, "output": 2}), None, usage) == (0.00001, "estimate")
    assert cost.cost(cast(Price, {"input": "1", "output": 2}), None, usage) == (0.00001, "estimate")
    assert cost.cost(cast(Price, {"input": float("nan"), "output": float("inf")}), None, usage) == (0, "none")
    assert cost.cost(cast(Price, {"input": True}), None, usage) == (0, "none")


def test_cost_rounds_half_up() -> None:
    usd, source = cost.cost({"input": 0.0005}, None, {"input_tokens": 1})
    assert 0.0005 / 1e6 * 1e9 == 0.5  # exactly half a nano-dollar
    assert round(0.0005 / 1e6 * 1e9) == 0  # what round() would give
    assert (usd, source) == (0.000000001, "price_table")
