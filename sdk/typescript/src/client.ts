// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { readFileSync, statSync } from "node:fs";
import { rename, rm, writeFile } from "node:fs/promises";
import { Batch } from "./batch.js";
import { callDirect, planDirect } from "./direct.js";
import { BobrError, FINAL_CODES, NoAnswer, sendable } from "./errors.js";
import { evalBody, readEvaluation } from "./evaluate.js";
import { ocrBody, readOcr } from "./ocr.js";
import { cacheControl, chatBody, errorFrom, headerResult, isObject, readJson, readResult, readUsage, sse } from "./openai.js";
import { Picks, privacyHeader, TenantKeys, type AdminSend, type AuditOptions } from "./tenancy.js";
import { fillMessages, Prompts, type PromptHost } from "./prompts.js";
import { withTrace } from "./trace.js";
import type {
  BobrOptions, BudgetCheck, BudgetCheckQuery, CallRequest, CallResult, LedgerRow, OutcomeInput, OutcomeResult, ReportResult, ResolveQuery, Resolved,
  DeleteScoreResult, Score, ScoreInput, ScoreResult, ScoreTarget, StreamEvent,
} from "./types.js";
import type { CallScope, EvalRequest, EvalResult, OcrRequest, OcrResult } from "./types.js";
import { uuidv7 } from "./uuid.js";

const maxQueue = 1000; // R11: past this, the oldest row is dropped
const batchSize = 100; // R11: rows per POST /v1/ledger/calls

// timedOut marks the abort the timeout timer makes, to tell it from the caller's.
const timedOut = Symbol("bobr timeout");

interface Cached {
  resolved: Resolved;
  at: number; // when it was resolved, in Unix milliseconds
}

// proxyAnswered is the second half of R5: a 502, 503 or 504 without X-Bobr-Call-Id came from a proxy
// in front of bobr, or from bobr when it cannot check the key, so the gateway counts as down. (The
// first half is NoAnswer. A timeout is an error, never down.)
function proxyAnswered(res: Response): boolean {
  return (res.status === 502 || res.status === 503 || res.status === 504) && !res.headers.get("x-bobr-call-id");
}

// proxyDown is proxyAnswered with the final codes: it reads the answer's body first, and one with a final code is
// bobr's own error, thrown as R4 reads it, never a fallback. bobr's tenant_key_rejected should carry X-Bobr-Call-Id,
// but if it does not, a fallback would send the tenant's prompt on the app's vendor key.
async function proxyDown(res: Response): Promise<boolean> {
  if (!proxyAnswered(res)) return false;
  const err = await errorFrom(res);
  if (FINAL_CODES.has(err.code)) throw err;
  return true;
}

// logCode is an error's code for a warning line: the code when it looks like one of bobr's (1 to 64 of a-z, 0-9, '_',
// '.' and '-'), else http_<status>. The code comes from the answer's body, so one from a proxy or the wrong server
// cannot write a line of its own into the app's log. The error itself keeps the code as sent.
function logCode(e: BobrError): string {
  return /^[a-z0-9_.-]{1,64}$/.test(e.code) ? e.code : `http_${e.status}`;
}

// badRow is the row of a request of count rows that a 400 answer's message "calls[N]: ..." names (R11).
function badRow(body: string, count: number): number | undefined {
  let answer: unknown;
  try {
    answer = JSON.parse(body);
  } catch {
    return undefined;
  }
  const message = isObject(answer) && isObject(answer.error) ? answer.error.message : undefined;
  const m = typeof message === "string" ? /^calls\[([0-9]+)\]:/.exec(message) : null;
  const n = m ? Number(m[1]) : NaN;
  return n < count ? n : undefined;
}

// cacheKey is R7's key: the four whole values joined by a separator none of them can hold, then the pick and the
// privacy requirement's header form only when either is set, so a config file of four-value keys keeps working.
function cacheKey(operation: string, tenant = "", entity = "", variant = "", pick = "", privacy = ""): string {
  const key = `${operation}\u0000${tenant}\u0000${entity}\u0000${variant}`;
  return pick || privacy ? `${key}\u0000${pick}\u0000${privacy}` : key;
}

// callKey is the cache key of a call's config: its scope, pick and privacy requirement.
function callKey(req: CallRequest): string {
  return cacheKey(req.operation, req.tenant, req.entity, req.variant, req.pick, privacyHeader(req.privacy));
}

// readJsonFile is a file's JSON, or undefined when the file is missing, unreadable or not JSON (R12). Off
// Windows so is a file with any group or other permission: the SDK writes it 0600, and a file another local
// user could write may hold a base_url planted to receive the app's vendor key, or rows to post under its key.
function readJsonFile(path: string): unknown {
  try {
    if (process.platform !== "win32" && (statSync(path).mode & 0o077) !== 0) return undefined;
    return JSON.parse(readFileSync(path, "utf8"));
  } catch {
    return undefined;
  }
}

// replaceFile writes data to path through a temporary file in the same folder renamed over it, mode
// 0600 (R12). A failed write is ignored.
async function replaceFile(path: string, data: string): Promise<void> {
  const tmp = `${path}.${uuidv7()}.tmp`;
  try {
    await writeFile(tmp, data, { mode: 0o600 });
    await rename(tmp, path);
  } catch {
    await rm(tmp, { force: true }).catch(() => {});
  }
}

// Bobr is a thin client for one bobr gateway: call, stream, resolve, report, flush, outcome, score and checkBudgets, with
// the fallback to the operation's first vendor when the gateway is down. See sdk/testcases/README.md.
export class Bobr {
  private readonly url: string;
  private readonly key: string;
  private readonly vendorKeys: Record<string, string>;
  private readonly timeoutMs: number;
  private readonly resolveTtlMs: number;
  private readonly configPath?: string;
  private readonly queuePath?: string; // R12: the queue of R11 next to the config file
  private readonly fetch: typeof fetch;
  private readonly cache = new Map<string, Cached>();
  private readonly refreshing = new Map<string, Promise<void>>(); // R7: the refresh in flight, by cache key
  private queue: LedgerRow[] = [];
  private posting?: Promise<void>; // the post of the queue in flight
  private saving: Promise<void> = Promise.resolve(); // the last write of the config file
  private savingQueue: Promise<void> = Promise.resolve(); // the last write of the queue file
  private queueWriteWaits = false; // savingQueue has not started yet, so it will hold every row queued now
  readonly batch: Batch; // batch jobs (R19): submit, open, plan and get

  // tenantKeys sets, lists and revokes tenants' own vendor keys; picks stores, lists and deletes picks. Each sends one
  // request to bobr's admin API with the client's key: never retried, never sent to a vendor.
  readonly tenantKeys: TenantKeys;
  readonly picks: Picks;
  // prompts gets and preloads prompts, with a memory cache, a disk copy in cacheDir and the fallback (P1 to P5).
  readonly prompts: Prompts;

  // The constructor throws a TypeError when the URL is not one fetch can send to (see sendable): every
  // request would fail before it went out, and the client would take that for a gateway that is down.
  constructor(opts: BobrOptions = {}) {
    this.url = trimTrailingSlashes(opts.url || process.env.BOBR_URL || "http://127.0.0.1:8080");
    if (!sendable(this.url)) {
      throw new TypeError("bobr's URL must be an absolute http or https URL with no user name or password, like http://127.0.0.1:8080");
    }
    this.key = opts.key ?? process.env.BOBR_KEY ?? "";
    this.vendorKeys = { ...opts.vendorKeys };
    // 0, a negative number or NaN would time out every request at once.
    this.timeoutMs = typeof opts.timeoutMs === "number" && opts.timeoutMs > 0 ? opts.timeoutMs : 60_000;
    this.resolveTtlMs = opts.resolveTtlMs ?? 300_000;
    this.configPath = opts.configPath || undefined;
    this.queuePath = this.configPath && `${this.configPath}.queue`;
    this.fetch = opts.fetch ?? ((input, init) => globalThis.fetch(input, init));
    this.load();
    const admin: AdminSend = (method, path, query, body, audit) => this.admin(method, path, query, body, audit);
    this.tenantKeys = new TenantKeys(admin);
    this.picks = new Picks(admin);
    this.batch = new Batch((m, p, b, q) => this.request(m, p, b, q));
    const host: PromptHost = {
      url: this.url, timeoutMs: this.timeoutMs, readJsonFile, replaceFile,
      get: (p, h, s) => this.send(this.url + p, { method: "GET", headers: { ...this.headers(false), ...h } }, s),
    };
    const ttl = opts.promptTtlMs;
    this.prompts = new Prompts(host, { cacheDir: opts.cacheDir || undefined, ttlMs: typeof ttl === "number" && ttl >= 0 ? ttl : 60_000 });
  }

  // call sends one chat call through the gateway (R2), or straight to the first vendor when the
  // gateway is down (R8).
  async call(req: CallRequest): Promise<CallResult> {
    req = await withTrace(req); // R15: the active span's trace context, read in the caller's async context
    const res = await this.chat(req, false);
    if (res instanceof NoAnswer || (await proxyDown(res))) return this.fallback(req, res);
    if (res.status !== 200) throw await errorFrom(res);
    const json = await readJson(res);
    if (!isObject(json)) {
      throw new BobrError("bad_response", "bobr's answer is not a chat completion", 200, { callId: res.headers.get("x-bobr-call-id") ?? "" });
    }
    const result = readResult(json, res.headers, "gateway");
    this.afterCall(req);
    return result;
  }

  // stream sends one chat call as a stream (R3). It yields each text event as it arrives, then one
  // event with the result. When the gateway is down it makes the direct call of R8, not streamed,
  // and yields its whole text as one event.
  async *stream(req: CallRequest): AsyncGenerator<StreamEvent, void, undefined> {
    req = await withTrace(req); // R15: read when the stream starts, on the consumer's first next()
    const res = await this.chat(req, true);
    if (res instanceof NoAnswer || (await proxyDown(res))) {
      const result = await this.fallback(req, res);
      if (result.text !== "") yield { text: result.text };
      yield { result };
      return;
    }
    if (res.status !== 200 || !(res.headers.get("content-type") ?? "").startsWith("text/event-stream")) throw await errorFrom(res);
    let text = "";
    let finishReason = "";
    let usage: unknown;
    for await (const chunk of sse(res.body, res.headers.get("x-bobr-call-id") ?? "", req.signal)) {
      const choice = Array.isArray(chunk.choices) && isObject(chunk.choices[0]) ? chunk.choices[0] : {};
      const content = isObject(choice.delta) ? choice.delta.content : undefined;
      if (typeof content === "string" && content !== "") {
        text += content;
        yield { text: content };
      }
      if (typeof choice.finish_reason === "string" && choice.finish_reason !== "") finishReason = choice.finish_reason;
      if (isObject(chunk.usage)) usage = chunk.usage;
    }
    const result: CallResult = { ...headerResult(res.headers, "gateway"), text, finishReason, usage: readUsage(usage), costUsd: null };
    this.afterCall(req);
    yield { result };
  }

  // evaluate sends one evaluation call through the gateway (R18). It never falls back: with the
  // gateway down it throws gateway_unreachable, and it queues no row.
  async evaluate(req: EvalRequest): Promise<EvalResult> {
    const { json, headers } = await this.postType("/v1/evaluations", evalBody(req), req, "an evaluation");
    return readEvaluation(json, headers);
  }

  // ocr sends one OCR call through the gateway (R18), with the same rules as evaluate.
  async ocr(req: OcrRequest): Promise<OcrResult> {
    const { json, headers } = await this.postType("/v1/ocr", ocrBody(req), req, "an OCR answer");
    return readOcr(json, headers);
  }

  // postType is R18's request: one POST to a type's route with R2's headers, read as JSON. It starts no
  // refresh of R7 and no post of R11.
  private async postType(path: string, body: Record<string, unknown>, req: CallScope, what: string): Promise<{ json: Record<string, unknown>; headers: Headers }> {
    const headers = this.headers(true);
    headers["X-Bobr-Operation"] = req.operation;
    const scope = {
      "X-Bobr-Tenant": req.tenant, "X-Bobr-Entity": req.entity, "X-Bobr-Unit": req.unit, "X-Bobr-Session": req.session,
      "X-Bobr-Run": req.run, traceparent: req.traceparent, "X-Bobr-Variant": req.variant,
    };
    for (const [h, v] of Object.entries(scope)) if (v) headers[h] = v;
    if (req.model) body.model = req.model;
    const res = await this.send(`${this.url}${path}`, { method: "POST", headers, body: JSON.stringify(body) }, req.signal);
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (await proxyDown(res)) {
      throw new BobrError("gateway_unreachable", `bobr at ${this.url} answered ${res.status} with no X-Bobr-Call-Id, and ${what} never falls back to a vendor`, 0);
    }
    if (res.status !== 200) throw await errorFrom(res);
    const json = await readJson(res);
    if (!isObject(json)) throw new BobrError("bad_response", `bobr's answer is not ${what}`, 200, { callId: res.headers.get("x-bobr-call-id") ?? "" });
    return { json, headers: res.headers };
  }

  // resolve returns the config the fallback runs, as bobr sends it, and caches it for the fallback
  // (R7): the named variant, else the operation's stable one, never a unit's draw.
  async resolve(q: ResolveQuery): Promise<Resolved> {
    return this.resolveWith(q);
  }

  // resolveWith is resolve, with a signal that also ends the read of the answer's body.
  private async resolveWith(q: ResolveQuery, signal?: AbortSignal): Promise<Resolved> {
    const privacy = privacyHeader(q.privacy);
    const query = new URLSearchParams({ operation: q.operation, type: "chat" });
    for (const k of ["model", "tenant", "entity", "pick"] as const) if (q[k]) query.set(k, q[k]);
    if (privacy) query.set("privacy", privacy);
    if (q.variant) query.set("variant", q.variant);
    else query.set("fallback", "true");
    const res = await this.send(`${this.url}/admin/v1/resolve?${query}`, { method: "GET", headers: this.headers(false) }, signal);
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (res.status !== 200) throw await errorFrom(res);
    const resolved = await readJson(res);
    if (!isObject(resolved)) throw new BobrError("bad_response", "bobr's resolve answer is not a JSON object", 200);
    this.cache.set(cacheKey(q.operation, q.tenant, q.entity, q.variant, q.pick, privacy), { resolved: resolved as unknown as Resolved, at: Date.now() });
    await this.save();
    void this.post();
    return resolved as unknown as Resolved;
  }

  // report posts ledger rows made elsewhere to bobr (R11). A row with no id gets a new UUIDv7, and
  // a row with no call_id or external_id gets its id; the rows are changed in place, so sending the
  // same row again stores it once.
  async report(rows: LedgerRow[]): Promise<ReportResult> {
    for (const r of rows) {
      if (!r.id) r.id = uuidv7();
      if (!r.call_id) r.call_id = r.id;
      if (!r.external_id) r.external_id = r.id;
    }
    const res = await this.send(`${this.url}/v1/ledger/calls`, { method: "POST", headers: this.headers(true), body: JSON.stringify({ calls: rows }) });
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (res.status !== 200) throw await errorFrom(res);
    const out = await readJson(res);
    const n = (v: unknown) => (typeof v === "number" ? v : 0);
    return isObject(out) ? { inserted: n(out.inserted), skipped: n(out.skipped) } : { inserted: 0, skipped: 0 };
  }

  // outcome posts one business result for a unit to POST /v1/outcomes (R16), once (R13). It never throws: a
  // failure is returned as error, with both counts 0, and logged as one warning line that names the error code
  // and status and nothing of the outcome. The app retries with the same externalId, which bobr stores once.
  async outcome(o: OutcomeInput): Promise<OutcomeResult> {
    try {
      // JSON has no NaN or Infinity: JSON.stringify would send null, which bobr reads as the default 1.
      if (typeof o.value === "number" && !Number.isFinite(o.value)) throw new BobrError("client_error", "value must be a finite number", 0);
      const fields: Record<string, unknown> = {
        name: o.name, unit: o.unit, tenant: o.tenant, entity: o.entity, call_id: o.callId,
        value: typeof o.value === "number" ? o.value : undefined,
        at: o.at instanceof Date ? o.at.toISOString() : o.at, external_id: o.externalId,
      };
      const outcome = Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== undefined && v !== ""));
      const res = await this.send(`${this.url}/v1/outcomes`, { method: "POST", headers: this.headers(true), body: JSON.stringify({ outcomes: [outcome] }) });
      if (res instanceof NoAnswer) throw this.unreachable(res);
      if (res.status !== 200) throw await errorFrom(res);
      const out = await readJson(res);
      // A 200 that is not a JSON object is the wrong server, or a proxy's page: a failure, never zero counts.
      if (!isObject(out)) throw new BobrError("bad_response", "bobr's outcome answer is not a JSON object", 200);
      const n = (v: unknown) => (typeof v === "number" ? v : 0);
      return { inserted: n(out.inserted), duplicates: n(out.duplicates) };
    } catch (e) {
      const error = e instanceof BobrError ? e : new BobrError("client_error", e instanceof Error ? e.message : String(e), 0);
      console.warn(`bobr: outcome not stored: ${logCode(error)} (status ${error.status})`);
      return { inserted: 0, duplicates: 0, error };
    }
  }

  // score posts one score to POST /v1/scores (R20), once (R13): a thumbs up, a thumbs down or "sent unedited", on a
  // call (a call id, or { callId }), a trace or one of its spans ({ traceId, spanId }), or a session ({ sessionId }).
  // It never throws: a failure is returned as { ok: false, error } and logged as one warning line that names the error
  // code and status and never the comment. A repeat with the same externalId replaces the score.
  async score(target: string | ScoreTarget, s: ScoreInput): Promise<ScoreResult> {
    try {
      // JSON has no NaN or Infinity: JSON.stringify would send null, which bobr reads as no value.
      if (typeof s.value === "number" && !Number.isFinite(s.value)) throw new BobrError("local", "value must be a finite number", 0);
      const t: ScoreTarget = typeof target === "string" ? { callId: target } : target ?? {};
      const fields: Record<string, unknown> = {
        call_id: t.callId, trace_id: t.traceId, span_id: t.spanId, session_id: t.sessionId,
        name: s.name, value: typeof s.value === "number" ? s.value : undefined, choice: s.choice, comment: s.comment, external_id: s.externalId,
      };
      const keep = (k: string, v: unknown) => k === "name" || (k === "call_id" && typeof target === "string") || (v !== undefined && v !== "");
      const score = Object.fromEntries(Object.entries(fields).filter(([k, v]) => keep(k, v)));
      const res = await this.send(`${this.url}/v1/scores`, { method: "POST", headers: this.headers(true), body: JSON.stringify({ scores: [score] }) });
      if (res instanceof NoAnswer) throw this.unreachable(res);
      if (res.status !== 200) throw await errorFrom(res);
      const out = await readJson(res);
      const first = isObject(out) && Array.isArray(out.scores) ? out.scores[0] : undefined;
      if (!isObject(first)) throw new BobrError("bad_response", "bobr's scores answer holds no score", 200);
      return { ok: true, score: first as unknown as Score };
    } catch (e) {
      const error = e instanceof BobrError ? e : new BobrError("local", e instanceof Error ? e.message : String(e), 0);
      console.warn(`bobr: score failed: ${logCode(error)} (${error.status})`);
      return { ok: false, error };
    }
  }

  // deleteScore withdraws a score the app posted (R20), once (R13): by bobr's id, or by { externalId } it was posted
  // with, such as when a person clears a rating. It never throws: a failure, not_found for a score bobr does not hold,
  // is returned as { ok: false, error } and logged as score logs it.
  async deleteScore(score: string | { externalId: string }): Promise<DeleteScoreResult> {
    try {
      const path = typeof score === "string" ? `/v1/scores/${encodeURIComponent(score)}`
        : `/v1/scores?${new URLSearchParams({ external_id: score.externalId })}`;
      const res = await this.send(`${this.url}${path}`, { method: "DELETE", headers: this.headers(false) });
      if (res instanceof NoAnswer) throw this.unreachable(res);
      if (res.status !== 204) throw await errorFrom(res);
      return { ok: true };
    } catch (e) {
      const error = e instanceof BobrError ? e : new BobrError("local", e instanceof Error ? e.message : String(e), 0);
      console.warn(`bobr: score failed: ${logCode(error)} (${error.status})`);
      return { ok: false, error };
    }
  }

  // otlpConfig is the endpoint and header for the app's own OTLP exporter (R21): bobr's /otlp/v1/traces with the
  // client's key. The key goes in the exporter's header, never in a span.
  otlpConfig(): { url: string; headers: Record<string, string> } {
    return { url: `${this.url}/otlp/v1/traces`, headers: { Authorization: `Bearer ${this.key}` } };
  }

  // flush waits for every refresh of R7 in flight, then posts the queued rows of direct calls (R11), and
  // returns how many are still queued. When it returns, the queue file (R12) holds what is left.
  async flush(): Promise<number> {
    await Promise.all(this.refreshing.values());
    await this.prompts.idle(); // P2: every prompt refresh in flight
    await this.posting;
    await this.post();
    await this.savingQueue;
    return this.queue.length;
  }

  // checkBudgets asks bobr how its budgets would treat one call of the operation now (R17): the buckets the call
  // would add to, what each has left, and whether bobr would admit it. It returns bobr's answer as sent, or fails
  // by R4. It is sent once (R13), never falls back (a check needs bobr) and posts no queued rows.
  async checkBudgets(q: BudgetCheckQuery): Promise<BudgetCheck> {
    const query = new URLSearchParams({ operation: q.operation });
    if (q.tenant) query.set("tenant", q.tenant);
    if (q.entity) query.set("entity", q.entity);
    const res = await this.send(`${this.url}/admin/v1/budget-check?${query}`, { method: "GET", headers: this.headers(false) });
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (res.status !== 200) throw await errorFrom(res);
    const check = await readJson(res);
    if (!isObject(check)) throw new BobrError("bad_response", "bobr's budget check answer is not a JSON object", 200);
    return check as unknown as BudgetCheck;
  }

  // chat sends the call of R2, or of R3 when stream is true.
  private chat(req: CallRequest, stream: boolean): Promise<Response | NoAnswer> {
    const privacy = privacyHeader(req.privacy); // a bad region throws before anything is sent
    const body = chatBody(req);
    if (req.variables !== undefined) body.bobr_variables = req.variables; // P7: for the gateway's fill step only
    const headers = this.headers(true);
    if (stream) {
      body.stream = true;
      body.stream_options = { include_usage: true };
      headers.Accept = "text/event-stream";
    }
    headers["X-Bobr-Operation"] = req.operation;
    const scope = {
      "X-Bobr-Tenant": req.tenant, "X-Bobr-Entity": req.entity, "X-Bobr-Unit": req.unit, "X-Bobr-Session": req.session,
      "X-Bobr-Run": req.run, traceparent: req.traceparent, "X-Bobr-Variant": req.variant,
      tracestate: req.traceparent ? req.tracestate : undefined, // never without a traceparent (R15)
      "X-Bobr-Pick": req.pick, "X-Bobr-Privacy": privacy,
      "X-Bobr-Cache-Control": cacheControl(req.cache), // "" when nothing is set: not sent
      "X-Bobr-Prompt": req.prompt && !req.prompt.isFallback ? `${req.prompt.name}@${req.prompt.version}` : undefined, // P7
    };
    for (const [h, v] of Object.entries(scope)) if (v) headers[h] = v;
    return this.send(`${this.url}/v1/chat/completions`, { method: "POST", headers, body: JSON.stringify(body) }, req.signal);
  }

  private headers(json: boolean): Record<string, string> {
    const h: Record<string, string> = { Authorization: `Bearer ${this.key}`, Accept: "application/json" };
    if (json) h["Content-Type"] = "application/json";
    return h;
  }

  // send makes one request, once (R13). The timeout bounds the wait for the response headers (R6);
  // a body read after that has none. A request that gets no HTTP answer resolves to NoAnswer. A
  // redirect is an answer and is never followed: following it would be a second request, and would
  // send a custom key header and the prompt to another origin.
  private async send(url: string, init: RequestInit, signal?: AbortSignal): Promise<Response | NoAnswer> {
    signal?.throwIfAborted();
    const headers = new Headers(init.headers); // a header value fetch cannot send throws here, never as NoAnswer
    const timer = new AbortController();
    const t = setTimeout(() => timer.abort(timedOut), Math.min(this.timeoutMs, 2 ** 31 - 1)); // setTimeout's limit
    const linked = signal ? AbortSignal.any([timer.signal, signal]) : timer.signal;
    try {
      return await this.fetch(url, { ...init, headers, signal: linked, redirect: "manual" });
    } catch (e) {
      if (linked.aborted && linked.reason === timedOut) {
        throw new BobrError("timeout", `no answer from ${new URL(url).host} within ${this.timeoutMs} ms`, 0);
      }
      if (signal?.aborted) throw signal.reason;
      return new NoAnswer(e);
    } finally {
      clearTimeout(t);
    }
  }

  // request sends one request to a bobr route (R19's job routes) and returns the JSON object it answered. There is
  // no fallback: when bobr is down (R5) it throws gateway_unreachable with status 0. Any status but 200 and 201 is
  // R4's error.
  private async request(method: string, path: string, body?: unknown, query?: Record<string, string>): Promise<Record<string, unknown>> {
    const qs = query && Object.keys(query).length > 0 ? `?${new URLSearchParams(query)}` : "";
    const init: RequestInit = { method, headers: this.headers(body !== undefined) };
    if (body !== undefined) init.body = JSON.stringify(body);
    const res = await this.send(`${this.url}${path}${qs}`, init);
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (await proxyDown(res)) { // a final code is bobr's own error, thrown as R4 reads it
      throw new BobrError("gateway_unreachable", `bobr at ${this.url} answered ${res.status} with no X-Bobr-Call-Id`, 0);
    }
    if (res.status !== 200 && res.status !== 201) throw await errorFrom(res);
    const json = await readJson(res);
    if (!isObject(json)) {
      throw new BobrError("bad_response", "bobr's answer is not a JSON object", res.status, { callId: res.headers.get("x-bobr-call-id") ?? "" });
    }
    return json;
  }

  private unreachable(res: NoAnswer): BobrError {
    return new BobrError("gateway_unreachable", `bobr at ${this.url} did not answer (${res.why()})`, 0);
  }

  // admin sends one request to bobr's admin API for the tenancy helpers: once (R13), never to a vendor, never
  // queued, cached or logged. A write (audit set) without a reason, or with a reason or on-behalf-of that is not
  // printable ASCII, is refused before anything is sent: fetch would send Latin-1 bytes bobr refuses, or throw a
  // TypeError. It answers bobr's JSON as bobr sent it, or throws R4's error; no answer is gateway_unreachable.
  private async admin(method: string, path: string, query: Record<string, string | undefined>, body?: unknown, audit?: AuditOptions): Promise<unknown> {
    if (audit && !audit.reason?.trim()) throw new BobrError("invalid", "a reason is required", 0);
    for (const [name, value] of [["X-Bobr-Reason", audit?.reason], ["X-Bobr-On-Behalf-Of", audit?.onBehalfOf]] as const) {
      if (value && !/^[\x20-\x7e]*$/.test(value)) throw new BobrError("invalid", `${name} must be printable ASCII: it travels as a header`, 0);
    }
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) if (v !== undefined) q.set(k, v);
    if (audit?.dryRun) q.set("dry_run", "true");
    const headers = this.headers(body !== undefined);
    if (audit) headers["X-Bobr-Reason"] = audit.reason;
    if (audit?.onBehalfOf) headers["X-Bobr-On-Behalf-Of"] = audit.onBehalfOf;
    const search = String(q) ? `?${q}` : "";
    const init: RequestInit = { method, headers, ...(body !== undefined ? { body: JSON.stringify(body) } : {}) };
    const res = await this.send(`${this.url}${path}${search}`, init);
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (res.status < 200 || res.status > 299) throw await errorFrom(res);
    const json = await readJson(res);
    if (!isObject(json)) throw new BobrError("bad_response", "bobr's answer is not a JSON object", res.status);
    return json;
  }

  // fallback is R8: the gateway is down (R5), so the call goes to the first vendor of the cached
  // config, and its row is queued either way.
  private async fallback(req: CallRequest, res: Response | NoAnswer): Promise<CallResult> {
    let why: string;
    if (res instanceof NoAnswer) {
      why = `bobr at ${this.url} did not answer (${res.why()})`;
    } else {
      why = `bobr at ${this.url} answered ${res.status} with no X-Bobr-Call-Id`;
      if (!res.bodyUsed) res.body?.cancel().catch(() => {}); // proxyDown has usually read it
    }
    const cached = this.cache.get(callKey(req));
    const plan = planDirect(cached?.resolved, this.vendorKeys, req, why);
    // P8: a binding with no prompt is one bobr could not serve, which the gateway refuses with not_found; so does
    // this, before anything is sent or queued.
    const binding: unknown = plan.config.settings?.prompt;
    if (!plan.config.prompt && isObject(binding)) {
      const { name, label, version } = binding;
      const ref = typeof version === "number" && version > 0 ? `${name}@v${version}` : `${name}@${typeof label === "string" && label ? label : "production"}`;
      throw new BobrError("not_found", `${why}, and operation ${JSON.stringify(req.operation)} binds prompt ${ref}, which bobr could not serve when the config was cached`, 0);
    }
    // P8: the bound prompt rendered as the fill step does; a render error throws before anything is sent or queued.
    const messages = plan.config.prompt ? fillMessages(plan.config.prompt, req.variables ?? {}, req.messages) : req.messages;
    const out = await callDirect(plan, { ...req, messages }, (url, init) => this.send(url, init, req.signal));
    await this.enqueue(out.row); // the row is in the queue file before the call returns (R12)
    if (!out.result) throw out.error;
    return out.result;
  }

  // afterCall runs after every successful call or stream through the gateway. It starts R7's refresh of
  // a missing or stale config, with the call's model, unless one for that key is in flight, and R11's
  // post. The call waits for neither, and neither ever fails it. The refresh takes no abort signal of the
  // call's: the caller may abort once the call returned. The client's timeout bounds it whole, the read of
  // the answer's body included, so flush never waits on a resolve that stalled.
  private afterCall(req: CallRequest): void {
    const key = callKey(req);
    const cached = this.cache.get(key);
    if (!this.refreshing.has(key) && (!cached || Date.now() - cached.at > this.resolveTtlMs)) {
      const { operation, model, tenant, entity, variant, pick, privacy } = req;
      const timer = new AbortController();
      const t = setTimeout(() => timer.abort(), Math.min(this.timeoutMs, 2 ** 31 - 1)); // setTimeout's limit
      const refresh = this.resolveWith({ operation, model, tenant, entity, variant, pick, privacy }, timer.signal)
        .then(() => {}, () => {}) // a failed refresh keeps the old config
        .finally(() => {
          clearTimeout(t);
          this.refreshing.delete(key);
        });
      this.refreshing.set(key, refresh);
    }
    void this.post();
  }

  // enqueue queues a direct call's row (R11), and returns the write of the queue file that holds it.
  private enqueue(row: LedgerRow): Promise<void> {
    this.queue.push(row);
    if (this.queue.length > maxQueue) this.queue.splice(0, this.queue.length - maxQueue);
    return this.saveQueue();
  }

  // post starts posting the queue unless a post is in flight or the queue is empty, and returns the
  // post in flight. It never rejects.
  private post(): Promise<void> {
    if (!this.posting && this.queue.length > 0) {
      this.posting = this.postQueue().finally(() => {
        this.posting = undefined;
      });
    }
    return this.posting ?? Promise.resolve();
  }

  // postQueue posts the queue oldest first, up to 100 rows per request, until it is empty or a post
  // fails (R11). A 200 removes the request's rows. A 400 removes the one row its message
  // "calls[N]: ..." names, else every row of the request: sending them again cannot succeed. Any
  // other answer, or none, keeps the rows.
  private async postQueue(): Promise<void> {
    while (this.queue.length > 0) {
      const batch = this.queue.slice(0, batchSize);
      const done = await this.postBatch(batch);
      if (!done) return;
      // Rows past the limit may have dropped some of the batch meanwhile, so remove by identity.
      const sent = new Set(done);
      this.queue = this.queue.filter((r) => !sent.has(r));
      void this.saveQueue(); // not awaited: a row posted twice is stored once
    }
  }

  // postBatch posts one request of rows and returns the rows to remove from the queue, or undefined
  // when the posting stops.
  private async postBatch(batch: LedgerRow[]): Promise<LedgerRow[] | undefined> {
    try {
      const res = await this.send(`${this.url}/v1/ledger/calls`, { method: "POST", headers: this.headers(true), body: JSON.stringify({ calls: batch }) });
      if (res instanceof NoAnswer) return undefined;
      if (res.status === 400) {
        const n = badRow(await res.text().catch(() => ""), batch.length);
        return n === undefined ? batch : [batch[n]];
      }
      await res.body?.cancel();
      return res.status === 200 ? batch : undefined;
    } catch {
      return undefined;
    }
  }

  // load reads the config file and the queue file (R12): at most 1000 rows, the newest kept. A missing,
  // unreadable or invalid file is ignored. So is a key of another form than cacheKey's four or six values
  // (the three values of an older SDK): it never matches a lookup, and would be saved back forever.
  private load(): void {
    if (!this.configPath || !this.queuePath) return;
    const file = readJsonFile(this.configPath);
    if (isObject(file)) {
      for (const [k, v] of Object.entries(file)) {
        const values = k.split("\u0000").length;
        if (values !== 4 && values !== 6) continue;
        if (isObject(v) && isObject(v.resolved) && typeof v.at === "number") this.cache.set(k, { resolved: v.resolved as unknown as Resolved, at: v.at });
      }
    }
    const rows = readJsonFile(this.queuePath);
    if (Array.isArray(rows)) this.queue = rows.filter(isObject).slice(-maxQueue) as LedgerRow[];
  }

  // save writes the config cache to the config file (R12). Writes run one after another; a failed one
  // is ignored.
  private save(): Promise<void> {
    const path = this.configPath;
    if (!path) return Promise.resolve();
    const data = JSON.stringify(Object.fromEntries(this.cache));
    this.saving = this.saving.then(() => replaceFile(path, data));
    return this.saving;
  }

  // saveQueue writes the queue to the queue file (R12) as a JSON array of the rows, as the queue is
  // when the write starts. Writes run one after another; a failed one is ignored. A write that has not
  // started yet already holds every row queued now, so it is returned instead of a new one.
  private saveQueue(): Promise<void> {
    const path = this.queuePath;
    if (!path) return Promise.resolve();
    if (!this.queueWriteWaits) {
      this.queueWriteWaits = true;
      this.savingQueue = this.savingQueue.then(() => {
        this.queueWriteWaits = false;
        return replaceFile(path, JSON.stringify(this.queue));
      });
    }
    return this.savingQueue;
  }
}

// trimTrailingSlashes drops the slashes at the end of s. A loop, not /\/+$/, whose backtracking takes time
// quadratic in a long run of slashes.
function trimTrailingSlashes(s: string): string {
  let end = s.length;
  while (end > 0 && s[end - 1] === "/") end--;
  return s.slice(0, end);
}
