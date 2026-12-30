// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { QueryResult } from '../analytics/analytics';
import { answer } from '../analytics/fixtures';
import { groupOf, LIMIT, planFor, readAs, type Scope, shapeOf, whereOf, windowOf } from './plan';
import { type ChartDef, everyKey, keyed, presetNamed, PRESETS } from './presets';

const NOW = new Date('2026-11-24T10:20:00Z');
const WEEK = windowOf({ range: '7d' }, NOW);
// under is the scope of a preset under a grouping: undefined is its own default.
const under = (name: string, by?: string | null): Scope => ({ ...WEEK, by: by === undefined ? (presetNamed(name)!.by ?? null) : by });
const sides = (name: string, by?: string | null) => planFor(presetNamed(name)!, under(name, by)).requests
  .map((r) => `${r.spec.grain === 'calls' ? 'C' : 'A'} [${r.spec.measures!.join(', ')}]${r.spec.by ? ` by ${r.spec.by.join(',')}` : ''}`);

describe('the window of a range', () => {
  it('is whole buckets that end after now', () => {
    expect(WEEK).toEqual({ since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z', interval: 'day' });
    expect(windowOf({ range: '24h' }, NOW)).toEqual({ since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', interval: 'hour' });
    expect(windowOf({ range: '7d', since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z' }, NOW))
      .toEqual({ since: '2026-11-01T00:00:00Z', until: '2026-11-11T00:00:00Z', interval: 'day' });
  });
});

describe('the plan of a dashboard', () => {
  it('turns each preset into the fewest requests of its table: two, and three where it mixes chart kinds', () => {
    expect(sides('overview')).toEqual(['C [calls, cost_usd, error_rate, call_latency_p95_ms, fallback_rate]', 'A [calls, input_tokens, output_tokens]']);
    // Cost and tokens asks three answers: the keys of its grouping over time (the stacked bars, and with them the
    // sums over every call, tokens in and out and wasted cost, which are those keys added up), the models over the
    // range (the bar list), and every call over time on the calls grain (cost per call, which no sum of keys gives).
    expect(sides('cost-and-tokens')).toEqual([
      'A [cost_usd, reasoning_tokens, input_tokens, output_tokens, wasted_cost_usd] by operation', 'A [cost_usd] by model',
      'C [cost_usd, cost_per_call_usd]']);
    expect(planFor(presetNamed('cost-and-tokens')!, under('cost-and-tokens')).reads).toEqual({ tokens: 'whole', wasted_cost_usd: 'whole' });
    const [, models] = planFor(presetNamed('cost-and-tokens')!, under('cost-and-tokens')).requests;
    expect(models.spec.interval).toBeUndefined();
    expect(sides('latency')).toEqual([
      'A [calls, latency_p50_ms, latency_p95_ms, latency_p99_ms, ttft_p50_ms, ttft_p95_ms] by model', 'C [calls, call_latency_p95_ms] by model']);
    expect(sides('errors')).toEqual(['C [calls, error_rate, failed_calls, fallback_rate] by operation', 'A [calls, errors, wasted_cost_usd, truncated_share] by operation']);
    expect(sides('vendors')).toEqual(['C [calls, cost_usd, error_rate, fallback_rate] by vendor', 'A [calls, latency_p95_ms, price_drift] by vendor']);
    expect(sides('cache')).toEqual([
      'A [calls, cache_share, cache_savings_usd, cache_write_premium_usd, cache_read_tokens, cache_write_tokens] by operation', 'A [calls] by cache_status']);
    expect(sides('agents')).toEqual(['C [cost_usd, calls, error_rate, call_latency_p95_ms, cost_per_call_usd] by caller', 'A [cost_usd, output_tokens] by caller']);
  });

  it('never needs more than two requests for a preset, whatever the grouping, and three for the one that mixes chart kinds', () => {
    for (const d of PRESETS) for (const by of [undefined, null, 'vendor', 'cache_status', 'model']) {
      expect(sides(d.name, by).length, `${d.name} by ${String(by)}`).toBeLessThanOrEqual(d.name === 'cost-and-tokens' ? 3 : 2);
    }
    // Grouped by model, its bar list of the models reads the answer of the stacked bars, the same measure and
    // grouping: each model's days added up. Two requests, as the presets that draw one kind of chart.
    expect(sides('cost-and-tokens', 'model')).toEqual([
      'A [cost_usd, reasoning_tokens, input_tokens, output_tokens, wasted_cost_usd] by model', 'C [cost_usd, cost_per_call_usd]']);
    expect(planFor(presetNamed('cost-and-tokens')!, under('cost-and-tokens', 'model')).reads).toEqual({ cost_by_model: 'range', tokens: 'whole', wasted_cost_usd: 'whole' });
    // With no grouping its two charts by the grouping join the ones over every call: three requests.
    expect(sides('cost-and-tokens', null)).toEqual(['C [cost_usd, cost_per_call_usd]', 'A [cost_usd] by model', 'A [cost_usd, input_tokens, output_tokens, reasoning_tokens, wasted_cost_usd]']);
    // The pinned chart keeps its grouping; grouped by it too, the whole dashboard is one request.
    expect(sides('cache', 'vendor')[1]).toBe('A [calls] by cache_status');
    expect(sides('cache', 'cache_status')).toHaveLength(1);
  });

  it('gives every request the window, the bucket, the limit and the order by its first measure', () => {
    const p = planFor(presetNamed('vendors')!, { ...under('vendors'), where: ' status:ok ' });
    expect(p.requests[0].spec).toEqual({
      grain: 'calls', measures: ['calls', 'cost_usd', 'error_rate', 'fallback_rate'], by: ['vendor'], where: 'status:ok',
      since: WEEK.since, until: WEEK.until, interval: 'day', limit: LIMIT, order: '-calls',
    });
    // The attempts request names no grain: it is the server's default.
    expect(p.requests[1].spec.grain).toBeUndefined();
    expect(p.requests.map((r) => r.id)).toEqual([...new Set(p.requests.map((r) => r.id))]);
    expect(p.buckets).toHaveLength(7);
    expect(p.of).toEqual({ calls: p.requests[0].id, cost_usd: p.requests[0].id, error_rate: p.requests[0].id, latency_p95_ms: p.requests[1].id,
      fallback_rate: p.requests[0].id, price_drift: p.requests[1].id });
  });

  it('asks the window before only when the scope compares', () => {
    expect(planFor(presetNamed('overview')!, under('overview')).requests.every((r) => r.spec.compare === undefined)).toBe(true);
    expect(planFor(presetNamed('overview')!, { ...under('overview'), compare: true }).requests.map((r) => r.spec.compare)).toEqual(['previous', 'previous']);
  });

  it("plans a stored dashboard: each chart's own grouping and filter, one request per kind", () => {
    const own = keyed([
      { title: 'Cost by model', type: 'line', span: 2, query: { measures: ['cost_usd'], by: ['model'], where: 'operation:support.*', window: '7d', limit: 3 } },
      { title: 'Error rate', type: 'number', span: 1, query: { measures: ['error_rate'], where: 'operation:support.*' } },
      { title: 'Calls by vendor', type: 'bar', span: 1, query: { measures: ['calls'], by: ['vendor'], where: 'operation:support.*' } },
      { title: 'Traces', type: 'line', span: 1, query: { measures: ['trace_cost_usd'], by: ['trace_name'] } },
    ]);
    const p = planFor({ lead: 'calls', charts: own }, { ...WEEK, where: 'vendor:fake-a' });
    expect(p.requests.map((r) => r.spec)).toEqual([
      { measures: ['calls', 'cost_usd'], by: ['model'], where: 'vendor:fake-a operation:support.*', since: WEEK.since, until: WEEK.until, interval: 'day', limit: LIMIT, order: '-calls' },
      // A number and a bar list read the window, not buckets: no interval.
      { grain: 'calls', measures: ['calls', 'error_rate'], where: 'vendor:fake-a operation:support.*', since: WEEK.since, until: WEEK.until, limit: LIMIT, order: '-calls' },
      { measures: ['calls'], by: ['vendor'], where: 'vendor:fake-a operation:support.*', since: WEEK.since, until: WEEK.until, limit: LIMIT, order: '-calls' },
      // A trace measure asks its own grain and takes no ledger lead.
      { grain: 'traces', measures: ['trace_cost_usd'], by: ['trace_name'], where: 'vendor:fake-a', since: WEEK.since, until: WEEK.until, interval: 'day', limit: LIMIT, order: '-trace_cost_usd' },
    ]);
    // The dashboard's Group by regroups every chart, so the number and the bar list now share a request; null
    // ungroups them.
    expect(planFor({ lead: 'calls', charts: own.slice(0, 3) }, { ...WEEK, by: 'vendor' }).requests.map((r) => r.spec.by)).toEqual([['vendor'], ['vendor']]);
    expect(planFor({ lead: 'calls', charts: own.slice(0, 3) }, { ...WEEK, by: null }).requests.map((r) => r.spec.by)).toEqual([undefined, undefined]);
  });

  it('leads a request only with a measure its grain reads', () => {
    const own = keyed([
      { title: 'Error rate', type: 'line', span: 1, query: { measures: ['error_rate'] } },
      { title: 'Errors', type: 'line', span: 1, query: { measures: ['errors'] } },
    ]);
    // The lead is a calls measure: the attempts request cannot ask it, and ranks by its own first measure.
    expect(planFor({ lead: 'error_rate', charts: own }, WEEK).requests.map((r) => [r.spec.grain, r.spec.measures, r.spec.order])).toEqual([
      ['calls', ['error_rate'], '-error_rate'], [undefined, ['errors'], '-errors']]);
    for (const r of planFor({ lead: 'error_rate', charts: own }, WEEK).requests) expect(answer(r.spec, NOW.getTime()).status).toBeUndefined();
    // A trace measure leads no ledger request either.
    expect(planFor({ lead: 'trace_cost_usd', charts: own.slice(1) }, WEEK).requests[0].spec.measures).toEqual(['errors']);
  });

  it('groups a chart by its own dimension, the scope\'s, or nothing', () => {
    const c: ChartDef = { key: 'c1', title: 'Cost', type: 'line', span: 1, query: { measures: ['cost_usd'], by: ['model'] } };
    expect(groupOf(c, WEEK)).toBe('model');
    expect(groupOf(c, { ...WEEK, by: 'vendor' })).toBe('vendor');
    expect(groupOf(c, { ...WEEK, by: null })).toBeUndefined();
    expect(groupOf({ ...c, pinned: true }, { ...WEEK, by: 'vendor' })).toBe('model');
    // A chart of several measures is one line per measure: it is never grouped, by its own dimension or the dashboard's.
    const two: ChartDef = { ...c, query: { measures: ['error_rate', 'fallback_rate'], by: ['model'] } };
    expect([groupOf(two, WEEK), groupOf(two, { ...WEEK, by: 'vendor' }), groupOf({ ...two, pinned: true }, WEEK)]).toEqual([undefined, undefined, undefined]);
    expect(whereOf(c, WEEK)).toBe('');
    expect(whereOf({ ...c, query: { ...c.query, where: ' op:a ' } }, { ...WEEK, where: 'status:ok ' })).toBe('status:ok op:a');
  });

  it("keeps a chart's own grouping when the dashboard's is no dimension of its grain", () => {
    const own = keyed([
      { title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } },
      { title: 'Traces', type: 'line', span: 1, query: { measures: ['traces'], by: ['trace_name'] } },
      { title: 'Trace cost', type: 'line', span: 1, query: { measures: ['trace_cost_usd'] } },
      { title: 'Steps', type: 'line', span: 1, query: { measures: ['spans'], by: ['span_type'] } },
    ]);
    const by = (group: string | null) => planFor({ lead: 'calls', charts: own }, { ...WEEK, by: group }).requests.map((r) => [r.spec.grain, r.spec.by]);
    // The traces grain has no operation and no vendor: those charts stay as saved. The spans grain has operation.
    expect(by('operation')).toEqual([[undefined, ['operation']], ['traces', ['trace_name']], ['traces', undefined], ['spans', ['operation']]]);
    expect(by('vendor')).toEqual([[undefined, ['vendor']], ['traces', ['trace_name']], ['traces', undefined], ['spans', ['span_type']]]);
    // Group by: Nothing still ungroups every chart.
    expect(by(null)).toEqual([[undefined, undefined], ['traces', undefined], ['spans', undefined]]);
    expect(groupOf(own[1], { ...WEEK, by: 'operation' })).toBe('trace_name');
    expect(groupOf(own[2], { ...WEEK, by: 'operation' })).toBeUndefined();
    // A ledger chart under a dimension only the trace grains have keeps its own too.
    expect(groupOf({ ...own[0], query: { measures: ['calls'], by: ['model'] } }, { ...WEEK, by: 'span_type' })).toBe('model');
    // A chart that names its grain is read by it, whatever its measure.
    expect(groupOf({ ...own[0], query: { grain: 'spans', measures: ['spans'], by: ['tool'] } }, { ...WEEK, by: 'vendor' })).toBe('tool');
  });

  it('plans a chart of several measures with no grouping, in a request of its own under a Group by', () => {
    const own = keyed([
      { title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } },
      { title: 'Rates', type: 'line', span: 1, query: { measures: ['error_rate', 'fallback_rate'], by: ['model'] } },
    ]);
    const specs = (scope: Scope) => planFor({ lead: 'calls', charts: own }, scope).requests.map((r) => [r.spec.measures, r.spec.by]);
    // A ratio is never asked per key and added up: the chart's request has no by, whatever the dashboard's is.
    expect(specs({ ...WEEK, by: 'operation' })).toEqual([[['calls'], ['operation']], [['calls', 'error_rate', 'fallback_rate'], undefined]]);
    expect(specs(WEEK)).toEqual([[['calls', 'error_rate', 'fallback_rate'], undefined]]);
    // Overview's Tokens chart leaves the grouped request: still two requests, the second not split.
    expect(sides('overview', 'vendor')).toEqual(['C [calls, cost_usd, error_rate, call_latency_p95_ms, fallback_rate] by vendor', 'A [calls, input_tokens, output_tokens]']);
  });

  it('is answered by the demo for every preset', () => {
    for (const d of PRESETS) for (const r of planFor(d, { ...under(d.name), compare: true }).requests) {
      const out = answer(r.spec, NOW.getTime());
      expect(out.status, `${d.name} ${r.id}: ${JSON.stringify(out.body)}`).toBeUndefined();
      expect((out.body as QueryResult).rows.length).toBeGreaterThan(0);
    }
  });

  it('names the same keys in both requests of a preset, so the cards agree on them', () => {
    const keysOf = (spec: Parameters<typeof answer>[0]) => {
      const res = answer(spec, NOW.getTime()).body as QueryResult;
      return [...new Set(res.rows.map((r) => r.keys[0]))];
    };
    // Overview's second request is its Tokens chart's alone, which is never split: it has no keys to agree on. Cost
    // and tokens has one request by its grouping; its others are by model or not split.
    for (const d of PRESETS.filter((x) => x.name !== 'cache' && x.name !== 'overview' && x.name !== 'cost-and-tokens')) {
      const [one, two] = planFor(d, under(d.name, d.by ?? 'operation')).requests;
      expect(keysOf(two.spec), d.name).toEqual(keysOf(one.spec));
    }
  });
});

describe('the charts of Cost and tokens', () => {
  const d = presetNamed('cost-and-tokens')!;
  const chartOf = (key: string) => d.charts.find((c) => c.key === key)!;

  it('follow the grouping only where a chart is the parts of a sum', () => {
    const scope = under('cost-and-tokens');
    expect(d.charts.map((c) => [c.key, groupOf(c, scope) ?? null])).toEqual([
      ['cost_usd', 'operation'], ['cost_by_model', 'model'], ['tokens', null], ['cost_per_call_usd', null], ['reasoning_tokens', 'operation'],
      ['wasted_cost_usd', null],
    ]);
    // Group by vendor moves the stacked bars, and leaves the models' list and the trends as they are.
    expect(d.charts.map((c) => groupOf(c, { ...scope, by: 'vendor' }) ?? null)).toEqual(['vendor', 'model', null, null, 'vendor', null]);
  });

  it('the bar list has a row per model over the range, and a trend is one line for every call', () => {
    const scope = under('cost-and-tokens');
    const p = planFor(d, scope);
    const shape = (key: string) => shapeOf(chartOf(key), scope, answer(p.requests.find((r) => r.id === p.of[key])!.spec, NOW.getTime()).body as QueryResult, p.buckets);
    const models = shape('cost_by_model');
    expect(models).toMatchObject({ by: 'model', unit: 'usd', lines: [] });
    expect(models.rows.length).toBeGreaterThan(1);
    // The answer ranks the models by cost, the measure the list draws: the largest first.
    const values = models.rows.filter((r) => r.key !== '_other').map((r) => r.value ?? 0);
    expect(values).toEqual([...values].sort((a, b) => b - a));
    for (const key of ['cost_per_call_usd', 'wasted_cost_usd']) {
      const s = shape(key);
      expect(s.by, key).toBeUndefined();
      expect(s.lines.map((l) => [l.key, l.label]), key).toEqual([['', chartOf(key).title]]);
      // The line is not flat on zero: the demo has a value in every day.
      expect(s.lines[0].points.filter((v) => (v ?? 0) > 0).length, key).toBeGreaterThan(3);
    }
  });
});

describe('a chart that reads another chart\'s answer', () => {
  const d = presetNamed('cost-and-tokens')!;
  const chartOf = (key: string) => d.charts.find((c) => c.key === key)!;
  // alone is what the chart draws from a request of its own, as it was asked before charts shared answers.
  const alone = (key: string, scope: Scope) => {
    const p = planFor({ lead: d.lead, charts: [chartOf(key)] }, scope);
    return shapeOf(chartOf(key), scope, answer(p.requests[0].spec, NOW.getTime()).body as QueryResult, p.buckets);
  };
  const shared = (key: string, scope: Scope) => {
    const p = planFor(d, scope);
    const res = answer(everyKey(p.requests).find((r) => r.id === p.of[key])!.spec, NOW.getTime()).body as QueryResult;
    return { p, res, shape: shapeOf(chartOf(key), scope, res, p.buckets) };
  };
  // The demo rounds each value it answers, as the server does: a sum of rounded parts is the whole to four places.
  const near = (a: (number | null)[], b: (number | null)[]) => a.forEach((v, i) => expect(v ?? 0).toBeCloseTo(b[i] ?? 0, 4));

  it('draws a sum over every call from the answer split by the grouping: the keys of each bucket added up', () => {
    for (const compare of [false, true]) {
      const scope = { ...under('cost-and-tokens'), compare };
      for (const key of ['tokens', 'wasted_cost_usd']) {
        const { res, shape } = shared(key, scope);
        // The answer it reads is split by operation; the chart is not.
        expect(res.columns[0]).toMatchObject({ kind: 'key', name: 'operation' });
        const own = alone(key, scope);
        expect(shape.by, key).toBeUndefined();
        expect(shape.lines.map((l) => [l.key, l.label]), key).toEqual(own.lines.map((l) => [l.key, l.label]));
        shape.lines.forEach((l, i) => near(l.points, own.lines[i].points));
        expect(shape.total, key).toBeCloseTo(own.total!, 4);
        expect(shape.previous ?? null, key).toEqual(own.previous === undefined ? null : expect.closeTo(own.previous, 4));
        if (compare && key === 'wasted_cost_usd') near(shape.before!, own.before!);
      }
    }
  });

  it('draws a bar list from the answer over time of the same measure and grouping: the buckets of each key added up', () => {
    const scope = under('cost-and-tokens', 'model');
    const { res, shape, p } = shared('cost_by_model', scope);
    expect(res.columns.map((c) => c.kind).slice(0, 2)).toEqual(['key', 'time']);
    expect(p.requests.filter((r) => r.spec.by?.[0] === 'model')).toHaveLength(1);
    const own = alone('cost_by_model', scope);
    expect(shape).toMatchObject({ by: 'model', unit: 'usd', lines: [] });
    expect(shape.rows.map((r) => r.key)).toEqual(own.rows.map((r) => r.key));
    near(shape.rows.map((r) => r.value), own.rows.map((r) => r.value));
    expect(shape.total).toBeCloseTo(own.total!, 4);
  });

  it('reads an answer as it is when the chart asked for it itself', () => {
    const scope = under('cost-and-tokens');
    const { res } = shared('cost_usd', scope);
    expect(readAs(undefined, res)).toBe(res);
    // Added up, the keys leave one row per bucket and no key column; the totals are the answer's own.
    const whole = readAs('whole', res);
    expect(whole.columns.map((c) => c.kind)).toEqual(['time', ...res.columns.filter((c) => c.kind === 'measure').map(() => 'measure')]);
    expect(whole.rows).toHaveLength(new Set(res.rows.map((r) => r.keys[1])).size);
    expect(whole.totals).toBe(res.totals);
    // A measure that does not add up has no sum: the dash, never a number.
    const rate = answer({ grain: 'calls', measures: ['calls', 'error_rate'], by: ['operation'], since: WEEK.since, until: WEEK.until, interval: 'day' }, NOW.getTime()).body as QueryResult;
    expect(readAs('whole', rate).rows.every((r) => r.values[1] === null && typeof r.values[0] === 'number')).toBe(true);
    // Over the range, the keys past the list's limit are added to Others.
    const many = answer({ measures: ['calls'], by: ['operation'], since: WEEK.since, until: WEEK.until, interval: 'day', limit: 50 }, NOW.getTime()).body as QueryResult;
    const range = readAs('range', many);
    expect(range.columns.map((c) => c.kind)).toEqual(['key', 'measure']);
    expect(range.rows).toHaveLength(LIMIT + 1);
    expect(range.rows.at(-1)!.keys).toEqual(['_other']);
    expect(range.rows.reduce((s, r) => s + (r.values[0] ?? 0), 0)).toBeCloseTo(many.totals.values[0]!, 4);
    const ranked = range.rows.slice(0, LIMIT).map((r) => r.values[0] ?? 0);
    expect(ranked).toEqual([...ranked].sort((a, b) => b - a));
  });
});

describe('a count of distinct calls', () => {
  // The ledger of these tests is one call, c1, that was sent twice. serve answers a request as the server does
  // (internal/analytics/measures.go): attempts is the rows, and calls at the attempts grain is the distinct calls of
  // each key and bucket, so a call is counted once under every key and in every bucket an attempt of it has.
  type Attempt = { call: string; at: string; status: string; model: string };
  const [, , TUE, WED] = planFor({ lead: 'calls', charts: [] }, WEEK).buckets;
  const serve = (ledger: Attempt[], spec: { measures?: string[]; by?: string[]; interval?: string }): QueryResult => {
    const by = spec.by?.[0] as 'status' | 'model' | undefined;
    const value = (rows: Attempt[], m: string) => (m === 'calls' ? new Set(rows.map((a) => a.call)).size : rows.length);
    const groups = new Map<string, Attempt[]>();
    for (const a of ledger) {
      const keys = [...(by ? [a[by]] : []), ...(spec.interval ? [a.at] : [])];
      groups.set(JSON.stringify(keys), [...(groups.get(JSON.stringify(keys)) ?? []), a]);
    }
    return {
      columns: [
        ...(by ? [{ name: by, kind: 'key' as const }] : []), ...(spec.interval ? [{ name: 'time', kind: 'time' as const }] : []),
        ...spec.measures!.map((name) => ({ name, kind: 'measure' as const, unit: 'count', additive: true })),
      ],
      rows: [...groups].map(([keys, rows]) => ({ keys: JSON.parse(keys) as string[], values: spec.measures!.map((m) => value(rows, m)) })),
      totals: { keys: [], values: spec.measures!.map((m) => value(ledger, m)) },
      filters: [], source: 'raw', approximate: false,
    };
  };
  // drawn is what each chart of a dashboard draws from the answers its plan asks for.
  const drawn = (ledger: Attempt[], charts: ChartDef[]) => {
    const p = planFor({ lead: 'calls', charts }, WEEK);
    const shapes = charts.map((c) => shapeOf(c, WEEK, readAs(p.reads?.[c.key], serve(ledger, p.requests.find((r) => r.id === p.of[c.key])!.spec)), p.buckets, p.sides?.[c.key]));
    return { p, shapes };
  };

  it('is never added up from an answer split by a key: a retried call is one call on the line and in its total', () => {
    // The first attempt failed and the second answered, the same day: one call under each of two statuses.
    const retried: Attempt[] = [{ call: 'c1', at: TUE, status: 'error', model: 'large-1' }, { call: 'c1', at: TUE, status: 'ok', model: 'large-1' }];
    const charts = keyed([
      { title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } },
      { title: 'Attempts by status', type: 'line', span: 1, query: { measures: ['attempts'], by: ['status'] } },
    ]);
    const { p, shapes: [calls, attempts] } = drawn(retried, charts);
    expect(calls.total).toBe(1);
    expect(calls.lines).toHaveLength(1);
    expect(calls.lines[0].points.filter((v) => v)).toEqual([1]);
    // The chart asks its own answer, over every call; the split one is still drawn from its own.
    expect(p.requests.map((r) => r.spec.by)).toEqual([undefined, ['status']]);
    expect(p.reads).toBeUndefined();
    expect(attempts.lines.map((l) => [l.key, l.points.filter((v) => v)])).toEqual([['error', [1]], ['ok', [1]]]);
    // The calls that ran without a price are counted distinct too.
    const unpriced = keyed([
      { title: 'Unpriced calls', type: 'line', span: 1, query: { measures: ['unpriced_calls'] } },
      { title: 'Cost by vendor', type: 'line', span: 1, query: { measures: ['cost_usd'], by: ['vendor'] } },
    ]);
    expect(planFor({ lead: 'calls', charts: unpriced }, WEEK).requests).toHaveLength(2);
  });

  it('is never added up over the buckets of a key either: a bar list counts a call sent again the next day once', () => {
    const twoDays: Attempt[] = [{ call: 'c1', at: TUE, status: 'error', model: 'large-1' }, { call: 'c1', at: WED, status: 'ok', model: 'large-1' }];
    const charts = keyed([
      { title: 'Calls by model', type: 'bar', span: 1, query: { measures: ['calls'], by: ['model'] } },
      { title: 'Attempts by model', type: 'line', span: 1, query: { measures: ['attempts'], by: ['model'] } },
    ]);
    const { p, shapes: [calls] } = drawn(twoDays, charts);
    expect(calls.rows.map((r) => [r.key, r.value])).toEqual([['large-1', 1]]);
    expect(calls.total).toBe(1);
    expect(p.requests.map((r) => r.spec.interval)).toEqual([undefined, 'day']);
    expect(p.reads).toBeUndefined();
  });

  it("is never added up over the buckets of a split line either: a call sent again the next day is not two calls of its key", () => {
    const twoDays: Attempt[] = [{ call: 'c1', at: TUE, status: 'error', model: 'large-1' }, { call: 'c1', at: WED, status: 'ok', model: 'large-1' }];
    const byModel = (measure: string, grain?: 'calls') =>
      keyed([{ title: `${measure} by model`, type: 'line', span: 1, query: { ...(grain ? { grain } : {}), measures: [measure], by: ['model'] } }]);
    const { p, shapes: [calls] } = drawn(twoDays, byModel('calls'));
    // The line is the call in each day it has an attempt in, and the total the answer's own: one call.
    expect(calls.lines.map((l) => [l.key, l.points.filter((v) => v)])).toEqual([['large-1', [1, 1]]]);
    expect(calls.total).toBe(1);
    // No row says 2 calls of large-1: the number of a key over the window is the table query's, which the open chart asks.
    expect(calls.rows).toEqual([]);
    expect(p.sides).toEqual({ c1: 'attempts' });
    // Attempts are rows and add up: two of them.
    expect(drawn(twoDays, byModel('attempts')).shapes[0].rows.map((r) => [r.key, r.value])).toEqual([['large-1', 2]]);
    // At the calls grain a row is a call, in one bucket: the chart that asks for that grain keeps its sums, and so
    // does one that rides the calls request of its dashboard, which the plan says (sides).
    const one = serve([twoDays[0]], { measures: ['calls'], by: ['model'], interval: 'day' });
    const [own] = byModel('calls', 'calls');
    expect(shapeOf(own, WEEK, one, p.buckets).rows.map((r) => [r.key, r.value])).toEqual([['large-1', 1]]);
    const [rides] = byModel('calls');
    expect(shapeOf(rides, WEEK, one, p.buckets, 'calls').rows.map((r) => [r.key, r.value])).toEqual([['large-1', 1]]);
    expect(shapeOf(rides, WEEK, one, p.buckets).rows).toEqual([]);
    const mixed = planFor({ lead: 'calls', charts: keyed([...byModel('calls'), { title: 'Error rate', type: 'line', span: 1, query: { measures: ['error_rate'], by: ['model'] } }]) }, WEEK);
    expect(mixed.sides).toEqual({ c1: 'calls', c2: 'calls' });
  });

  it("says each measure's own total in a chart of several: the legend of a count is the answer's, not its buckets added up", () => {
    const twoDays: Attempt[] = [{ call: 'c1', at: TUE, status: 'error', model: 'large-1' }, { call: 'c1', at: WED, status: 'ok', model: 'large-1' }];
    const charts = keyed([{ title: 'Calls and attempts', type: 'line', span: 1, query: { measures: ['calls', 'attempts'] } }]);
    const { shapes: [both] } = drawn(twoDays, charts);
    expect(both.lines.map((l) => [l.key, l.points.filter((v) => v), l.total])).toEqual([['calls', [1, 1], 1], ['attempts', [1, 1], 2]]);
  });

  it('still shares an answer where a count adds up: the rows of the calls grain are one per call, and attempts are rows', () => {
    const split = { title: 'Failed calls by status', type: 'line' as const, span: 1 as const, query: { measures: ['failed_calls'], by: ['status'] } };
    const perCall = keyed([{ title: 'Calls', type: 'line', span: 1, query: { grain: 'calls', measures: ['calls'] } }, split]);
    const p = planFor({ lead: 'calls', charts: perCall }, WEEK);
    expect(p.requests.map((r) => [r.spec.grain, r.spec.by])).toEqual([['calls', ['status']]]);
    expect(p.reads).toEqual({ c1: 'whole' });
    const rows = keyed([
      { title: 'Attempts', type: 'line', span: 1, query: { measures: ['attempts'] } },
      { title: 'Errors by status', type: 'line', span: 1, query: { measures: ['errors'], by: ['status'] } },
    ]);
    expect(planFor({ lead: 'cost_usd', charts: rows }, WEEK).reads).toEqual({ c1: 'whole' });
  });
});

describe('what a chart draws', () => {
  const run = (name: string, key: string, scope: Scope) => {
    const d = presetNamed(name)!;
    const p = planFor(d, scope);
    const c = d.charts.find((x) => x.key === key)!;
    const res = answer(p.requests.find((r) => r.id === p.of[key])!.spec, NOW.getTime()).body as QueryResult;
    return { shape: shapeOf(c, scope, res, p.buckets), res, p };
  };

  it('is one line named by the chart when it is not split', () => {
    const { shape, res } = run('overview', 'cost_usd', { ...under('overview'), compare: true });
    expect(shape.lines.map((l) => [l.key, l.label, l.points.length])).toEqual([['', 'Cost', 7]]);
    expect(shape).toMatchObject({ unit: 'usd', additive: true, rows: [] });
    expect(shape.by).toBeUndefined();
    // The total is the answer's, for this chart's measure (the second of the request).
    expect(shape.total).toBe(res.totals.values[1]);
    expect(shape.previous).toBe(res.totals.previous![1]);
    expect(shape.lines[0].points.reduce<number>((s, v) => s + (v ?? 0), 0)).toBeCloseTo(shape.total!, 4);
    // Under compare a chart that is not split also has the window before, bucket by bucket: the comparison line.
    expect(shape.before).toHaveLength(7);
    expect(shape.before!.some((v) => (v ?? 0) > 0)).toBe(true);
    expect(run('overview', 'cost_usd', under('overview')).shape.before).toBeUndefined();
  });

  it('is one line per key when it is split, Others last and toned, with the rows of a measure that adds up', () => {
    const { shape } = run('cost-and-tokens', 'cost_usd', under('cost-and-tokens'));
    expect(shape.by).toBe('operation');
    expect(shape.lines).toHaveLength(LIMIT + 1);
    expect(shape.lines.at(-1)).toMatchObject({ key: '_other', label: 'Others', tone: 'other' });
    expect(shape.lines.slice(0, -1).every((l) => l.tone === undefined && l.label === l.key)).toBe(true);
    expect(shape.rows.map((r) => r.key)).toEqual(shape.lines.map((l) => l.key));
    expect(shape.rows.reduce((s, r) => s + (r.value ?? 0), 0)).toBeCloseTo(shape.total!, 4);
    expect(shape.previous).toBeUndefined();
    // A split chart has no comparison line, compare or not: nine lines are enough.
    expect(run('cost-and-tokens', 'cost_usd', { ...under('cost-and-tokens'), compare: true }).shape.before).toBeUndefined();
  });

  it('has gaps and no rows for a measure that does not add up', () => {
    const { shape } = run('agents', 'cost_per_call_usd', under('agents', 'operation'));
    expect(shape).toMatchObject({ unit: 'usd', additive: false, by: 'operation', rows: [] });
    expect(shape.lines).toHaveLength(LIMIT + 1);
    // The total of a ratio is the answer's own, never a sum of the lines.
    expect(shape.total).toBeGreaterThan(0);
    expect(shape.total).toBeLessThan(shape.lines.reduce((s, l) => s + l.points.reduce<number>((t, v) => t + (v ?? 0), 0), 0));
  });

  it('is one line per measure for a chart of several, the same under any grouping', () => {
    const grouped = run('overview', 'tokens', { ...under('overview'), by: 'vendor' });
    const plain = run('overview', 'tokens', under('overview'));
    expect(grouped.shape.lines.map((l) => [l.key, l.label])).toEqual([['input_tokens', 'Input tokens'], ['output_tokens', 'Output tokens']]);
    expect(grouped.shape.by).toBeUndefined();
    // Its answer has no key column: every line is the answer's own, not a sum over keys.
    expect(grouped.res.columns.filter((x) => x.kind === 'key')).toEqual([]);
    expect(grouped.shape.lines).toEqual(plain.shape.lines);
  });

  it('never adds up a ratio or a percentile across keys', () => {
    // Eight operations at 5% are 5%, not 40%.
    const c: ChartDef = { key: 'c1', title: 'Rates', type: 'line', span: 1, query: { measures: ['error_rate', 'fallback_rate'] } };
    const scope: Scope = { ...WEEK, by: 'operation' };
    const p = planFor({ lead: 'calls', charts: [c] }, scope);
    const res = answer(p.requests[0].spec, NOW.getTime()).body as QueryResult;
    const shape = shapeOf(c, scope, res, p.buckets);
    expect(shape.lines.map((l) => l.key)).toEqual(['error_rate', 'fallback_rate']);
    for (const l of shape.lines) for (const v of l.points) if (v !== null) expect(v).toBeLessThanOrEqual(1);
    expect(shape.lines[0].points).toEqual(res.rows.map((r) => r.values[1]));
  });

  it('totals what a chart of several measures draws when they add up: Tokens is input plus output', () => {
    const { shape, res } = run('overview', 'tokens', { ...under('overview'), compare: true });
    const at = (m: string) => res.columns.filter((c) => c.kind === 'measure').findIndex((c) => c.name === m);
    const [input, output] = [at('input_tokens'), at('output_tokens')];
    const [now, earlier] = [res.totals!.values as number[], res.totals!.previous as number[]];
    expect(now[output]).toBeGreaterThan(0);
    expect(shape.total).toBe(now[input] + now[output]);
    expect(shape.previous).toBe(earlier[input] + earlier[output]);
    // The card's number is the sum of the bars under it.
    expect(shape.lines.reduce((s, l) => s + l.points.reduce<number>((t, v) => t + (v ?? 0), 0), 0)).toBeCloseTo(shape.total!, 4);
  });

  it('keeps the total of the first measure where the measures of a chart do not add up, or are not one unit', () => {
    const bks = ['2026-11-24T08:00:00Z', '2026-11-24T09:00:00Z'];
    const scope: Scope = { since: bks[0], until: '2026-11-24T10:00:00Z', interval: 'hour' };
    const res = (a: { name: string; unit: string; additive: boolean }, b: { name: string; unit: string; additive: boolean }): QueryResult => ({
      columns: [{ name: 'hour', kind: 'time' }, { ...a, kind: 'measure' }, { ...b, kind: 'measure' }],
      rows: [{ keys: [bks[1]], values: [120, 900] }], totals: { keys: [], values: [120, 900] }, filters: [], source: 'raw', approximate: false,
    } as QueryResult);
    const chart = (...measures: string[]): ChartDef => ({ key: 'c1', title: 'Two', type: 'line', span: 1, query: { measures } });
    // Two percentiles are not parts of a whole.
    expect(shapeOf(chart('latency_p50_ms', 'latency_p95_ms'), scope,
      res({ name: 'latency_p50_ms', unit: 'ms', additive: false }, { name: 'latency_p95_ms', unit: 'ms', additive: false }), bks).total).toBe(120);
    // Calls and dollars both add up, and never to one number.
    expect(shapeOf(chart('calls', 'cost_usd'), scope,
      res({ name: 'calls', unit: 'count', additive: true }, { name: 'cost_usd', unit: 'usd', additive: true }), bks).total).toBe(120);
  });

  it('keeps the gaps of a chart of several measures that do not add up', () => {
    const c: ChartDef = { key: 'c1', title: 'Latency', type: 'line', span: 1, query: { measures: ['latency_p50_ms', 'latency_p95_ms'] } };
    const bks = ['2026-11-24T08:00:00Z', '2026-11-24T09:00:00Z'];
    const res: QueryResult = {
      columns: [{ name: 'hour', kind: 'time' }, { name: 'latency_p50_ms', kind: 'measure', unit: 'ms', additive: false },
        { name: 'latency_p95_ms', kind: 'measure', unit: 'ms', additive: false }],
      rows: [{ keys: [bks[1]], values: [120, 900] }], totals: { keys: [], values: [120, 900] }, filters: [], source: 'raw', approximate: false,
    };
    // An hour with no call has no percentile: a gap, never a line that falls to 0.
    expect(shapeOf(c, { since: bks[0], until: '2026-11-24T10:00:00Z', interval: 'hour' }, res, bks).lines.map((l) => l.points)).toEqual([[null, 120], [null, 900]]);
  });

  it('reads a bar list and a number from an answer with no buckets', () => {
    const own = keyed([
      { title: 'Calls by vendor', type: 'bar', span: 1, query: { measures: ['calls'], by: ['vendor'] } },
      { title: 'Error rate', type: 'number', span: 1, query: { measures: ['error_rate'] } },
    ]);
    const p = planFor({ lead: 'calls', charts: own }, WEEK);
    const of = (c: ChartDef) => shapeOf(c, WEEK, answer(p.requests.find((r) => r.id === p.of[c.key])!.spec, NOW.getTime()).body as QueryResult, p.buckets);
    const bar = of(own[0]);
    expect(bar.lines).toEqual([]);
    expect(bar.rows.map((r) => r.key).sort()).toEqual(['fake-a', 'fake-b', 'fake-c']);
    expect(bar.rows.reduce((s, r) => s + (r.value ?? 0), 0)).toBe(bar.total);
    const number = of(own[1]);
    expect(number).toMatchObject({ unit: 'ratio', additive: false, lines: [] });
    expect(number.total).toBeGreaterThan(0);
    // With no grouping the one row is the chart's own, named by its title.
    expect(number.rows).toEqual([{ key: '', label: 'Error rate', value: number.total }]);
  });

  it('ranks a bar list by the measure it draws, whatever measure ranked the answer', () => {
    // The demo's own dashboard leads its requests with calls: the small model has the most calls and the least cost.
    const c: ChartDef = { key: 'c1', title: 'Cost by model', type: 'bar', span: 1, query: { measures: ['cost_usd'], by: ['model'], where: 'operation:support.*' } };
    const p = planFor({ lead: 'calls', charts: [c] }, WEEK);
    expect(p.requests[0].spec.order).toBe('-calls');
    const res = answer(p.requests[0].spec, NOW.getTime()).body as QueryResult;
    const byCalls = res.rows.map((r) => r.keys[0]);
    const shape = shapeOf(c, WEEK, res, p.buckets);
    const values = shape.rows.map((r) => r.value ?? 0);
    expect(values).toEqual([...values].sort((a, b) => b - a));
    expect(shape.rows.map((r) => r.key)).not.toEqual(byCalls);
    // A table keeps the answer's order.
    expect(shapeOf({ ...c, type: 'table' }, WEEK, res, p.buckets).rows.map((r) => r.key)).toEqual(byCalls);
  });

  it('keeps a value the answer has none of as none: a row and a total that are null, the row last', () => {
    const [bar, number] = keyed([
      { title: 'TTFT p95 by model', type: 'bar', span: 1, query: { measures: ['ttft_p95_ms'], by: ['model'] } },
      { title: 'TTFT p95', type: 'number', span: 1, query: { measures: ['ttft_p95_ms'] } },
    ]);
    const columns: QueryResult['columns'] = [{ name: 'model', kind: 'key' }, { name: 'ttft_p95_ms', kind: 'measure', unit: 'ms', additive: false }];
    const res: QueryResult = {
      columns, rows: [{ keys: ['embed-1'], values: [null] }, { keys: ['large-1'], values: [420] }],
      totals: { keys: [], values: [420] }, filters: [], source: 'raw', approximate: false,
    };
    // A model that streams nothing has no time to first token: not 0 ms, and not ahead of the model that has one.
    expect(shapeOf(bar, WEEK, res, []).rows).toEqual([{ key: 'large-1', label: 'large-1', value: 420 }, { key: 'embed-1', label: 'embed-1', value: null }]);
    const none: QueryResult = { ...res, columns: [columns[1]], rows: [{ keys: [], values: [null] }], totals: { keys: [], values: [null] } };
    expect(shapeOf(number, WEEK, none, [])).toMatchObject({ total: null, rows: [{ key: '', label: 'TTFT p95', value: null }] });
  });
});
