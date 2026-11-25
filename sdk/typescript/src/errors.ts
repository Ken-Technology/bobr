// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BobrError is every error the SDK raises (R4). The SDK never retries (R13): the app reads
// retryable and retryAfterMs and decides.
//
// code is the error kind on a call (rate_limit, server_error, ...), bobr's error code, "http_<status>"
// when bobr's answer has no code, or one of the SDK's own: gateway_unreachable, vendor_error, timeout,
// stream_error and bad_response.
export class BobrError extends Error {
  readonly code: string;
  readonly status: number; // the HTTP status; 0 when there was no HTTP answer
  readonly retryAfterMs: number; // Retry-After in whole seconds times 1000; 0 when absent
  readonly callId: string; // X-Bobr-Call-Id; "" when absent
  readonly retryable: boolean; // true only when the answer carried x-should-retry: true; never for a final code (FINAL_CODES)

  constructor(code: string, message: string, status: number, opts: { retryAfterMs?: number; callId?: string; retryable?: boolean } = {}) {
    super(message);
    this.name = "BobrError";
    this.code = code;
    this.status = status;
    this.retryAfterMs = opts.retryAfterMs ?? 0;
    this.callId = opts.callId ?? "";
    this.retryable = opts.retryable ?? false;
  }
}

// FINAL_CODES are bobr's answers that end a call for good: privacy_unmet (no vendor meets the call's requirement),
// pick_not_allowed, tenant_key_required and tenant_key_rejected (the tenant's own key was refused). For these,
// retryable is always false, whatever x-should-retry says, and an answer with one is never the gateway being down:
// falling back would send the prompt to a vendor that does not meet the requirement, or on the app's key.
export const FINAL_CODES: ReadonlySet<string> = new Set(["privacy_unmet", "pick_not_allowed", "tenant_key_required", "tenant_key_rejected"]);

// NoAnswer is a request that got no HTTP answer: the connection was refused or reset, the name did
// not resolve, or TLS failed. It is not exported from the package.
export class NoAnswer {
  constructor(readonly cause: unknown) {}

  // why says what went wrong, with the system error when fetch gives one.
  why(): string {
    const e = this.cause;
    if (!(e instanceof Error)) return String(e);
    const cause = e.cause as { code?: unknown; message?: unknown } | undefined;
    const detail = typeof cause?.code === "string" ? cause.code : typeof cause?.message === "string" ? cause.message : "";
    return detail ? `${e.message}: ${detail}` : e.message;
  }
}

// sendable says whether fetch can send a request to url: an absolute http or https URL with no user
// name or password. fetch refuses any other URL before the request goes out, and a request that never
// went out is not a gateway or vendor that is down (R5).
export function sendable(url: string): boolean {
  try {
    const u = new URL(url);
    return (u.protocol === "http:" || u.protocol === "https:") && u.username === "" && u.password === "";
  } catch {
    return false;
  }
}

// A sender makes one HTTP request with the client's timeout (R6). It resolves to the response or to
// NoAnswer, and rejects with a timeout BobrError or with the caller's abort reason.
export type Sender = (url: string, init: RequestInit) => Promise<Response | NoAnswer>;
