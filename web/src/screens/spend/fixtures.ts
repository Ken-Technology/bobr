// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented spend for `pnpm demo`. Every row comes from five operations, so the four dimensions add up
// to the same totals. The numbers are deterministic: the same day gives the same rows.
import type { SpendRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';

const OPS = [
  { operation: 'support.reply', group: 'support', model: 'large-1', vendor: 'fake-a', base: 310 },
  { operation: 'support.classify', group: 'support', model: 'small-1', vendor: 'fake-b', base: 64 },
  { operation: 'search.embed', group: 'search', model: 'embed-1', vendor: 'fake-c', base: 41 },
  { operation: 'search.rerank', group: 'search', model: 'small-2', vendor: 'fake-b', base: 92 },
  { operation: 'agents.plan', group: 'agents', model: 'large-1', vendor: 'fake-c', base: 175 },
];
type Dim = 'group' | 'operation' | 'model' | 'vendor';
const DIMS: Dim[] = ['group', 'operation', 'model', 'vendor'];
const DAY = 86_400_000;

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

// rowFor is one operation's row on the UTC day that starts at t; today's counts the part of the day gone.
function rowFor(index: number, t: number, now: number): Omit<SpendRow, 'key'> {
  const n = Math.floor(t / DAY);
  const weekday = new Date(t).getUTCDay();
  const gone = Math.min(1, (now - t) / DAY);
  const cost = OPS[index].base * (weekday === 0 || weekday === 6 ? 0.62 : 1) * (1 + 0.08 * Math.sin(n * 1.7 + index)) * gone;
  const failing = n % 9 === 0;
  return {
    day: new Date(t).toISOString().slice(0, 10),
    calls: Math.round(cost * 12),
    cost_usd: cost,
    wasted_cost_usd: failing ? cost * 0.03 : 0,
    unpriced_calls: OPS[index].operation === 'search.embed' && n % 13 === 0 ? 3 : 0,
    input_tokens: Math.round(cost * 4000),
    cache_read_tokens: Math.round(cost * 1500),
    cache_write_tokens: Math.round(cost * 200),
    cache_write_long_tokens: Math.round(cost * 20),
    reasoning_tokens: Math.round(cost * 300),
    output_tokens: Math.round(cost * 600),
    errors: failing ? 2 : 0,
  };
}

function add(a: SpendRow, b: Omit<SpendRow, 'key'>): void {
  a.calls += b.calls;
  a.cost_usd += b.cost_usd;
  a.wasted_cost_usd += b.wasted_cost_usd;
  a.unpriced_calls += b.unpriced_calls;
  a.input_tokens += b.input_tokens;
  a.cache_read_tokens += b.cache_read_tokens;
  a.cache_write_tokens += b.cache_write_tokens;
  a.cache_write_long_tokens += b.cache_write_long_tokens;
  a.reasoning_tokens += b.reasoning_tokens;
  a.output_tokens += b.output_tokens;
  a.errors += b.errors;
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/spend',
    reply: (req) => {
      const q = req.query;
      const by = (q.get('by') ?? 'group') as Dim;
      if (!DIMS.includes(by)) return invalid('the demo answers by group, operation, model or vendor');
      const since = Date.parse(q.get('since') ?? '');
      const until = Date.parse(q.get('until') ?? '');
      if (Number.isNaN(since) || Number.isNaN(until)) return invalid('the demo needs since and until');
      const now = Date.now();
      const rows: SpendRow[] = [];
      for (let t = Math.floor(since / DAY) * DAY; t < Math.min(until, now); t += DAY) {
        const day = new Map<string, SpendRow>();
        OPS.forEach((op, i) => {
          if ((q.get('group') && q.get('group') !== op.group) || (q.get('operation') && q.get('operation') !== op.operation)) return;
          const r = rowFor(i, t, now);
          const key = op[by];
          const sum = day.get(key);
          if (sum) add(sum, r);
          else day.set(key, { key, ...r });
        });
        rows.push(...[...day.values()].sort((a, b) => (a.key < b.key ? -1 : 1)));
      }
      return { body: { rows } };
    },
  },
];
