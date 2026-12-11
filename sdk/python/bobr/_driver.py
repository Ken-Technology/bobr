# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The driver of the shared SDK cases: python -m bobr._driver [--async] [--via openai].

It speaks the line protocol of sdk/testcases/README.md: one JSON message per stdin line, one JSON
answer per stdout line, flushed after each. Logs go to stderr only. It exits 0 when stdin closes,
after closing the client. With --async it drives an AsyncClient instead of a Client. With --via openai,
call and stream go through the official OpenAI client on the client's http_client(), and resolve,
report and flush through the client itself. Its OpenTelemetry SDK exports the spans of the op trace to the
client's bobr, as an app's would.
"""

from __future__ import annotations

import asyncio
import contextlib
import json
import re
import secrets
import sys
from collections.abc import Awaitable, Callable, Generator, Sequence
from typing import TYPE_CHECKING, Any, NamedTuple, cast

import httpx

import bobr
from bobr._client import _response  # pyright: ignore[reportPrivateUsage]
from bobr._core.call import read_error, read_result

if TYPE_CHECKING:  # a dev dependency: imported only by the --via openai mode
    import openai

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
    "tracestate",
    "pick",
    "variables",
)
"""The optional fields of a call or stream message, passed to the SDK when present. privacy is converted."""

RESOLVE_OPTIONS = ("model", "tenant", "entity", "variant", "pick")
"""The optional fields of a resolve message. privacy is converted."""

SCOPE_OPTIONS = ("model", "tenant", "entity", "unit", "session", "run", "variant", "traceparent")
"""The optional fields an evaluate and an ocr message share (R18)."""

EVALUATE_OPTIONS = ("context", "allow_abstain", "extra", *SCOPE_OPTIONS)
"""The optional fields of an evaluate message."""

OCR_OPTIONS = ("pages", "include_image_base64", *SCOPE_OPTIONS)
"""The optional fields of an ocr message."""

FEATURES = ["adapters", "prompts", "batch", "tracing"]
"""What the config answer lists: adapters runs the evaluate and ocr cases (R18), prompts the prompt cases, batch the
batch ops (R19), tracing the op trace (R21)."""

BATCH_SPEC = ("within", "deadline", "lanes", "escalate", "max_cost_usd", "confidence", "max_concurrency", "page_rows")
"""The optional fields of a batch_submit message, passed to submit when present."""

WAIT_MAX_DELAY = 2.0
"""The longest wait between a batch_submit's reads of its job, in seconds: with the SDK's 30, a job that ends after
15 seconds would be read at 31, past the runner's 30-second answer timeout."""

OUTCOME_OPTIONS = ("unit", "tenant", "entity", "call_id", "value", "at", "external_id")
"""The optional fields of an outcome message (R16)."""

SCORE_OPTIONS = ("value", "choice", "comment", "external_id", "trace_id", "span_id", "session_id")
"""The optional fields of a score message (R20), the targets other than call_id among them."""

TRACE_OPTIONS = ("session", "user", "input", "sensitive")
"""The optional fields of a trace message (R21), passed to trace() when present."""

TRACING: dict[str, Any] = {}
"""The driver's OpenTelemetry SDK, set up once per process at the first config: "provider", and "exporter", which
forwards each span to the OTLP exporter of the latest config."""

TRACEPARENT = re.compile(r"00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})")
"""A version 00 traceparent: its trace id, span id and flags."""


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
    if m.get("prompt_ttl_ms") is not None:
        args["prompt_ttl"] = m["prompt_ttl_ms"] / 1000
    if m.get("prompt_cache_dir"):
        args["cache_dir"] = m["prompt_cache_dir"]
    return args


def privacy_of(m: Msg) -> Msg:
    """The privacy field of a message ({"zdr", "no_training", "regions"}) as the SDK's PrivacyNeed, when present."""
    p: object = m.get("privacy")
    if not isinstance(p, dict):
        return {}
    d = cast(Msg, p)
    regions = tuple(d.get("regions") or ())
    return {
        "privacy": bobr.PrivacyNeed(zdr=bool(d.get("zdr")), no_training=bool(d.get("no_training")), regions=regions)
    }


def call_args(m: Msg) -> tuple[str, list[bobr.Message], Msg]:
    """The operation, the messages and the options present in a call or stream message."""
    options = {**{k: m[k] for k in CALL_OPTIONS if k in m}, **privacy_of(m)}
    if isinstance(m.get("cache"), dict):
        options["cache"] = cache_options(m["cache"])
    return m["operation"], m.get("messages") or [], options


def cache_options(c: Msg) -> bobr.CacheOptions:
    """A message's cache option, {"no_cache", "no_store", "max_age_seconds"}, as CacheOptions."""
    return bobr.CacheOptions(
        no_cache=c.get("no_cache") is True,
        no_store=c.get("no_store") is True,
        max_age_seconds=c.get("max_age_seconds"),
    )


def budget_json(b: bobr.BudgetMark | None) -> Msg | None:
    """A result's budget mark with its six keys; None when there is none."""
    if b is None:
        return None
    return {
        "name": b.name,
        "bucket": b.bucket,
        "used": b.used,
        "remaining": b.remaining,
        "resets": b.resets,
        "action": b.action,
    }


def resolve_options(m: Msg) -> Msg:
    """The options present in a resolve message."""
    return {**{k: m[k] for k in RESOLVE_OPTIONS if k in m}, **privacy_of(m)}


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
        "trace_id": r.trace_id,
        "payer": r.payer,
        "privacy": r.privacy,
        "cache": {
            "status": r.cache.status,
            "reason": r.cache.reason,
            "age_seconds": r.cache.age_seconds if r.cache.age_seconds is not None else 0,  # the README's 0
        },
        "budget": budget_json(r.budget),
    }


def stream_json(events: int, parts: list[str], result: bobr.Result) -> Msg:
    """A stream's answer: the count of text events, their text joined, and the call answer."""
    return {"ok": True, "events": events, "text": "".join(parts), "result": result_json(result)}


def media_options(m: Msg, names: tuple[str, ...]) -> Msg:
    """The options of a message that are present and not null."""
    return {k: m[k] for k in names if m.get(k) is not None}


def info_json(r: bobr.EvalResult | bobr.OcrResult) -> Msg:
    """The call fields of an evaluate or ocr answer (R18)."""
    return {
        "call_id": r.call_id,
        "vendor": r.vendor,
        "model": r.model,
        "variant": r.variant,
        "cost_usd": r.cost_usd,
        "fell_back": r.fell_back,
        "via": r.via,
    }


def answer_json(a: bobr.EvalAnswer) -> Msg:
    """One EvalAnswer as bobr's JSON: question, kind and abstained, and each other field it carries."""
    out: Msg = {"question": a.question, "kind": a.kind, "abstained": a.abstained}
    for name in ("boolean", "probability", "choice", "probabilities", "confidence", "score", "level"):
        value = getattr(a, name)
        if value is not None:
            out[name] = dict(value) if name == "probabilities" else value
    if a.reason:
        out["reason"] = a.reason
    return out


def evaluation_json(r: bobr.EvalResult) -> Msg:
    """An evaluate answer: the verdicts, the usage's three fields and the call fields."""
    u = r.usage
    return {
        "ok": True,
        "id": r.id,
        "verdicts": [{"item": v.item, "answers": [answer_json(a) for a in v.answers]} for v in r.verdicts],
        "usage": {
            "units": u.get("units", 0),
            "unit_kind": u.get("unit_kind", ""),
            "units_counted": u.get("units_counted", False) is True,
        },
        **info_json(r),
    }


def ocr_json(r: bobr.OcrResult) -> Msg:
    """An ocr answer: each page's index and markdown, pages_processed and the call fields."""
    pages = [{"index": p.index, "markdown": p.markdown} for p in r.pages]
    return {"ok": True, "pages": pages, "pages_processed": r.pages_processed, **info_json(r)}


def outcome_json(r: bobr.OutcomeResult) -> Msg:
    """An outcome answer; a result that holds an error is raised, so it is answered as a failed method."""
    if r.error is not None:
        raise r.error
    return {"ok": True, "inserted": r.inserted, "duplicates": r.duplicates}


def score_json(r: bobr.ScoreResult) -> Msg:
    """A score answer: the score as bobr sent it; a result that holds an error is raised, as for an outcome."""
    if r.error is not None:
        raise r.error
    return {"ok": True, "score": r.score}


def deleted_json(r: bobr.ScoreResult) -> Msg:
    """A score_delete answer; a result that holds an error is raised, as for an outcome."""
    if r.error is not None:
        raise r.error
    return {"ok": True}


@contextlib.contextmanager
def in_span(m: Msg) -> Generator[Msg, None, None]:
    """With active_span, run the block inside a new span that is a child of active_span.traceparent: its trace id
    and flags, active_span.tracestate as its trace state, and a new random span id, which it yields as
    {"active_span_id": ...} for the answer. With no active_span it yields {}."""
    active: object = m.get("active_span")
    if not isinstance(active, dict):
        yield {}
        return
    from opentelemetry.trace import NonRecordingSpan, SpanContext, TraceFlags, TraceState, use_span

    a = cast(Msg, active)
    p = TRACEPARENT.fullmatch(str(a.get("traceparent") or ""))
    if p is None:
        raise ValueError("active_span.traceparent is not a valid version 00 traceparent")
    span_id = secrets.randbits(64) or 1  # never the invalid all-zero id
    state = TraceState.from_header([a["tracestate"]]) if a.get("tracestate") else TraceState()
    ctx = SpanContext(
        trace_id=int(p[1], 16),
        span_id=span_id,
        is_remote=True,
        trace_flags=TraceFlags(int(p[3], 16)),
        trace_state=state,
    )
    with use_span(NonRecordingSpan(ctx), end_on_exit=False):
        yield {"active_span_id": f"{span_id:016x}"}


class ForwardExporter:
    """A span exporter that hands each export to the OTLP exporter of the latest config. The global tracer provider
    is set once per process, so a later config changes where it exports instead."""

    def __init__(self, to: Any) -> None:
        self.to = to

    def export(self, spans: Any) -> Any:
        return self.to.export(spans)

    def shutdown(self) -> None:
        self.to.shutdown()

    def force_flush(self, timeout_millis: int = 30000) -> bool:
        return bool(self.to.force_flush(timeout_millis))


def setup_tracing(client: bobr.Client | bobr.AsyncClient) -> None:
    """Point the driver's OpenTelemetry SDK at the client's bobr with otlp_config, as an app does (R21): one provider
    per process, exporting each span through an OTLP exporter when it ends."""
    from opentelemetry import trace as otel
    from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import SimpleSpanProcessor
    from opentelemetry.sdk.trace.id_generator import RandomIdGenerator

    cfg = bobr.otlp_config(client)
    exporter = OTLPSpanExporter(endpoint=cfg.url, headers=dict(cfg.headers))
    forward = TRACING.get("exporter")
    if isinstance(forward, ForwardExporter):
        old, forward.to = forward.to, exporter
        old.shutdown()
        return

    class Level1Ids(RandomIdGenerator):
        """Random ids without the W3C level 2 random-trace-id flag, so traceparent's flags are 01, as the other
        SDKs' drivers send them (the cases expect 01)."""

        def is_trace_id_random(self) -> bool:
            return False

    forward = ForwardExporter(exporter)
    provider = TracerProvider(id_generator=Level1Ids())
    provider.add_span_processor(SimpleSpanProcessor(cast(Any, forward)))
    otel.set_tracer_provider(provider)
    TRACING.update(provider=provider, exporter=forward)


def flush_spans() -> None:
    """Export every ended span before the answer."""
    provider = TRACING.get("provider")
    if provider is not None:
        provider.force_flush()


def returns(value: object) -> Callable[[], object]:
    """A tool function that returns value."""
    return lambda: value


def returns_later(value: object) -> Callable[[], Awaitable[object]]:
    """An async tool function that returns value after a turn of the event loop."""

    async def later() -> object:
        await asyncio.sleep(0)
        return value

    return later


def unknown_step(s: Msg) -> ValueError:
    return ValueError(f"a trace step is a tool or a call, not {s.get('op')!r}")


def run_trace(m: Msg, call: Callable[[Msg], Msg]) -> Msg:
    """trace: each step in order inside one trace (a tool through tool, a call through call), then its output; then
    every span is exported before the answer. A step that fails ends the op with its error."""
    steps: list[Msg] = []
    try:
        with bobr.trace(m["name"], **media_options(m, TRACE_OPTIONS)) as t:
            for s in cast(list[Msg], m.get("steps") or []):
                if s.get("op") == "tool":
                    steps.append({"ok": True, "result": bobr.tool(s["name"], s.get("args"), returns(s.get("result")))})
                elif s.get("op") == "call":
                    steps.append(call(s))
                else:
                    raise unknown_step(s)
            if m.get("output") is not None:
                t.output(m["output"])
    finally:
        flush_spans()
    return {"ok": True, "trace_id": t.trace_id, "span_id": t.span_id, "steps": steps}


async def async_run_trace(m: Msg, call: Callable[[Msg], Awaitable[Msg]]) -> Msg:
    """run_trace with async with, and each tool through the async path of tool."""
    steps: list[Msg] = []
    try:
        async with bobr.trace(m["name"], **media_options(m, TRACE_OPTIONS)) as t:
            for s in cast(list[Msg], m.get("steps") or []):
                if s.get("op") == "tool":
                    result = await bobr.tool(s["name"], s.get("args"), returns_later(s.get("result")))
                    steps.append({"ok": True, "result": result})
                elif s.get("op") == "call":
                    steps.append(await call(s))
                else:
                    raise unknown_step(s)
            if m.get("output") is not None:
                t.output(m["output"])
    finally:
        flush_spans()
    return {"ok": True, "trace_id": t.trace_id, "span_id": t.span_id, "steps": steps}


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


def get_args(m: Msg) -> Msg:
    """The prompts.get arguments of a message: name, and label, version and fallback when present."""
    return {"name": m["name"], **{k: m[k] for k in ("label", "version", "fallback") if m.get(k) is not None}}


def prompt_json(p: bobr.Prompt) -> Msg:
    """A prompt_get answer."""
    return {
        "ok": True,
        "name": p.name,
        "version": p.version,
        "label": p.label,
        "type": p.type,
        "text": p.text,
        "messages": p.messages,
        "variables": p.variables,
        "hash": p.hash,
        "is_fallback": p.is_fallback,
    }


def given_prompt(d: Msg) -> bobr.Prompt:
    """A prompt_render message's prompt: a prompt as prompt_get answers it, or a ResolvedPrompt JSON."""
    raw = cast(bobr.ResolvedPrompt, {k: v for k, v in d.items() if k not in ("ok", "is_fallback")})
    return bobr.Prompt(
        d["name"],
        d.get("version", 0),
        d.get("hash", ""),
        d.get("is_fallback") is True,
        d.get("label", ""),
        d["type"],
        raw,
    )


def rendered_json(p: bobr.Prompt, out: str | list[dict[str, Any]]) -> Msg:
    """A prompt_render answer: the text of a text prompt, the messages of a chat prompt."""
    return {"ok": True, "type": p.type, **({"text": out} if isinstance(out, str) else {"messages": out})}


def write(answer: Msg) -> None:
    """Write one answer line on stdout and flush it."""
    sys.stdout.write(json.dumps(answer) + "\n")
    sys.stdout.flush()


# ---- The sync ops: each takes the client and the message and returns the answer ----


def call_prompt(client: bobr.Client, m: Msg) -> Msg:
    """{"prompt": the prompt a call or stream message names, fetched (P7)}, or {} when it names none."""
    return {"prompt": client.prompts.get(**get_args(m["prompt"]))} if isinstance(m.get("prompt"), dict) else {}


def op_call(client: bobr.Client, m: Msg) -> Msg:
    """call: one Client.call."""
    operation, messages, options = call_args(m)
    options.update(call_prompt(client, m))
    return {"ok": True, **result_json(client.call(operation, messages, **options))}


def op_stream(client: bobr.Client, m: Msg) -> Msg:
    """stream: one Client.stream, read to its end."""
    operation, messages, options = call_args(m)
    options.update(call_prompt(client, m))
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


def op_evaluate(client: bobr.Client, m: Msg) -> Msg:
    """evaluate: one Client.evaluate."""
    options = media_options(m, EVALUATE_OPTIONS)
    return evaluation_json(client.evaluate(m["operation"], m.get("items") or [], m.get("questions") or [], **options))


def op_ocr(client: bobr.Client, m: Msg) -> Msg:
    """ocr: one Client.ocr."""
    return ocr_json(client.ocr(m["operation"], m.get("document") or {}, **media_options(m, OCR_OPTIONS)))


def op_budget_check(client: bobr.Client, m: Msg) -> Msg:
    """budget_check: one Client.check_budgets."""
    check = client.check_budgets(m["operation"], tenant=m.get("tenant"), entity=m.get("entity"))
    return {"ok": True, "check": check}


def op_prompt_get(client: bobr.Client, m: Msg) -> Msg:
    """prompt_get: one prompts.get."""
    return prompt_json(client.prompts.get(**get_args(m)))


def op_prompt_render(client: bobr.Client, m: Msg) -> Msg:
    """prompt_render: render the given prompt, or the one prompts.get returns."""
    p = given_prompt(m["prompt"]) if isinstance(m.get("prompt"), dict) else client.prompts.get(**get_args(m))
    return rendered_json(p, p.render(m.get("variables") or {}))


def op_prompt_preload(client: bobr.Client, m: Msg) -> Msg:
    """prompt_preload: one prompts.preload."""
    return {"ok": True, "count": client.prompts.preload(**({"label": m["label"]} if m.get("label") else {}))}


def op_outcome(client: bobr.Client, m: Msg) -> Msg:
    """outcome: one Client.outcome."""
    return outcome_json(client.outcome(m["name"], **media_options(m, OUTCOME_OPTIONS)))


def op_score(client: bobr.Client, m: Msg) -> Msg:
    """score: one Client.score."""
    return score_json(client.score(m.get("call_id"), name=m["name"], **media_options(m, SCORE_OPTIONS)))


def op_score_delete(client: bobr.Client, m: Msg) -> Msg:
    """score_delete: one Client.delete_score."""
    return deleted_json(client.delete_score(m.get("id"), external_id=m.get("external_id")))


def op_trace(client: bobr.Client, m: Msg) -> Msg:
    """trace: the steps inside one trace, each call through Client.call."""
    return run_trace(m, lambda s: op_call(client, s))


def batch_options(m: Msg) -> Msg:
    """The options present in a batch_submit message."""
    return {k: m[k] for k in BATCH_SPEC if m.get(k) is not None}


def results_options(m: Msg) -> Msg:
    """The options present in a batch_results message."""
    return {k: m[k] for k in ("state", "limit") if m.get(k) is not None}


def by_custom_id(results: list[bobr.BatchRowResult]) -> list[bobr.BatchRowResult]:
    """Results sorted by custom_id, as batch_results answers them."""
    return sorted(results, key=lambda r: r.get("custom_id", ""))


def op_batch_submit(client: bobr.Client, m: Msg) -> Msg:
    """batch_submit: one Batch.submit, then a wait when the message asks for one."""
    job = client.batch.submit(m["operation"], m.get("rows") or [], **batch_options(m))
    if m.get("wait"):
        job.wait(max_delay=WAIT_MAX_DELAY)
    return {"ok": True, "job_id": job.id, "job": job.job, "added": job.added, "skipped": job.skipped}


def op_batch_show(client: bobr.Client, m: Msg) -> Msg:
    """batch_show: one Batch.get."""
    job = client.batch.get(m["job_id"])
    return {"ok": True, "job_id": job.id, "job": job.job}


def op_batch_results(client: bobr.Client, m: Msg) -> Msg:
    """batch_results: Batch.get, then every page of results."""
    job = client.batch.get(m["job_id"])
    return {"ok": True, "results": by_custom_id(list(job.results(**results_options(m))))}


OPS: dict[str, Callable[[bobr.Client, Msg], Msg]] = {
    "call": op_call,
    "stream": op_stream,
    "resolve": op_resolve,
    "report": op_report,
    "flush": op_flush,
    "evaluate": op_evaluate,
    "ocr": op_ocr,
    "budget_check": op_budget_check,
    "prompt_get": op_prompt_get,
    "prompt_render": op_prompt_render,
    "prompt_preload": op_prompt_preload,
    "outcome": op_outcome,
    "score": op_score,
    "score_delete": op_score_delete,
    "batch_submit": op_batch_submit,
    "batch_show": op_batch_show,
    "batch_results": op_batch_results,
    "trace": op_trace,
}
"""The sync handler of each op but config."""


# ---- The async ops: the same, with an AsyncClient ----


async def async_call_prompt(client: bobr.AsyncClient, m: Msg) -> Msg:
    """call_prompt with an AsyncClient."""
    return {"prompt": await client.prompts.get(**get_args(m["prompt"]))} if isinstance(m.get("prompt"), dict) else {}


async def async_op_call(client: bobr.AsyncClient, m: Msg) -> Msg:
    """call: one AsyncClient.call."""
    operation, messages, options = call_args(m)
    options.update(await async_call_prompt(client, m))
    return {"ok": True, **result_json(await client.call(operation, messages, **options))}


async def async_op_stream(client: bobr.AsyncClient, m: Msg) -> Msg:
    """stream: one AsyncClient.stream, read to its end."""
    operation, messages, options = call_args(m)
    options.update(await async_call_prompt(client, m))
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


async def async_op_evaluate(client: bobr.AsyncClient, m: Msg) -> Msg:
    """evaluate: one AsyncClient.evaluate."""
    options = media_options(m, EVALUATE_OPTIONS)
    r = await client.evaluate(m["operation"], m.get("items") or [], m.get("questions") or [], **options)
    return evaluation_json(r)


async def async_op_ocr(client: bobr.AsyncClient, m: Msg) -> Msg:
    """ocr: one AsyncClient.ocr."""
    return ocr_json(await client.ocr(m["operation"], m.get("document") or {}, **media_options(m, OCR_OPTIONS)))


async def async_op_budget_check(client: bobr.AsyncClient, m: Msg) -> Msg:
    """budget_check: one AsyncClient.check_budgets."""
    check = await client.check_budgets(m["operation"], tenant=m.get("tenant"), entity=m.get("entity"))
    return {"ok": True, "check": check}


async def async_op_prompt_get(client: bobr.AsyncClient, m: Msg) -> Msg:
    """prompt_get: one AsyncPrompts.get."""
    return prompt_json(await client.prompts.get(**get_args(m)))


async def async_op_prompt_render(client: bobr.AsyncClient, m: Msg) -> Msg:
    """prompt_render with an AsyncClient."""
    p = given_prompt(m["prompt"]) if isinstance(m.get("prompt"), dict) else await client.prompts.get(**get_args(m))
    return rendered_json(p, p.render(m.get("variables") or {}))


async def async_op_prompt_preload(client: bobr.AsyncClient, m: Msg) -> Msg:
    """prompt_preload: one AsyncPrompts.preload."""
    return {"ok": True, "count": await client.prompts.preload(**({"label": m["label"]} if m.get("label") else {}))}


async def async_op_outcome(client: bobr.AsyncClient, m: Msg) -> Msg:
    """outcome: one AsyncClient.outcome."""
    return outcome_json(await client.outcome(m["name"], **media_options(m, OUTCOME_OPTIONS)))


async def async_op_score(client: bobr.AsyncClient, m: Msg) -> Msg:
    """score: one AsyncClient.score."""
    return score_json(await client.score(m.get("call_id"), name=m["name"], **media_options(m, SCORE_OPTIONS)))


async def async_op_score_delete(client: bobr.AsyncClient, m: Msg) -> Msg:
    """score_delete: one AsyncClient.delete_score."""
    return deleted_json(await client.delete_score(m.get("id"), external_id=m.get("external_id")))


async def async_op_trace(client: bobr.AsyncClient, m: Msg) -> Msg:
    """trace: the steps inside one trace, each call through AsyncClient.call."""
    return await async_run_trace(m, lambda s: async_op_call(client, s))


async def async_op_batch_submit(client: bobr.AsyncClient, m: Msg) -> Msg:
    """batch_submit: one AsyncBatch.submit, then a wait when the message asks for one."""
    job = await client.batch.submit(m["operation"], m.get("rows") or [], **batch_options(m))
    if m.get("wait"):
        await job.wait(max_delay=WAIT_MAX_DELAY)
    return {"ok": True, "job_id": job.id, "job": job.job, "added": job.added, "skipped": job.skipped}


async def async_op_batch_show(client: bobr.AsyncClient, m: Msg) -> Msg:
    """batch_show: one AsyncBatch.get."""
    job = await client.batch.get(m["job_id"])
    return {"ok": True, "job_id": job.id, "job": job.job}


async def async_op_batch_results(client: bobr.AsyncClient, m: Msg) -> Msg:
    """batch_results: AsyncBatch.get, then every page of results."""
    job = await client.batch.get(m["job_id"])
    return {"ok": True, "results": by_custom_id([r async for r in job.results(**results_options(m))])}


ASYNC_OPS: dict[str, Callable[[bobr.AsyncClient, Msg], Awaitable[Msg]]] = {
    "call": async_op_call,
    "stream": async_op_stream,
    "resolve": async_op_resolve,
    "report": async_op_report,
    "flush": async_op_flush,
    "evaluate": async_op_evaluate,
    "ocr": async_op_ocr,
    "budget_check": async_op_budget_check,
    "prompt_get": async_op_prompt_get,
    "prompt_render": async_op_prompt_render,
    "prompt_preload": async_op_prompt_preload,
    "outcome": async_op_outcome,
    "score": async_op_score,
    "score_delete": async_op_score_delete,
    "batch_submit": async_op_batch_submit,
    "batch_show": async_op_batch_show,
    "batch_results": async_op_batch_results,
    "trace": async_op_trace,
}
"""The async handler of each op but config; the same keys as OPS."""


# ---- --via openai: call and stream through the official OpenAI client ----

SCOPE = ("tenant", "entity", "unit", "session", "variant", "run", "traceparent", "tracestate", "pick", "privacy")
"""The call options that travel as R2's headers, through bobr.headers()."""


def openai_client(client: bobr.Client, m: Msg) -> openai.OpenAI:
    """The OpenAI client of a config message, on client.http_client()."""
    import openai

    timeout = m["timeout_ms"] / 1000 if m.get("timeout_ms") is not None else openai.NOT_GIVEN
    http: Any = client.http_client()  # openai 3.x types it as httpx2's client and takes httpx's
    return openai.OpenAI(
        base_url=client.url + "/v1", api_key=client.key, max_retries=0, timeout=timeout, http_client=http
    )


def async_openai_client(client: bobr.AsyncClient, m: Msg) -> openai.AsyncOpenAI:
    """The AsyncOpenAI client of a config message, on client.http_client()."""
    import openai

    timeout = m["timeout_ms"] / 1000 if m.get("timeout_ms") is not None else openai.NOT_GIVEN
    http: Any = client.http_client()
    return openai.AsyncOpenAI(
        base_url=client.url + "/v1", api_key=client.key, max_retries=0, timeout=timeout, http_client=http
    )


class CreateArgs(NamedTuple):
    """The create() arguments of a call or stream message: each optional one omitted unless the case sets it."""

    model: str
    messages: Any
    max_tokens: Any
    temperature: Any
    reasoning_effort: Any
    headers: dict[str, str]
    extra_body: Any


def create_args(m: Msg, *, stream: bool = False, prompt: bobr.Prompt | None = None) -> CreateArgs:
    """The create() arguments of a call or stream message, with R2's headers from bobr.headers(), and its
    variables as extra_body's bobr_variables (P7)."""
    import openai

    operation, messages, options = call_args(m)
    scope = {k: options[k] for k in SCOPE if k in options}
    headers = bobr.headers(operation, **scope, cache=options.get("cache"), prompt=prompt)
    if stream:
        headers["Accept"] = "text/event-stream"
    thinking = options.get("thinking")
    return CreateArgs(
        # The official client requires model: NOT_GIVEN leaves it out of the body, as R2 does with none.
        model=options["model"] if "model" in options else cast(str, openai.NOT_GIVEN),
        messages=messages,
        max_tokens=options.get("max_tokens", openai.omit),
        temperature=options.get("temperature", openai.omit),
        reasoning_effort=openai.omit if thinking is None else "xhigh" if thinking == "max" else thinking,
        headers=headers,
        extra_body={"bobr_variables": options["variables"]} if "variables" in options else None,
    )


def raw_result(response: object) -> bobr.Result:
    """R2's reading of the raw httpx response, with via from Bobr-Via."""
    resp = cast(httpx.Response, response)
    return read_result(_response(resp, resp.content), via=resp.headers.get("bobr-via", "gateway"))


def chunks_result(response: object, parts: list[str], finish_reason: str, usage: object) -> bobr.Result:
    """A stream's result: its text, finish reason and usage, and the rest from the headers as R2 reads them.

    cost_usd is the X-Bobr-Cost of a stream that fell back, and None from bobr, which sends no cost on one.
    """
    resp = cast(httpx.Response, response)
    choice = {"message": {"content": "".join(parts)}, "finish_reason": finish_reason}
    body = json.dumps({"choices": [choice], "usage": usage}).encode()
    return read_result(_response(resp, body), via=resp.headers.get("bobr-via", "gateway"))


def openai_error_answer(op: str, e: Exception) -> Msg:
    """The answer for an exception the OpenAI client raised: a bobr error in its chain first."""
    import openai

    seen: BaseException | None = e
    for _ in range(16):  # a chain is short; a cycle ends here
        if seen is None:
            break
        if isinstance(seen, bobr.Error):
            return error_answer(op, seen)
        seen = seen.__cause__ or seen.__context__
    if isinstance(e, openai.APIStatusError):
        resp = cast(httpx.Response, e.response)
        try:
            content = resp.content  # the official client reads it before it raises
        except httpx.ResponseNotRead:
            content = b""
        return error_answer(op, read_error(_response(resp, content)))
    if isinstance(e, openai.APITimeoutError):
        return error_answer(op, bobr.Timeout("timeout", "the request timed out", status=0))
    if isinstance(e, openai.APIError) and not isinstance(e, openai.APIConnectionError):  # a stream's error chunk
        detail: object = e.body
        code: object = cast(dict[str, Any], detail).get("code") if isinstance(detail, dict) else None
        code = code if isinstance(code, str) and code else "stream_error"
        return error_answer(op, bobr.StreamError(code, e.message, status=200))
    return error_answer(op, e)


def via_call(client: bobr.Client, oa: openai.OpenAI, m: Msg) -> Msg:
    """call: one create() with the raw response."""
    a = create_args(m, **call_prompt(client, m))
    raw = oa.chat.completions.with_raw_response.create(
        model=a.model,
        messages=a.messages,
        max_tokens=a.max_tokens,
        temperature=a.temperature,
        reasoning_effort=a.reasoning_effort,
        extra_headers=a.headers,
        extra_body=a.extra_body,
    )
    return {"ok": True, **result_json(raw_result(raw.http_response))}


def via_stream(client: bobr.Client, oa: openai.OpenAI, m: Msg) -> Msg:
    """stream: one create(stream=True), read to its end."""
    parts: list[str] = []
    finish_reason: str = ""
    usage: dict[str, Any] | None = None
    a = create_args(m, stream=True, **call_prompt(client, m))
    stream = oa.chat.completions.create(
        model=a.model,
        messages=a.messages,
        max_tokens=a.max_tokens,
        temperature=a.temperature,
        reasoning_effort=a.reasoning_effort,
        extra_headers=a.headers,
        extra_body=a.extra_body,
        stream=True,
        stream_options={"include_usage": True},
    )
    with stream:
        for chunk in stream:
            if chunk.choices:
                choice = chunk.choices[0]
                if isinstance(choice.delta.content, str) and choice.delta.content:
                    parts.append(choice.delta.content)
                finish_reason = choice.finish_reason or finish_reason
            if chunk.usage is not None:
                usage = chunk.usage.model_dump()
        response = stream.response
    return stream_json(len(parts), parts, chunks_result(response, parts, finish_reason, usage))


def via_trace(client: bobr.Client, oa: openai.OpenAI, m: Msg) -> Msg:
    """trace: the steps inside one trace, each call through the OpenAI client."""
    return run_trace(m, lambda s: via_call(client, oa, s))


VIA_OPENAI_OPS: dict[str, Callable[[bobr.Client, openai.OpenAI, Msg], Msg]] = {
    "call": via_call,
    "stream": via_stream,
    "trace": via_trace,
}
"""The ops --via openai sends through the OpenAI client; the others go to OPS."""


async def async_via_call(client: bobr.AsyncClient, oa: openai.AsyncOpenAI, m: Msg) -> Msg:
    """call: one create() with the raw response."""
    a = create_args(m, **(await async_call_prompt(client, m)))
    raw = await oa.chat.completions.with_raw_response.create(
        model=a.model,
        messages=a.messages,
        max_tokens=a.max_tokens,
        temperature=a.temperature,
        reasoning_effort=a.reasoning_effort,
        extra_headers=a.headers,
        extra_body=a.extra_body,
    )
    return {"ok": True, **result_json(raw_result(raw.http_response))}


async def async_via_stream(client: bobr.AsyncClient, oa: openai.AsyncOpenAI, m: Msg) -> Msg:
    """stream: one create(stream=True), read to its end."""
    parts: list[str] = []
    finish_reason: str = ""
    usage: dict[str, Any] | None = None
    a = create_args(m, stream=True, **(await async_call_prompt(client, m)))
    stream = await oa.chat.completions.create(
        model=a.model,
        messages=a.messages,
        max_tokens=a.max_tokens,
        temperature=a.temperature,
        reasoning_effort=a.reasoning_effort,
        extra_headers=a.headers,
        extra_body=a.extra_body,
        stream=True,
        stream_options={"include_usage": True},
    )
    async with stream:
        async for chunk in stream:
            if chunk.choices:
                choice = chunk.choices[0]
                if isinstance(choice.delta.content, str) and choice.delta.content:
                    parts.append(choice.delta.content)
                finish_reason = choice.finish_reason or finish_reason
            if chunk.usage is not None:
                usage = chunk.usage.model_dump()
        response = stream.response
    return stream_json(len(parts), parts, chunks_result(response, parts, finish_reason, usage))


async def async_via_trace(client: bobr.AsyncClient, oa: openai.AsyncOpenAI, m: Msg) -> Msg:
    """trace: the steps inside one trace, each call through the AsyncOpenAI client."""
    return await async_run_trace(m, lambda s: async_via_call(client, oa, s))


ASYNC_VIA_OPENAI_OPS: dict[str, Callable[[bobr.AsyncClient, openai.AsyncOpenAI, Msg], Awaitable[Msg]]] = {
    "call": async_via_call,
    "stream": async_via_stream,
    "trace": async_via_trace,
}
"""The async VIA_OPENAI_OPS."""


# ---- The two loops ----


def no_client(op: str) -> Msg:
    """The answer for an op sent before a config message built a client."""
    return driver_error(f"{op}: no client; the config message failed or was not sent")


def run_sync(via_openai: bool = False) -> None:
    """Answer each stdin line with a Client until stdin closes, then close the client.

    With via_openai, call and stream go through an OpenAI client on the Client's http_client().
    """
    client: bobr.Client | None = None
    oa: openai.OpenAI | None = None
    try:
        while line := sys.stdin.readline():
            if not line.strip():
                continue
            op = ""
            try:
                op, m = parse(line)
                if op == "config":
                    if oa is not None:
                        old_oa, oa = oa, None
                        old_oa.close()
                    if client is not None:
                        old, client = client, None
                        old.close()
                    client = bobr.Client(**client_args(m))
                    setup_tracing(client)
                    if via_openai:
                        oa = openai_client(client, m)
                    answer: Msg = {"ok": True, "features": FEATURES}
                elif op not in OPS:
                    answer = driver_error(f"unknown op {op}")
                elif client is None:
                    answer = no_client(op)
                elif oa is not None and op in VIA_OPENAI_OPS:
                    with in_span(m) as span:  # active_span: the whole op runs inside the span
                        answer = {**VIA_OPENAI_OPS[op](client, oa, m), **span}
                else:
                    with in_span(m) as span:
                        answer = {**OPS[op](client, m), **span}
            except Exception as e:
                answer = openai_error_answer(op, e) if via_openai else error_answer(op, e)
            write(answer)
    finally:
        if oa is not None:
            try:
                oa.close()
            except Exception as e:
                print(f"driver: close failed: {type(e).__name__}", file=sys.stderr)
        if client is not None:
            try:
                client.close()
            except Exception as e:
                print(f"driver: close failed: {type(e).__name__}", file=sys.stderr)


async def run_async(via_openai: bool = False) -> None:
    """Answer each stdin line with an AsyncClient until stdin closes, then close the client.

    With via_openai, call and stream go through an AsyncOpenAI client on the AsyncClient's http_client().
    """
    loop = asyncio.get_running_loop()
    client: bobr.AsyncClient | None = None
    oa: openai.AsyncOpenAI | None = None
    try:
        while line := await loop.run_in_executor(None, sys.stdin.readline):
            if not line.strip():
                continue
            op = ""
            try:
                op, m = parse(line)
                if op == "config":
                    if oa is not None:
                        old_oa, oa = oa, None
                        await old_oa.close()
                    if client is not None:
                        old, client = client, None
                        await old.close()
                    client = bobr.AsyncClient(**client_args(m))
                    setup_tracing(client)
                    if via_openai:
                        oa = async_openai_client(client, m)
                    answer: Msg = {"ok": True, "features": FEATURES}
                elif op not in ASYNC_OPS:
                    answer = driver_error(f"unknown op {op}")
                elif client is None:
                    answer = no_client(op)
                elif oa is not None and op in ASYNC_VIA_OPENAI_OPS:
                    with in_span(m) as span:  # active_span: the whole op runs inside the span
                        answer = {**(await ASYNC_VIA_OPENAI_OPS[op](client, oa, m)), **span}
                else:
                    with in_span(m) as span:
                        answer = {**(await ASYNC_OPS[op](client, m)), **span}
            except Exception as e:
                answer = openai_error_answer(op, e) if via_openai else error_answer(op, e)
            write(answer)
    finally:
        if oa is not None:
            try:
                await oa.close()
            except Exception as e:
                print(f"driver: close failed: {type(e).__name__}", file=sys.stderr)
        if client is not None:
            try:
                await client.close()
            except Exception as e:
                print(f"driver: close failed: {type(e).__name__}", file=sys.stderr)


def main(argv: Sequence[str]) -> int:
    """Run the driver; argv holds the flags. Returns the exit code."""
    use_async = via_openai = False
    args = list(argv)
    while args:
        flag = args.pop(0)
        if flag == "--async":
            use_async = True
        elif flag == "--via" and args[:1] == ["openai"]:
            args.pop(0)
            via_openai = True
        else:
            print(f"unknown flag {flag}", file=sys.stderr)
            return 2
    if use_async:
        asyncio.run(run_async(via_openai))
    else:
        run_sync(via_openai)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
