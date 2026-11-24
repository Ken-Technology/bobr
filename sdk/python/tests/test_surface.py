# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The SDK's public surface, its errors and the driver's protocol, with no network."""

from __future__ import annotations

import dataclasses
import json
import subprocess
import sys
from typing import Any

import pytest

import bobr
from bobr._core.state import State
from bobr._driver import error_answer


def run_driver(
    lines: list[dict[str, Any]], *flags: str
) -> tuple[list[dict[str, Any]], subprocess.CompletedProcess[str]]:
    """Run the driver with these messages on stdin; return its answers and the finished process."""
    stdin = "".join(json.dumps(m) + "\n" for m in lines)
    proc = subprocess.run(
        [sys.executable, "-m", "bobr._driver", *flags],
        input=stdin,
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )
    return [json.loads(line) for line in proc.stdout.splitlines()], proc


def test_public_names() -> None:
    for name in bobr.__all__:
        assert hasattr(bobr, name), name
    assert bobr.__version__ == "0.0.0"


def test_error_fields() -> None:
    e = bobr.RateLimited("rate_limit", "slow down", status=429, retry_after_ms=2000, call_id="c1", retryable=True)
    assert isinstance(e, bobr.APIError)
    assert isinstance(e, bobr.Error)
    assert (e.code, e.message, e.status, e.retry_after_ms, e.call_id, e.retryable) == (
        "rate_limit",
        "slow down",
        429,
        2000,
        "c1",
        True,
    )
    assert str(e) == "rate_limit: slow down"


def test_result_is_frozen() -> None:
    r = bobr.Result(
        text="",
        finish_reason="",
        usage={},
        call_id="",
        vendor="",
        model="",
        variant="",
        cost_usd=None,
        fell_back=False,
        via="gateway",
    )
    for f in dataclasses.fields(r):
        with pytest.raises(dataclasses.FrozenInstanceError):
            setattr(r, f.name, "x")


def test_state_repr_hides_keys() -> None:
    s = State(
        url="http://127.0.0.1:8080",
        key="sk-secret",
        vendor_keys={"fake-a": "vk-secret"},
        vendor_hosts={"fake-a": "127.0.0.1"},
        timeout=60.0,
        resolve_ttl=300.0,
        config_path=None,
    )
    text = repr(s)
    assert "sk-secret" not in text
    assert "vk-secret" not in text
    assert "http://127.0.0.1:8080" in text


def test_driver_not_built() -> None:
    # In process, so the check stays true once the SDK methods are built.
    assert error_answer("call", NotImplementedError()) == {
        "ok": False,
        "error": {"code": "driver", "message": "call is not built yet", "status": 0},
    }


@pytest.mark.parametrize("flags", [[], ["--async"]])
def test_driver_call_before_config(flags: list[str]) -> None:
    # No config message, so no client: the answer stays the driver's own whatever the SDK builds.
    call = {"op": "call", "operation": "support.reply", "messages": [{"role": "user", "content": "hi"}]}
    answers, proc = run_driver([call], *flags)
    assert proc.returncode == 0, proc.stderr
    assert len(answers) == 1, proc.stdout
    assert answers[0]["ok"] is False
    assert answers[0]["error"]["code"] == "driver"
    assert answers[0]["error"]["status"] == 0


@pytest.mark.parametrize("flags", [[], ["--async"]])
def test_driver_unknown_op(flags: list[str]) -> None:
    answers, proc = run_driver([{"op": "nope"}], *flags)
    assert proc.returncode == 0, proc.stderr
    assert len(answers) == 1, proc.stdout
    assert answers[0]["ok"] is False
    assert answers[0]["error"]["code"] == "driver"
    assert "nope" in answers[0]["error"]["message"]


def test_driver_answers_a_bad_message() -> None:
    proc = subprocess.run(
        [sys.executable, "-m", "bobr._driver"],
        input="not json\n[1]\n",
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )
    assert proc.returncode == 0, proc.stderr
    answers = [json.loads(line) for line in proc.stdout.splitlines()]
    assert [a["error"]["code"] for a in answers] == ["driver", "driver"]
    assert "JSONDecodeError" in answers[0]["error"]["message"]
    assert "ValueError" in answers[1]["error"]["message"]


def test_driver_rejects_unknown_flag() -> None:
    _, proc = run_driver([], "--no-such-flag")
    assert proc.returncode == 2
    assert "unknown flag" in proc.stderr
