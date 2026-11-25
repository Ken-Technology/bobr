// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented spend for `pnpm demo`. Every row comes from five operations, so the six dimensions add up
// to the same totals. Each operation serves one tenant or none; support.reply runs a variant b on a
// third of its spend. The numbers are deterministic: the same day gives the same rows.
import type { SpendRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';

const OPS = [
  { operation: 'support.reply', group: 'support', model: 'large-1', vendor: 'fake-a', tenant: 't-acme', b: 1 / 3, base: 310 },
  { operation: 'support.classify', group: 'support', model: 'small-1', vendor: 'fake-b', tenant: 't-globex', b: 0, base: 64 },
  { operation: 'search.embed', group: 'search', model: 'embed-1', vendor: 'fake-c', tenant: '', b: 0, base: 41 },
  { operation: 'search.rerank', group: 'search', model: 'small-2', vendor: 'fake-b', tenant: 't-acme', b: 0, base: 92 },
  { operation: 'agents.plan', group: 'agents', model: 'large-1', vendor: 'fake-c', tenant: 't-globex', b: 0, base: 175 },
];
type Dim = 'group' | 'operation' | 'model' | 'vendor' | 'tenant' | 'variant';
const DIMS: Dim[] = ['group', 'operation', 'model', 'vendor', 'tenant', 'variant'];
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

const SUMS = ['calls', 'cost_usd', 'wasted_cost_usd', 'unpriced_calls', 'input_tokens', 'cache_read_tokens', 'cache_write_tokens',
  'cache_write_long_tokens', 'reasoning_tokens', 'output_tokens', 'errors'] as const;

function add(a: SpendRow, b: Omit<SpendRow, 'key'>): void {
  for (const k of SUMS) a[k] += b[k];
}

// parts are an operation's row split by key: by variant, an operation with a b arm gives that share of
// its row to b (whole counts rounded) and the rest to default, so the two add up to the row.
function parts(op: (typeof OPS)[number], r: Omit<SpendRow, 'key'>, by: Dim): [string, Omit<SpendRow, 'key'>][] {
  if (by !== 'variant') return [[op[by], r]];
  if (!op.b) return [['default', r]];
  const b = { ...r };
  const rest = { ...r };
  for (const k of SUMS) {
    b[k] = k.endsWith('_usd') ? r[k] * op.b : Math.round(r[k] * op.b);
    rest[k] = r[k] - b[k];
  }
  return [['default', rest], ['b', b]];
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/spend',
    reply: (req) => {
      const q = req.query;
      const by = (q.get('by') ?? 'group') as Dim;
      if (!DIMS.includes(by)) return invalid('the demo answers by group, operation, model, vendor, tenant or variant');
      const since = Date.parse(q.get('since') ?? '');
      const until = Date.parse(q.get('until') ?? '');
      if (Number.isNaN(since) || Number.isNaN(until)) return invalid('the demo needs since and until');
      const now = Date.now();
      const rows: SpendRow[] = [];
      for (let t = Math.floor(since / DAY) * DAY; t < Math.min(until, now); t += DAY) {
        const day = new Map<string, SpendRow>();
        OPS.forEach((op, i) => {
          if ((q.get('group') && q.get('group') !== op.group) || (q.get('operation') && q.get('operation') !== op.operation)) return;
          for (const [key, r] of parts(op, rowFor(i, t, now), by)) {
            const sum = day.get(key);
            if (sum) add(sum, r);
            else day.set(key, { key, ...r });
          }
        });
        rows.push(...[...day.values()].sort((a, b) => (a.key < b.key ? -1 : 1)));
      }
      return { body: { rows } };
    },
  },
];
