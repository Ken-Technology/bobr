// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The tracing helpers of R21: trace, span, tool and retrieval open OpenTelemetry spans through the app's own
// OpenTelemetry setup, with the bobr.* and gen_ai.* attributes bobr reads, so the app's OTLP exporter (pointed at bobr
// with otlpConfig) sends a trace bobr stores. They use @opentelemetry/api, the optional peer dependency R15 loads:
// without it, or with no OpenTelemetry SDK registered, they run the function and record nothing. Tracing never throws
// into the app: an attribute that cannot be written is left out.
import type { Attributes, Context, Span, SpanStatusCode } from "@opentelemetry/api";
import type { Bobr } from "./client.js";
import { loadOtel, scopeKey, type Scope } from "./trace.js";

export type SpanType = "span" | "generation" | "embedding" | "agent" | "tool" | "retriever" | "chain" | "evaluator" | "guardrail" | "event";

export interface TraceOptions {
  type?: SpanType; // default agent
  session?: string; // sent as X-Bobr-Session by every call inside the trace that sets none
  user?: string;
  tags?: string[];
  metadata?: Record<string, string>;
  environment?: string;
  release?: string;
  input?: unknown;
  sensitive?: boolean; // no input or output on this span or any span the helpers open under it
}

export interface SpanOptions { type?: SpanType; input?: unknown; sensitive?: boolean }

// TraceHandle is the open span: its ids ("" when nothing is recorded) and its output.
export interface TraceHandle { readonly traceId: string; readonly spanId: string; output(value: unknown): void }

const maxValue = 1_048_576; // bytes: every value is cut at 1 MiB on a UTF-8 boundary

const noSpan: TraceHandle = { traceId: "", spanId: "", output() {} };

// One helper's span: its name, its attributes, the text it may record, the session a trace sets, and what its result
// records.
interface Plan {
  name: string;
  attrs: Record<string, unknown>;
  text: Record<string, unknown>; // left out when sensitive
  session?: string;
  sensitive?: boolean;
  result?: (s: Span, value: unknown) => void; // runs only when not sensitive
}

// trace opens the root of an agent's trace, or a child of the active span.
export function trace<T>(name: string, options: TraceOptions, fn: (t: TraceHandle) => T | Promise<T>): Promise<T> {
  const o = options ?? {};
  const attrs: Record<string, unknown> = {
    "bobr.span.type": o.type ?? "agent", "bobr.trace.name": name, "bobr.session": o.session, "bobr.user": o.user,
    "bobr.environment": o.environment, "bobr.release": o.release,
  };
  for (const [k, v] of Object.entries(o.metadata ?? {})) attrs[`bobr.metadata.${k}`] = v;
  return run({ name, attrs, text: { "bobr.input": o.input }, session: o.session || undefined, sensitive: o.sensitive }, fn, o.tags);
}

// span opens one step of the work, a child of the active span.
export function span<T>(name: string, options: SpanOptions, fn: (s: TraceHandle) => T | Promise<T>): Promise<T> {
  const o = options ?? {};
  return run({ name, attrs: { "bobr.span.type": o.type ?? "span" }, text: { "bobr.input": o.input }, sensitive: o.sensitive }, fn);
}

// tool records one tool call: its arguments and its result.
export function tool<T>(name: string, args: unknown, fn: () => T | Promise<T>, options?: { sensitive?: boolean }): Promise<T> {
  return run({
    name: `execute_tool ${name}`,
    attrs: { "bobr.span.type": "tool", "gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": name },
    text: { "gen_ai.tool.call.arguments": args }, sensitive: options?.sensitive,
    result: (s, v) => setValue(s, "gen_ai.tool.call.result", v),
  }, () => fn());
}

// retrieval records one search: its query and the documents it found ({id, score} each), else its result as output.
export function retrieval<T>(query: string, fn: () => T | Promise<T>, options?: { source?: string; sensitive?: boolean }): Promise<T> {
  const source = options?.source;
  return run({
    name: source ? `retrieval ${source}` : "retrieval",
    attrs: { "bobr.span.type": "retriever", "gen_ai.operation.name": "retrieval", "gen_ai.data_source.id": source },
    text: { "gen_ai.retrieval.query.text": query }, sensitive: options?.sensitive,
    result: (s, v) => {
      const ok = Array.isArray(v) && v.every((d) => typeof d?.id === "string" && typeof d?.score === "number");
      if (ok) setValue(s, "gen_ai.retrieval.documents", v.map((d) => ({ id: d.id, score: d.score })));
      else setValue(s, "bobr.output", v);
    },
  }, () => fn());
}

// otlpConfig is the endpoint and header for the app's own OTLP exporter: bobr's /otlp/v1/traces with the client's key.
export function otlpConfig(client: Bobr): { url: string; headers: Record<string, string> } {
  return client.otlpConfig();
}

// run opens the plan's span as the active one, in a context that carries the scope (the session, and whether a span
// above was sensitive), runs fn, records its result or its error, and ends the span. fn runs exactly once: when the
// API is missing or the tracer fails before fn starts, it runs with no span.
async function run<T>(p: Plan, fn: (h: TraceHandle) => T | Promise<T>, tags?: string[]): Promise<T> {
  const api = await loadOtel();
  if (!api) return fn(noSpan);
  let started = false;
  try {
    const active: Context = api.context.active();
    const parent = active.getValue(scopeKey) as Scope | undefined;
    const sensitive = Boolean(parent?.sensitive || p.sensitive);
    const scope: Scope = { session: p.session ?? parent?.session, sensitive };
    const tracer = api.trace.getTracer("bobr");
    return await tracer.startActiveSpan(p.name, { kind: api.SpanKind.INTERNAL }, active.setValue(scopeKey, scope), async (s: Span) => {
      started = true;
      for (const [k, v] of Object.entries(p.attrs)) setValue(s, k, v);
      if (Array.isArray(tags)) setValue(s, "bobr.tags", tags.filter((x) => typeof x === "string").map(cut), true); // other items are left out
      if (sensitive) setValue(s, "bobr.sensitive", true, true);
      else for (const [k, v] of Object.entries(p.text)) setValue(s, k, v);
      let ids = { traceId: "", spanId: "" };
      try {
        const sc = s.spanContext();
        if (api.isSpanContextValid(sc)) ids = { traceId: sc.traceId, spanId: sc.spanId };
      } catch {
        // no ids
      }
      const handle: TraceHandle = { ...ids, output: (v) => { if (!sensitive) setValue(s, "bobr.output", v); } };
      try {
        const out = await fn(handle);
        if (!sensitive && p.result && out !== undefined && out !== null) p.result(s, out);
        return out;
      } catch (e) {
        fail(s, e, sensitive, api.SpanStatusCode.ERROR);
        throw e;
      } finally {
        try {
          s.end();
        } catch {
          // tracing never throws into the app
        }
      }
    });
  } catch (e) {
    if (started) throw e; // fn's own error, already recorded
    return fn(noSpan);
  }
}

// fail records an error on the span: status ERROR with its message and an exception event with its type, message and
// stack; when sensitive, no message and an event with the type only.
function fail(s: Span, e: unknown, sensitive: boolean, error: SpanStatusCode): void {
  try {
    const err = e instanceof Error ? e : undefined;
    const message = err ? err.message : String(e);
    s.setStatus(sensitive ? { code: error } : { code: error, message: cut(message) });
    const attrs: Attributes = { "exception.type": err ? err.constructor?.name || err.name : typeof e };
    if (!sensitive) {
      attrs["exception.message"] = cut(message);
      if (err?.stack) attrs["exception.stacktrace"] = cut(err.stack);
    }
    s.addEvent("exception", attrs);
  } catch {
    // tracing never throws into the app
  }
}

// setValue writes one attribute: undefined and null are left out; a string is written as it is and any other value as
// its compact JSON, cut at 1 MiB (raw: the value as given, a bool or a string array). A value that cannot be encoded
// or written is left out.
function setValue(s: Span, key: string, value: unknown, raw = false): void {
  try {
    if (value === undefined || value === null) return;
    const v = raw ? value : typeof value === "string" ? value : JSON.stringify(value);
    if (v === undefined) return; // a function, a symbol
    s.setAttribute(key, typeof v === "string" ? cut(v) : (v as boolean | string[]));
  } catch {
    // an attribute that cannot be written is left out
  }
}

// cut is s cut to at most 1 MiB of UTF-8, at a character boundary. A lone surrogate becomes U+FFFD first: bobr refuses
// a whole JSON export that holds one.
function cut(s: string): string {
  s = (s as string & { toWellFormed(): string }).toWellFormed(); // Node 20+; not in the es2023 lib
  if (s.length * 3 <= maxValue) return s; // fits whatever its characters
  const b = new TextEncoder().encode(s);
  if (b.length <= maxValue) return s;
  let n = maxValue;
  while (n > 0 && (b[n] & 0xc0) === 0x80) n--; // b[n] is a continuation byte: the character starts before it
  return new TextDecoder().decode(b.subarray(0, n));
}
