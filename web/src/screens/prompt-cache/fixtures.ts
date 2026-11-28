// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented prompt cache numbers for `pnpm demo`: five operations, one per tier, each with a row per
// variant and vendor per UTC day. The numbers are deterministic: the same day gives the same rows.
// An operation the response cache screen also counts takes its calls from there, so both screens agree.
// support.classify closed yesterday below its prediction. The calls are the Calls folder's fixtures;
// this file only explains them. Only fixtures mode loads it.
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { vendorCalls } from '../cache/fixtures';
import { callVendor } from '../calls/fixtures';
import type {
  CacheAlert, CacheAlertList, CacheCalibrationList, CacheExplanation, CacheMissCause, CachePlanList, CachePlanRecord, CacheReport,
  CacheReportRow, CacheTier,
} from './types';

const DAY = 86_400_000;
const HOUR = 3_600_000;

interface Lane {
  operation: string;
  variant: string;
  vendor: string;
  vendor_model: string;
  tier: CacheTier;
  calls: number; // a weekday's calls; for an operation the response cache counts, its part of them
  read: number | null; // the predicted read share it wobbles around; null is not computed yet
  plan: number;
  calibration: number;
}

const LANES: Lane[] = [
  { operation: 'support.reply', variant: 'a', vendor: 'fake-a', vendor_model: 'a-large', tier: 'hot', calls: 820, read: 0.87, plan: 12, calibration: 3 },
  { operation: 'support.reply', variant: 'a', vendor: 'fake-b', vendor_model: 'b-large', tier: 'warm', calls: 60, read: 0.58, plan: 12, calibration: 0 },
  { operation: 'support.reply', variant: 'b', vendor: 'fake-a', vendor_model: 'a-large', tier: 'hot', calls: 790, read: 0.83, plan: 0, calibration: 3 },
  { operation: 'agents.plan', variant: 'default', vendor: 'fake-a', vendor_model: 'a-large', tier: 'warm', calls: 240, read: 0.66, plan: 14, calibration: 3 },
  { operation: 'support.classify', variant: 'default', vendor: 'fake-b', vendor_model: 'b-small', tier: 'cold', calls: 1400, read: 0.24, plan: 0, calibration: 4 },
  { operation: 'support.classify', variant: 'default', vendor: 'fake-c', vendor_model: 'c-small', tier: 'cold', calls: 90, read: 0.12, plan: 0, calibration: 0 },
  { operation: 'support.tag', variant: 'default', vendor: 'fake-c', vendor_model: 'c-small-2', tier: 'none', calls: 310, read: 0, plan: 0, calibration: 0 },
  { operation: 'support.draft', variant: 'default', vendor: 'fake-a', vendor_model: 'a-large', tier: 'unknown', calls: 6, read: null, plan: 0, calibration: 3 },
];

// The day support.classify closed below its prediction: yesterday, counted from when the demo started.
const NOW = Date.now();
const TODAY = Math.floor(NOW / DAY) * DAY;
const BELOW_DAY = TODAY - DAY;

const iso = (t: number) => new Date(t).toISOString().replace(/\.\d{3}Z$/, 'Z');
const clamp = (v: number) => Math.min(1, Math.max(0, Math.round(v * 1000) / 1000));

// laneCalls is lane i's calls on the UTC day that starts at t, up to now. For an operation the response
// cache screen counts, they are the calls the response cache did not answer, which reached a vendor,
// split over the operation's lanes by their calls. Any other operation has its own.
function laneCalls(i: number, t: number, now: number): number {
  const lane = LANES[i];
  const total = vendorCalls(lane.operation, t, now);
  if (total === undefined) {
    const n = Math.floor(t / DAY);
    const weekday = new Date(t).getUTCDay();
    const gone = Math.min(1, (now - t) / DAY);
    return Math.round(lane.calls * (weekday === 0 || weekday === 6 ? 0.55 : 1) * (1 + 0.1 * Math.sin(n * 1.9 + i)) * gone);
  }
  const mine = LANES.filter((l) => l.operation === lane.operation);
  const all = mine.reduce((s, l) => s + l.calls, 0);
  const before = mine.slice(0, mine.indexOf(lane)).reduce((s, l) => s + l.calls, 0);
  return Math.round((total * (before + lane.calls)) / all) - Math.round((total * before) / all);
}

// rowFor is lane i's row on the UTC day that starts at t, or nothing when it had no calls that day.
function rowFor(i: number, t: number, now: number): CacheReportRow | null {
  const lane = LANES[i];
  const n = Math.floor(t / DAY);
  if (lane.tier === 'unknown' && n % 3 !== 0) return null; // a few calls on some days only
  const calls = laneCalls(i, t, now);
  if (calls === 0) return null;
  let predicted: number | null = null;
  let modeled: number | null = null;
  let achieved: number | null = null;
  if (lane.read !== null) {
    predicted = lane.read === 0 ? 0 : clamp(lane.read + 0.03 * Math.sin(n * 0.9 + i));
    modeled = lane.read === 0 ? 0 : clamp(predicted - 0.015 + 0.02 * Math.cos(n * 1.3 + i));
    achieved = lane.read === 0 ? 0 : clamp(modeled - 0.01 + 0.025 * Math.sin(n * 2.1 + i * 3));
    if (lane.operation === 'support.classify' && t === BELOW_DAY) achieved = clamp(predicted - 0.15);
  }
  const computed = t + 5 * 60_000; // written just after the day starts
  return {
    operation: lane.operation, variant: lane.variant, vendor: lane.vendor, vendor_model: lane.vendor_model, calls,
    predicted_read: predicted, predicted_write: predicted === null ? null : clamp(predicted * 0.08),
    modeled_read: modeled, achieved_read: achieved, achieved_write: achieved === null ? null : clamp(achieved * 0.07),
    tier: lane.tier, error_30d: lane.read === null ? null : lane.read === 0 ? 0 : clamp(0.012 + 0.006 * i), plan_id: lane.plan, calibration_id: lane.calibration,
    computed_at: lane.read === null || computed > now ? null : iso(computed),
  };
}

// sum folds one lane's day rows into the window's row: calls added, shares weighted by calls.
function sum(rows: CacheReportRow[]): CacheReportRow {
  const total = rows.reduce((s, r) => s + r.calls, 0);
  const mean = (f: (r: CacheReportRow) => number | null) => {
    const known = rows.filter((r) => f(r) !== null);
    const calls = known.reduce((s, r) => s + r.calls, 0);
    return calls ? clamp(known.reduce((s, r) => s + f(r)! * r.calls, 0) / calls) : null;
  };
  const computed = rows.map((r) => r.computed_at).filter((c): c is string => c !== null).sort();
  return {
    ...rows[rows.length - 1], calls: total,
    predicted_read: mean((r) => r.predicted_read), predicted_write: mean((r) => r.predicted_write), modeled_read: mean((r) => r.modeled_read),
    achieved_read: mean((r) => r.achieved_read), achieved_write: mean((r) => r.achieved_write),
    computed_at: computed.length ? computed[computed.length - 1] : null,
  };
}

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

// report answers GET /admin/v1/cache/report: each lane summed over the UTC days the window touches. The
// demo counts in whole hours, as the response cache's does.
function report(req: ApiRequest) {
  const q = req.query;
  const now = Math.floor(Date.now() / HOUR) * HOUR;
  const since = Date.parse(q.get('since') ?? '');
  const until = q.get('until') ? Date.parse(q.get('until')!) : now;
  if (Number.isNaN(since) || Number.isNaN(until)) return invalid('the demo needs since, and until when it is set');
  const op = q.get('operation');
  const rows: CacheReportRow[] = [];
  LANES.forEach((lane, i) => {
    if (op && lane.operation !== op) return;
    const days: CacheReportRow[] = [];
    for (let t = Math.floor(since / DAY) * DAY; t < Math.min(until, now); t += DAY) {
      const r = rowFor(i, t, now);
      if (r) days.push(r);
    }
    if (days.length) rows.push(sum(days));
  });
  return { body: { rows } satisfies CacheReport };
}

// The planner tries a split only when it chose an affinity, so support.reply's table has none.
const LEVERS_REPLY: CachePlanRecord['levers'] = [
  { lever: 'ttl', value: 'long', read_share: 0.88, usd_day: 41.2 },
  { lever: 'breakpoints', value: 'system', read_share: 0.86, usd_day: 42.85 },
  { lever: 'affinity', value: 'none', read_share: 0.86, usd_day: 42.85 },
];

const LEVERS_PLAN: CachePlanRecord['levers'] = [
  { lever: 'ttl', value: 'short', read_share: 0.61, usd_day: 18.9 },
  { lever: 'breakpoints', value: 'tools,system', read_share: 0.64, usd_day: 18.3 },
  { lever: 'affinity', value: 'signature', read_share: 0.7, usd_day: 16.95 },
  { lever: 'affinity_split', value: '2', read_share: 0.69, usd_day: 17.1 },
  { lever: 'warm_first', value: 'on', read_share: 0.7, usd_day: 16.95 },
];

const at = (days: number, hours = 3) => iso(TODAY - days * DAY + hours * HOUR);

// PLANS is every plan, newest first; the active ones are in force.
const PLANS = [
  {
    id: 14, project: 'demo', operation: 'agents.plan', variant: 'default',
    plan: { breakpoints: ['tools', 'system'], affinity: 'signature', affinity_split: 2, warm_first: true },
    expected_read_share: 0.7, saving_usd_day: 1.95, levers: LEVERS_PLAN, reason: 'affinity by signature reads 6 points more',
    active: true, created_at: at(2),
  },
  {
    id: 12, project: 'demo', operation: 'support.reply', variant: 'a',
    plan: { ttl: 'long', breakpoints: ['system'], affinity: 'none', affinity_split: 1 },
    expected_read_share: 0.88, saving_usd_day: 6.4, levers: LEVERS_REPLY, reason: 'the long ttl outlives the gaps between calls',
    active: true, created_at: at(4),
  },
  {
    id: 9, project: 'demo', operation: 'support.reply', variant: 'a',
    plan: { breakpoints: ['system', 'message:-1'], affinity: 'tenant', affinity_split: 4 },
    expected_read_share: 0.84, saving_usd_day: 3.1, levers: [], reason: 'affinity by tenant spreads the load',
    active: false, created_at: at(13), ended_at: at(4), end_reason: 'reverted',
  },
  {
    id: 6, project: 'demo', operation: 'agents.plan', variant: 'default', plan: { breakpoints: ['system'], affinity: 'none', affinity_split: 1 },
    expected_read_share: 0.62, saving_usd_day: 0.8, levers: [], reason: 'a breakpoint after the system prompt',
    active: false, created_at: at(20), ended_at: at(2), end_reason: 'replaced',
  },
  {
    id: 4, project: 'demo', operation: 'support.reply', variant: 'a', plan: { breakpoints: ['system'], affinity: 'none', affinity_split: 1 },
    expected_read_share: 0.8, saving_usd_day: 2.2, levers: [], reason: 'a breakpoint after the system prompt',
    active: false, created_at: at(25), ended_at: at(13), end_reason: 'replaced',
  },
] satisfies CachePlanRecord[];

const fit = (id: number, vendor: string, vendor_model: string, replicas: number, stickiness: number, error: number, calls: number) => ({
  id, project: 'demo', vendor, vendor_model, replicas, stickiness, error, calls,
  window_start: iso(TODAY - 7 * DAY), window_end: iso(TODAY), computed_at: iso(TODAY + 40 * 60_000),
});

const CALIBRATIONS: CacheCalibrationList = {
  calibrations: [fit(3, 'fake-a', 'a-large', 4, 0.92, 0.018, 41_280), fit(4, 'fake-b', 'b-small', 2, 0.81, 0.034, 9_610)],
};

const ALERTS = [
  {
    id: 31, project: 'demo', type: 'cache.below_prediction', operation: 'support.classify', variant: 'default', vendor: 'fake-b',
    day: iso(BELOW_DAY),
    body: { vendor: 'fake-b', predicted_read: 0.24, achieved_read: 0.09 }, created_at: iso(TODAY + 10 * 60_000),
    delivered: { ops: { state: 'sent', at: iso(TODAY + 11 * 60_000) } },
  },
  {
    id: 22, project: 'demo', type: 'cache.plan_reverted', operation: 'support.reply', variant: 'a', vendor: '', day: iso(TODAY - 4 * DAY),
    body: { plan_id: 9, expected_read: 0.84, achieved_read: 0.71 }, created_at: at(4),
    delivered: { ops: { state: 'failed', error: 'the channel answered 503', at: at(4) } },
  },
] satisfies CacheAlert[];

const CAUSES: CacheMissCause[] = ['first_call', 'expired', 'in_flight', 'other_vendor', 'other_replica', 'prefix_changed', 'below_minimum'];

// explain is a call's invented cache outcome, picked from its id so the same call always gets the same one,
// on vendor, the vendor of the call's last attempt.
function explain(id: string, vendor: string): CacheExplanation {
  let h = 0;
  for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  if (h % 6 === 0) return { call_id: id, response_cache: { status: 'off' } }; // no fingerprint was recorded
  const cause = CAUSES[h % CAUSES.length];
  const modeled = 1024 + (h % 7) * 128;
  return {
    call_id: id,
    response_cache: { status: 'off' },
    prompt_cache: {
      vendor, read_tokens: 0, modeled_tokens: cause === 'first_call' || cause === 'below_minimum' ? 0 : modeled,
      ...(cause !== 'first_call' && { previous_call_id: `0194a3c0-5e1d-7a00-8000-${(h % 0xffffff).toString(16).padStart(12, '0')}` }),
      shared_tokens: cause === 'first_call' ? 0 : modeled + (h % 5) * 64,
      first_difference: cause === 'prefix_changed' ? 2400 + (h % 900) : -1,
      cause,
    },
  };
}

const only = <T extends { operation: string }>(items: T[], op: string | null) => (op ? items.filter((x) => x.operation === op) : items);

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/cache/report', reply: report },
  {
    method: 'GET',
    path: '/admin/v1/cache/plans',
    reply: (req) => ({ body: { plans: only(PLANS, req.query.get('operation')).filter((p) => p.active) } satisfies CachePlanList }),
  },
  {
    method: 'GET',
    path: '/admin/v1/cache/plans/history',
    reply: (req) => {
      const op = req.query.get('operation');
      if (!op) return invalid('operation is required');
      const variant = req.query.get('variant');
      return { body: { plans: only(PLANS, op).filter((p) => !variant || p.variant === variant) } satisfies CachePlanList };
    },
  },
  { method: 'GET', path: '/admin/v1/cache/calibrations', reply: () => ({ body: CALIBRATIONS }) },
  {
    method: 'GET',
    path: '/admin/v1/cache/alerts',
    reply: (req) => {
      const since = Date.parse(req.query.get('since') ?? '');
      const alerts = only(ALERTS, req.query.get('operation')).filter((a) => Number.isNaN(since) || Date.parse(a.created_at) >= since);
      return { body: { alerts } satisfies CacheAlertList };
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/calls\/([^/]+)\/cache$/,
    reply: (_req, m) => {
      const id = decodeURIComponent(m![1]).toLowerCase();
      const vendor = callVendor(id);
      return vendor ? { body: explain(id, vendor) } : { status: 404, body: { error: { code: 'not_found', message: 'no call with this id' } } };
    },
  },
];
