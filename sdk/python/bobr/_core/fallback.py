# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The direct call to an operation's first vendor while the gateway is down (R8, R9)."""

from __future__ import annotations

import contextlib
import dataclasses
import ipaddress
import json
import math
import time
from collections.abc import Generator, Mapping
from dataclasses import dataclass, field
from typing import Any, cast
from urllib.parse import urlsplit

from bobr._core import call, cost, ids, ledger, prompts, resolve, tenancy
from bobr._core.effects import Effect, HTTPRequest, HTTPResponse, NoAnswer
from bobr._core.state import State
from bobr._errors import Error, GatewayUnreachable, Timeout, VendorError
from bobr._types import Message, Price, Resolved, Result, Usage

_NO_USAGE = Usage(
    input_tokens=0,
    cache_read_tokens=0,
    cache_write_tokens=0,
    cache_write_long_tokens=0,
    reasoning_tokens=0,
    output_tokens=0,
)


@dataclass(frozen=True)
class _Plan:
    """What a direct call needs, taken from the cached config (R8 steps 1 to 4)."""

    resolved: Resolved
    vendor: str  # the first vendor's name
    vendor_model: str  # the route vendor's id for the model; "" when it has none
    endpoint: dict[str, Any]
    model_price: Price | None
    vendor_price: Price | None  # the route vendor's price, which replaces the model's (R9)
    key: str = field(repr=False)  # never in a repr (constraint 14)


def _now_ms() -> int:
    """Unix time in milliseconds. A module function, so tests can replace it."""
    return int(time.time() * 1000)


def _obj(value: object) -> dict[str, Any]:
    """value when it is a JSON object, else {}."""
    return cast(dict[str, Any], value) if isinstance(value, dict) else {}


def _first(value: object) -> object:
    """The first element of a non-empty list, else None."""
    return cast(list[object], value)[0] if isinstance(value, list) and value else None


def _str(value: object) -> str:
    return value if isinstance(value, str) else ""


def _loopback(host: str) -> bool:
    """Whether host is localhost or a literal loopback address: 127.0.0.0/8 or ::1. A name that only starts
    with 127. is not one, nor is an IPv4-mapped IPv6 address, which Python 3.13 and later call loopback."""
    if host == "localhost":
        return True
    try:
        ip = ipaddress.ip_address(host)
    except ValueError:
        return False
    return ip.is_loopback and not (isinstance(ip, ipaddress.IPv6Address) and ip.ipv4_mapped is not None)


def _host_of(pin: str) -> str:
    """A pinned host name, lower case, without a port."""
    try:
        return urlsplit(f"//{pin.strip()}").hostname or pin.strip().lower()
    except ValueError:
        return pin.strip().lower()


def _plan(state: State, req: call.CallRequest, resolved: Resolved | None) -> _Plan:
    """R8 steps 1 to 4 and the vendor_hosts rule. Each refusal raises gateway_unreachable, sending nothing."""

    def refuse(what: str) -> GatewayUnreachable:
        return GatewayUnreachable("gateway_unreachable", f"bobr at {state.url} is down, and {what}", status=0)

    op = json.dumps(req.operation, ensure_ascii=False)
    if resolved is None:
        scope = [
            f"{name} {json.dumps(value, ensure_ascii=False)}"
            for name, value in (
                ("tenant", req.tenant),
                ("entity", req.entity),
                ("variant", req.variant),
                ("pick", req.pick),
                ("privacy", tenancy.privacy_header(req.privacy)),
            )
            if value
        ]
        raise refuse(f"no config is cached for operation {op}" + (f" ({', '.join(scope)})" if scope else ""))
    if resolved.get("no_direct_fallback"):
        raise refuse(f"the cached config of operation {op} says no_direct_fallback: it never goes to a vendor directly")
    model = _obj(resolved.get("model"))
    route_vendor = _obj(_first(_obj(_first(model.get("route"))).get("vendors")))
    vendor = _str(route_vendor.get("vendor"))
    if not vendor:
        raise refuse(f"the cached config of operation {op} has no route")
    endpoint = _obj(_obj(resolved.get("vendors")).get(vendor))
    base_url = _str(endpoint.get("base_url"))
    if not base_url:
        raise refuse(f"the cached config names no endpoint for vendor {vendor}")
    try:
        parts = urlsplit(base_url)
        host = parts.hostname or ""
        _ = parts.port  # raises ValueError for a port that is not a number
    except ValueError:
        parts, host = None, ""
    if (
        parts is None
        or parts.scheme not in ("http", "https")
        or not host
        or "@" in parts.netloc
        or "?" in base_url  # a query or a fragment would swallow the /chat/completions the request adds
        or "#" in base_url
    ):
        raise refuse(f"the cached config's endpoint for vendor {vendor} is not a valid http or https URL")
    if parts.scheme != "https" and not _loopback(host):
        shown = f"[{host}]" if ":" in host else host
        raise refuse(
            "the SDK sends a vendor key only over https or to a loopback address, "
            f"and the endpoint of vendor {vendor} is {parts.scheme}://{shown}"
        )
    pin = state.vendor_hosts.get(vendor)
    if pin and _host_of(pin) != host:
        raise refuse(f"vendor {vendor} is pinned to host {pin}, and the cached config's endpoint is on {host}")
    adapter = _str(endpoint.get("adapter"))
    if adapter != "openai":
        raise refuse(f"this SDK cannot call the {adapter or 'unnamed'} adapter of vendor {vendor} directly")
    key = state.vendor_keys.get(vendor, "")
    if not key:
        raise refuse(f"the app holds no key for vendor {vendor}")
    model_price, vendor_price = model.get("price"), route_vendor.get("price")
    return _Plan(
        resolved=resolved,
        vendor=vendor,
        vendor_model=_str(route_vendor.get("vendor_model")),
        endpoint=endpoint,
        model_price=cast(Price, model_price) if isinstance(model_price, dict) else None,
        vendor_price=cast(Price, vendor_price) if isinstance(vendor_price, dict) else None,
        key=key,
    )


def _direct_body(
    req: call.CallRequest, resolved: Resolved, endpoint: Mapping[str, Any], vendor_model: str
) -> dict[str, Any]:
    """R8 step 5's body: the registry's settings win over the caller, field by field. Never a stream key."""
    settings = _obj(resolved.get("settings"))
    body: dict[str, Any] = {
        "model": vendor_model or _str(resolved.get("model_name")),
        "messages": [{"role": m.get("role", ""), "content": m.get("content", "")} for m in req.messages],
    }
    max_tokens: object = settings.get("max_tokens")
    if isinstance(max_tokens, bool) or not isinstance(max_tokens, int) or max_tokens <= 0:
        max_tokens = req.max_tokens if req.max_tokens is not None and req.max_tokens > 0 else None
    if max_tokens is not None:
        body[_str(endpoint.get("max_tokens_field")) or "max_tokens"] = max_tokens
    temperature: object = settings.get("temperature")
    if isinstance(temperature, bool) or not isinstance(temperature, (int, float)) or not math.isfinite(temperature):
        temperature = req.temperature
    if temperature is not None:
        body["temperature"] = temperature
    thinking = _str(settings.get("thinking")) or req.thinking
    if thinking:
        body["reasoning_effort"] = "xhigh" if thinking == "max" else thinking
    return body


def direct_call(state: State, req: call.CallRequest) -> Generator[Effect, Any, Result]:
    """R8 and R9: plan, send, cost, queue the row."""
    with state.lock:
        cached = state.configs.get(resolve.call_key(req))  # its pick and privacy too: never a config without them
    plan = _plan(state, req, cached.resolved if cached is not None else None)
    v, key = plan.vendor, plan.key
    bound = plan.resolved.get("prompt")
    binding: object = _obj(plan.resolved.get("settings")).get("prompt")
    if not isinstance(bound, dict) and isinstance(binding, dict):
        # P8: a binding with no prompt is one bobr could not serve, which the gateway refuses with not_found; so does
        # this, before anything is sent or queued.
        b = cast(dict[str, object], binding)
        version, label = b.get("version"), b.get("label")
        ref = f"{b.get('name')}@" + (
            f"v{version}"
            if isinstance(version, int) and not isinstance(version, bool) and version > 0
            else (label if isinstance(label, str) and label else "production")
        )
        raise Error(
            "not_found",
            f"bobr at {state.url} is down, and operation {json.dumps(req.operation, ensure_ascii=False)} binds prompt "
            f"{ref}, which bobr could not serve when the config was cached",
        )
    if isinstance(bound, dict):  # P8: the fill step; a render error raises before anything is sent or queued
        filled = prompts.fill_messages(bound, req.variables or {}, req.messages)
        req = dataclasses.replace(req, messages=cast(list[Message], filled))

    def redact(message: str) -> str:
        return message.replace(key, "***")  # a vendor may echo the key it got

    body = _direct_body(req, plan.resolved, plan.endpoint, plan.vendor_model)
    headers = {"Content-Type": "application/json", "Accept": "application/json"}
    key_header = _str(plan.endpoint.get("key_header"))
    if key_header:
        headers[key_header] = key
    else:
        headers["Authorization"] = f"Bearer {key}"
    url = _str(plan.endpoint.get("base_url")).rstrip("/") + "/chat/completions"

    call_id = ids.uuid7()
    started = _now_ms()
    status, finish_reason, usage, usd, source, error_code, bad_body = 0, "", _NO_USAGE.copy(), 0.0, "none", "", False
    outcome: Result | Exception
    try:
        answer: object = yield HTTPRequest("POST", url, headers, json.dumps(body, separators=(",", ":")).encode())
    except Exception as e:  # the loop could not send it: no answer, and the row is queued all the same
        outcome = e
    else:
        if isinstance(answer, NoAnswer):
            if answer.timeout:
                outcome = Timeout("timeout", f"vendor {v} sent no answer within {state.timeout} s", status=0)
            else:
                outcome = VendorError("vendor_error", redact(f"vendor {v} did not answer ({answer.detail})"), status=0)
        elif isinstance(answer, HTTPResponse):
            status = answer.status
            try:
                parsed: object = json.loads(answer.body)
            except (ValueError, RecursionError):
                parsed = None
            if status == 200 and isinstance(parsed, dict):
                text, finish_reason, usage = call.read_completion(parsed)
                usd, source = cost.cost(plan.model_price, plan.vendor_price, usage)
                outcome = Result(
                    text=text,
                    finish_reason=finish_reason,
                    usage=usage,
                    call_id=call_id,
                    vendor=v,
                    model=_str(plan.resolved.get("model_name")),
                    variant=_str(plan.resolved.get("variant")),
                    cost_usd=usd,
                    fell_back=False,
                    via="direct",
                    trace_id=ledger.trace_id(req.traceparent, call_id),  # the row's (R15)
                )
            else:
                err = _obj(_obj(parsed).get("error"))
                error_code, message = _str(err.get("code")), _str(err.get("message"))
                detail = f"vendor {v} answered {status}" + (f": {message}" if message else "")
                outcome = VendorError("vendor_error", redact(detail), status=status)
                bad_body = status == 200
        else:
            outcome = TypeError(f"an HTTPRequest was answered with {type(answer).__name__}")

    with contextlib.suppress(Exception):  # the queue never fails a call (constraint 12)
        row = ledger.direct_row(
            req,
            plan.resolved,
            call_id=call_id,
            started_at_ms=started,
            latency_ms=_now_ms() - started,
            vendor=v,
            vendor_model=_str(body.get("model")),
            status=status,
            finish_reason=finish_reason,
            usage=usage,
            cost_usd=usd,
            cost_source=source,
            error_code=error_code,
        )
        if isinstance(bound, dict):  # the prompt version the call ran with: the bound one, else a fetched one
            row["prompt_name"], row["prompt_version"] = _str(bound.get("name")), bound.get("version", 0)
        elif req.prompt is not None and not req.prompt.is_fallback:
            row["prompt_name"], row["prompt_version"] = req.prompt.name, req.prompt.version
        if bad_body:  # direct_row would read status 200 as ok
            row["status"], row["error_kind"], row["http_status"] = "error", "server_error", 200
            row.pop("finish_reason", None)
        yield from ledger.enqueue(state, row)

    if isinstance(outcome, Result):
        return outcome
    raise outcome
