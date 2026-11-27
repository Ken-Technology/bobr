// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace context of R15: a call whose caller set no traceparent takes it, and tracestate, from the span active
// when the call starts, through @opentelemetry/api when the app has it. The package is an optional peer
// dependency: the SDK loads it once, lazily, and without it a call simply carries no trace context.
import type { CallRequest } from "./types.js";

type OtelApi = typeof import("@opentelemetry/api");

const maxTraceState = 512; // bytes; the W3C limit, and a header that may travel

// webpackIgnore leaves the import to run time, so an app bundled with webpack builds without the package; @vite-ignore
// keeps Vite from warning about it. Other bundlers need the package marked external (the README says so).
let load: () => Promise<unknown> = () => import(/* webpackIgnore: true */ /* @vite-ignore */ "@opentelemetry/api");
let api: Promise<OtelApi | undefined> | undefined;

// scopeKey holds the tracing helpers' scope (R21) in an OpenTelemetry context: the session of the nearest trace that
// set one, and whether a helper above was sensitive. It is made once the API loads.
export let scopeKey: symbol;
export interface Scope { session?: string; sensitive: boolean }

// loadOtel is the API, loaded on the first call. A failed import caches none: it is never retried and never logged.
export function loadOtel(): Promise<OtelApi | undefined> {
  api ??= load().then((m) => {
    const a = m as OtelApi;
    scopeKey = a.createContextKey("bobr.scope");
    return a;
  }, () => undefined);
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
// printable ASCII and at most 512 bytes; one that cannot be read is left out, and the traceparent still goes. It never
// throws.
export async function activeTrace(): Promise<{ traceparent: string; tracestate?: string } | undefined> {
  const a = await loadOtel();
  if (!a) return undefined;
  try {
    const sc = a.trace.getSpanContext(a.context.active());
    if (!sc || !a.isSpanContextValid(sc)) return undefined;
    const flags = (sc.traceFlags & 0xff).toString(16).padStart(2, "0");
    const traceparent = `00-${sc.traceId.toLowerCase()}-${sc.spanId.toLowerCase()}-${flags}`;
    let state: string | undefined;
    try {
      state = sc.traceState?.serialize();
    } catch {
      state = undefined;
    }
    const travels = typeof state === "string" && state !== "" && state.length <= maxTraceState && /^[\x20-\x7e]*$/.test(state);
    return travels ? { traceparent, tracestate: state } : { traceparent };
  } catch {
    return undefined;
  }
}

// traceSession is the session of the nearest enclosing trace that set one (R21), read from the active context.
async function traceSession(): Promise<string | undefined> {
  const a = await loadOtel();
  try {
    return (a?.context.active().getValue(scopeKey) as Scope | undefined)?.session || undefined;
  } catch {
    return undefined;
  }
}

// withTrace is the request every step of a call uses (R15). A caller's traceparent wins: the request goes as given,
// with the caller's tracestate. Otherwise it is a copy with the active span's pair, or with no tracestate at all
// when there is no active span: a tracestate never goes without a traceparent. A request with no session takes the
// session of the trace it runs in (R21).
export async function withTrace(req: CallRequest): Promise<CallRequest> {
  const session = req.session ? undefined : await traceSession();
  if (session) req = { ...req, session };
  if (req.traceparent) return req;
  const active = await activeTrace();
  const { tracestate: _, ...rest } = req;
  return active ? { ...rest, ...active } : rest;
}
