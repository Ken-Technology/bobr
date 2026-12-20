// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The API client. Every request goes through one Transport: fetch in the browser, fixtures in
// tests and in `pnpm demo`.
import { storedKey } from '../session/key';

export type Query = Record<string, string | number | boolean | undefined>;
export interface ApiRequest { method: string; path: string; query: URLSearchParams; headers: Record<string, string>; body?: string }
export interface ApiResponse { status: number; body: string }
export type Transport = (req: ApiRequest) => Promise<ApiResponse>;
// query adds parameters to the address, such as a DELETE's expected_version.
export interface WriteOptions { reason?: string; onBehalfOf?: string; dryRun?: boolean; query?: Query }

// A check the server ran on a write: an eval gate's, for one operation and variant.
export interface ApiCheck { name: string; ok: boolean; message?: string; advisory?: boolean }

// ApiError is an answer outside 2xx: the status, and the code and message of the error envelope.
// checks are the checks of a refused write (code check_failed).
export class ApiError extends Error {
  status: number;
  code: string;
  kind?: string;
  checks?: ApiCheck[];

  constructor(status: number, code: string, message: string, kind?: string, checks?: ApiCheck[]) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.kind = kind;
    this.checks = checks;
  }
}

const fetchTransport: Transport = async ({ method, path, query, headers, body }) => {
  const res = await fetch(path + (query.size ? '?' + query.toString() : ''), { method, headers, body, credentials: 'same-origin' });
  return { status: res.status, body: await res.text() };
};

let transport: Transport = fetchTransport;
const unauthorized = new Set<() => void>();

// setTransport replaces how requests are sent: tests and fixtures mode use it.
export function setTransport(t: Transport): void {
  transport = t;
}

// onUnauthorized calls fn on every 401 answer. It returns the unsubscribe.
export function onUnauthorized(fn: () => void): () => void {
  unauthorized.add(fn);
  return () => {
    unauthorized.delete(fn);
  };
}

// utf8 writes s as its UTF-8 bytes, one character per byte. A browser sends a header's characters
// as single bytes and refuses any above 0xff; the server reads the bytes as UTF-8, so text in any
// language arrives as it was typed.
const utf8 = (s: string) => String.fromCharCode(...new TextEncoder().encode(s));

function toQuery(q?: Query): URLSearchParams {
  const out = new URLSearchParams();
  for (const [k, v] of Object.entries(q ?? {})) {
    if (v !== undefined) out.set(k, String(v));
  }
  return out;
}

function toError(status: number, body: string): ApiError {
  try {
    const e = (JSON.parse(body) as { error?: { code?: unknown; message?: unknown; kind?: unknown; checks?: unknown } }).error;
    if (e && typeof e.code === 'string' && typeof e.message === 'string') {
      const checks = Array.isArray(e.checks) ? (e.checks as ApiCheck[]) : undefined;
      return new ApiError(status, e.code, e.message, typeof e.kind === 'string' ? e.kind : undefined, checks);
    }
  } catch {
    // Not JSON: fall through.
  }
  return new ApiError(status, 'internal', `HTTP ${status}`);
}

// send runs one request with the stored key and answers its body as text; an answer outside 2xx
// throws its ApiError, after telling the listeners about a 401.
async function send(method: string, path: string, query: URLSearchParams, headers: Record<string, string>, body?: string): Promise<string> {
  const key = storedKey();
  if (key) headers['Authorization'] = `Bearer ${key}`;
  const res = await transport({ method, path, query, headers, body });
  if (res.status >= 200 && res.status < 300) return res.body;
  if (res.status === 401) {
    for (const fn of [...unauthorized]) fn();
  }
  throw toError(res.status, res.body);
}

async function request<T>(method: string, path: string, query: URLSearchParams, headers: Record<string, string>, body?: string): Promise<T> {
  const text = await send(method, path, query, headers, body);
  return (text ? JSON.parse(text) : undefined) as T;
}

export const api = {
  // get reads path as JSON. It asks for JSON by name: a route that answers other types too, such as
  // the registry export's YAML, picks its form by Accept.
  get<T>(path: string, query?: Query): Promise<T> {
    return request<T>('GET', path, toQuery(query), { Accept: 'application/json' });
  },
  // getText reads path as text in the type accept names, such as the registry's YAML; errors as get's.
  getText(path: string, accept: string, query?: Query): Promise<string> {
    return send('GET', path, toQuery(query), { Accept: accept });
  },
  send<T>(method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown, opts: WriteOptions = {}): Promise<T> {
    const headers: Record<string, string> = {};
    let text: string | undefined;
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      text = JSON.stringify(body);
    }
    if (opts.reason) headers['X-Bobr-Reason'] = utf8(opts.reason);
    if (opts.onBehalfOf) headers['X-Bobr-On-Behalf-Of'] = utf8(opts.onBehalfOf);
    const query = toQuery(opts.query);
    if (opts.dryRun) query.set('dry_run', 'true');
    return request<T>(method, path, query, headers, text);
  },
  // sendText sends text as the body with its own content type, as send does for JSON: the same key,
  // reason and on-behalf-of headers, the same dry run query, the same errors.
  sendText<T>(method: 'POST' | 'PUT', path: string, text: string, contentType: string, opts: WriteOptions = {}): Promise<T> {
    const headers: Record<string, string> = { 'Content-Type': contentType };
    const query = new URLSearchParams();
    if (opts.reason) headers['X-Bobr-Reason'] = utf8(opts.reason);
    if (opts.onBehalfOf) headers['X-Bobr-On-Behalf-Of'] = utf8(opts.onBehalfOf);
    if (opts.dryRun) query.set('dry_run', 'true');
    return request<T>(method, path, query, headers, text);
  },
};
