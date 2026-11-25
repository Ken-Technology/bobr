// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace context of R15: a call whose caller set no traceparent takes it, and tracestate, from the span active
// when the call starts, through @opentelemetry/api when the app has it. The package is an optional peer
// dependency: the SDK loads it once, lazily, and without it a call simply carries no trace context.
import type { CallRequest } from "./types.js";

// The part of @opentelemetry/api the SDK reads.
interface SpanContext {
  traceId: string;
  spanId: string;
  traceFlags: number;
  traceState?: { serialize(): string };
}
interface OtelApi {
  context: { active(): unknown };
  trace: { getSpanContext(ctx: never): SpanContext | undefined };
  isSpanContextValid(sc: never): boolean;
}

const maxTraceState = 512; // bytes; the W3C limit, and a header that may travel

let load: () => Promise<unknown> = () => import("@opentelemetry/api");
let api: Promise<OtelApi | undefined> | undefined;

// otel is the API, loaded on the first call. A failed import caches none: it is never retried and never logged.
function otel(): Promise<OtelApi | undefined> {
  api ??= load().then((m) => m as OtelApi, () => undefined);
  return api;
}

// setOtelLoaderForTests replaces the import of @opentelemetry/api and clears what it loaded. Tests only: it is not
// exported from the package.
export function setOtelLoaderForTests(loader: () => Promise<unknown>): void {
  load = loader;
  api = undefined;
}

// activeTrace is the trace context of the span active in the caller's async context, or undefined when there is
// none, it is invalid, or the app has no @opentelemetry/api. Its trace state comes along only when it is not empty,
// printable ASCII and at most 512 bytes. It never throws.
export async function activeTrace(): Promise<{ traceparent: string; tracestate?: string } | undefined> {
  const a = await otel();
  if (!a) return undefined;
  try {
    const sc = a.trace.getSpanContext(a.context.active() as never);
    if (!sc || !a.isSpanContextValid(sc as never)) return undefined;
    const flags = (sc.traceFlags & 0xff).toString(16).padStart(2, "0");
    const traceparent = `00-${sc.traceId.toLowerCase()}-${sc.spanId.toLowerCase()}-${flags}`;
    const state = sc.traceState?.serialize();
    const travels = typeof state === "string" && state !== "" && state.length <= maxTraceState && /^[\x20-\x7e]*$/.test(state);
    return travels ? { traceparent, tracestate: state } : { traceparent };
  } catch {
    return undefined;
  }
}

// withTrace is the request every step of a call uses (R15). A caller's traceparent wins: the request goes as given,
// with the caller's tracestate. Otherwise it is a copy with the active span's pair, or with no tracestate at all
// when there is no active span: a tracestate never goes without a traceparent.
export async function withTrace(req: CallRequest): Promise<CallRequest> {
  if (req.traceparent) return req;
  const active = await activeTrace();
  const { tracestate: _, ...rest } = req;
  return active ? { ...rest, ...active } : rest;
}
