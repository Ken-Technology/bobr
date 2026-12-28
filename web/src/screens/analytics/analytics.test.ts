// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  buckets,
  changeText,
  drillHref,
  drillQuery,
  type Filter,
  fixView,
  formatValue,
  fromSaved,
  isPreset,
  lastOpen,
  linesFrom,
  measureAt,
  measureLabel,
  openSaved,
  type QueryResult,
  type QueryRow,
  type QuerySpec,
  type SavedView,
  savedNamed,
  saveQuery,
  seriesFrom,
  specs,
  tableFrom,
  termOf,
  titleFor,
  titleOf,
  totalOf,
  type View,
  viewFrom,
  viewQuery,
  windowFor,
  words,
} from './analytics';
import { answer, viewFixtures } from './fixtures';
import { AGENT_START, TRACES } from '../traces/fixtures_list';
import { TRACE_BYS, TRACE_MEASURES } from '../traces/list';

function result(rows: QueryRow[], total?: number): QueryResult {
  return {
    columns: [],
    rows,
    totals: { keys: [], values: total === undefined ? [] : [total] },
    filters: [],
    source: 'raw',
    approximate: false,
  };
}

const NOW = new Date('2026-11-24T10:20:00Z');

describe('the view in the address', () => {
  it('falls back to cost by operation over 24 hours, and writes only what differs', () => {
    expect(viewFrom(new URLSearchParams(''))).toEqual({ measure: 'cost_usd', by: 'operation', range: '24h' });
    expect(viewFrom(new URLSearchParams('measure=latency&by=nope&range=1y'))).toEqual({ measure: 'cost_usd', by: 'operation', range: '24h' });
    expect(viewFrom(new URLSearchParams('measure=errors&by=vendor&range=7d'))).toEqual({ measure: 'errors', by: 'vendor', range: '7d' });

    expect(viewQuery({ measure: 'cost_usd', by: 'operation', range: '24h' })).toBe('');
    expect(viewQuery({ measure: 'errors', by: 'vendor', range: '7d' })).toBe('measure=errors&by=vendor&range=7d');
    expect(viewQuery({ measure: 'cost_usd', by: 'model', range: '30d' })).toBe('by=model&range=30d');
    for (const v of [{ measure: 'calls', by: 'group', range: '30d' }, { measure: 'cost_usd', by: 'vendor', range: '24h' }] as const) {
      expect(viewFrom(new URLSearchParams(viewQuery(v)))).toEqual(v);
    }
  });

  it('titles the page after the measure and the breakdown', () => {
    expect(titleFor({ measure: 'cost_usd', by: 'operation', range: '24h' })).toBe('Cost by operation');
    expect(titleFor({ measure: 'errors', by: 'vendor', range: '24h' })).toBe('Errors by vendor');
    expect(titleFor({ measure: 'calls', by: 'model', range: '7d' })).toBe('Calls by model');
  });
});

describe('the queries of a view', () => {
  it('round the window up to the next bucket start and ask for the top 8', () => {
    expect(windowFor({ measure: 'cost_usd', by: 'operation', range: '24h' }, NOW))
      .toEqual({ since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' });
    expect(windowFor({ measure: 'cost_usd', by: 'operation', range: '7d' }, NOW))
      .toEqual({ since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z' });
    expect(windowFor({ measure: 'cost_usd', by: 'operation', range: '30d' }, NOW))
      .toEqual({ since: '2026-10-26T00:00:00Z', until: '2026-11-25T00:00:00Z' });
    // On a bucket's first instant, the window still holds that bucket.
    expect(windowFor({ measure: 'calls', by: 'group', range: '24h' }, new Date('2026-11-24T10:00:00Z')).until).toBe('2026-11-24T11:00:00Z');

    const { series, table } = specs({ measure: 'errors', by: 'vendor', range: '24h' }, NOW);
    const both = { measures: ['errors'], by: ['vendor'], since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', limit: 8 };
    expect(table).toEqual(both);
    expect(series).toEqual({ ...both, interval: 'hour' });
    expect(specs({ measure: 'calls', by: 'model', range: '30d' }, NOW).series.interval).toBe('day');
  });

  it('end a window that is not a whole number of buckets at now', () => {
    const at = (range: string) => windowFor({ measure: 'calls', by: 'vendor', range }, NOW);
    expect(at('30m')).toEqual({ since: '2026-11-24T09:50:00Z', until: '2026-11-24T10:20:00Z' });
    expect(at('90m')).toEqual({ since: '2026-11-24T08:50:00Z', until: '2026-11-24T10:20:00Z' });
    expect(at('50h')).toEqual({ since: '2026-11-22T08:20:00Z', until: '2026-11-24T10:20:00Z' });
    // A whole number of buckets still ends at the next bucket start.
    expect(at('2h')).toEqual({ since: '2026-11-24T09:00:00Z', until: '2026-11-24T11:00:00Z' });
    expect(at('3d')).toEqual({ since: '2026-11-22T00:00:00Z', until: '2026-11-25T00:00:00Z' });
  });

  it('list every bucket start in the window, the end left out', () => {
    expect(buckets('2026-11-23T22:00:00Z', '2026-11-24T02:00:00Z', 'hour'))
      .toEqual(['2026-11-23T22:00:00Z', '2026-11-23T23:00:00Z', '2026-11-24T00:00:00Z', '2026-11-24T01:00:00Z']);
    expect(buckets('2026-11-29T00:00:00Z', '2026-12-02T00:00:00Z', 'day'))
      .toEqual(['2026-11-29T00:00:00Z', '2026-11-30T00:00:00Z', '2026-12-01T00:00:00Z']);
    expect(buckets('2026-11-24T00:00:00Z', '2026-11-24T00:00:00Z', 'hour')).toEqual([]);
  });
});

describe('isPreset', () => {
  it('is a shared view with the name of a built-in one', () => {
    expect(isPreset({ name: 'cost-by-operation', owner: '' })).toBe(true);
    expect(isPreset({ name: 'price-drift-by-model', owner: '' })).toBe(true);
    // The three trace presets (internal/analytics/presets.go) are presets too, so the app offers no delete.
    for (const name of ['cost-per-trace-by-name', 'tool-errors-by-tool', 'slowest-steps-by-name']) expect(isPreset({ name, owner: '' })).toBe(true);
    expect(isPreset({ name: 'cost-by-operation', owner: 'ana@example.com' })).toBe(false); // yours, which you may delete
    expect(isPreset({ name: 'team-weekly', owner: '' })).toBe(false);
  });
});

describe('what the chart and the table draw', () => {
  const bks = buckets('2026-11-24T08:00:00Z', '2026-11-24T12:00:00Z', 'hour');

  it('knows when the last bucket is still open', () => {
    // At 10:20 the 10:00 hour is open and the 09:00 one ended.
    expect(lastOpen(buckets('2026-11-24T08:00:00Z', '2026-11-24T11:00:00Z', 'hour'), '2026-11-24T11:00:00Z', 'hour', NOW)).toBe(true);
    expect(lastOpen(buckets('2026-11-24T08:00:00Z', '2026-11-24T10:00:00Z', 'hour'), '2026-11-24T10:00:00Z', 'hour', NOW)).toBe(false);
    // 7 days of days to tomorrow: today is the open bucket; a fixed range that ended is closed, even cut mid-bucket.
    const { since, until } = windowFor({ measure: 'cost_usd', by: 'model', range: '7d' }, NOW);
    expect(lastOpen(buckets(since, until, 'day'), until, 'day', NOW)).toBe(true);
    expect(lastOpen(buckets('2026-11-20T00:00:00Z', '2026-11-24T06:00:00Z', 'day'), '2026-11-24T06:00:00Z', 'day', NOW)).toBe(false);
    expect(lastOpen([], until, 'day', NOW)).toBe(false);
  });

  it('makes one line per key in the answer order, Others last, 0 where a bucket has no row', () => {
    const res = result([
      { keys: ['support.reply', '2026-11-24T08:00:00Z'], values: [5] },
      { keys: ['support.reply', '2026-11-24T10:00:00.000Z'], values: [7] },
      { keys: ['_other', '2026-11-24T09:00:00Z'], values: [1] },
      { keys: ['agents.plan', '2026-11-24T11:00:00Z'], values: [4] },
      { keys: ['search.embed', '2026-11-24T09:00:00Z'], values: [null] },
      { keys: ['search.embed', '2026-11-24T08:00:00Z'], values: [2] },
    ]);
    expect(seriesFrom(res, bks)).toEqual([
      { key: 'support.reply', values: [5, 0, 7, 0] },
      { key: 'agents.plan', values: [0, 0, 0, 4] },
      { key: 'search.embed', values: [2, 0, 0, 0] },
      { key: '_other', values: [0, 1, 0, 0] },
    ]);
  });

  it('draws at most 8 lines and adds the rest to Others', () => {
    const rows: QueryRow[] = [];
    for (let i = 1; i <= 9; i++) rows.push({ keys: [`k${i}`, '2026-11-24T08:00:00Z'], values: [10 - i] });
    rows.push({ keys: ['_other', '2026-11-24T08:00:00Z'], values: [0.5] });
    const lines = seriesFrom(result(rows), bks);
    expect(lines.map((s) => s.key)).toEqual(['k1', 'k2', 'k3', 'k4', 'k5', 'k6', 'k7', 'k8', '_other']);
    expect(lines[8].values[0]).toBe(1.5); // k9 and _other
  });

  it('gives each row its share, names Others and the empty key, and formats values in their unit', () => {
    const rows = tableFrom(result([
      { keys: ['_other'], values: [10] },
      { keys: ['support.reply'], values: [50] },
      { keys: [''], values: [10] },
      { keys: ['agents.plan'], values: [30] },
    ], 100));
    expect(rows).toEqual([
      { key: 'support.reply', label: 'support.reply', value: 50, share: 0.5 },
      { key: '', label: '(none)', value: 10, share: 0.1 },
      { key: 'agents.plan', label: 'agents.plan', value: 30, share: 0.3 },
      { key: '_other', label: 'Others', value: 10, share: 0.1 },
    ]);
    expect(rows.reduce((s, r) => s + (r.share ?? 0), 0)).toBeCloseTo(1);

    expect(tableFrom(result([{ keys: ['a'], values: [0] }, { keys: ['b'], values: [null] }], 0)).map((r) => r.share)).toEqual([null, null]);
    // With no totals, the total is the sum of the rows.
    expect(tableFrom(result([{ keys: ['a'], values: [3] }, { keys: ['b'], values: [1] }])).map((r) => r.share)).toEqual([0.75, 0.25]);

    expect(formatValue(1234.5, 'usd')).toBe('$1,234.50');
    expect(formatValue(0.0042, 'usd')).toBe('$0.0042');
    expect(formatValue(1204, 'count')).toBe('1,204');
    expect(formatValue(3.6, 'count')).toBe('4');
  });
});

describe('the demo fixture', () => {
  const now = NOW.getTime();

  it('answers the top keys and folds the rest into _other, adding up to the totals', () => {
    const { table, series } = specs({ measure: 'cost_usd', by: 'operation', range: '24h' }, NOW);
    const t = answer(table, now).body as QueryResult;
    expect(t.rows.map((r) => r.keys[0]).slice(0, 2)).toEqual(['agents.plan', 'support.reply']);
    expect(t.rows).toHaveLength(9);
    expect(t.rows[8].keys).toEqual(['_other']);
    const sum = t.rows.reduce((s, r) => s + r.values[0]!, 0);
    expect(sum).toBeCloseTo(t.totals.values[0]!, 4);
    expect(t.columns).toEqual([
      { name: 'operation', kind: 'key' },
      { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true },
    ]);

    const s = answer(series, now).body as QueryResult;
    expect(s.columns.map((c) => c.kind)).toEqual(['key', 'time', 'measure']);
    expect(new Set(s.rows.map((r) => r.keys[0])).size).toBe(9);
    // No row after now: the last bucket is the hour now is in.
    expect(s.rows.every((r) => r.keys[1] < '2026-11-24T11:00:00Z')).toBe(true);
    expect(s.totals.values[0]).toBeCloseTo(t.totals.values[0]!, 4);
  });

  it('refuses a measure the catalog does not have', () => {
    expect(answer({ measures: ['latency'] }, now)).toEqual({
      status: 400,
      body: { error: { code: 'invalid', message: 'unknown measure "latency"' } },
    });
  });
});

const BASE: View = { measure: 'cost_usd', by: 'operation', range: '24h' };

function saved(name: string, query: SavedView['query'], extra: Partial<SavedView> = {}): SavedView {
  return { project: 'demo', name, owner: '', page: 'analytics', query, updated_at: '2026-11-20T10:00:00Z', updated_by: 'bobr', ...extra };
}

describe("the demo's day that still runs", () => {
  // Right after midnight UTC a dashboard's last day drops to nearly nothing. The demo's calls do not: they go on
  // across midnight hour by hour, and the day's bucket holds the calls made since midnight, as a real project's
  // does. The drop is the chart drawing a part of a day beside whole days, which it marks with a dashed step.
  const rows = (spec: QuerySpec, now: string) => (answer(spec, Date.parse(now)).body as QueryResult).rows;
  const week = { measures: ['calls'], since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z', interval: 'day' as const };

  it('holds the calls since midnight and no fewer: half an hour of them at half past', () => {
    const days = rows(week, '2026-11-24T00:30:00Z');
    expect(days.map((r) => r.keys[0]).at(-1)).toBe('2026-11-24T00:00:00Z');
    const [yesterday, today] = days.slice(-2).map((r) => r.values[0] ?? 0);
    // The day before is whole, some thousands of calls; today has the few of its first half hour.
    expect(yesterday).toBeGreaterThan(1000);
    expect(today).toBeGreaterThan(0);
    expect(today).toBeLessThan(yesterday / 24);
    // The same calls by hour: the hour that still runs holds what the day does.
    const hours = rows({ measures: ['calls'], since: '2026-11-23T22:00:00Z', until: '2026-11-24T01:00:00Z', interval: 'hour' }, '2026-11-24T00:30:00Z');
    expect(hours.map((r) => r.keys[0])).toEqual(['2026-11-23T22:00:00Z', '2026-11-23T23:00:00Z', '2026-11-24T00:00:00Z']);
    expect(hours[2].values[0]).toBe(today);
    // No hour is missing or empty around midnight: the last whole hours are like each other.
    const [late, last] = hours.slice(0, 2).map((r) => r.values[0] ?? 0);
    expect(Math.min(late, last)).toBeGreaterThan(Math.max(late, last) / 3);
  });

  it('grows through the day up to a whole day, and has no row before its first call', () => {
    const today = (now: string) => rows(week, now).find((r) => r.keys[0] === '2026-11-24T00:00:00Z')?.values[0] ?? 0;
    const through = ['2026-11-24T00:30:00Z', '2026-11-24T02:00:00Z', '2026-11-24T12:00:00Z', '2026-11-24T23:59:00Z'].map(today);
    expect(through).toEqual([...through].sort((a, b) => a - b));
    expect(new Set(through).size).toBe(4);
    expect(through[3]).toBeGreaterThan(1000);
  });
});

describe('the filter terms', () => {
  const f = (key: string, op: Filter['op'], values: string[], negate?: boolean): Filter => ({ key, op, values, negate });

  it('writes each echoed filter back as a term of the grammar', () => {
    expect(termOf(f('vendor', 'eq', ['fake-a', 'fake-b']))).toBe('vendor:fake-a,fake-b');
    expect(termOf(f('status', 'eq', ['ok'], true))).toBe('-status:ok');
    expect(termOf(f('operation', 'prefix', ['support.']))).toBe('operation:support.*');
    expect(termOf(f('cost', 'gt', ['0.01']))).toBe('cost:>0.01');
    expect(termOf(f('latency', 'lte', ['250']))).toBe('latency:<=250');
    expect(termOf(f('ttft', 'gte', ['10']))).toBe('ttft:>=10');
    expect(termOf(f('tokens', 'lt', ['5000'], true))).toBe('-tokens:<5000');
    expect(termOf(f('tenant', 'eq', ['acme corp']))).toBe('tenant:"acme corp"');
  });

  it('quotes a value the parser would read otherwise, as where.json reads quotes', () => {
    expect(termOf(f('tenant', 'eq', ['a,b']))).toBe('tenant:"a,b"');
    expect(termOf(f('tenant', 'eq', ['say "hi"']))).toBe('tenant:"say \\"hi\\""');
    expect(termOf(f('tenant', 'eq', ['a b\\c']))).toBe('tenant:"a b\\\\c"');
    expect(termOf(f('tenant', 'eq', ['a\\b']))).toBe('tenant:a\\b'); // outside quotes a backslash is a plain character
    expect(termOf(f('tenant', 'eq', ['']))).toBe('tenant:""');
    expect(termOf(f('tenant', 'eq', ['big*']))).toBe('tenant:"big*"'); // not a prefix
    expect(termOf(f('tenant', 'eq', ['>1']))).toBe('tenant:">1"'); // not a comparison
    expect(termOf(f('tenant', 'prefix', ['acme co']))).toBe('tenant:"acme co"*');
    // Every value of a prefix term ends in *, or the parser reads a mix of exact and prefix values.
    expect(termOf(f('operation', 'prefix', ['support.', 'shop.']))).toBe('operation:support.*,shop.*');
  });
});

describe('the title', () => {
  it('builds the title from the pickers, or takes a matching view in words', () => {
    expect(titleOf(BASE, [])).toBe('Cost by operation');
    expect(titleOf({ ...BASE, measure: 'latency_p95_ms', by: 'error_kind' }, [])).toBe('Latency p95 by error kind');
    expect(measureLabel('error_rate')).toBe('Error rate');
    expect(measureLabel('cost_per_call_usd')).toBe('Cost per call');
    expect(measureLabel('ttft_p95_ms')).toBe('TTFT p95');
    expect(words('ttft-by-operation')).toBe('TTFT by operation');
    expect(words('my-ttft_week')).toBe('My TTFT week');
    expect(words('ttftx-by-op')).toBe('Ttftx by op');

    const views = [
      saved('calls-only', { measures: ['cost_usd'], by: ['operation'] }, { page: 'calls' }),
      saved('support_costs-weekly', { measures: ['cost_usd'], by: ['operation'], where: 'operation:support.*', compare: '' }),
      saved('cost-by-operation', { measures: ['cost_usd'], by: ['operation'] }),
      saved('later-match', { measures: ['cost_usd'], by: ['operation'], where: '' }),
    ];
    expect(titleOf(BASE, views)).toBe('Cost by operation');
    expect(titleOf({ ...BASE, where: 'operation:support.*' }, views)).toBe('Support costs weekly');
    // A view of another grain or compare is another query.
    expect(titleOf({ ...BASE, where: 'operation:support.*', compare: 'previous' }, views)).toBe('Cost by operation');
    expect(titleOf({ ...BASE, grain: 'calls' }, views)).toBe('Cost by operation');
    expect(titleOf({ ...BASE, grain: 'calls' }, [saved('per-call', { measures: ['cost_usd'], by: ['operation'], grain: 'calls' })])).toBe('Per call');
  });
});

describe('the drill-through link', () => {
  const W = { since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' };
  const read = (h: string) => {
    expect(h.startsWith('#/calls?')).toBe(true);
    const q = new URLSearchParams(h.slice('#/calls?'.length));
    return { q: q.get('q'), since: q.get('since'), until: q.get('until'), keys: [...q.keys()] };
  };

  it("adds the row's key and the measure's failure term to the page's where", () => {
    const h = drillHref({ where: 'operation:support.*', by: ['vendor'], keys: ['fake-a'], measure: 'errors', ...W });
    expect(read(h)).toEqual({ q: 'operation:support.* vendor:fake-a -status:ok', ...W, keys: ['q', 'since', 'until'] });
    expect(h).toBe('#/calls?q=operation%3Asupport.*%20vendor%3Afake-a%20-status%3Aok&since=2026-11-23T11%3A00%3A00Z&until=2026-11-24T11%3A00%3A00Z');

    expect(read(drillHref({ by: ['vendor'], keys: ['_other'], measure: 'cost_usd', ...W })).q).toBe('');
    expect(read(drillHref({ where: 'op:a', by: ['vendor'], keys: ['_other'], measure: 'wasted_cost_usd', ...W })).q).toBe('op:a -status:ok');
    expect(read(drillHref({ by: ['model'], keys: ['large-1'], measure: 'truncated_share', ...W })).q).toBe('model:large-1 finish_reason:length');
    expect(read(drillHref({ by: ['tenant'], keys: ['acme corp'], measure: 'error_rate', ...W })).q).toBe('tenant:"acme corp" -status:ok');
    expect(read(drillHref({ by: ['operation'], keys: ['x'], measure: 'failed_calls', ...W })).q).toBe('operation:x -status:ok');
    expect(read(drillHref({ by: ['operation', 'vendor'], keys: ['x', 'fake-b'], measure: 'calls', ...W })).q).toBe('operation:x vendor:fake-b');
  });

  it('narrows the window to a chart point, or to a time key', () => {
    const point = read(drillHref({ by: ['vendor'], keys: ['fake-a'], measure: 'calls', ...W, bucket: { start: '2026-11-24T09:00:00Z', interval: 'hour' } }));
    expect(point).toEqual({ q: 'vendor:fake-a', since: '2026-11-24T09:00:00Z', until: '2026-11-24T10:00:00Z', keys: ['q', 'since', 'until'] });
    const day = read(drillHref({ by: ['vendor'], keys: ['fake-a'], measure: 'calls', ...W, bucket: { start: '2026-11-20T00:00:00Z', interval: 'day' } }));
    expect([day.since, day.until]).toEqual(['2026-11-20T00:00:00Z', '2026-11-21T00:00:00Z']);
    const timed = read(drillHref({ by: ['vendor', 'day'], keys: ['fake-a', '2026-11-20T00:00:00Z'], measure: 'calls', ...W }));
    expect(timed).toEqual({ q: 'vendor:fake-a', since: '2026-11-20T00:00:00Z', until: '2026-11-21T00:00:00Z', keys: ['q', 'since', 'until'] });
    // Only hour, day and week are time keys, not a name every object has.
    expect(read(drillHref({ by: ['constructor'], keys: ['x'], measure: 'calls', ...W }))).toEqual({ q: 'constructor:x', ...W, keys: ['q', 'since', 'until'] });
  });
});

describe('the page state of task 20', () => {
  it('reads and writes where, compare, order, grain, view and a fixed range', () => {
    const v = viewFrom(new URLSearchParams('where=vendor%3Afake-a+-status%3Aok&compare=previous&order=change&grain=calls&view=mine'));
    expect(v).toEqual({ ...BASE, where: 'vendor:fake-a -status:ok', compare: 'previous', order: 'change', grain: 'calls', view: 'mine' });
    expect(viewFrom(new URLSearchParams(viewQuery(v)))).toEqual(v);
    // order means something only with compare; unknown values fall back.
    expect(viewFrom(new URLSearchParams('order=change&compare=month&grain=spans'))).toEqual(BASE);
    // A window the switch has no button for, and a fixed range.
    expect(viewFrom(new URLSearchParams('range=2h')).range).toBe('2h');
    const fixed = viewFrom(new URLSearchParams('since=2026-11-20T00:00:00Z&until=2026-11-22T00:00:00Z&range=7d'));
    expect(fixed).toEqual({ ...BASE, since: '2026-11-20T00:00:00Z', until: '2026-11-22T00:00:00Z' });
    expect(viewQuery(fixed)).toBe('since=2026-11-20T00%3A00%3A00Z&until=2026-11-22T00%3A00%3A00Z');
  });

  it('sends where, compare and the order, or the saved view with the window', () => {
    const { table, series } = specs({ ...BASE, where: 'vendor:fake-a', compare: 'week', order: 'change', grain: 'attempts' }, NOW);
    expect(table).toEqual({
      measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a', grain: 'attempts', compare: 'week', order: 'delta:cost_usd',
      since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', limit: 8,
    });
    // Ordered by change, the chart still draws the top keys by value: only the table follows the order.
    expect(series).toEqual({ ...table, interval: 'hour', order: '-cost_usd' });
    expect(specs({ ...BASE, compare: 'previous' }, NOW).table.order).toBe('-cost_usd');
    const savedChange = specs({ ...BASE, compare: 'previous', order: 'change', view: 'mine' }, NOW);
    expect(savedChange.table.order).toBeUndefined();
    expect(savedChange.series.order).toBe('-cost_usd');

    const s = specs({ ...BASE, range: '7d', view: 'cost-by-operation' }, NOW);
    expect(s.table).toEqual({ saved: 'cost-by-operation', since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z', limit: 8 });
    expect(s.series).toEqual({ ...s.table, interval: 'day' });

    const custom = specs({ ...BASE, range: '2h' }, NOW).series;
    expect([custom.since, custom.until, custom.interval]).toEqual(['2026-11-24T09:00:00Z', '2026-11-24T11:00:00Z', 'hour']);
    const fixed = specs({ ...BASE, since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' }, NOW).series;
    expect([fixed.since, fixed.until, fixed.interval]).toEqual(['2026-11-01T00:00:00Z', '2026-11-11T00:00:00Z', 'day']);
  });

  it('saves a relative range as window and a fixed range as since and until', () => {
    expect(saveQuery({ ...BASE, range: '7d', where: 'op:a', compare: 'previous', view: 'old' }))
      .toEqual({ measures: ['cost_usd'], by: ['operation'], where: 'op:a', compare: 'previous', order: '-cost_usd', window: '7d' });
    expect(saveQuery({ ...BASE, since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' }))
      .toEqual({ measures: ['cost_usd'], by: ['operation'], since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' });
  });

  it("opens a saved view with its query and its range", () => {
    const cur: View = { ...BASE, measure: 'calls', by: 'model', where: 'op:x', compare: 'previous', range: '30d' };
    expect(fromSaved(saved('errors-by-vendor', { measures: ['errors'], by: ['vendor'] }), cur))
      .toEqual({ measure: 'errors', by: 'vendor', range: '30d', view: 'errors-by-vendor' });
    expect(fromSaved(saved('w', { measures: ['cost_usd'], by: ['vendor'], window: '7d', where: 'op:a', compare: 'week', order: 'delta:cost_usd', grain: 'calls' }), cur))
      .toEqual({ measure: 'cost_usd', by: 'vendor', range: '7d', where: 'op:a', compare: 'week', order: 'change', grain: 'calls', view: 'w' });
    expect(fromSaved(saved('odd', { measures: ['calls'], by: ['vendor'], window: '90m' }), cur).range).toBe('90m');
    expect(fromSaved(saved('f', { measures: ['calls'], by: ['vendor'], since: '2026-11-01T00:00:00Z', until: '2026-11-02T00:00:00Z' }), cur))
      .toEqual({ measure: 'calls', by: 'vendor', range: '30d', since: '2026-11-01T00:00:00Z', until: '2026-11-02T00:00:00Z', view: 'f' });
    // The page draws one measure by one dimension: a view of two opens as its first, without saved.
    expect(fromSaved(saved('two', { measures: ['calls', 'errors'], by: ['vendor', 'model'] }), cur))
      .toEqual({ measure: 'calls', by: 'vendor', range: '30d' });
    // So does a view with an interval (sent by name, the table would come back split by time), and one whose
    // measure, dimension or grain the pickers do not have.
    expect(fromSaved(saved('hourly', { measures: ['calls'], by: ['vendor'], interval: 'hour' }), cur))
      .toEqual({ measure: 'calls', by: 'vendor', range: '30d' });
    for (const q of [
      { measures: ['nope'], by: ['vendor'] },
      { measures: ['calls'], by: ['nope'] },
      { measures: ['calls'], by: ['vendor'], grain: 'traces' },
    ] satisfies SavedView['query'][]) expect(fromSaved(saved('odd', q), cur).view).toBeUndefined();
    expect(fromSaved(saved('g', { measures: ['calls'], by: ['vendor'], grain: 'calls' }), cur).view).toBe('g');
  });

  it('opens a shared view a view of yours hides as a plain query', () => {
    const preset = saved('cost-by-operation', { measures: ['cost_usd'], by: ['operation'] });
    const mine = saved('cost-by-operation', { measures: ['errors'], by: ['vendor'] }, { owner: 'ana@example.com' });
    const views = [preset, saved('errors-by-vendor', { measures: ['errors'], by: ['vendor'] }), mine];
    expect(savedNamed('cost-by-operation', views)).toBe(mine); // the server runs yours: own, then shared
    expect(savedNamed('errors-by-vendor', views)?.owner).toBe('');
    expect(savedNamed('nope', views)).toBeUndefined();
    expect(openSaved(preset, views, BASE)).toEqual({ measure: 'cost_usd', by: 'operation', range: '24h' });
    expect(openSaved(mine, views, BASE)).toEqual({ measure: 'errors', by: 'vendor', range: '24h', view: 'cost-by-operation' });
    expect(openSaved(views[1], views, BASE).view).toBe('errors-by-vendor');
  });

  it("makes an address's view match the view the server runs", () => {
    const views = [
      saved('errors-by-vendor', { measures: ['errors'], by: ['vendor'] }),
      saved('my-week', { measures: ['cost_usd'], by: ['vendor'], window: '7d' }, { owner: 'ana@example.com' }),
      saved('calls-only', { measures: ['calls'], by: ['vendor'] }, { page: 'calls' }),
      saved('hourly', { measures: ['calls'], by: ['vendor'], interval: 'hour' }),
    ];
    // The pickers of another view: the page takes the view's.
    expect(fixView({ ...BASE, view: 'errors-by-vendor' }, views)).toEqual({ measure: 'errors', by: 'vendor', range: '24h', view: 'errors-by-vendor' });
    expect(fixView({ measure: 'errors', by: 'vendor', range: '24h', where: 'op:x', view: 'errors-by-vendor' }, views))
      .toEqual({ measure: 'errors', by: 'vendor', range: '24h', view: 'errors-by-vendor' });
    // Already the view's, with the page's own range: nothing to do.
    expect(fixView({ measure: 'errors', by: 'vendor', range: '7d', view: 'errors-by-vendor' }, views)).toBeNull();
    expect(fixView({ measure: 'cost_usd', by: 'vendor', range: '24h', view: 'my-week' }, views)).toBeNull();
    expect(fixView(BASE, views)).toBeNull();
    // No analytics view of that name: view is dropped. One the page cannot draw opens as a plain query.
    expect(fixView({ ...BASE, view: 'nope' }, views)).toEqual(BASE);
    expect(fixView({ ...BASE, view: 'calls-only' }, views)).toEqual(BASE);
    expect(fixView({ measure: 'calls', by: 'vendor', range: '24h', view: 'hourly' }, views)).toEqual({ measure: 'calls', by: 'vendor', range: '24h' });
  });
});

describe('the table of task 20', () => {
  it('adds previous and change with compare, and leaves share blank for a measure that does not add up', () => {
    const res = result([
      { keys: ['a'], values: [0.2], previous: [0.1], delta: [0.1] },
      { keys: ['b'], values: [0.4], previous: [0], delta: [0.4] },
    ], 0.3);
    expect(tableFrom(res, false)).toEqual([
      { key: 'a', label: 'a', value: 0.2, previous: 0.1, delta: 0.1, share: null },
      { key: 'b', label: 'b', value: 0.4, previous: 0, delta: 0.4, share: null },
    ]);
    expect(formatValue(0.075, 'ratio')).toBe('7.5%');
    expect(formatValue(1420, 'ms')).toBe('1.4\u00a0s');
  });
});

describe('the demo fixture of task 20', () => {
  const now = NOW.getTime();
  const ask = (spec: Parameters<typeof answer>[0]) => answer({ since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', ...spec }, now);

  it('answers every measure by every dimension', () => {
    const measures = ['calls', 'attempts', 'errors', 'failed_calls', 'error_rate', 'fallback_rate', 'cost_usd', 'wasted_cost_usd',
      'cost_per_call_usd', 'input_tokens', 'cache_read_tokens', 'cache_write_tokens', 'cache_write_long_tokens', 'reasoning_tokens',
      'output_tokens', 'units', 'cache_share', 'cache_savings_usd', 'cache_write_premium_usd', 'latency_p50_ms', 'latency_p95_ms',
      'latency_p99_ms', 'call_latency_p95_ms', 'ttft_p50_ms', 'ttft_p95_ms', 'truncated_share', 'unpriced_calls', 'price_drift'];
    const dims = ['operation', 'group', 'variant', 'model', 'vendor', 'vendor_model', 'tier', 'attempt', 'status', 'error_kind',
      'cache_status', 'thinking_sent', 'prompt', 'finish_reason', 'stream', 'tenant', 'entity', 'caller', 'source', 'trusted',
      'session_id', 'run', 'experiment', 'lane', 'payer', 'family'];
    for (const m of measures) {
      const r = ask({ measures: [m], by: ['vendor'] });
      expect(r.status, m).toBeUndefined();
      const body = r.body as QueryResult;
      expect(body.rows.length, m).toBeGreaterThan(0);
      expect(body.rows.some((x) => (x.values[0] ?? 0) > 0), m).toBe(true);
    }
    for (const d of dims) {
      const r = ask({ measures: ['calls'], by: [d] });
      expect(r.status, d).toBeUndefined();
      expect((r.body as QueryResult).rows.length, d).toBeGreaterThan(0);
    }
    const ratio = ask({ measures: ['error_rate'], by: ['vendor'] }).body as QueryResult;
    expect(ratio.columns[1]).toEqual({ name: 'error_rate', kind: 'measure', unit: 'ratio', additive: false });
    // Two by, and an alerts-style query with no by and an hour interval.
    expect((ask({ measures: ['calls'], by: ['vendor', 'status'] }).body as QueryResult).rows[0].keys).toHaveLength(2);
    const alert = ask({ measures: ['error_rate'], by: [], where: '', interval: 'hour', grain: 'calls' }).body as QueryResult;
    expect(alert.rows[0].keys).toHaveLength(1);
  });

  it('folds past limit, compares, orders, and echoes the filters', () => {
    const folded = ask({ measures: ['calls'], by: ['operation'], limit: 3 }).body as QueryResult;
    expect(folded.rows.map((r) => r.keys[0])).toHaveLength(4);
    expect(folded.rows[3].keys).toEqual(['_other']);

    const cmp = ask({ measures: ['cost_usd'], by: ['vendor'], compare: 'previous' }).body as QueryResult;
    for (const r of cmp.rows) {
      expect(r.previous).toHaveLength(1);
      expect(r.delta![0]).toBeCloseTo(r.values[0]! - r.previous![0]!, 5);
    }
    const asc = ask({ measures: ['cost_usd'], by: ['vendor'], order: 'cost_usd' }).body as QueryResult;
    const values = asc.rows.map((r) => r.values[0]!);
    expect(values).toEqual([...values].sort((a, b) => a - b));
    const grown = ask({ measures: ['cost_usd'], by: ['operation'], compare: 'week', order: 'delta:cost_usd', limit: 50 }).body as QueryResult;
    const deltas = grown.rows.map((r) => r.delta![0]!);
    expect(deltas).toEqual([...deltas].sort((a, b) => b - a));

    const f = ask({ measures: ['calls'], by: ['vendor'], where: 'op:support.* vendor:fake-a,fake-b -status:ok cost:>0.0001 tenant:"blue fox"' }).body as QueryResult;
    expect(f.filters).toEqual([
      { key: 'operation', op: 'prefix', values: ['support.'] },
      { key: 'vendor', op: 'eq', values: ['fake-a', 'fake-b'] },
      { key: 'status', op: 'eq', values: ['ok'], negate: true },
      { key: 'cost', op: 'gt', values: ['0.0001'] },
      { key: 'tenant', op: 'eq', values: ['blue fox'] },
    ]);
    const only = ask({ measures: ['calls'], by: ['vendor'], where: 'vendor:fake-a' }).body as QueryResult;
    expect(only.rows.map((r) => r.keys[0])).toEqual(['fake-a']);

    const bad = ask({ measures: ['calls'], where: 'nope:1' });
    expect(bad.status).toBe(400);
    expect(JSON.stringify(bad.body)).toContain('unknown key nope; the keys are ');
  });

  it('keeps a list of views that PUT and DELETE change, and refuses to delete a preset', async () => {
    const routes = viewFixtures();
    const call = async (method: string, path: string, body?: unknown) => {
      const r = routes.find((x) => x.method === method && (typeof x.path === 'string' ? x.path === path : x.path.test(path)))!;
      const m = typeof r.path === 'string' ? null : path.match(r.path);
      const req = { method, path, query: new URLSearchParams(), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) };
      return r.reply(req, m);
    };
    const list = async () => ((await call('GET', '/admin/v1/views')).body as { views: SavedView[] }).views;
    const first = await list();
    expect(first.filter((v) => v.owner === '')).toHaveLength(11);
    expect(first.filter((v) => v.owner === 'ana@example.com')).toHaveLength(3);
    expect(first.filter((v) => v.page === 'dashboard').map((v) => v.name)).toEqual(['support-costs']);

    expect((await call('PUT', '/admin/v1/views/my-costs', { page: 'analytics', query: { measures: ['cost_usd'], by: ['model'], window: '7d' } })).status).toBeUndefined();
    expect((await list()).find((v) => v.name === 'my-costs')).toMatchObject({ owner: 'ana@example.com', query: { window: '7d' } });
    expect((await call('PUT', '/admin/v1/views/team?shared=true', { page: 'analytics', query: { measures: ['calls'], by: ['vendor'] } })).status).toBeUndefined();
    expect((await list()).find((v) => v.name === 'team')!.owner).toBe('');

    expect((await call('DELETE', '/admin/v1/views/my-costs')).status).toBeUndefined();
    expect((await list()).some((v) => v.name === 'my-costs')).toBe(false);
    // A name the person has no view of, while the project has: the server's 409, and nothing is deleted.
    expect(await call('DELETE', '/admin/v1/views/team')).toEqual({
      status: 409, body: { error: { code: 'conflict', message: "view team is the project's shared view, not your own: send the delete with shared=true" } },
    });
    const refused = await call('DELETE', `/admin/v1/views/${first[0].name}?shared=true`);
    expect(refused).toEqual({ status: 403, body: { error: { code: 'forbidden', message: 'presets cannot be deleted' } } });
    expect(await list()).toHaveLength(15);
  });

  it('keeps a dashboard and its charts in order, and replaces the list on a PUT', async () => {
    const routes = viewFixtures();
    const call = async (method: string, path: string, body?: unknown) => {
      const r = routes.find((x) => x.method === method && (typeof x.path === 'string' ? x.path === path : x.path.test(path)))!;
      const req = { method, path, query: new URLSearchParams(), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) };
      return r.reply(req, typeof r.path === 'string' ? null : path.match(r.path));
    };
    const named = async (name: string) =>
      ((await call('GET', '/admin/v1/views')).body as { views: SavedView[] }).views.find((v) => v.name === name);
    const seeded = await named('support-costs');
    expect(seeded).toMatchObject({ page: 'dashboard', owner: 'ana@example.com', query: {} });
    expect(seeded!.charts!.map((c) => [c.title, c.type, c.span])).toEqual([
      // No chart of it is a line per key with all but one on zero: the cost by model is a bar list.
      ['Cost by model', 'bar', 1], ['Error rate', 'number', 1], ['Calls by vendor', 'bar', 1], ['TTFT p95 by operation', 'bar', 1],
    ]);

    const cost = { title: 'Cost', type: 'line', query: { measures: ['cost_usd'], by: ['model'] }, span: 2 };
    const errs = { title: 'Errors', type: 'number', query: { measures: ['error_rate'] }, span: 1 };
    const put = await call('PUT', '/admin/v1/views/board', { page: 'dashboard', charts: [cost, errs] });
    expect(put).toMatchObject({ body: { page: 'dashboard', query: {}, charts: [cost, errs] } });
    await call('PUT', '/admin/v1/views/board', { page: 'dashboard', charts: [errs, cost] });
    expect((await named('board'))!.charts).toEqual([errs, cost]);
    // No chart: the dashboard stays, with no charts key, as the server answers it.
    await call('PUT', '/admin/v1/views/board', { page: 'dashboard' });
    expect(await named('board')).toMatchObject({ page: 'dashboard', query: {} });
    expect('charts' in (await named('board'))!).toBe(false);
    // A view of one query answers no charts key either.
    await call('PUT', '/admin/v1/views/plain', { page: 'analytics', query: { measures: ['calls'] } });
    expect('charts' in (await named('plain'))!).toBe(false);
  });

  it('refuses a dashboard the server refuses, with its message', async () => {
    const put = viewFixtures().find((r) => r.method === 'PUT')!;
    const refuse = async (body: unknown) => {
      const path = '/admin/v1/views/bad';
      const reply = await put.reply({ method: 'PUT', path, query: new URLSearchParams(), headers: {}, body: JSON.stringify(body) }, path.match(put.path)!);
      return [reply.status, (reply.body as { error: { message: string } }).error.message];
    };
    const ok = { title: 'T', type: 'bar', query: { measures: ['calls'] }, span: 1 };
    expect(await refuse({ page: 'charts', query: { measures: ['calls'] } })).toEqual([400, 'page must be analytics, calls, traces or dashboard']);
    expect(await refuse({ page: 'dashboard', query: { measures: ['calls'] }, charts: [ok] })).toEqual([400, 'a dashboard holds charts, not a query']);
    expect(await refuse({ page: 'analytics', query: { measures: ['calls'] }, charts: [ok] })).toEqual([400, 'only a dashboard holds charts (page dashboard)']);
    expect(await refuse({ page: 'dashboard', charts: Array.from({ length: 25 }, () => ok) })).toEqual([400, 'a dashboard holds at most 24 charts']);
    expect(await refuse({ page: 'dashboard', charts: [ok, { ...ok, title: ' ' }] })).toEqual([400, 'charts[1].title is empty']);
    expect(await refuse({ page: 'dashboard', charts: [{ ...ok, type: 'pie' }] })).toEqual([400, 'charts[0].type must be line, bar, number or table']);
    expect(await refuse({ page: 'dashboard', charts: [{ ...ok, span: 3 }] })).toEqual([400, 'charts[0].span must be 1 or 2']);
    expect(await refuse({ page: 'dashboard', charts: [{ ...ok, query: {} }] })).toEqual([400, 'charts[0]: query.measures needs at least one measure']);
    expect(await refuse({ page: 'dashboard', charts: [{ ...ok, query: { measures: ['calls'], saved: 'x' } }] }))
      .toEqual([400, 'charts[0]: a view cannot name another view (query.saved)']);
  });

  // send is one PUT to the demo: the status and the error's message, or the stored view. A string is sent as it is.
  const sender = () => {
    const put = viewFixtures().find((r) => r.method === 'PUT')!;
    return async (body: unknown, path = '/admin/v1/views/mine'): Promise<[number, unknown]> => {
      const text = typeof body === 'string' ? body : JSON.stringify(body);
      const reply = await put.reply({ method: 'PUT', path, query: new URLSearchParams(), headers: {}, body: text }, path.match(put.path)!);
      const error = (reply.body as { error?: { code: string; message: string } }).error;
      if (error) expect(error.code).toBe('invalid');
      return [reply.status ?? 200, error ? error.message : reply.body];
    };
  };
  const ok = { title: 'T', type: 'bar', query: { measures: ['calls'] }, span: 1 };
  const board = (query: unknown, more: Record<string, unknown> = {}) => ({ page: 'dashboard', charts: [{ ...ok, query, ...more }] });
  // readJSON's words (internal/api/errors.go) before what Go's encoding/json says of the body.
  const NOT_JSON = 'the body is not the JSON this route takes: json: ';

  // Each message is the server's own: checkViewInput and checkViewQuery in internal/api/views.go.
  it('answers a PUT the server refuses with the server\'s status and message', async () => {
    const send = sender();
    expect(await send(board({ measures: ['calls'], by: ['operation', 'model', 'vendor'] }))).toEqual([400, 'charts[0]: query.by takes at most two dimensions']);
    expect(await send(board({ measures: ['calls'], window: '7d', until: '2026-11-24T11:00:00Z' })))
      .toEqual([400, 'charts[0]: a view takes window or until, not both']);
    expect(await send(board({ measures: ['calls'], window: '7d', since: '2026-11-23T11:00:00Z' })))
      .toEqual([400, 'charts[0]: a view takes window or since, not both']);
    expect(await send(board({ measures: ['calls'] }, { nope: 1 }))).toEqual([400, `${NOT_JSON}unknown field "nope"`]);
    expect(await send(board({ measures: ['calls'], nope: 1 }))).toEqual([400, `${NOT_JSON}unknown field "nope"`]);
    expect(await send({ page: 'dashboard', nope: 1 })).toEqual([400, `${NOT_JSON}unknown field "nope"`]);
    expect(await send(board({ measures: ['calls'], saved: 'x' }))).toEqual([400, 'charts[0]: a view cannot name another view (query.saved)']);
    expect(await send(board({ measures: ['calls'], window: '1w' }))).toEqual([400, 'charts[0]: query.window takes a duration like 1h or 7d']);
    expect(await send(board({ measures: ['calls', 'nope'] }))).toEqual([400, 'charts[0]: unknown measure nope']);
    expect(await send(board({ measures: ['calls'], by: ['nope'] }))).toEqual([400, 'charts[0]: unknown dimension nope']);
    // A view of one query follows the same rules, with no chart's place before the message.
    expect(await send({ page: 'analytics', query: {} })).toEqual([400, 'query.measures needs at least one measure']);
    expect(await send({ page: 'analytics' })).toEqual([400, 'query.measures needs at least one measure']);
    expect(await send({ page: 'analytics', query: { measures: ['calls'], saved: 'x' } })).toEqual([400, 'a view cannot name another view (query.saved)']);
    expect(await send({ page: 'analytics', query: { measures: ['calls'], by: ['operation', 'model', 'vendor'] } }))
      .toEqual([400, 'query.by takes at most two dimensions']);
    expect(await send({ page: 'analytics', query: { measures: ['calls'], window: '24h', until: '2026-11-24T11:00:00Z' } }))
      .toEqual([400, 'a view takes window or until, not both']);
    // The server's order: the saved view, the measures, the by, then the window.
    expect(await send({ page: 'analytics', query: { saved: 'x', measures: ['nope'], by: ['a', 'b', 'c'], window: '1w' } }))
      .toEqual([400, 'a view cannot name another view (query.saved)']);
    expect(await send({ page: 'analytics', query: { measures: ['nope'], by: ['a', 'b', 'c'], window: '1w' } })).toEqual([400, 'unknown measure nope']);
    expect(await send({ page: 'analytics', query: { measures: ['calls'], by: ['a', 'b', 'c'], window: '1w' } }))
      .toEqual([400, 'query.by takes at most two dimensions']);
    expect(await send({ page: 'analytics', query: { measures: ['calls'], by: ['nope'], window: '1w' } })).toEqual([400, 'unknown dimension nope']);
    expect(await send({ page: 'analytics', query: { measures: ['calls'], window: '1w', since: '2026-11-23T11:00:00Z' } }))
      .toEqual([400, 'query.window takes a duration like 1h or 7d']);
    // The name comes before the body.
    expect(await send({ page: 'nope' }, '/admin/v1/views/Bad'))
      .toEqual([400, "a view name is 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"]);
  });

  it('takes a by of the first measure\'s grain, and no key that only filters', async () => {
    const send = sender();
    const view = (measures: string[], by: string[]) => send({ page: 'traces', query: { measures, by } });
    expect((await view(['traces'], ['trace_name', 'release']))[0]).toBe(200);
    expect((await view(['spans'], ['operation', 'tool']))[0]).toBe(200);
    expect((await view(['calls'], ['operation', 'family']))[0]).toBe(200);
    expect(await view(['traces'], ['operation'])).toEqual([400, 'unknown dimension operation']);
    expect(await view(['spans'], ['trace_name'])).toEqual([400, 'unknown dimension trace_name']);
    expect(await view(['calls'], ['trace_name'])).toEqual([400, 'unknown dimension trace_name']);
    expect(await view(['calls'], ['trace_id'])).toEqual([400, 'unknown dimension trace_id']);
    expect(await view(['spans'], ['session'])).toEqual([400, 'unknown dimension session']);
    // A view that mixes grains saves: its query answers why when it runs.
    expect((await view(['calls', 'traces'], ['operation']))[0]).toBe(200);
  });

  it('reads a window as the server does: a whole number, then m, h or d', async () => {
    const send = sender();
    const view = (window: string) => send({ page: 'analytics', query: { measures: ['calls'], window } });
    for (const window of ['1h', '7d', '90m', '0d', '007d', '106751d', '153722867m']) expect([window, (await view(window))[0]]).toEqual([window, 200]);
    for (const window of ['7', 'd', '1w', '-1d', '+1d', '1.5h', '7 d', ' 7d', '7D', '106752d', '153722868m', '9'.repeat(30) + 'd']) {
      expect([window, ...(await view(window))]).toEqual([window, 400, 'query.window takes a duration like 1h or 7d']);
    }
  });

  it('takes what the server takes: a dashboard whose own query is empty, and stores a query as the server writes it', async () => {
    const send = sender();
    for (const query of [{ measures: [] }, { where: '' }, { by: [], limit: 0, raw: false, grain: '' }, null]) {
      const [status, view] = await send({ page: 'dashboard', query, charts: [ok] });
      expect([status, JSON.stringify((view as SavedView).query)]).toEqual([200, '{}']);
      expect((view as SavedView).charts).toEqual([ok]);
    }
    expect(await send({ page: 'dashboard', query: { where: 'vendor:fake-a' } })).toEqual([400, 'a dashboard holds charts, not a query']);
    expect(await send({ page: 'dashboard', query: { limit: 5 } })).toEqual([400, 'a dashboard holds charts, not a query']);
    // What is empty is left out of the stored query, as the server's JSON leaves it out; null is as if not sent.
    // Under a name of its own: a view of one query does not replace the dashboard saved above.
    const [, plain] = await send({ page: 'analytics', charts: null, query: { measures: ['calls'], by: [], where: '', limit: 0, raw: false, window: null } }, '/admin/v1/views/plain');
    expect(JSON.stringify((plain as SavedView).query)).toBe('{"measures":["calls"]}');
    expect('charts' in (plain as SavedView)).toBe(false);
    const [, chart] = await send(board({ measures: ['calls'], where: '', order: '-calls', limit: 5, raw: true }));
    expect(JSON.stringify((chart as SavedView).charts![0].query)).toBe('{"measures":["calls"],"order":"-calls","limit":5,"raw":true}');
  });

  it('refuses what the server\'s store refuses, 409: a dashboard over a view of one query and the reverse, and a view that moved since it was read', async () => {
    const views: SavedView[] = [];
    const put = viewFixtures(views).find((r) => r.method === 'PUT')!;
    const send = async (name: string, body: unknown): Promise<[number, string] | SavedView> => {
      const path = `/admin/v1/views/${name}`;
      const reply = await put.reply({ method: 'PUT', path, query: new URLSearchParams(), headers: {}, body: JSON.stringify(body) }, path.match(put.path)!);
      const error = (reply.body as { error?: { code: string; message: string } }).error;
      if (error) expect(error.code).toBe('conflict');
      return error ? [reply.status ?? 200, error.message] : (reply.body as SavedView);
    };
    const plain = { page: 'traces', query: { measures: ['calls'] } };
    const dash = { page: 'dashboard', charts: [ok] };
    const first = (await send('team-board', dash)) as SavedView;
    await send('errs', plain);
    expect(await send('team-board', plain))
      .toEqual([409, 'view team-board is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first']);
    expect(await send('errs', dash))
      .toEqual([409, 'view errs is a view of the traces page, not a dashboard: a dashboard does not replace it; pick another name, or delete the view first']);
    // The project's view of a name is another view than one's own.
    expect(((await send('errs?shared=true', dash)) as SavedView).owner).toBe('');
    expect(views.find((v) => v.name === 'team-board')).toEqual(first);

    // With the updated_at that was read, a write lands once: the next one that names it is refused.
    const second = (await send('team-board', { ...dash, charts: [ok, ok], expected_updated_at: first.updated_at })) as SavedView;
    expect(second.charts).toHaveLength(2);
    // Each write stores a later time, also when the clock has not moved.
    expect(Date.parse(second.updated_at!)).toBeGreaterThan(Date.parse(first.updated_at!));
    expect(await send('team-board', { ...dash, expected_updated_at: first.updated_at })).toEqual([409, 'view team-board was changed by another write since it was read']);
    expect(await send('gone', { ...dash, expected_updated_at: first.updated_at })).toEqual([409, 'view gone was deleted since it was read']);
    // The same instant written another way is the same time; none, or null, replaces whatever is stored.
    const at = new Date(second.updated_at!).toISOString().replace('Z', '+00:00');
    expect(((await send('team-board', { ...dash, expected_updated_at: at })) as SavedView).charts).toHaveLength(1);
    expect(((await send('team-board', { ...dash, charts: [], expected_updated_at: null })) as SavedView).charts).toBeUndefined();
    expect(((await send('team-board', dash)) as SavedView).charts).toHaveLength(1);
  });

  it('creates only with expected_absent, says a view is the project\'s, and deletes only the view that was read, answering it', async () => {
    const views: SavedView[] = [];
    const routes = viewFixtures(views);
    const call = async (method: 'PUT' | 'DELETE', path: string, body?: unknown, query: Record<string, string> = {}): Promise<[number, string] | unknown> => {
      const route = routes.find((r) => r.method === method)!;
      const reply = await route.reply(
        { method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) }, path.match(route.path)!,
      );
      const error = (reply.body as { error?: { message: string } }).error;
      return error ? [reply.status ?? 200, error.message] : reply.body;
    };
    const dash = { page: 'dashboard', charts: [ok] };
    const exists = 'view team-board exists already: a write with expected_absent only creates; read the view, or pick another name';

    // A create is stored once: the next one finds the view and replaces nothing, whatever its kind.
    const first = (await call('PUT', '/admin/v1/views/team-board?shared=true', { ...dash, expected_absent: true })) as SavedView;
    expect(first.charts).toHaveLength(1);
    expect(await call('PUT', '/admin/v1/views/team-board?shared=true', { page: 'dashboard', expected_absent: true })).toEqual([409, exists]);
    expect(await call('PUT', '/admin/v1/views/team-board?shared=true', { page: 'traces', query: { measures: ['calls'] }, expected_absent: true })).toEqual([409, exists]);
    expect(views).toEqual([first]);
    // false and null are no precondition; with expected_updated_at beside it the write is refused as the server refuses it.
    expect(((await call('PUT', '/admin/v1/views/team-board?shared=true', { ...dash, charts: [ok, ok], expected_absent: false })) as SavedView).charts).toHaveLength(2);
    expect(((await call('PUT', '/admin/v1/views/team-board?shared=true', { ...dash, expected_absent: null })) as SavedView).charts).toHaveLength(1);
    expect(await call('PUT', '/admin/v1/views/team-board?shared=true', { ...dash, expected_absent: true, expected_updated_at: first.updated_at }))
      .toEqual([400, 'send expected_updated_at or expected_absent, not both']);
    expect(await call('PUT', '/admin/v1/views/team-board?shared=true', { ...dash, expected_absent: 'yes' }))
      .toEqual([400, 'the body is not the JSON this route takes: json: cannot unmarshal string into Go struct field viewInput.expected_absent of type bool']);

    // The project's view read at one's own address is not one's own: the 409 says so, not that it was deleted.
    const stored = views[0];
    expect(await call('PUT', '/admin/v1/views/team-board', { ...dash, expected_updated_at: stored.updated_at }))
      .toEqual([409, "view team-board is the project's shared view, not your own: send the write with shared=true"]);
    // With any other updated_at the view read there was one's own, deleted since, or the project's, saved since:
    // the server cannot tell which, and its 409 says both.
    expect(await call('PUT', '/admin/v1/views/team-board', { ...dash, expected_updated_at: '2026-11-19T08:00:00Z' }))
      .toEqual([409, "Your own view team-board was deleted, or the project's view team-board changed since it was read. Read it again."]);

    // A delete that names another updated_at than the stored one is refused; the right one deletes and answers the view.
    expect(await call('DELETE', '/admin/v1/views/team-board', undefined, { shared: 'true', expected_updated_at: first.updated_at! }))
      .toEqual([409, 'view team-board was changed by another write since it was read']);
    expect(await call('DELETE', '/admin/v1/views/team-board', undefined, { shared: 'true', expected_updated_at: 'yesterday' }))
      .toEqual([400, 'expected_updated_at must be an RFC 3339 time, like 2026-11-24T10:20:00Z']);
    expect(views).toEqual([stored]);
    expect(await call('DELETE', '/admin/v1/views/team-board', undefined, { shared: 'true', expected_updated_at: stored.updated_at! }))
      .toEqual({ name: 'team-board', deleted: true, view: stored });
    expect(views).toEqual([]);
    // shared in the address itself still names the project's view, and a delete with no precondition answers the view too.
    const again = (await call('PUT', '/admin/v1/views/team-board?shared=true', dash)) as SavedView;
    expect(await call('DELETE', '/admin/v1/views/team-board?shared=true')).toEqual({ name: 'team-board', deleted: true, view: again });
  });

  it("answers a delete of a view that is not there as the server does: the project's 409, a preset's 403, else the server's 404", async () => {
    const at = '2026-11-20T09:00:00Z';
    const views: SavedView[] = [
      { project: 'demo', name: 'cost-by-operation', owner: '', page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'] }, updated_by: 'bobr' },
      { project: 'demo', name: 'team', owner: '', page: 'dashboard', query: {}, updated_at: at, updated_by: 'bo@example.com' },
    ];
    const route = viewFixtures(views).find((r) => r.method === 'DELETE')!;
    const call = async (path: string, query: Record<string, string> = {}): Promise<[number, string] | unknown> => {
      const reply = await route.reply({ method: 'DELETE', path, query: new URLSearchParams(query), headers: {}, body: undefined }, path.match(route.path)!);
      const error = (reply.body as { error?: { message: string } }).error;
      return error ? [reply.status ?? 200, error.message] : reply.body;
    };
    const projects = "view team is the project's shared view, not your own: send the delete with shared=true";
    // The person has no Team and the project has one: GET at this address answers the project's, so 409, with no
    // updated_at or with the one the project's view has.
    expect(await call('/admin/v1/views/team')).toEqual([409, projects]);
    expect(await call('/admin/v1/views/team', { expected_updated_at: at })).toEqual([409, projects]);
    // Any other updated_at was read of a view of their own, deleted since, or of the project's, saved since: the
    // 409 a write there gets, which sends nobody on to delete the project's.
    expect(await call('/admin/v1/views/team', { expected_updated_at: '2026-11-21T09:00:00Z' }))
      .toEqual([409, "Your own view team was deleted, or the project's view team changed since it was read. Read it again."]);
    // A name neither has: the server's 404, in its words, at either address.
    expect(await call('/admin/v1/views/nope')).toEqual([404, 'view nope not found']);
    expect(await call('/admin/v1/views/nope', { expected_updated_at: at })).toEqual([404, 'view nope not found']);
    expect(await call('/admin/v1/views/nope', { shared: 'true' })).toEqual([404, 'view nope not found']);
    // An updated_at that is empty is no time: nothing is deleted on the word of a client that lost the one it read.
    expect(await call('/admin/v1/views/team', { shared: 'true', expected_updated_at: '' }))
      .toEqual([400, 'expected_updated_at must be an RFC 3339 time, like 2026-11-24T10:20:00Z']);
    // A preset is not stored, so it is no shared view to send the person on to: its name with no view of their own is 403.
    expect(await call('/admin/v1/views/cost-by-operation')).toEqual([403, 'presets cannot be deleted']);
    expect(await call('/admin/v1/views/cost-by-operation', { shared: 'true' })).toEqual([403, 'presets cannot be deleted']);
    // With an updated_at the view read under the preset's name was their own, deleted since: gone, the server's 404.
    expect(await call('/admin/v1/views/cost-by-operation', { expected_updated_at: at })).toEqual([404, 'view cost-by-operation not found']);
    expect(await call('/admin/v1/views/cost-by-operation', { shared: 'true', expected_updated_at: at })).toEqual([403, 'presets cannot be deleted']);
    expect(views).toHaveLength(2);
    // Their own view of the project's name, stored again since it was read, is 409 for that, not for the project's.
    views.push({ ...views[1], owner: 'ana@example.com', updated_at: '2026-11-24T10:00:00Z' });
    expect(await call('/admin/v1/views/team', { expected_updated_at: at })).toEqual([409, 'view team was changed by another write since it was read']);
    expect(await call('/admin/v1/views/team', { expected_updated_at: '2026-11-24T10:00:00Z' })).toMatchObject({ deleted: true, view: { owner: 'ana@example.com' } });
    expect(views.map((v) => v.owner)).toEqual(['', '']);
  });

  it('answers 400 for a body that is not a view, and never throws', async () => {
    const send = sender();
    const field = (kind: string, at: string, type: string) => `${NOT_JSON}cannot unmarshal ${kind} into Go struct field viewInput.${at} of type ${type}`;
    expect(await send({ page: 'dashboard', charts: {} })).toEqual([400, field('object', 'charts', '[]core.DashboardChart')]);
    expect(await send({ page: 'dashboard', charts: 'x' })).toEqual([400, field('string', 'charts', '[]core.DashboardChart')]);
    expect(await send({ page: 'dashboard', charts: 5 })).toEqual([400, field('number', 'charts', '[]core.DashboardChart')]);
    expect(await send({ page: 'dashboard', charts: true })).toEqual([400, field('bool', 'charts', '[]core.DashboardChart')]);
    // null is Go's zero value: a chart with no title, and no charts at all.
    expect(await send({ page: 'dashboard', charts: [null] })).toEqual([400, 'charts[0].title is empty']);
    expect((await send({ page: 'dashboard', charts: null }))[0]).toBe(200);
    expect(await send('null')).toEqual([400, 'page must be analytics, calls, traces or dashboard']);
    expect(await send({ page: 'dashboard', charts: [ok, 5] })).toEqual([400, `${NOT_JSON}cannot unmarshal number into viewInput.charts.1 of type core.DashboardChart`]);
    expect(await send({ page: 'dashboard', charts: [[]] })).toEqual([400, `${NOT_JSON}cannot unmarshal array into viewInput.charts.0 of type core.DashboardChart`]);
    expect(await send(board(ok.query, { title: 5 }))).toEqual([400, field('number', 'charts.0.title', 'string')]);
    expect(await send(board(ok.query, { title: ['T'] }))).toEqual([400, field('array', 'charts.0.title', 'string')]);
    expect(await send(board(ok.query, { type: {} }))).toEqual([400, field('object', 'charts.0.type', 'string')]);
    expect(await send(board(ok.query, { span: '1' }))).toEqual([400, field('string', 'charts.0.span', 'int')]);
    expect(await send(board(ok.query, { span: 1.5 }))).toEqual([400, field('number 1.5', 'charts.0.span', 'int')]);
    expect(await send(board([]))).toEqual([400, field('array', 'charts.0.query', 'core.QuerySpec')]);
    expect(await send(board({ measures: 'calls' }))).toEqual([400, field('string', 'charts.0.query.measures', '[]string')]);
    expect(await send(board({ measures: [1] }))).toEqual([400, `${NOT_JSON}cannot unmarshal number into viewInput.charts.0.query.measures.0 of type string`]);
    expect(await send(board({ measures: ['calls'], raw: 'yes' }))).toEqual([400, field('string', 'charts.0.query.raw', 'bool')]);
    expect(await send(board({ measures: ['calls'], since: 5 }))).toEqual([400, field('number', 'charts.0.query.since', 'time.Time')]);
    expect(await send({ page: 5 })).toEqual([400, field('number', 'page', 'string')]);
    expect(await send({ page: 'analytics', query: 'x' })).toEqual([400, field('string', 'query', 'core.QuerySpec')]);
    expect(await send('[]')).toEqual([400, `${NOT_JSON}cannot unmarshal array into Go value of type api.viewInput`]);
    expect(await send('"x"')).toEqual([400, `${NOT_JSON}cannot unmarshal string into Go value of type api.viewInput`]);
    // The first thing wrong in the body is the one named, as the server reads it.
    expect(await send(board(ok.query, { title: 5, nope: 1 }))).toEqual([400, field('number', 'charts.0.title', 'string')]);
    expect(await send({ page: 'dashboard', charts: [{ nope: 1, title: 5 }] })).toEqual([400, `${NOT_JSON}unknown field "nope"`]);
    expect(await send({ constructor: 1, page: 'dashboard' })).toEqual([400, `${NOT_JSON}unknown field "constructor"`]);
    // A time is RFC 3339; Go's message goes on to name the part it could not read.
    expect(await send(board({ measures: ['calls'], since: 'soon' })))
      .toEqual([400, 'the body is not the JSON this route takes: parsing time "soon" as "2006-01-02T15:04:05Z07:00"']);
    expect((await send(board({ measures: ['calls'], since: '2026-11-23T11:00:00.5+02:00', until: '2026-11-24T11:00:00Z' })))[0]).toBe(200);
    // No body, a body that is not JSON, and one over the server's 64 KiB.
    expect(await send('')).toEqual([400, 'the body is empty; send a JSON object']);
    expect(await send('  \n')).toEqual([400, 'the body is empty; send a JSON object']);
    const [status, message] = await send('{"page":');
    expect([status, String(message).startsWith('the body is not the JSON this route takes: ')]).toEqual([400, true]);
    expect(await send(board(ok.query, { title: 'T'.repeat(66_000) }))).toEqual([400, 'the body is larger than 65536 bytes']);
    // Nothing a refused PUT sent is stored.
    const list = viewFixtures();
    const put = list.find((r) => r.method === 'PUT')!;
    const path = '/admin/v1/views/mine';
    await put.reply({ method: 'PUT', path, query: new URLSearchParams(), headers: {}, body: JSON.stringify({ page: 'dashboard', charts: [null] }) }, path.match(put.path)!);
    const views = ((await list.find((r) => r.method === 'GET')!.reply({ method: 'GET', path: '/admin/v1/views', query: new URLSearchParams(), headers: {} }, null))
      .body as { views: SavedView[] }).views;
    expect(views.some((v) => v.name === 'mine')).toBe(false);
  });

  it('does not run a dashboard as a saved query', () => {
    const board: SavedView = { project: 'demo', name: 'board', owner: 'ana@example.com', page: 'dashboard', query: {}, updated_by: 'ana@example.com' };
    expect(answer({ saved: 'board' }, Date.now(), [board])).toEqual({
      status: 400, body: { error: { code: 'invalid', message: 'view board is a dashboard: it holds charts, not one query' } },
    });
  });
});

describe("the demo fixture's traces", () => {
  // The demo's thirty traces start 45 minutes apart, the newest at AGENT_START: a window that holds them all.
  const now = AGENT_START + 3_600_000;
  const window = { since: new Date(AGENT_START - 24 * 3_600_000).toISOString(), until: new Date(now).toISOString() };
  const ask = (spec: Parameters<typeof answer>[0], empty = false) => answer({ ...window, ...spec }, now, [], empty);
  const body = (spec: Parameters<typeof answer>[0]) => ask(spec).body as QueryResult;
  const refusal = (spec: Parameters<typeof answer>[0]) => {
    const r = ask(spec);
    return [r.status, (r.body as { error: { message: string } }).error.message];
  };
  const failed = TRACES.filter((t) => t.status === 'error');

  it('answers every trace and span measure the Add chart form offers, by every dimension of its grain', () => {
    expect(TRACE_MEASURES).toHaveLength(24);
    for (const m of TRACE_MEASURES) {
      const first = TRACE_BYS.find((b) => b.grain === m.grain)!.name;
      const r = ask({ measures: [m.name], by: [first], interval: 'hour' });
      expect(r.status, m.name).toBeUndefined();
      const got = r.body as QueryResult;
      expect(got.rows.length, m.name).toBeGreaterThan(0);
      expect(got.rows.some((x) => (x.values[0] ?? 0) > 0), m.name).toBe(true);
      expect(got.columns.map((c) => [c.name, c.kind]), m.name).toEqual([[first, 'key'], ['hour', 'time'], [m.name, 'measure']]);
      expect(got.columns[2].unit, m.name).toBe(m.unit);
      expect(typeof (ask({ measures: [m.name] }).body as QueryResult).totals.values[0], m.name).toBe('number');
    }
    for (const b of TRACE_BYS) {
      const got = body({ measures: [b.grain], by: [b.name] });
      expect(got.rows.length, b.name).toBeGreaterThan(0);
      // Every key adds up to the grain's count: no trace or step is lost or counted twice.
      expect(got.rows.reduce((n, r) => n + r.values[0]!, 0), b.name).toBe(body({ measures: [b.grain] }).totals.values[0]);
    }
    // A count adds up across keys, a rate or a percentile does not.
    expect(body({ measures: ['traces', 'trace_error_rate', 'trace_duration_p95_ms'] }).columns.map((c) => c.additive)).toEqual([true, false, false]);
  });

  it('counts what the Traces list lists, and the steps their pages show', () => {
    const totals = (...measures: string[]) => body({ measures }).totals.values;
    expect(totals('traces', 'failed_traces', 'trace_error_rate')).toEqual([30, failed.length, failed.length / 30]);
    expect(totals('trace_cost_usd')[0]).toBeCloseTo(TRACES.reduce((n, t) => n + t.cost_usd, 0), 6);
    expect(totals('sessions', 'users')).toEqual([new Set(TRACES.map((t) => t.session_id).filter(Boolean)).size, 3]);
    // A trace's row says how many steps it has: five, and the failed refund in a trace that failed.
    expect(totals('spans')[0]).toBe(TRACES.reduce((n, t) => n + t.spans, 0));
    expect(totals('tool_calls', 'failed_tool_calls', 'failed_spans', 'retrievals')).toEqual([30 + failed.length, failed.length, failed.length + 1, 30]);
    const names = body({ measures: ['traces'], by: ['trace_name'] });
    expect(Object.fromEntries(names.rows.map((r) => [r.keys[0], r.values[0]]))).toEqual({
      'invoke_agent support-bot': 10, 'invoke_agent shop-search': 9, 'invoke_agent pr-reviewer': 5, 'invoke_agent ide-assist': 5, 'shop.search': 1,
    });
    // The highest first.
    expect(names.rows.map((r) => r.values[0])).toEqual([10, 9, 5, 5, 1]);
    expect(body({ measures: ['spans'], by: ['span_type'] }).rows.map((r) => r.keys[0]).sort()).toEqual(['agent', 'generation', 'retriever', 'tool']);
    expect(Object.fromEntries(body({ measures: ['tool_calls', 'tool_error_rate'], by: ['tool'], where: 'status:error' }).rows.map((r) => [r.keys[0], r.values])))
      .toEqual({ lookup_order: [failed.length, 0], refund: [failed.length, 1], '': [0, 0] });
  });

  it("filters with the trace list's keys, buckets, compares and folds as the ledger's answer does", () => {
    expect(body({ measures: ['traces'], where: 'status:error' }).totals.values).toEqual([failed.length]);
    expect(body({ measures: ['traces'], where: 'agent:shop-search -status:error' }).totals.values)
      .toEqual([TRACES.filter((t) => t.agents[0] === 'shop-search' && t.status !== 'error').length]);
    const hourly = body({ measures: ['traces'], by: ['trace_name'], interval: 'hour' });
    expect(hourly.rows.every((r) => r.keys.length === 2 && /:00:00Z$/.test(r.keys[1]))).toBe(true);
    expect(hourly.rows.reduce((n, r) => n + r.values[0]!, 0)).toBe(30);
    const folded = body({ measures: ['traces'], by: ['trace_name'], limit: 1 });
    expect(folded.rows.map((r) => [r.keys[0], r.values[0]])).toEqual([['invoke_agent support-bot', 10], ['_other', 20]]);
    // The day before holds no trace: every key had none then, and the change is the whole value.
    const cmp = body({ measures: ['traces', 'trace_duration_p95_ms'], by: ['trace_name'], compare: 'previous' });
    expect(cmp.rows.map((r) => [r.previous, r.delta![0]])).toEqual([[[0, null], 10], [[0, null], 9], [[0, null], 5], [[0, null], 5], [[0, null], 1]]);
    // A percentile of no trace is no value, and so is its change.
    expect(cmp.rows.every((r) => r.delta![1] === null)).toBe(true);
    // A window with no trace in it: the counts are 0, and a percentile has no value.
    const before = { since: new Date(AGENT_START - 72 * 3_600_000).toISOString(), until: new Date(AGENT_START - 48 * 3_600_000).toISOString() };
    expect((answer({ ...before, measures: ['traces', 'trace_cost_usd', 'trace_duration_p50_ms'], by: ['user'] }, now).body as QueryResult))
      .toMatchObject({ rows: [], totals: { keys: [], values: [0, 0, null] } });
    // The project with nothing in it has no trace either.
    expect((ask({ measures: ['spans', 'step_latency_p95_ms'], by: ['tool'] }, true).body as QueryResult)).toMatchObject({ rows: [], totals: { values: [0, null] } });
  });

  it('refuses what the server refuses of a query of traces, in its words', () => {
    expect(refusal({ measures: ['traces'], by: ['operation'] }))
      .toEqual([400, 'dimension operation is not in the traces grain; its dimensions are: environment, release, session, tenant, trace_name, user']);
    expect(refusal({ measures: ['spans'], by: ['trace_name'] })[1])
      .toBe('dimension trace_name is not in the spans grain; its dimensions are: agent, environment, level, model, operation, service, span_name, span_type, status, tool');
    expect(refusal({ measures: ['traces', 'calls'] })).toEqual([400, 'traces reads traces and calls reads attempts; one query reads one grain']);
    expect(refusal({ measures: ['traces', 'spans'] })).toEqual([400, 'traces reads traces and spans reads spans; one query reads one grain']);
    expect(refusal({ measures: ['traces'], grain: 'spans' })).toEqual([400, 'traces reads traces, not spans']);
    expect(refusal({ measures: ['failed_calls'], grain: 'traces' })).toEqual([400, 'failed_calls reads calls, not traces']);
    expect(refusal({ measures: ['traces'], where: 'vendor:fake-a' })[1]).toMatch(/^unknown key "vendor": the keys are name, user, /);
    expect(refusal({ measures: ['traces', 'nope'] })).toEqual([400, 'unknown measure "nope"']);
    expect(refusal({ measures: ['traces'], by: ['trace_name', 'user', 'session'] })).toEqual([400, 'by takes at most two dimensions']);
    // A ledger query is refused as before.
    expect(refusal({ measures: ['calls'], grain: 'steps' as never })).toEqual([400, 'grain must be attempts, calls, traces or spans, got "steps"']);
  });
});

describe("the demo fixture's values that are missing", () => {
  const now = NOW.getTime();
  const ask = (spec: Parameters<typeof answer>[0]) => answer({ since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', ...spec }, now).body as QueryResult;

  it('answers no time to first token for a model that streams nothing, ranked as the server ranks it', () => {
    // The calls through the gateway: an app that calls its vendor itself streams on any model.
    const rows = ask({ measures: ['ttft_p95_ms', 'calls'], by: ['model'], compare: 'previous', where: 'source:gateway' }).rows;
    const of = Object.fromEntries(rows.map((r) => [r.keys[0], r]));
    // Only large-1 streams: the other models made calls, and have no time to first token to say.
    expect(Object.keys(of).sort()).toEqual(['embed-1', 'large-1', 'mid-1', 'small-1', 'small-2']);
    expect(of['large-1'].values[0]).toBeGreaterThan(0);
    for (const model of ['embed-1', 'mid-1', 'small-1', 'small-2']) {
      expect([of[model].values[0], of[model].previous![0], of[model].delta![0]], model).toEqual([null, null, null]);
      expect(of[model].values[1], model).toBeGreaterThan(0);
    }
    // The highest first puts the keys with no value first, as Postgres does; the lowest first puts them last.
    expect(rows.map((r) => r.keys[0])).toEqual(['embed-1', 'mid-1', 'small-1', 'small-2', 'large-1']);
    expect(ask({ measures: ['ttft_p95_ms'], by: ['model'], order: 'ttft_p95_ms', where: 'source:gateway' }).rows.map((r) => r.keys[0]))
      .toEqual(['large-1', 'embed-1', 'mid-1', 'small-1', 'small-2']);
    // The total is over what streamed, so it has a value.
    expect(ask({ measures: ['ttft_p50_ms'] }).totals.values[0]).toBeGreaterThan(0);
    expect(ask({ measures: ['ttft_p50_ms'], where: 'model:embed-1' }).totals.values).toEqual([null]);
  });
});

describe('the readers by column', () => {
  const bks = buckets('2026-11-24T08:00:00Z', '2026-11-24T11:00:00Z', 'hour');
  const cols = (by: boolean, ...measures: [string, boolean][]): QueryResult['columns'] => [
    ...(by ? [{ name: 'vendor', kind: 'key' as const }] : []),
    { name: 'hour', kind: 'time' as const },
    ...measures.map(([name, additive]) => ({ name, kind: 'measure' as const, unit: additive ? 'count' : 'ratio', additive })),
  ];
  const res = (columns: QueryResult['columns'], rows: QueryRow[], totals: QueryRow = { keys: [], values: [] }): QueryResult =>
    ({ columns, rows, totals, filters: [], source: 'raw', approximate: false });

  it('finds a measure among the values by its column', () => {
    const r = res(cols(true, ['calls', true], ['error_rate', false]), []);
    expect(measureAt(r, 'calls')).toBe(0);
    expect(measureAt(r, 'error_rate')).toBe(1);
    // A measure the answer does not name, or none asked for, is the first.
    expect(measureAt(r, 'cost_usd')).toBe(0);
    expect(measureAt(r)).toBe(0);
  });

  it('reads an answer with no grouping as one line, keyed by nothing', () => {
    const r = res(cols(false, ['calls', true]), [
      { keys: ['2026-11-24T08:00:00Z'], values: [5] },
      { keys: ['2026-11-24T10:00:00Z'], values: [7] },
    ]);
    expect(linesFrom(r, bks)).toEqual([{ key: '', values: [5, 0, 7] }]);
  });

  it('reads the asked measure of several, one line per key, Others last', () => {
    const r = res(cols(true, ['calls', true], ['error_rate', false]), [
      { keys: ['_other', '2026-11-24T08:00:00Z'], values: [9, 0.5] },
      { keys: ['fake-a', '2026-11-24T08:00:00Z'], values: [5, 0.1] },
      { keys: ['fake-a', '2026-11-24T10:00:00.000Z'], values: [7, null] },
      { keys: ['fake-b', '2026-11-24T09:00:00Z'], values: [2, 0.25] },
      { keys: ['fake-b', '2026-11-25T09:00:00Z'], values: [4, 0.75] },
    ]);
    expect(linesFrom(r, bks, 'calls')).toEqual([
      { key: 'fake-a', values: [5, 0, 7] },
      { key: 'fake-b', values: [0, 2, 0] },
      { key: '_other', values: [9, 0, 0] },
    ]);
    // A measure that does not add up has a gap where a bucket has no row or no value, never a 0.
    expect(linesFrom(r, bks, 'error_rate')).toEqual([
      { key: 'fake-a', values: [0.1, null, null] },
      { key: 'fake-b', values: [null, 0.25, null] },
      { key: '_other', values: [0.5, null, null] },
    ]);
  });

  it('reads an answer that names no column as a key and a time', () => {
    const r = res([], [{ keys: ['fake-a', '2026-11-24T09:00:00Z'], values: [3] }, { keys: ['2026-11-24T08:00:00Z'], values: [1] }]);
    expect(linesFrom(r, bks)).toEqual([{ key: 'fake-a', values: [0, 3, 0] }, { key: '', values: [1, 0, 0] }]);
  });

  it('reads the window before from the same rows, when asked', () => {
    const r = res(cols(false, ['calls', true], ['error_rate', false]), [
      { keys: ['2026-11-24T08:00:00Z'], values: [5, 0.1], previous: [4, 0.2], delta: [1, -0.1] },
      { keys: ['2026-11-24T10:00:00Z'], values: [7, 0.3], previous: [0, null], delta: [7, 0.3] },
    ]);
    expect(linesFrom(r, bks, 'calls', true)).toEqual([{ key: '', values: [4, 0, 0] }]);
    expect(linesFrom(r, bks, 'error_rate', true)).toEqual([{ key: '', values: [0.2, null, null] }]);
    // The values themselves are untouched by it.
    expect(linesFrom(r, bks, 'calls')).toEqual([{ key: '', values: [5, 0, 7] }]);
  });

  it('reads the totals of a measure, with the window before when the answer has it', () => {
    const c = cols(true, ['calls', true], ['error_rate', false]);
    expect(totalOf(res(c, [], { keys: [], values: [40, 0.02] }), 'error_rate')).toEqual({ value: 0.02 });
    expect(totalOf(res(c, [], { keys: [], values: [40, 0.02], previous: [30, 0.04], delta: [10, -0.02] }), 'error_rate')).toEqual({ value: 0.02, previous: 0.04 });
    expect(totalOf(res(c, [], { keys: [], values: [40, 0.02], previous: [30, null] }), 'error_rate')).toEqual({ value: 0.02 });
    expect(totalOf(res(c, []), 'calls')).toEqual({ value: 0 });
    // A total the answer has no value for is none, not 0: no call of the window has an error rate to read.
    expect(totalOf(res(c, [], { keys: [], values: [0, null] }), 'error_rate')).toEqual({ value: null });
    expect(totalOf(res(c, [], { keys: [], values: [0, null], previous: [30, 0.04] }), 'error_rate')).toEqual({ value: null, previous: 0.04 });
  });

  it('keeps a null value null in the table, ranked after the keys that have one', () => {
    const c = cols(true, ['ttft_p95_ms', false]);
    const r = res(c, [
      { keys: ['_other'], values: [300] }, { keys: ['embed-1'], values: [null], previous: [null], delta: [null] },
      { keys: ['large-1'], values: [420], previous: [400], delta: [20] }, { keys: ['small-1'], values: [0] },
    ], { keys: [], values: [380] });
    // A key with no value is not a key at 0: it comes after every key that has one, and Others stays last.
    expect(tableFrom(r, false, 'ttft_p95_ms')).toEqual([
      { key: 'large-1', label: 'large-1', value: 420, previous: 400, delta: 20, share: null },
      { key: 'small-1', label: 'small-1', value: 0, share: null },
      { key: 'embed-1', label: 'embed-1', value: null, share: null },
      { key: '_other', label: 'Others', value: 300, share: null },
    ]);
    // Of a measure that adds up it has no share either, and it is no part of the sum.
    const calls = res(cols(true, ['calls', true]), [{ keys: ['a'], values: [null] }, { keys: ['b'], values: [3] }, { keys: ['c'], values: [1] }]);
    expect(tableFrom(calls).map((x) => [x.key, x.value, x.share])).toEqual([['b', 3, 0.75], ['c', 1, 0.25], ['a', null, null]]);
    expect(changeText(tableFrom(r, false, 'ttft_p95_ms')[2])).toBe('');
    // A value there is none of is written as the dash every empty cell shows.
    expect([formatValue(null, 'ms'), formatValue(null, 'ratio'), formatValue(0, 'ms')]).toEqual(['–', '–', '0\u00a0ms']);
  });

  it('reads the table of the asked measure', () => {
    const r: QueryResult = {
      columns: [{ name: 'vendor', kind: 'key' }, { name: 'calls', kind: 'measure', unit: 'count', additive: true },
        { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true }],
      rows: [{ keys: ['fake-a'], values: [30, 3], previous: [20, 1], delta: [10, 2] }, { keys: ['fake-b'], values: [10, 1] }],
      totals: { keys: [], values: [40, 4] }, filters: [], source: 'raw', approximate: false,
    };
    expect(tableFrom(r, true, 'cost_usd')).toEqual([
      { key: 'fake-a', label: 'fake-a', value: 3, share: 0.75, previous: 1, delta: 2 },
      { key: 'fake-b', label: 'fake-b', value: 1, share: 0.25 },
    ]);
    // Without a measure, the first, as before.
    expect(tableFrom(r).map((x) => x.value)).toEqual([30, 10]);
  });
});

describe('the drill-through query', () => {
  const W = { since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' };

  it('is what the link holds', () => {
    const o = { where: 'operation:support.*', by: ['vendor'], keys: ['fake-a'], measure: 'errors', ...W };
    expect(drillQuery(o)).toEqual({ q: 'operation:support.* vendor:fake-a -status:ok', ...W });
    const e = encodeURIComponent;
    expect(drillHref(o)).toBe(`#/calls?q=${e('operation:support.* vendor:fake-a -status:ok')}&since=${e(W.since)}&until=${e(W.until)}`);
  });

  it('narrows to a bucket', () => {
    expect(drillQuery({ by: ['vendor'], keys: ['fake-a'], measure: 'calls', ...W, bucket: { start: '2026-11-24T09:00:00Z', interval: 'hour' } }))
      .toEqual({ q: 'vendor:fake-a', since: '2026-11-24T09:00:00Z', until: '2026-11-24T10:00:00Z' });
  });

  it('lists the other keys for Others, when it knows the named ones', () => {
    const o = { by: ['vendor'], keys: ['_other'], measure: 'cost_usd', ...W };
    expect(drillQuery({ ...o, others: ['fake-a', 'red owl'] }).q).toBe('-vendor:fake-a,"red owl"');
    expect(drillQuery({ ...o, where: 'op:a', measure: 'errors', others: ['fake-a'] }).q).toBe('op:a -vendor:fake-a -status:ok');
    // With no named keys, as before: no term, every call of the window.
    expect(drillQuery(o).q).toBe('');
    expect(drillQuery({ ...o, others: [] }).q).toBe('');
  });
});
