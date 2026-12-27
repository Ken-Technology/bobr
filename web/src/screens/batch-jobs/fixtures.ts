// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Three invented batch jobs for `pnpm demo` and the tests: one running, one that escalated from a late
// vendor batch to sync, and one completed on batch. Times are relative to now.
import type { FixtureRoute } from '../../fixtures/transport';
import type { Chunk, Explain, Job, JobEvent, JobPage } from './batch';

// T0 is the start of the escalated job when the tests pass now = T0 + 30 minutes.
export const T0 = Date.parse('2026-11-25T10:00:00Z');

const ZERO = { total: 0, queued: 0, running: 0, succeeded: 0, failed: 0, canceled: 0 };

export function job(over: Partial<Job> = {}): Job {
  return {
    id: '019ab7c4-1f00-7a3c-9d41-6e2b8c0f5a17',
    project: 'demo',
    operation: 'support.reply',
    state: 'draft',
    source: 'native',
    spec: { operation: 'support.reply' },
    open: false,
    sensitive: false,
    created_by: 'app-a',
    created_by_kind: 'key',
    counts: ZERO,
    bytes: 0,
    by_lane: {},
    cost_usd: 0,
    sync_equivalent_usd: 0,
    savings_usd: 0,
    superseded_usd: 0,
    created_at: new Date(T0).toISOString(),
    ...over,
  };
}

export function chunk(over: Partial<Chunk> = {}): Chunk {
  return {
    id: '019ab7a0-6000-7000-8000-0000000c0001',
    job_id: '019ab7a0-52d1-7b8e-a3f0-41c97d2e6b05',
    project: 'demo',
    lane: 'batch',
    model: 'small-1',
    vendor: 'fake-a',
    vendor_model: 'small-1',
    tier: 0,
    state: 'ended',
    rows: 50,
    counts: ZERO,
    est_usd: 0,
    created_at: new Date(T0).toISOString(),
    poll_every_s: 30,
    ...over,
  };
}

let nextEvent = 1;

export function event(over: Partial<JobEvent> = {}): JobEvent {
  return { id: nextEvent++, job_id: '019ab7a0-52d1-7b8e-a3f0-41c97d2e6b05', at: new Date(T0).toISOString(), kind: 'created', ...over };
}

const ESCALATIONS = ['cancel_ahead', 'escalated', 'budget_exceeded'];

// explain is a job's explain as the server builds it: plans and escalations are picked from events.
export function explain(j: Job, chunks: Chunk[], events: JobEvent[]): Explain {
  return {
    job: j,
    chunks,
    events,
    plans: events.filter((e) => e.kind === 'planned'),
    escalations: events.filter((e) => ESCALATIONS.includes(e.kind)),
  };
}

// detail is an event's detail object; the generated type names an object with no properties.
export const detail = (d: Record<string, unknown>) => d as JobEvent['detail'];

const lane = (rows: number, cost: number, sync: number, superseded = 0) =>
  ({ rows, attempts: rows, cost_usd: cost, sync_equivalent_usd: sync, savings_usd: sync - cost, superseded_usd: superseded });

// batchData is the three jobs, newest first, each with its explain, at now.
export function batchData(now: Date): { jobs: Job[]; running: Explain; escalated: Explain; completed: Explain } {
  const n = now.getTime();
  const ago = (minutes: number) => new Date(n - minutes * 60_000).toISOString();

  // Running: 38 of 100 rows done after 10 minutes, 70 rows in a vendor batch and 30 on sync.
  const runningId = '019ab7c4-1f00-7a3c-9d41-6e2b8c0f5a17';
  const running = job({
    id: runningId,
    operation: 'catalog.tag',
    state: 'running',
    spec: { operation: 'catalog.tag', within: '3h' },
    created_at: ago(11),
    started_at: ago(10),
    deadline_at: ago(10 - 180),
    counts: { total: 100, queued: 0, running: 62, succeeded: 36, failed: 2, canceled: 0 },
    bytes: 48_200,
    by_lane: { batch: lane(70, 0.21, 0.42), sync: lane(30, 0.18, 0.18) },
    cost_usd: 0.39,
    sync_equivalent_usd: 0.6,
    savings_usd: 0.21,
  });
  const runBatch = '019ab7c4-2000-7000-8000-0000000a0001';
  const runSync = '019ab7c4-2000-7000-8000-0000000a0002';
  const runningChunks = [
    chunk({ id: runBatch, job_id: runningId, lane: 'batch', vendor: 'fake-a', state: 'running', rows: 70,
      counts: { total: 70, queued: 0, running: 62, succeeded: 8, failed: 0, canceled: 0 }, est_usd: 0.42, created_at: ago(10), submitted_at: ago(10) }),
    chunk({ id: runSync, job_id: runningId, lane: 'sync', vendor: 'fake-b', state: 'ended', rows: 30,
      counts: { total: 30, queued: 0, running: 0, succeeded: 28, failed: 2, canceled: 0 }, est_usd: 0.18, created_at: ago(10), submitted_at: ago(10), ended_at: ago(6) }),
  ];

  // The running job's events, as the server writes them: the plan, then the vendor batch made for the
  // batch chunk. The sync chunk sends its rows itself, so it has no vendor batch.
  const run = (kind: string, at: string, over: Partial<JobEvent> = {}) => event({ job_id: runningId, kind, at, ...over });
  const runningEvents = [
    run('created', ago(11), { rows: 100, detail: detail({ rows: 100, source: 'native' }) }),
    run('started', ago(10), { detail: detail({ deadline_at: ago(10 - 180) }) }),
    run('planned', ago(10), { rows: 100, detail: detail({ chunks: [
      { chunk_id: runBatch, target: 'fake-a@batch', rows: 70 }, { chunk_id: runSync, target: 'fake-b@sync', rows: 30 }], est_usd: 0.6 }) }),
    run('submitted', ago(10), { chunk_id: runBatch, rows: 70, detail: detail({ vendor_batch_id: 'batch_demo_0002' }) }),
  ];

  // Escalated: the batch on fake-a was cancelled ahead at minute 3, its 50 rows ran on sync from minute 3
  // to 4, the last moment was minute 4, and the deadline minute 6. Late batch answers billed after the
  // cancel are the hedge tax.
  const escalatedId = '019ab7a0-52d1-7b8e-a3f0-41c97d2e6b05';
  const t = (minute: number) => ago(30 - minute);
  const escalated = job({
    id: escalatedId,
    operation: 'support.reply',
    state: 'completed',
    spec: { operation: 'support.reply', within: '6m', escalate: 'auto', max_cost_usd: 2 },
    created_at: t(0),
    started_at: t(0),
    deadline_at: t(6),
    ended_at: t(4),
    counts: { total: 50, queued: 0, running: 0, succeeded: 50, failed: 0, canceled: 0 },
    bytes: 21_400,
    by_lane: { batch: { rows: 0, attempts: 50, cost_usd: 0.11, sync_equivalent_usd: 0, savings_usd: -0.11, superseded_usd: 0.11 }, sync: lane(50, 0.84, 0.84) },
    cost_usd: 0.95,
    sync_equivalent_usd: 0.84,
    savings_usd: -0.11,
    superseded_usd: 0.11,
    results_expire_at: ago(30 - 7 * 24 * 60),
  });
  const batchChunk = '019ab7a0-6000-7000-8000-0000000b0001';
  const syncChunk = '019ab7a0-6000-7000-8000-0000000b0002';
  const escalatedChunks = [
    chunk({ id: batchChunk, job_id: escalatedId, lane: 'batch', vendor: 'fake-a', state: 'abandoned', rows: 50,
      counts: { total: 50, queued: 0, running: 0, succeeded: 0, failed: 0, canceled: 50 }, est_usd: 0.42,
      created_at: t(0), submitted_at: t(0), cancel_requested_at: t(3), ended_at: t(5) }),
    chunk({ id: syncChunk, job_id: escalatedId, lane: 'sync', vendor: 'fake-a', state: 'ended', rows: 50,
      counts: { total: 50, queued: 0, running: 0, succeeded: 50, failed: 0, canceled: 0 }, est_usd: 0.84,
      created_at: t(3), submitted_at: t(3), ended_at: t(4) }),
  ];
  const ev = (kind: string, at: string, over: Partial<JobEvent> = {}) => event({ job_id: escalatedId, kind, at, ...over });
  const escalatedEvents = [
    ev('created', t(0), { rows: 50, detail: detail({ rows: 50, source: 'native' }) }),
    ev('started', t(0), { detail: detail({ deadline_at: t(6) }) }),
    ev('planned', t(0), { rows: 50, detail: detail({ chunks: 1 }) }),
    ev('submitted', t(0), { chunk_id: batchChunk, rows: 50, detail: detail({ vendor_batch_id: 'batch_demo_0001' }) }),
    ev('cancel_ahead', t(3), { chunk_id: batchChunk, rows: 50, detail: detail({ from: 'fake-a@batch', to: 'fake-a@sync' }) }),
    ev('escalated', t(4), { chunk_id: batchChunk, rows: 50, detail: detail({ rows: 50, from: 'fake-a@batch', to: 'fake-a@sync', est_usd: 0.84 }) }),
    ev('ingested', t(4), { chunk_id: syncChunk, rows: 50, detail: detail({ rows: 50 }) }),
    ev('completed', t(4), { rows: 50 }),
  ];

  // Completed on batch two days ago: half the sync price.
  const completedId = '019ab1e2-0c4b-7e61-8f2a-93d5b0a47c3e';
  const start = 2 * 24 * 60;
  const completed = job({
    id: completedId,
    operation: 'docs.summarize',
    state: 'completed',
    spec: { operation: 'docs.summarize', within: '24h' },
    created_by: 'nightly',
    created_at: ago(start + 1),
    started_at: ago(start),
    deadline_at: ago(start - 24 * 60),
    ended_at: ago(start - 5 * 60),
    counts: { total: 1200, queued: 0, running: 0, succeeded: 1196, failed: 4, canceled: 0 },
    bytes: 1_840_000,
    by_lane: { batch: lane(1200, 3.12, 6.24) },
    cost_usd: 3.12,
    sync_equivalent_usd: 6.24,
    savings_usd: 3.12,
    results_expire_at: ago(start - 7 * 24 * 60),
  });
  const doneChunk = '019ab1e2-1000-7000-8000-0000000d0001';
  const completedChunks = [
    chunk({ id: doneChunk, job_id: completedId, lane: 'batch', vendor: 'fake-b', vendor_model: 'small-1', state: 'ended',
      rows: 1200, counts: { total: 1200, queued: 0, running: 0, succeeded: 1196, failed: 4, canceled: 0 }, est_usd: 3.12,
      created_at: ago(start), submitted_at: ago(start - 1), ended_at: ago(start - 5 * 60) }),
  ];

  const fin = (kind: string, at: string, over: Partial<JobEvent> = {}) => event({ job_id: completedId, kind, at, ...over });
  const completedEvents = [
    fin('created', ago(start + 1), { rows: 1200, detail: detail({ rows: 1200, source: 'native' }) }),
    fin('started', ago(start), { detail: detail({ deadline_at: ago(start - 24 * 60) }) }),
    fin('planned', ago(start), { rows: 1200, detail: detail({ chunks: [{ chunk_id: doneChunk, target: 'fake-b@batch', rows: 1200 }], est_usd: 3.12 }) }),
    fin('submitted', ago(start - 1), { chunk_id: doneChunk, rows: 1200, detail: detail({ vendor_batch_id: 'batch_demo_0003' }) }),
    fin('completed', ago(start - 5 * 60), { rows: 1200 }),
  ];

  return {
    jobs: [running, escalated, completed],
    running: explain(running, runningChunks, runningEvents),
    escalated: explain(escalated, escalatedChunks, escalatedEvents),
    completed: explain(completed, completedChunks, completedEvents),
  };
}

// batchRoutes answers the list (filtered by state and operation, two jobs a page with a cursor), each job, and each
// explain, from data.
export function batchRoutes(data: ReturnType<typeof batchData>): FixtureRoute[] {
  const explains = [data.running, data.escalated, data.completed];
  const PAGE = 2;
  return [
    {
      method: 'GET',
      path: '/admin/v1/batch/jobs',
      reply: (req) => {
        const state = req.query.get('state');
        const operation = req.query.get('operation');
        const jobs = data.jobs.filter((j) => (!state || j.state === state) && (!operation || j.operation === operation));
        const from = Number(req.query.get('cursor') ?? 0);
        const page: JobPage = { jobs: jobs.slice(from, from + PAGE) };
        if (from + PAGE < jobs.length) page.next_cursor = String(from + PAGE);
        return { body: page };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/batch\/jobs\/([^/]+)\/explain$/,
      reply: (_req, m) => {
        const e = explains.find((x) => x.job.id === m?.[1]);
        return e ? { body: e } : { status: 404, body: { error: { code: 'not_found', message: `batch job ${m?.[1]} not found` } } };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/batch\/jobs\/([^/]+)$/,
      reply: (_req, m) => {
        const j = data.jobs.find((x) => x.id === m?.[1]);
        return j ? { body: j } : { status: 404, body: { error: { code: 'not_found', message: `batch job ${m?.[1]} not found` } } };
      },
    },
  ];
}

export const fixtures: FixtureRoute[] = batchRoutes(batchData(new Date()));
