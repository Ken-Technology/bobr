# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""Budgets (R17): the X-Bobr-Budget mark on a call's answer, and the budget check."""

from __future__ import annotations

import json
import math
import re
from collections.abc import Generator
from typing import cast
from urllib.parse import urlencode

from bobr._core import call
from bobr._core.effects import HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import BadResponse, GatewayUnreachable
from bobr._types import BudgetCheck, BudgetMark

# Of RFC 8941 as R17 reads it: a member's key, a bare value (printable ASCII but a space or a quote), an action
# token, a number, and a whole number of at most 15 digits.
_KEY = re.compile(r"[a-z*][a-z0-9_.*-]*")
_BARE = re.compile(r"[!#-~]+")
_TOKEN = re.compile(r"[A-Za-z*][!#$%&'*+.^_`|~0-9A-Za-z:/-]*")
_NUMBER = re.compile(r"-?[0-9]+(\.[0-9]+)?")
_WHOLE = re.compile(r"-?[0-9]{1,15}")
# The keys of a BudgetMark: R17 reads only these, and skips any other key whatever follows it.
_FIELDS = ("name", "bucket", "used", "remaining", "resets", "action")


def _members(value: str) -> list[str] | None:
    """value split on the commas outside double quotes, each member trimmed of spaces and tabs. None when a
    quote is left open or a member is empty."""
    members: list[str] = []
    start, quoted, i = 0, False, 0
    while i < len(value):
        c = value[i]
        if quoted and c == "\\":
            i += 1  # the escaped character
        elif c == '"':
            quoted = not quoted
        elif not quoted and c == ",":
            members.append(value[start:i])
            start = i + 1
        i += 1
    if quoted:
        return None
    members.append(value[start:])
    members = [m.strip(" \t") for m in members]
    return None if "" in members else members


def _value(value: str) -> tuple[str, bool] | None:
    """A member's value and whether it was quoted: a string in double quotes, with \\" and \\\\ unescaped and
    nothing after the closing quote, or a bare token or number. None when it does not parse."""
    if not value.startswith('"'):
        return (value, False) if _BARE.fullmatch(value) else None
    out: list[str] = []
    i = 1
    while i < len(value):
        c = value[i]
        if c == "\\":
            if value[i + 1 : i + 2] not in ('"', "\\"):
                return None
            out.append(value[i + 1])
            i += 2
            continue
        if c == '"':
            return ("".join(out), True) if i == len(value) - 1 else None
        if not " " <= c <= "~":
            return None
        out.append(c)
        i += 1
    return None  # no closing quote


def parse_budget_header(value: str | None) -> BudgetMark | None:
    """X-Bobr-Budget as a BudgetMark (R17); None when it is absent or does not parse, never an error.

    name and bucket are strings, action a token or a string, used and remaining numbers, resets a whole number;
    a key the SDK does not know is skipped whatever follows it, a flag, parameters or a list (R14), and a key that
    comes twice takes its last value.
    """
    members = _members(value) if value is not None else None
    if members is None:
        return None
    name = action = ""
    bucket = ""
    used: float | None = None
    remaining: float | None = None
    resets: int | None = None
    for member in members:
        key = re.split("[=;]", member, maxsplit=1)[0]  # up to its value or its first parameter
        if not _KEY.fullmatch(key):
            return None
        if key not in _FIELDS:
            continue
        rest = member[len(key) :]
        parsed = _value(rest[1:]) if rest.startswith("=") else None
        if parsed is None:
            return None
        text, quoted = parsed
        if key in ("name", "bucket"):
            if not quoted:
                return None
            if key == "name":
                name = text
            else:
                bucket = text
        elif key == "action":
            if not quoted and not _TOKEN.fullmatch(text):
                return None
            action = text
        elif key in ("used", "remaining"):
            if quoted or not _NUMBER.fullmatch(text) or not math.isfinite(float(text)):
                return None
            if key == "used":
                used = float(text)
            else:
                remaining = float(text)
        elif key == "resets":
            if quoted or not _WHOLE.fullmatch(text):
                return None
            resets = int(text)
    if not name or not action or used is None or remaining is None:
        return None
    return BudgetMark(name=name, bucket=bucket, used=used, remaining=remaining, resets=resets, action=action)


def check_budgets(
    state: State, operation: str, *, tenant: str | None = None, entity: str | None = None
) -> Generator[HTTPRequest, HTTPResponse | NoAnswer, BudgetCheck]:
    """Ask bobr how its budgets would treat one call of operation now (R17), and return its answer as sent.

    Sent once (R13). It never falls back (a check needs bobr) and posts no queued rows (R11).
    """
    pairs = [("operation", operation)]
    pairs += [(name, v) for name, v in (("tenant", tenant), ("entity", entity)) if v]
    headers = {"Authorization": f"Bearer {state.key}", "Accept": "application/json"}
    answer = cast(object, (yield HTTPRequest("GET", f"{state.url}/admin/v1/budget-check?{urlencode(pairs)}", headers)))
    if not isinstance(answer, (HTTPResponse, NoAnswer)):
        raise TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")
    if isinstance(answer, HTTPResponse) and call.gateway_down(answer):  # a proxy's 502, 503 or 504 (R5)
        raise GatewayUnreachable("gateway_unreachable", f"bobr gave no answer (a proxy answered {answer.status})")
    if isinstance(answer, NoAnswer) or answer.status != 200:
        raise call.read_error(answer)  # R4's error; with no answer gateway_unreachable, or timeout (R6)
    try:
        body: object = json.loads(answer.body)
    except (ValueError, RecursionError):  # UnicodeDecodeError is a ValueError
        body = None
    if not isinstance(body, dict):
        raise BadResponse("bad_response", "bobr's budget check answer is not a JSON object", status=200)
    return cast(BudgetCheck, body)
