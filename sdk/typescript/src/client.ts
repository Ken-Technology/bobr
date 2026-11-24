// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from "node:fs";
import { rename, rm, writeFile } from "node:fs/promises";
import { callDirect, planDirect } from "./direct.js";
import { BobrError, NoAnswer, sendable } from "./errors.js";
import { chatBody, errorFrom, headerResult, isObject, readJson, readResult, readUsage, sse } from "./openai.js";
import type { BobrOptions, CallRequest, CallResult, LedgerRow, ReportResult, ResolveQuery, Resolved, StreamEvent } from "./types.js";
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

// cacheKey is R7's key: the four whole values joined by a separator none of them can hold.
function cacheKey(operation: string, tenant = "", entity = "", variant = ""): string {
  return `${operation}\u0000${tenant}\u0000${entity}\u0000${variant}`;
}

// Bobr is a thin client for one bobr gateway: call, stream, resolve, report and flush, with the
// fallback to the operation's first vendor when the gateway is down. See sdk/testcases/README.md.
export class Bobr {
  private readonly url: string;
  private readonly key: string;
  private readonly vendorKeys: Record<string, string>;
  private readonly timeoutMs: number;
  private readonly resolveTtlMs: number;
  private readonly configPath?: string;
  private readonly fetch: typeof fetch;
  private readonly cache = new Map<string, Cached>();
  private queue: LedgerRow[] = [];
  private posting?: Promise<void>; // the post of the queue in flight
  private saving: Promise<void> = Promise.resolve(); // the last write of the config file

  // The constructor throws a TypeError when the URL is not one fetch can send to (see sendable): every
  // request would fail before it went out, and the client would take that for a gateway that is down.
  constructor(opts: BobrOptions = {}) {
    this.url = (opts.url || process.env.BOBR_URL || "http://localhost:8080").replace(/\/+$/, "");
    if (!sendable(this.url)) {
      throw new TypeError("bobr's URL must be an absolute http or https URL with no user name or password, like http://localhost:8080");
    }
    this.key = opts.key ?? process.env.BOBR_KEY ?? "";
    this.vendorKeys = { ...opts.vendorKeys };
    // 0, a negative number or NaN would time out every request at once.
    this.timeoutMs = typeof opts.timeoutMs === "number" && opts.timeoutMs > 0 ? opts.timeoutMs : 60_000;
    this.resolveTtlMs = opts.resolveTtlMs ?? 300_000;
    this.configPath = opts.configPath || undefined;
    this.fetch = opts.fetch ?? ((input, init) => globalThis.fetch(input, init));
    this.load();
  }

  // call sends one chat call through the gateway (R2), or straight to the first vendor when the
  // gateway is down (R8).
  async call(req: CallRequest): Promise<CallResult> {
    const res = await this.chat(req, false);
    if (res instanceof NoAnswer || proxyAnswered(res)) return this.fallback(req, res);
    if (res.status !== 200) throw await errorFrom(res);
    const json = await readJson(res);
    if (!isObject(json)) {
      throw new BobrError("bad_response", "bobr's answer is not a chat completion", 200, { callId: res.headers.get("x-bobr-call-id") ?? "" });
    }
    const result = readResult(json, res.headers, "gateway");
    await this.afterCall(req);
    return result;
  }

  // stream sends one chat call as a stream (R3). It yields each text event as it arrives, then one
  // event with the result. When the gateway is down it makes the direct call of R8, not streamed,
  // and yields its whole text as one event.
  async *stream(req: CallRequest): AsyncGenerator<StreamEvent, void, undefined> {
    const res = await this.chat(req, true);
    if (res instanceof NoAnswer || proxyAnswered(res)) {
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
    await this.afterCall(req);
    yield { result };
  }

  // resolve returns the config the fallback runs, as bobr sends it, and caches it for the fallback
  // (R7): the named variant, else the operation's stable one, never a unit's draw.
  async resolve(q: ResolveQuery): Promise<Resolved> {
    const query = new URLSearchParams({ operation: q.operation, type: "chat" });
    for (const k of ["model", "tenant", "entity"] as const) if (q[k]) query.set(k, q[k]);
    if (q.variant) query.set("variant", q.variant);
    else query.set("fallback", "true");
    const res = await this.send(`${this.url}/admin/v1/resolve?${query}`, { method: "GET", headers: this.headers(false) });
    if (res instanceof NoAnswer) throw this.unreachable(res);
    if (res.status !== 200) throw await errorFrom(res);
    const resolved = await readJson(res);
    if (!isObject(resolved)) throw new BobrError("bad_response", "bobr's resolve answer is not a JSON object", 200);
    this.cache.set(cacheKey(q.operation, q.tenant, q.entity, q.variant), { resolved: resolved as unknown as Resolved, at: Date.now() });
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

  // flush posts the queued rows of direct calls (R11) and returns how many are still queued.
  async flush(): Promise<number> {
    await this.posting;
    await this.post();
    return this.queue.length;
  }

  // chat sends the call of R2, or of R3 when stream is true.
  private chat(req: CallRequest, stream: boolean): Promise<Response | NoAnswer> {
    const body = chatBody(req);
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

  private unreachable(res: NoAnswer): BobrError {
    return new BobrError("gateway_unreachable", `bobr at ${this.url} did not answer (${res.why()})`, 0);
  }

  // fallback is R8: the gateway is down (R5), so the call goes to the first vendor of the cached
  // config, and its row is queued either way.
  private async fallback(req: CallRequest, res: Response | NoAnswer): Promise<CallResult> {
    let why: string;
    if (res instanceof NoAnswer) {
      why = `bobr at ${this.url} did not answer (${res.why()})`;
    } else {
      why = `bobr at ${this.url} answered ${res.status} with no X-Bobr-Call-Id`;
      res.body?.cancel().catch(() => {});
    }
    const cached = this.cache.get(cacheKey(req.operation, req.tenant, req.entity, req.variant));
    const plan = planDirect(cached?.resolved, this.vendorKeys, req, why);
    const out = await callDirect(plan, req, (url, init) => this.send(url, init, req.signal));
    this.enqueue(out.row);
    if (!out.result) throw out.error;
    return out.result;
  }

  // afterCall runs after every successful call or stream through the gateway: R7's refresh of a
  // missing or stale config, then R11's post. Neither ever fails the call.
  private async afterCall(req: CallRequest): Promise<void> {
    const cached = this.cache.get(cacheKey(req.operation, req.tenant, req.entity, req.variant));
    if (!cached || Date.now() - cached.at > this.resolveTtlMs) {
      try {
        await this.resolve({ operation: req.operation, tenant: req.tenant, entity: req.entity, variant: req.variant });
      } catch {
        // the old config stays
      }
    }
    void this.post();
  }

  private enqueue(row: LedgerRow): void {
    this.queue.push(row);
    if (this.queue.length > maxQueue) this.queue.splice(0, this.queue.length - maxQueue);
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

  // load reads the config file (R12). A missing, unreadable or invalid file is ignored.
  private load(): void {
    if (!this.configPath) return;
    let file: unknown;
    try {
      file = JSON.parse(readFileSync(this.configPath, "utf8"));
    } catch {
      return;
    }
    if (!isObject(file)) return;
    for (const [k, v] of Object.entries(file)) {
      if (isObject(v) && isObject(v.resolved) && typeof v.at === "number") this.cache.set(k, { resolved: v.resolved as unknown as Resolved, at: v.at });
    }
  }

  // save writes the config cache to the config file (R12), through a temporary file in the same
  // folder renamed over it, mode 0600. Writes run one after another; a failed one is ignored.
  private save(): Promise<void> {
    const path = this.configPath;
    if (!path) return Promise.resolve();
    const data = JSON.stringify(Object.fromEntries(this.cache));
    this.saving = this.saving.then(async () => {
      const tmp = `${path}.${uuidv7()}.tmp`;
      try {
        await writeFile(tmp, data, { mode: 0o600 });
        await rename(tmp, path);
      } catch {
        await rm(tmp, { force: true }).catch(() => {});
      }
    });
    return this.saving;
  }
}
