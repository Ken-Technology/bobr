// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Batch jobs (R19 of sdk/testcases/README.md): the client side of bobr's job routes. A job has no fallback: it
// needs bobr to track its vendor batches, so when bobr is down every method throws gateway_unreachable with
// status 0, nothing is sent to a vendor and no ledger row is queued. Inputs are camelCase and go on the wire in
// snake_case; outputs are bobr's JSON as sent, and a state or lane the SDK does not know stays a string (R14).
import { BobrError } from "./errors.js";
import { isObject } from "./openai.js";

// BatchRow is one row as bobr's BatchRowIn takes it, sent as given: custom_id, and request (a chat row) or embed
// (an embedding row), with optional tenant, entity and unit.
export type BatchRow = { custom_id: string; [field: string]: unknown };

export interface BatchSpec {
  operation: string;
  within?: string; // how long the job may take from its start, such as "4h"; not with deadline
  deadline?: string; // RFC 3339
  lanes?: string[]; // sync, flex, batch; absent means all
  escalate?: "never" | "auto"; // "never" when absent; "auto" needs maxCostUsd
  maxCostUsd?: number;
  confidence?: number;
  maxConcurrency?: number;
}

export interface BatchSubmit extends BatchSpec {
  rows: BatchRow[];
  pageRows?: number; // rows per add request: at most 10,000, the default
}

export interface BatchOpen extends BatchSpec {
  minChunkRows?: number;
  maxWaitS?: number;
}

export interface BatchAdded {
  added: number;
  skipped: number; // rows whose custom_id was already in the job, or repeated in the request
}

// BatchJob is bobr's BatchJob JSON, as sent.
export type BatchJob = { id: string; state: string; [field: string]: unknown };

// BatchRowResult is bobr's BatchRowResult JSON, as sent: custom_id, state, lane, response or embedding, error,
// cost_usd and attempts.
export type BatchRowResult = { custom_id: string; state: string; [field: string]: unknown };

// A Requester sends one request to a bobr route and returns the JSON object bobr answered. It throws R4's error
// on any status but 200 and 201, and gateway_unreachable with status 0 when bobr is down (R5).
export type Requester = (method: string, path: string, body?: unknown, query?: Record<string, string>) => Promise<Record<string, unknown>>;

const maxPageRows = 10_000; // rows per add request
const maxPageBytes = (32 << 20) - 64; // JSON bytes of an add request's rows: 32 MiB, less the envelope
const maxResults = 1_000; // results per page

function jobPath(id: string, action = ""): string {
  return `/v1/batch/jobs/${encodeURIComponent(id)}${action ? `/${action}` : ""}`;
}

// wireSpec is the job spec on the wire: each field that is set, in snake_case.
function wireSpec(s: BatchSpec, extra: Record<string, unknown> = {}): Record<string, unknown> {
  const fields: Record<string, unknown> = {
    operation: s.operation, within: s.within, deadline: s.deadline, lanes: s.lanes, escalate: s.escalate,
    max_cost_usd: s.maxCostUsd, confidence: s.confidence, max_concurrency: s.maxConcurrency, ...extra,
  };
  return Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== undefined));
}

// asJob checks that bobr answered a job: an object with a string id and state.
function asJob(v: Record<string, unknown>): BatchJob {
  if (typeof v.id !== "string" || v.id === "" || typeof v.state !== "string") {
    throw new BobrError("bad_response", "bobr's answer is not a batch job", 200);
  }
  return v as BatchJob;
}

const count = (v: unknown) => (typeof v === "number" ? v : 0);

// pages cuts rows into add requests, in order: at most pageRows rows and 32 MiB of JSON each. A row counts its
// JSON's bytes plus one for the comma. A row bigger than a page goes alone, and bobr answers it 413.
function pages(rows: BatchRow[], pageRows?: number): BatchRow[][] {
  const limit = pageRows !== undefined && Number.isInteger(pageRows) && pageRows > 0 && pageRows < maxPageRows ? pageRows : maxPageRows;
  const out: BatchRow[][] = [];
  let page: BatchRow[] = [];
  let bytes = 0;
  for (const row of rows) {
    const n = Buffer.byteLength(JSON.stringify(row)) + 1;
    if (page.length > 0 && (page.length >= limit || bytes + n > maxPageBytes)) {
      out.push(page);
      page = [];
      bytes = 0;
    }
    page.push(row);
    bytes += n;
  }
  if (page.length > 0) out.push(page);
  return out;
}

// addPages sends each page to the job's rows route, in order, and sums what bobr answered. The first failure throws.
async function addPages(request: Requester, id: string, list: BatchRow[][]): Promise<BatchAdded> {
  const sum = { added: 0, skipped: 0 };
  for (const rows of list) {
    const out = await request("POST", jobPath(id, "rows"), { rows });
    sum.added += count(out.added);
    sum.skipped += count(out.skipped);
  }
  return sum;
}

// delayMs is a wait's delay: ms when it is a finite number of at least 1, else the default.
function delayMs(ms: number | undefined, fallback: number): number {
  return typeof ms === "number" && Number.isFinite(ms) && ms >= 1 ? ms : fallback;
}

// sleep waits ms, or rejects with the signal's reason when it aborts first.
function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const onAbort = () => {
      clearTimeout(t);
      reject(signal?.reason);
    };
    const t = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

// Batch is bobr.batch: submit, open, plan and get.
export class Batch {
  constructor(private readonly request: Requester) {}

  // submit creates the job with no rows, adds the rows in pages (pageRows, at most 10,000, and 32 MiB each), in
  // order, and starts it. When an add or the start fails, it cancels the job once with the reason "submit failed",
  // ignores how that ends, and throws the first error.
  async submit(s: BatchSubmit): Promise<BatchJobHandle> {
    const draft = asJob(await this.request("POST", "/v1/batch/jobs", { spec: wireSpec(s) }));
    let job: BatchJob;
    let sum: BatchAdded;
    try {
      sum = await addPages(this.request, draft.id, pages(s.rows, s.pageRows));
      job = asJob(await this.request("POST", jobPath(draft.id, "start")));
    } catch (e) {
      await this.request("POST", jobPath(draft.id, "cancel"), { reason: "submit failed" }).catch(() => {});
      throw e;
    }
    return new BatchJobHandle(this.request, job, sum.added, sum.skipped);
  }

  // open creates an open job and starts it: rows go in with add() until close(). When the start fails, it cancels
  // the draft once with the reason "open failed", ignores how that ends, and throws the start's error.
  async open(o: BatchOpen): Promise<BatchJobHandle> {
    const spec = wireSpec(o, { open: true, min_chunk_rows: o.minChunkRows, max_wait_s: o.maxWaitS });
    const draft = asJob(await this.request("POST", "/v1/batch/jobs", { spec }));
    let job: BatchJob;
    try {
      job = asJob(await this.request("POST", jobPath(draft.id, "start")));
    } catch (e) {
      await this.request("POST", jobPath(draft.id, "cancel"), { reason: "open failed" }).catch(() => {});
      throw e;
    }
    return new BatchJobHandle(this.request, job);
  }

  // plan answers which lane and vendor would run each row, at what estimated cost, as bobr sent it. It stores nothing.
  async plan(p: BatchSubmit): Promise<Record<string, unknown>> {
    return this.request("POST", "/v1/batch/plan", { spec: wireSpec(p), rows: p.rows });
  }

  // get reads a job.
  async get(id: string): Promise<BatchJobHandle> {
    return new BatchJobHandle(this.request, asJob(await this.request("GET", jobPath(id))));
  }
}

// BatchJobHandle is one job: its id, the last job bobr answered, and the methods on it.
export class BatchJobHandle {
  readonly id: string;
  job: BatchJob; // the last job bobr answered
  readonly added: number; // submit's sums; 0 for open and get
  readonly skipped: number;

  constructor(private readonly request: Requester, job: BatchJob, added = 0, skipped = 0) {
    this.id = job.id;
    this.job = job;
    this.added = added;
    this.skipped = skipped;
  }

  // add adds rows to an open job in pages, as submit does, and returns the sums.
  add(rows: BatchRow[]): Promise<BatchAdded> {
    return addPages(this.request, this.id, pages(rows));
  }

  // close stops an open job from taking rows; it runs the rows it has.
  close(): Promise<BatchJob> {
    return this.move("POST", "close");
  }

  // cancel cancels the job, with the reason when one is given.
  cancel(reason?: string): Promise<BatchJob> {
    return this.move("POST", "cancel", reason !== undefined ? { reason } : {});
  }

  // refresh reads the job again.
  refresh(): Promise<BatchJob> {
    return this.move("GET", "");
  }

  // wait reads the job after firstDelayMs (1 second), then after each wait doubled up to maxDelayMs (30 seconds),
  // until it is completed or canceled, and returns it. A delay that is not a finite number of at least 1 ms is its
  // default, so a wait always backs off. A failed read throws and is not retried (R13). The signal ends the wait
  // between reads.
  async wait(opts: { signal?: AbortSignal; firstDelayMs?: number; maxDelayMs?: number } = {}): Promise<BatchJob> {
    const max = delayMs(opts.maxDelayMs, 30_000);
    for (let delay = Math.min(delayMs(opts.firstDelayMs, 1_000), max); ; delay = Math.min(delay * 2, max)) {
      await sleep(delay, opts.signal);
      const job = await this.refresh();
      if (job.state === "completed" || job.state === "canceled") return job;
    }
  }

  // results yields every row result in the order bobr sent them, page by page (limit, at most 1,000, the
  // default), following next_cursor until a page has none. Without state, bobr sends only finished rows.
  async *results(opts: { state?: string; limit?: number } = {}): AsyncGenerator<BatchRowResult, void, undefined> {
    const limit = opts.limit !== undefined && Number.isInteger(opts.limit) && opts.limit > 0 && opts.limit < maxResults ? opts.limit : maxResults;
    const query: Record<string, string> = { limit: String(limit) };
    if (opts.state) query.state = opts.state;
    for (;;) {
      const page = await this.request("GET", jobPath(this.id, "results"), undefined, query);
      for (const r of Array.isArray(page.results) ? page.results : []) if (isObject(r)) yield r as BatchRowResult;
      if (typeof page.next_cursor !== "string" || page.next_cursor === "") return;
      query.after = page.next_cursor;
    }
  }

  // move sends one request to the job's route and keeps the job bobr answered.
  private async move(method: string, action: string, body?: unknown): Promise<BatchJob> {
    this.job = asJob(await this.request(method, jobPath(this.id, action), body));
    return this.job;
  }
}
