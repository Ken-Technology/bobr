// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Batch jobs (R18): bobr.batch against a fake fetch.
import { test } from "node:test";
import assert from "node:assert/strict";
import { Bobr, BobrError, type BatchRow } from "../src/index.js";

type Seen = { method: string; path: string; query: URLSearchParams; headers: Headers; body: any };
type Handler = (s: Seen) => Response | Promise<Response>;

const base = "http://bobr.test";

// client is a Bobr whose fetch records every request in seen and answers with h.
function client(seen: Seen[], h: Handler): Bobr {
  const fake = (async (input: string | URL | Request, init: RequestInit = {}) => {
    const u = new URL(String(input));
    const s: Seen = {
      method: init.method ?? "GET", path: u.pathname, query: u.searchParams, headers: new Headers(init.headers),
      body: init.body ? JSON.parse(String(init.body)) : undefined,
    };
    seen.push(s);
    return h(s);
  }) as typeof fetch;
  return new Bobr({ url: base, key: "k", fetch: fake, timeoutMs: 5000 });
}

const job = (state: string, extra: Record<string, unknown> = {}) => ({ id: "j1", state, operation: "support.summarize", ...extra });

// jobs answers the job routes as bobr does: a create 201 draft, an add counts the page's rows as added, a start
// and a close answer the running job, a cancel the canceling one.
function jobs(s: Seen): Response {
  const route = `${s.method} ${s.path}`;
  if (route === "POST /v1/batch/jobs") return Response.json(job("draft"), { status: 201 });
  if (route === "POST /v1/batch/jobs/j1/rows") return Response.json({ added: s.body.rows.length, skipped: 0 });
  if (route === "POST /v1/batch/jobs/j1/start" || route === "POST /v1/batch/jobs/j1/close") return Response.json(job("running"));
  if (route === "POST /v1/batch/jobs/j1/cancel") return Response.json(job("canceling"));
  if (route === "GET /v1/batch/jobs/j1") return Response.json(job("running"));
  return Response.json({ error: { code: "not_found", message: `no route ${route}` } }, { status: 404 });
}

const rows = (n: number, text = "hi"): BatchRow[] =>
  Array.from({ length: n }, (_, i) => ({ custom_id: `r${i + 1}`, request: { messages: [{ role: "user", content: [{ type: "text", text }] }] } }));

const routes = (seen: Seen[]) => seen.map((s) => `${s.method} ${s.path}`);

test("submit pages by rows", async () => {
  const seen: Seen[] = [];
  const handle = await client(seen, jobs).batch.submit({ operation: "support.summarize", within: "4h", rows: rows(20_001) });
  assert.deepEqual(routes(seen), [
    "POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/start",
  ]);
  assert.deepEqual(seen.slice(1, 4).map((s) => s.body.rows.length), [10_000, 10_000, 1]);
  assert.equal(seen[1].body.rows[0].custom_id, "r1");
  assert.equal(seen[3].body.rows[0].custom_id, "r20001");
  assert.equal(handle.id, "j1");
  assert.equal(handle.job.state, "running"); // the start's answer
  assert.equal(handle.added, 20_001);
  assert.equal(handle.skipped, 0);
  assert.equal(seen[0].headers.get("authorization"), "Bearer k");
  assert.equal(seen[1].headers.get("content-type"), "application/json");
});

test("submit pages by pageRows, and counts a skipped row", async () => {
  const seen: Seen[] = [];
  const h = await client(seen, (s) => (s.path.endsWith("/rows") ? Response.json({ added: s.body.rows.length - 1, skipped: 1 }) : jobs(s)))
    .batch.submit({ operation: "support.summarize", rows: rows(5), pageRows: 2 });
  assert.deepEqual(seen.filter((s) => s.path.endsWith("/rows")).map((s) => s.body.rows.length), [2, 2, 1]);
  assert.equal(h.added, 2);
  assert.equal(h.skipped, 3);
});

test("submit pages by bytes", async () => {
  const seen: Seen[] = [];
  const big = rows(3, "x".repeat(12 << 20)); // 3 x 12 MiB would pass 32 MiB in one add
  await client(seen, jobs).batch.submit({ operation: "support.summarize", rows: big });
  const adds = seen.filter((s) => s.path.endsWith("/rows"));
  assert.deepEqual(adds.map((s) => s.body.rows.map((r: BatchRow) => r.custom_id)), [["r1", "r2"], ["r3"]]);
});

test("submit cancels the draft when an add fails", async () => {
  const seen: Seen[] = [];
  let adds = 0;
  const c = client(seen, (s) => {
    if (s.path.endsWith("/rows") && ++adds === 2) return Response.json({ error: { code: "conflict", message: "the job is not open" } }, { status: 409 });
    if (s.path.endsWith("/cancel")) return Response.json({ error: { code: "server_error", message: "the cancel failed too" } }, { status: 500 });
    return jobs(s);
  });
  const err = await c.batch.submit({ operation: "support.summarize", rows: rows(3), pageRows: 1 }).catch((e) => e);
  assert.ok(err instanceof BobrError);
  assert.equal(err.code, "conflict"); // the add's error, not the cancel's
  assert.equal(err.status, 409);
  assert.deepEqual(routes(seen), [
    "POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/cancel",
  ]);
  assert.deepEqual(seen.at(-1)!.body, { reason: "submit failed" });
});

test("submit cancels the draft when the start fails", async () => {
  const seen: Seen[] = [];
  const c = client(seen, (s) =>
    s.path.endsWith("/start") ? Response.json({ error: { code: "budget_exceeded", message: "the cap cannot cover the rows" } }, { status: 409 }) : jobs(s));
  const err = await c.batch.submit({ operation: "support.summarize", rows: rows(1) }).catch((e) => e);
  assert.equal(err.code, "budget_exceeded");
  assert.deepEqual(routes(seen).slice(-2), ["POST /v1/batch/jobs/j1/start", "POST /v1/batch/jobs/j1/cancel"]);
});

test("submit sends camelCase inputs as snake_case", async () => {
  const seen: Seen[] = [];
  await client(seen, jobs).batch.submit({
    operation: "support.summarize", within: "4h", lanes: ["sync", "batch"], escalate: "auto", maxCostUsd: 2.5, confidence: 0.9, maxConcurrency: 4,
    rows: rows(1),
  });
  assert.deepEqual(seen[0].body, {
    spec: { operation: "support.summarize", within: "4h", lanes: ["sync", "batch"], escalate: "auto", max_cost_usd: 2.5, confidence: 0.9, max_concurrency: 4 },
  });
});

test("wait polls until the job ends, doubling the delay", async (t) => {
  const seen: Seen[] = [];
  const states = ["running", "running", "completed"];
  const c = client(seen, (s) => (s.method === "GET" ? Response.json(job(states.shift()!)) : jobs(s)));
  const h = await c.batch.submit({ operation: "support.summarize", rows: rows(1) });
  const delays: number[] = [];
  const real = globalThis.setTimeout;
  t.mock.method(globalThis, "setTimeout", ((fn: () => void, ms: number) => {
    if (ms !== 5000) delays.push(ms); // 5000 is the client's request timeout
    return real(fn, ms);
  }) as typeof setTimeout);
  const done = await h.wait({ firstDelayMs: 1 });
  assert.equal(done.state, "completed");
  assert.equal(h.job.state, "completed");
  assert.deepEqual(delays, [1, 2, 4]);
  assert.equal(seen.filter((s) => s.method === "GET" && s.path === "/v1/batch/jobs/j1").length, 3);
});

test("wait caps the delay at maxDelayMs, and stops when its signal aborts", async (t) => {
  const seen: Seen[] = [];
  const states = ["running", "running", "running", "canceled"];
  const c = client(seen, (s) => (s.method === "GET" ? Response.json(job(states.shift()!)) : jobs(s)));
  const h = await c.batch.get("j1");
  states.unshift("running"); // get read one
  const delays: number[] = [];
  const real = globalThis.setTimeout;
  t.mock.method(globalThis, "setTimeout", ((fn: () => void, ms: number) => {
    if (ms !== 5000) delays.push(ms);
    return real(fn, ms);
  }) as typeof setTimeout);
  assert.equal((await h.wait({ firstDelayMs: 1, maxDelayMs: 3 })).state, "canceled");
  assert.deepEqual(delays, [1, 2, 3, 3]);

  const stop = new AbortController();
  const waiting = h.wait({ firstDelayMs: 60_000, signal: stop.signal });
  stop.abort(new Error("stopped"));
  await assert.rejects(waiting, /stopped/);
});

test("wait treats a delay below 1 ms, or not a number, as its default", async (t) => {
  const seen: Seen[] = [];
  const states = ["running", "running", "running", "completed"];
  const c = client(seen, (s) => (s.method === "GET" ? Response.json(job(states.shift()!)) : jobs(s)));
  const h = await c.batch.submit({ operation: "support.summarize", rows: rows(1) });
  const delays: number[] = [];
  const real = globalThis.setTimeout;
  t.mock.method(globalThis, "setTimeout", ((fn: () => void, ms: number) => {
    if (ms === 5000) return real(fn, ms); // the client's request timeout
    delays.push(ms);
    return real(fn, 0); // record the wait's delay, but do not spend it
  }) as typeof setTimeout);
  assert.equal((await h.wait({ firstDelayMs: 0, maxDelayMs: 0 })).state, "completed");
  assert.deepEqual(delays, [1_000, 2_000, 4_000, 8_000]);

  delays.length = 0;
  states.push("completed");
  assert.equal((await h.wait({ firstDelayMs: Number.NaN, maxDelayMs: -5 })).state, "completed");
  assert.deepEqual(delays, [1_000]);
});

test("a failed read in wait throws and is not retried", async () => {
  const seen: Seen[] = [];
  const c = client(seen, (s) => (s.method === "GET" ? Response.json({ error: { code: "server_error", message: "boom" } }, { status: 500 }) : jobs(s)));
  const h = await c.batch.submit({ operation: "support.summarize", rows: rows(1) });
  const err = await h.wait({ firstDelayMs: 1 }).catch((e) => e);
  assert.equal(err.code, "server_error");
  assert.equal(err.status, 500);
  assert.equal(seen.filter((s) => s.method === "GET").length, 1);
});

test("results follow the cursor", async () => {
  const seen: Seen[] = [];
  const c = client(seen, (s) => {
    if (s.path !== "/v1/batch/jobs/j1/results") return jobs(s);
    return s.query.get("after") === "c2"
      ? Response.json({ results: [{ custom_id: "r3", state: "a_new_state", lane: "a_new_lane", cost_usd: 0 }] }) // R14: kept as sent
      : Response.json({ results: [{ custom_id: "r1", state: "succeeded" }, { custom_id: "r2", state: "failed" }], next_cursor: "c2" });
  });
  const h = await c.batch.get("j1");
  const got = [];
  for await (const r of h.results()) got.push(r);
  assert.deepEqual(got.map((r) => [r.custom_id, r.state]), [["r1", "succeeded"], ["r2", "failed"], ["r3", "a_new_state"]]);
  assert.equal(got[2].lane, "a_new_lane");
  const reads = seen.filter((s) => s.path.endsWith("/results"));
  assert.equal(reads.length, 2);
  assert.equal(reads[0].query.get("limit"), "1000");
  assert.equal(reads[0].query.has("after"), false);
  assert.equal(reads[1].query.get("after"), "c2");
  assert.equal(reads[1].query.get("limit"), "1000");
});

test("results send the state and a limit of at most 1,000, and stop at an empty next_cursor", async () => {
  const seen: Seen[] = [];
  const c = client(seen, (s) => (s.path.endsWith("/results") ? Response.json({ results: [], next_cursor: "" }) : jobs(s)));
  const h = await c.batch.get("j1");
  for await (const _ of h.results({ state: "failed", limit: 5 })) assert.fail("no results");
  for await (const _ of h.results({ limit: 5000 })) assert.fail("no results");
  const reads = seen.filter((s) => s.path.endsWith("/results"));
  assert.deepEqual(reads.map((s) => s.query.toString()), ["limit=5&state=failed", "limit=1000"]);
});

test("gateway down throws gateway_unreachable", async () => {
  for (const [why, h] of [
    ["no answer", () => Promise.reject(new TypeError("fetch failed"))],
    ["a proxy's 503", () => new Response("gateway unavailable", { status: 503, headers: { "content-type": "text/plain" } })],
  ] as [string, Handler][]) {
    const seen: Seen[] = [];
    const err = await client(seen, h).batch.submit({ operation: "support.summarize", rows: rows(2) }).catch((e) => e);
    assert.ok(err instanceof BobrError, why);
    assert.equal(err.code, "gateway_unreachable", why);
    assert.equal(err.status, 0, why);
    assert.deepEqual(routes(seen), ["POST /v1/batch/jobs"], `${why}: nothing follows, and nothing goes to a vendor`);
  }
});

test("gateway down at an add still sends the one cancel", async () => {
  const seen: Seen[] = [];
  let up = true;
  const c = client(seen, (s) => {
    if (!up) throw new TypeError("fetch failed");
    if (s.path.endsWith("/rows")) up = false;
    return jobs(s);
  });
  const err = await c.batch.submit({ operation: "support.summarize", rows: rows(3), pageRows: 1 }).catch((e) => e);
  assert.equal(err.code, "gateway_unreachable");
  assert.deepEqual(routes(seen), ["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/cancel"]);
});

test("a 503 from bobr with X-Bobr-Call-Id is an error, not down", async () => {
  const seen: Seen[] = [];
  const c = client(seen, () =>
    Response.json({ error: { code: "unavailable", message: "the store is busy" } }, { status: 503, headers: { "X-Bobr-Call-Id": "c1", "Retry-After": "2" } }));
  const err = await c.batch.get("j1").catch((e) => e);
  assert.equal(err.code, "unavailable");
  assert.equal(err.status, 503);
  assert.equal(err.callId, "c1");
  assert.equal(err.retryAfterMs, 2000);
});

test("a 503 without X-Bobr-Call-Id that carries a final code is bobr's error, not down (R5)", async () => {
  const seen: Seen[] = [];
  const c = client(seen, () => Response.json({ error: { code: "privacy_unmet", message: "no target meets the requirement" } }, { status: 503 }));
  const err = await c.batch.submit({ operation: "support.summarize", rows: rows(1) }).catch((e) => e);
  assert.equal(err.code, "privacy_unmet");
  assert.equal(err.status, 503);
  assert.deepEqual(routes(seen), ["POST /v1/batch/jobs"]);
});

test("open creates an open job and starts it", async () => {
  const seen: Seen[] = [];
  const h = await client(seen, jobs).batch.open({ operation: "support.summarize", within: "1h", minChunkRows: 1000, maxWaitS: 60 });
  assert.deepEqual(seen[0].body, { spec: { operation: "support.summarize", within: "1h", open: true, min_chunk_rows: 1000, max_wait_s: 60 } });
  assert.deepEqual(routes(seen), ["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/start"]);
  assert.equal(h.job.state, "running");
  assert.equal(h.added, 0);

  assert.deepEqual(await h.add(rows(3)), { added: 3, skipped: 0 });
  assert.equal((await h.close()).state, "running");
  assert.deepEqual(routes(seen).slice(2), ["POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/close"]);
});

test("open cancels the draft when the start fails", async () => {
  const seen: Seen[] = [];
  const c = client(seen, (s) =>
    s.path.endsWith("/start") ? Response.json({ error: { code: "conflict", message: "too many running jobs" } }, { status: 409 }) : jobs(s));
  const err = await c.batch.open({ operation: "support.summarize", within: "1h" }).catch((e) => e);
  assert.ok(err instanceof BobrError);
  assert.equal(err.code, "conflict");
  assert.equal(err.status, 409);
  assert.deepEqual(routes(seen), ["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/start", "POST /v1/batch/jobs/j1/cancel"]);
  assert.deepEqual(seen[2].body, { reason: "open failed" });
});

test("cancel sends the reason", async () => {
  const seen: Seen[] = [];
  const h = await client(seen, jobs).batch.get("j1");
  assert.equal((await h.cancel("not needed")).state, "canceling");
  await h.cancel();
  const cancels = seen.filter((s) => s.path.endsWith("/cancel"));
  assert.deepEqual(cancels.map((s) => s.body), [{ reason: "not needed" }, {}]);
  assert.equal(h.job.state, "canceling");
});

test("plan returns the answer as sent", async () => {
  const seen: Seen[] = [];
  const plan = { rows: 2, by_lane: { sync: { rows: 2, cost_usd: 0.1 } }, a_new_field: [1, 2] };
  const got = await client(seen, () => Response.json(plan)).batch.plan({ operation: "support.summarize", within: "4h", rows: rows(2) });
  assert.deepEqual(got, plan);
  assert.deepEqual(routes(seen), ["POST /v1/batch/plan"]);
  assert.deepEqual(seen[0].body, { spec: { operation: "support.summarize", within: "4h" }, rows: rows(2) });
});

test("a job route's id is escaped in the path", async () => {
  const seen: Seen[] = [];
  await client(seen, () => Response.json(job("running", { id: "a/b" }))).batch.get("a/b");
  assert.equal(seen[0].path, "/v1/batch/jobs/a%2Fb");
});
