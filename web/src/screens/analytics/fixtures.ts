// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented analytics for `pnpm demo`: POST /admin/v1/query over the five operations of the spend
// fixtures and twelve small ones under one group, so a breakdown by operation has an Others row. Each
// operation's numbers come from the hour and the operation alone, and a day or a week is the sum of
// its hours, so every range and every dimension add up to the same totals.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';

type QuerySpec = components['schemas']['QuerySpec'];
type QueryResult = components['schemas']['QueryResult'];
type QueryRow = components['schemas']['QueryRow'];

interface Op { operation: string; group: string; model: string; vendor: string; base: number }

const SMALL = ['lookup', 'translate', 'summarize', 'extract', 'tag', 'detect-lang', 'spellcheck', 'title', 'redact', 'score',
  'route', 'format'];
const MODELS = ['small-1', 'small-2', 'embed-1'];
const VENDORS = ['fake-a', 'fake-b', 'fake-c'];

// base is dollars a day on a weekday.
const OPS: Op[] = [
  { operation: 'support.reply', group: 'support', model: 'large-1', vendor: 'fake-a', base: 310 },
  { operation: 'support.classify', group: 'support', model: 'small-1', vendor: 'fake-b', base: 64 },
  { operation: 'search.embed', group: 'search', model: 'embed-1', vendor: 'fake-c', base: 41 },
  { operation: 'search.rerank', group: 'search', model: 'small-2', vendor: 'fake-b', base: 92 },
  { operation: 'agents.plan', group: 'agents', model: 'large-1', vendor: 'fake-c', base: 175 },
  ...SMALL.map((name, i) => ({
    operation: `tools.${name}`,
    group: 'tools',
    model: MODELS[i % 3],
    vendor: VENDORS[(i + 1) % 3],
    base: 1.5 + ((i * 7) % 12) * 0.5,
  })),
];
const ERROR_RATE: Record<string, number> = { 'fake-a': 0.004, 'fake-b': 0.018, 'fake-c': 0.008 };
const MEASURES: Record<string, 'usd' | 'count'> = { cost_usd: 'usd', calls: 'count', errors: 'count', attempts: 'count' };
const BYS = ['operation', 'group', 'model', 'vendor'] as const;
type By = (typeof BYS)[number];
const HOUR = 3_600_000;
const DAY = 24 * HOUR;

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

function iso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// hourOf is one operation's numbers in the UTC hour that starts at t.
function hourOf(op: Op, index: number, t: number): Record<string, number> {
  const n = Math.floor(t / HOUR);
  const d = new Date(t);
  const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
  const shape = 1 + 0.6 * Math.sin((2 * Math.PI * (d.getUTCHours() - 9)) / 24);
  const cost = (op.base / 24) * shape * (weekend ? 0.62 : 1) * (1 + 0.1 * Math.sin(n * 1.3 + index));
  const calls = Math.round(cost * 12);
  const spike = op.vendor === 'fake-b' && n % 17 === 0 ? 6 : 1;
  const errors = Math.round(calls * ERROR_RATE[op.vendor] * spike * (1 + 0.5 * Math.sin(n * 0.7 + index)));
  return { cost_usd: Math.round(cost * 1e6) / 1e6, calls, errors, attempts: calls + errors };
}

// bucketOf is the start of t's bucket: its hour, its day, or its week from Monday.
function bucketOf(t: number, interval: string): number {
  if (interval === 'hour') return Math.floor(t / HOUR) * HOUR;
  const day = Math.floor(t / DAY) * DAY;
  return interval === 'day' ? day : day - ((new Date(day).getUTCDay() + 6) % 7) * DAY;
}

function add(into: number[], from: number[]): void {
  from.forEach((v, i) => (into[i] += v));
}

export function answer(spec: QuerySpec, now: number): { status?: number; body: unknown } {
  const measures = spec.measures?.length ? spec.measures : ['calls'];
  for (const m of measures) if (!(m in MEASURES)) return invalid(`measure ${m} is not built yet`);
  const by = (spec.by ?? []) as By[];
  if (by.length > 1) return invalid('the demo answers one by');
  if (by.some((b) => !BYS.includes(b))) return invalid('the demo answers by operation, group, model or vendor');
  const interval = spec.interval;
  const limit = spec.limit || 10;
  if (limit < 0 || limit > 50) return invalid('limit is at most 50');
  const until = spec.until ? Date.parse(spec.until) : Math.floor(now / HOUR) * HOUR + HOUR;
  const since = spec.since ? Date.parse(spec.since) : until - DAY;
  if (Number.isNaN(since) || Number.isNaN(until)) return invalid('since and until are RFC 3339 times');

  // Sum every hour of the window that has started, by key and bucket.
  const cells = new Map<string, Map<number, number[]>>(); // key, then bucket start, then one value per measure
  const total = new Array<number>(measures.length).fill(0);
  const byKey = new Map<string, number[]>();
  for (let t = Math.ceil(since / HOUR) * HOUR; t < Math.min(until, now); t += HOUR) {
    OPS.forEach((op, i) => {
      const h = hourOf(op, i, t);
      if (!h.calls) return;
      const values = measures.map((m) => h[m]);
      const key = by.length ? op[by[0]] : '';
      const b = interval ? bucketOf(t, interval) : 0;
      let row = cells.get(key);
      if (!row) cells.set(key, (row = new Map()));
      const cell = row.get(b);
      if (cell) add(cell, values);
      else row.set(b, [...values]);
      const k = byKey.get(key);
      if (k) add(k, values);
      else byKey.set(key, [...values]);
      add(total, values);
    });
  }

  // The top keys by the first measure, highest first; the rest fold into _other.
  const ranked = [...byKey.entries()].sort((a, b) => b[1][0] - a[1][0] || (a[0] < b[0] ? -1 : 1)).map(([k]) => k);
  const keep = by.length ? ranked.slice(0, limit) : ranked;
  const folded = by.length ? ranked.slice(limit) : [];
  const groups: [string, string[]][] = keep.map((k) => [k, [k]]);
  if (folded.length) groups.push(['_other', folded]);

  const rows: QueryRow[] = [];
  for (const [name, keys] of groups) {
    const merged = new Map<number, number[]>();
    for (const k of keys) {
      for (const [b, values] of cells.get(k) ?? []) {
        const m = merged.get(b);
        if (m) add(m, values);
        else merged.set(b, [...values]);
      }
    }
    for (const [b, values] of [...merged.entries()].sort((x, y) => x[0] - y[0])) {
      rows.push({ keys: [...(by.length ? [name] : []), ...(interval ? [iso(b)] : [])], values: values.map(round) });
    }
  }

  const result: QueryResult = {
    columns: [
      ...by.map((b) => ({ name: b, kind: 'key' as const })),
      ...(interval ? [{ name: interval, kind: 'time' as const }] : []),
      ...measures.map((m) => ({ name: m, kind: 'measure' as const, unit: MEASURES[m], additive: true })),
    ],
    rows,
    totals: { keys: [], values: total.map(round) },
    filters: [],
    source: 'raw',
    approximate: false,
  };
  return { body: result };
}

function round(v: number): number {
  return Math.round(v * 1e6) / 1e6;
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'POST',
    path: '/admin/v1/query',
    reply: (req) => {
      let spec: QuerySpec;
      try {
        spec = JSON.parse(req.body ?? '{}') as QuerySpec;
      } catch {
        return invalid('the body is not JSON');
      }
      return answer(spec, Date.now());
    },
  },
];
