// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented response cache numbers for `pnpm demo`. Each operation's calls of a UTC day come from its
// day number, so the same day gives the same numbers on every load, and a window is the sum of its
// days. The demo counts in whole hours, so every load in the same hour gives the same numbers. A purge
// empties an operation's entries until the page reloads. GET /admin/v1/resolve is not here: the
// tenants folder's fixtures answer it, and its answers carry no cache scope. The prompt cache's
// fixtures take their calls from vendorCalls, so both screens count the same calls.
import type { FixtureRoute } from '../../fixtures/transport';
import type { CacheOperationStats, CachePurgeRequest, CachePurgeResult, CacheStats } from './types';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

// LEDGER_DAYS is how far back the demo's calls go.
const LEDGER_DAYS = 90;

// hour is t back to the start of its hour.
const hour = (t: number) => Math.floor(t / HOUR) * HOUR;

// Op is an operation's calls on a full weekday, its share of each status, its bypass reasons' shares,
// what one hit saves, and the entries it holds with their average size.
interface Op {
  operation: string;
  base: number;
  hit: number;
  bypass: number;
  refresh: number;
  partial: number;
  reasons: Record<string, number>;
  usd: number;
  ms: number;
  entries: number;
  size: number;
}

const OPS: Op[] = [
  { operation: 'help.faq', base: 1400, hit: 0.71, bypass: 0.03, refresh: 0.02, partial: 0, reasons: { no_tenant: 1 }, usd: 0.0062, ms: 1800, entries: 2140, size: 2600 },
  { operation: 'support.classify', base: 3100, hit: 0.48, bypass: 0.07, refresh: 0.01, partial: 0, reasons: { sampling: 0.8, sensitive: 0.2 }, usd: 0.0009, ms: 420, entries: 5210, size: 900 },
  { operation: 'support.reply', base: 2600, hit: 0.09, bypass: 0.18, refresh: 0.02, partial: 0, reasons: { tools: 0.6, sensitive: 0.4 }, usd: 0.021, ms: 3100, entries: 3900, size: 5200 },
  { operation: 'search.rerank', base: 1900, hit: 0.27, bypass: 0.04, refresh: 0, partial: 0.03, reasons: { sampling: 1 }, usd: 0.0014, ms: 650, entries: 4100, size: 1800 },
  { operation: 'agents.plan', base: 380, hit: 0, bypass: 1, refresh: 0, partial: 0, reasons: { tools: 1 }, usd: 0, ms: 0, entries: 0, size: 0 },
];

// purged holds the operations a purge emptied; changeId is the last purge's change row.
const purged = new Set<string>();
let changeId = 4100;

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

// held is what an operation stores now: the window does not change it.
function held(op: Op): { entries: number; bytes: number } {
  const entries = purged.has(op.operation) ? 0 : op.entries;
  return { entries, bytes: entries * op.size };
}

// piece is one operation's calls in the part of the UTC day starting at t that runs from start to end.
function piece(op: Op, i: number, t: number, start: number, end: number): CacheOperationStats {
  const n = Math.floor(t / DAY);
  const weekday = new Date(t).getUTCDay();
  const full = op.base * (weekday === 0 || weekday === 6 ? 0.55 : 1) * (1 + 0.12 * Math.sin(n * 1.3 + i));
  const calls = Math.round((full * (end - start)) / DAY);
  const hitShare = Math.min(0.95, op.hit * (1 + 0.15 * Math.sin(n * 0.7 + i * 2)));
  const hit = Math.round(calls * hitShare);
  const bypass = Math.min(calls - hit, Math.round(calls * op.bypass));
  const refresh = Math.min(calls - hit - bypass, Math.round(calls * op.refresh));
  const partial = Math.min(calls - hit - bypass - refresh, Math.round(calls * op.partial));
  const miss = calls - hit - bypass - refresh - partial;
  const reasons = Object.entries(op.reasons);
  const bypass_reasons: Record<string, number> = {};
  let left = bypass;
  reasons.forEach(([reason, share], k) => {
    const c = k === reasons.length - 1 ? left : Math.min(left, Math.round(bypass * share));
    left -= c;
    if (c > 0) bypass_reasons[reason] = c;
  });
  return {
    operation: op.operation,
    calls,
    statuses: { hit, miss, bypass, refresh, partial },
    hit_rate: hit + miss + refresh > 0 ? hit / (hit + miss + refresh) : 0,
    bypass_reasons,
    saved_usd: hit * op.usd,
    saved_ms: hit * op.ms,
    entries: 0,
    bytes: 0,
  };
}

// vendorCalls is an operation's calls in the UTC day that starts at t, up to end at the latest, that
// the response cache did not answer: a hit never reaches a vendor, every other call does. Nothing for an
// operation that is not here.
export function vendorCalls(operation: string, t: number, end: number): number | undefined {
  const i = OPS.findIndex((op) => op.operation === operation);
  if (i < 0) return undefined;
  const p = piece(OPS[i], i, t, t, Math.max(t, Math.min(t + DAY, hour(end))));
  return p.calls - (p.statuses.hit ?? 0);
}

function add(a: CacheOperationStats, b: CacheOperationStats): void {
  a.calls += b.calls;
  for (const [k, v] of Object.entries(b.statuses)) a.statuses[k] = (a.statuses[k] ?? 0) + v;
  for (const [k, v] of Object.entries(b.bypass_reasons)) a.bypass_reasons[k] = (a.bypass_reasons[k] ?? 0) + v;
  a.saved_usd += b.saved_usd;
  a.saved_ms += b.saved_ms;
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/cache/stats',
    reply: (req) => {
      const q = req.query;
      // The demo's ledger begins 90 UTC days back: all time, which asks from 1970, is those days.
      const began = (Math.floor(Date.now() / DAY) - LEDGER_DAYS) * DAY;
      const since = Math.max(hour(Date.parse(q.get('since') ?? '')), began);
      const until = hour(Math.min(Date.parse(q.get('until') ?? ''), Date.now()));
      if (Number.isNaN(since) || Number.isNaN(until)) return invalid('the demo needs since and until');
      const only = q.get('operation');
      const operations = OPS.flatMap((op, i) => {
        if (only && only !== op.operation) return [];
        const sum: CacheOperationStats = {
          operation: op.operation, calls: 0, statuses: {}, hit_rate: 0, bypass_reasons: {}, saved_usd: 0, saved_ms: 0, ...held(op),
        };
        for (let t = Math.floor(since / DAY) * DAY; t < until; t += DAY) {
          add(sum, piece(op, i, t, Math.max(t, since), Math.min(t + DAY, until)));
        }
        const s = sum.statuses;
        const counted = (s.hit ?? 0) + (s.miss ?? 0) + (s.refresh ?? 0);
        sum.hit_rate = counted > 0 ? (s.hit ?? 0) / counted : 0;
        return [sum];
      });
      return { body: { since: q.get('since')!, until: q.get('until')!, operations } satisfies CacheStats };
    },
  },
  {
    method: 'POST',
    path: '/admin/v1/cache/purge',
    reply: (req) => {
      const body = JSON.parse(req.body ?? '{}') as CachePurgeRequest;
      if ([body.operation !== undefined, body.tenant !== undefined, body.all === true].filter(Boolean).length !== 1) {
        return invalid('name exactly one of operation, tenant or all');
      }
      const hit = OPS.filter((op) => body.all || op.operation === body.operation);
      // A tenant's entries are spread over every operation: the demo counts an eighth of them.
      const deleted = body.tenant !== undefined
        ? Math.round(OPS.reduce((n, op) => n + held(op).entries, 0) / 8)
        : hit.reduce((n, op) => n + held(op).entries, 0);
      const dry = req.query.get('dry_run') === 'true';
      if (!dry && body.tenant === undefined) for (const op of hit) purged.add(op.operation);
      return { body: { deleted, change_id: dry ? 0 : ++changeId } satisfies CachePurgeResult };
    },
  },
];
