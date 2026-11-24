# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The driver of the shared SDK cases: python -m bobr._driver [--async].

It speaks the line protocol of sdk/testcases/README.md: one JSON message per stdin line, one JSON
answer per stdout line, flushed after each. Logs go to stderr only. It exits 0 when stdin closes,
after closing the client. With --async it drives an AsyncClient instead of a Client.
"""

from __future__ import annotations

import asyncio
import json
import sys
from collections.abc import Awaitable, Callable, Sequence
from typing import Any, cast

import bobr

Msg = dict[str, Any]
"""One message or answer of the protocol."""

CALL_OPTIONS = (
    "model",
    "max_tokens",
    "temperature",
    "thinking",
    "tenant",
    "entity",
    "unit",
    "session",
    "run",
    "variant",
    "traceparent",
)
"""The optional fields of a call or stream message, passed to the SDK when present."""

RESOLVE_OPTIONS = ("model", "tenant", "entity", "variant")
"""The optional fields of a resolve message."""


def parse(line: str) -> tuple[str, Msg]:
    """The op and the message of one stdin line."""
    m: Any = json.loads(line)
    if not isinstance(m, dict):
        raise ValueError("a message must be a JSON object")
    msg = cast(Msg, m)
    return str(msg.get("op", "")), msg


def client_args(m: Msg) -> Msg:
    """The client's arguments from a config message."""
    args: Msg = {"url": m.get("url"), "key": m.get("key"), "vendor_keys": m.get("vendor_keys") or {}}
    if m.get("timeout_ms") is not None:
        args["timeout"] = m["timeout_ms"] / 1000
    if m.get("resolve_ttl_ms") is not None:
        args["resolve_ttl"] = m["resolve_ttl_ms"] / 1000
    if m.get("config_path"):
        args["config_path"] = m["config_path"]
    return args


def call_args(m: Msg) -> tuple[str, list[bobr.Message], Msg]:
    """The operation, the messages and the options present in a call or stream message."""
    return m["operation"], m.get("messages") or [], {k: m[k] for k in CALL_OPTIONS if k in m}


def resolve_options(m: Msg) -> Msg:
    """The options present in a resolve message."""
    return {k: m[k] for k in RESOLVE_OPTIONS if k in m}


def result_json(r: bobr.Result) -> Msg:
    """A call's answer without "ok": every Result field, and usage with its six counts."""
    u = r.usage
    return {
        "text": r.text,
        "finish_reason": r.finish_reason,
        "usage": {
            "input_tokens": u.get("input_tokens", 0),
            "cache_read_tokens": u.get("cache_read_tokens", 0),
            "cache_write_tokens": u.get("cache_write_tokens", 0),
            "cache_write_long_tokens": u.get("cache_write_long_tokens", 0),
            "reasoning_tokens": u.get("reasoning_tokens", 0),
            "output_tokens": u.get("output_tokens", 0),
        },
        "call_id": r.call_id,
        "vendor": r.vendor,
        "model": r.model,
        "variant": r.variant,
        "cost_usd": r.cost_usd,
        "fell_back": r.fell_back,
        "via": r.via,
    }


def stream_json(events: int, parts: list[str], result: bobr.Result) -> Msg:
    """A stream's answer: the count of text events, their text joined, and the call answer."""
    return {"ok": True, "events": events, "text": "".join(parts), "result": result_json(result)}


def driver_error(message: str) -> Msg:
    """An answer for a failure of the driver itself."""
    return {"ok": False, "error": {"code": "driver", "message": message, "status": 0}}


def error_answer(op: str, e: Exception) -> Msg:
    """The answer for an exception an op raised."""
    if isinstance(e, bobr.Error):
        return {
            "ok": False,
            "error": {
                "code": e.code,
                "message": e.message,
                "status": e.status,
                "retry_after_ms": e.retry_after_ms,
                "call_id": e.call_id,
                "retryable": e.retryable,
            },
        }
    if isinstance(e, NotImplementedError):
        return driver_error(f"{op} is not built yet")
    return driver_error(f"{op or 'message'} failed: {type(e).__name__}: {e}")


def write(answer: Msg) -> None:
    """Write one answer line on stdout and flush it."""
    sys.stdout.write(json.dumps(answer) + "\n")
    sys.stdout.flush()


# ---- The sync ops: each takes the client and the message and returns the answer ----


def op_call(client: bobr.Client, m: Msg) -> Msg:
    """call: one Client.call."""
    operation, messages, options = call_args(m)
    return {"ok": True, **result_json(client.call(operation, messages, **options))}


def op_stream(client: bobr.Client, m: Msg) -> Msg:
    """stream: one Client.stream, read to its end."""
    operation, messages, options = call_args(m)
    parts: list[str] = []
    with client.stream(operation, messages, **options) as s:
        for text in s:
            parts.append(text)
        result = s.result
    return stream_json(len(parts), parts, result)


def op_resolve(client: bobr.Client, m: Msg) -> Msg:
    """resolve: one Client.resolve."""
    return {"ok": True, "resolved": client.resolve(m["operation"], **resolve_options(m))}


def op_report(client: bobr.Client, m: Msg) -> Msg:
    """report: one Client.report."""
    r = client.report(m.get("rows") or [])
    return {"ok": True, "inserted": r.inserted, "skipped": r.skipped}


def op_flush(client: bobr.Client, m: Msg) -> Msg:
    """flush: one Client.flush."""
    return {"ok": True, "pending": client.flush()}


OPS: dict[str, Callable[[bobr.Client, Msg], Msg]] = {
    "call": op_call,
    "stream": op_stream,
    "resolve": op_resolve,
    "report": op_report,
    "flush": op_flush,
}
"""The sync handler of each op but config."""


# ---- The async ops: the same, with an AsyncClient ----


async def async_op_call(client: bobr.AsyncClient, m: Msg) -> Msg:
    """call: one AsyncClient.call."""
    operation, messages, options = call_args(m)
    return {"ok": True, **result_json(await client.call(operation, messages, **options))}


async def async_op_stream(client: bobr.AsyncClient, m: Msg) -> Msg:
    """stream: one AsyncClient.stream, read to its end."""
    operation, messages, options = call_args(m)
    parts: list[str] = []
    async with client.stream(operation, messages, **options) as s:
        async for text in s:
            parts.append(text)
        result = s.result
    return stream_json(len(parts), parts, result)


async def async_op_resolve(client: bobr.AsyncClient, m: Msg) -> Msg:
    """resolve: one AsyncClient.resolve."""
    return {"ok": True, "resolved": await client.resolve(m["operation"], **resolve_options(m))}


async def async_op_report(client: bobr.AsyncClient, m: Msg) -> Msg:
    """report: one AsyncClient.report."""
    r = await client.report(m.get("rows") or [])
    return {"ok": True, "inserted": r.inserted, "skipped": r.skipped}


async def async_op_flush(client: bobr.AsyncClient, m: Msg) -> Msg:
    """flush: one AsyncClient.flush."""
    return {"ok": True, "pending": await client.flush()}


ASYNC_OPS: dict[str, Callable[[bobr.AsyncClient, Msg], Awaitable[Msg]]] = {
    "call": async_op_call,
    "stream": async_op_stream,
    "resolve": async_op_resolve,
    "report": async_op_report,
    "flush": async_op_flush,
}
"""The async handler of each op but config; the same keys as OPS."""


# ---- The two loops ----


def no_client(op: str) -> Msg:
    """The answer for an op sent before a config message built a client."""
    return driver_error(f"{op}: no client; the config message failed or was not sent")


def run_sync() -> None:
    """Answer each stdin line with a Client until stdin closes, then close the client."""
    client: bobr.Client | None = None
    try:
        while line := sys.stdin.readline():
            if not line.strip():
                continue
            op = ""
            try:
                op, m = parse(line)
                if op == "config":
                    if client is not None:
                        old, client = client, None
                        old.close()
                    client = bobr.Client(**client_args(m))
                    answer: Msg = {"ok": True}
                elif op not in OPS:
                    answer = driver_error(f"unknown op {op}")
                elif client is None:
                    answer = no_client(op)
                else:
                    answer = OPS[op](client, m)
            except Exception as e:
                answer = error_answer(op, e)
            write(answer)
    finally:
        if client is not None:
            try:
                client.close()
            except Exception as e:
                print(f"driver: close failed: {type(e).__name__}", file=sys.stderr)


async def run_async() -> None:
    """Answer each stdin line with an AsyncClient until stdin closes, then close the client."""
    loop = asyncio.get_running_loop()
    client: bobr.AsyncClient | None = None
    try:
        while line := await loop.run_in_executor(None, sys.stdin.readline):
            if not line.strip():
                continue
            op = ""
            try:
                op, m = parse(line)
                if op == "config":
                    if client is not None:
                        old, client = client, None
                        await old.close()
                    client = bobr.AsyncClient(**client_args(m))
                    answer: Msg = {"ok": True}
                elif op not in ASYNC_OPS:
                    answer = driver_error(f"unknown op {op}")
                elif client is None:
                    answer = no_client(op)
                else:
                    answer = await ASYNC_OPS[op](client, m)
            except Exception as e:
                answer = error_answer(op, e)
            write(answer)
    finally:
        if client is not None:
            try:
                await client.close()
            except Exception as e:
                print(f"driver: close failed: {type(e).__name__}", file=sys.stderr)


def main(argv: Sequence[str]) -> int:
    """Run the driver; argv holds the flags. Returns the exit code."""
    use_async = False
    for flag in argv:
        if flag == "--async":
            use_async = True
        else:
            print(f"unknown flag {flag}", file=sys.stderr)
            return 2
    if use_async:
        asyncio.run(run_async())
    else:
        run_sync()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
