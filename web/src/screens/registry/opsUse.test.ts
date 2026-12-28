// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { setTransport } from '../../api/client';
import { type FixtureReply, type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { callsOf, daySpec, dayUseSpec, health, healthWord, opsSpecs, rowsAsOne, slow, useDayUse, useOpsUse, useOpsUseOf, useOpUse } from './opsUse';

describe('daySpec', () => {
  it('asks for the calls of every operation from the top of the hour, 24 hours back', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(daySpec(at)).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate', 'call_latency_p95_ms', 'cost_usd'], by: ['operation'],
      since: '2026-12-26T10:00:00.000Z', limit: 50, order: '-calls',
    });
    // A redraw within the hour asks the same question, so nothing is sent again.
    expect(daySpec(at + 15 * 60_000)).toEqual(daySpec(at));
  });

  it('asks for one operation alone for its page', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(daySpec(at, 'support.reply')).toEqual({ ...daySpec(at), where: 'operation:support.reply' });
  });

  it('names the names the operation had too, as more values of the one filter', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(daySpec(at, 'support.reply', ['support.answer', 'support.respond']).where).toBe('operation:support.reply,support.answer,support.respond');
    // No former name is the question as it was.
    expect(daySpec(at, 'support.reply', [])).toEqual(daySpec(at, 'support.reply'));
  });
});

describe('dayUseSpec', () => {
  it("asks for one model's or one vendor's calls and cost of the same 24 hours, for its page's header", () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    // A model's calls are whole calls, as its card and the Operations list count them.
    expect(dayUseSpec('model', 'large-1', at)).toEqual({
      grain: 'calls', measures: ['calls', 'cost_usd'], by: ['model'], where: 'model:large-1', since: daySpec(at).since, limit: 50, order: '-calls',
    });
    // A vendor's are the attempts it took: a call it failed and another vendor answered is its call too.
    expect(dayUseSpec('vendor', 'fake-a', at)).toEqual({
      grain: 'attempts', measures: ['calls', 'cost_usd'], by: ['vendor'], where: 'vendor:fake-a', since: daySpec(at).since, limit: 50, order: '-calls',
    });
  });

  it('names the names it had too: one question, more values', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    expect(dayUseSpec('vendor', 'fake-a', at, ['fake-old'])).toEqual({ ...dayUseSpec('vendor', 'fake-a', at), where: 'vendor:fake-a,fake-old' });
    expect(dayUseSpec('model', 'large-1', at, ['large-0']).where).toBe('model:large-1,large-0');
  });
});

describe('rowsAsOne', () => {
  const row = (key: string, values: (number | null)[]) => ({ keys: [key], values });

  it('is no value for no row, and one row as it is', () => {
    expect(rowsAsOne([])).toEqual([]);
    expect(rowsAsOne([row('a', [3, 0.048, 4100, 1.5])], { rate: 1, p95: 2 })).toEqual([3, 0.048, 4100, 1.5]);
  });

  it('adds up the calls and the cost of several, weighs a rate by the calls and takes the highest p95', () => {
    const rows = [row('a', [100, 0.02, 900, 2]), row('b', [300, 0.1, 6200, 4.5])];
    // 2 failed of 100 and 30 of 300 are 32 of 400.
    expect(rowsAsOne(rows, { rate: 1, p95: 2 })).toEqual([400, 0.08, 6200, 6.5]);
    // The totals of a question that named these names alone say the rate and the p95 of the calls together.
    expect(rowsAsOne(rows, { rate: 1, p95: 2 }, { keys: [], values: [400, 0.08, 5100, 6.5] })).toEqual([400, 0.08, 5100, 6.5]);
    // A number no row knows stays unknown.
    expect(rowsAsOne([row('a', [0, null, null, 0]), row('b', [0, null, null, 0])], { rate: 1, p95: 2 })).toEqual([0, null, null, 0]);
  });
});

describe('opsSpecs', () => {
  const at = Date.parse('2026-12-27T10:40:12Z');
  const names = (n: number) => Array.from({ length: n }, (_, i) => `batch.step-${String(i + 1).padStart(3, '0')}`);

  it('asks for the named operations by name, 50 names a question, so no answer folds a row away', () => {
    const asks = opsSpecs(names(120), [], at);
    expect(asks.map((a) => a.names.length)).toEqual([50, 50, 20]);
    expect(asks[0].spec).toEqual({ ...daySpec(at), where: `operation:${names(50).join(',')}` });
    expect(asks[2].spec.where).toBe(`operation:${names(120).slice(100).join(',')}`);
    // The same operations in another order, or named twice, are the same questions.
    expect(opsSpecs([...names(120).reverse(), 'batch.step-001'], [], at)).toEqual(asks);
    expect(opsSpecs([], [], at)).toEqual([]);
  });

  it('counts a former name as a name of the question, and keeps an operation with its former names', () => {
    const former = names(49).map((name) => ({ name, former_names: [] as string[] }));
    former[48].former_names = ['batch.old-a', 'batch.old-b'];
    const asks = opsSpecs(names(49), former, at);
    expect(asks.map((a) => a.names.length)).toEqual([48, 1]);
    expect(asks[1].spec.where).toBe('operation:batch.step-049,batch.old-a,batch.old-b');
  });
});

// The hooks, each over an analytics query that answers as rowsFor says. sent holds each question.
interface Asked { grain?: string; by?: string[]; where?: string }
type Row = { keys: string[]; values: number[] };
function answering(rowsFor: (q: Asked) => Row[] | FixtureReply | Promise<FixtureReply>, totals: number[] = []): Asked[] {
  const sent: Asked[] = [];
  const route: FixtureRoute = {
    method: 'POST', path: '/admin/v1/query',
    reply: (req) => {
      const q = JSON.parse(req.body ?? '{}') as Asked;
      sent.push(q);
      const rows = rowsFor(q);
      return Array.isArray(rows) ? { body: { columns: [], filters: [], source: 'rollup', approximate: false, rows, totals: { keys: [], values: totals } } } : rows;
    },
  };
  setTransport(fixtureTransport([route]));
  return sent;
}
const body = (rows: Row[]): FixtureReply => ({ body: { columns: [], filters: [], source: 'rollup', approximate: false, rows, totals: { keys: [], values: [] } } });
// named is the names a question's filter lists.
const named = (q: Asked) => (q.where ?? '').replace(/^[a-z]+:/, '').split(',');

describe('the numbers of a renamed operation, model or vendor', () => {
  const REPLY = [{ name: 'support.reply', former_names: ['support.answer'] }];
  const rows: Row[] = [
    { keys: ['support.reply'], values: [100, 0.02, 900, 2] }, { keys: ['support.answer'], values: [300, 0.1, 6200, 4.5] },
    { keys: ['agents.plan'], values: [310, 0, 900, 0.9] },
  ];

  it("counts on the list the calls made under a name the operation had: the rows of its names are one", async () => {
    answering(() => rows);
    const { result } = renderHook(() => useOpsUse(REPLY));
    // Until the answer comes the numbers are on their way.
    expect(result.current.of('support.reply')).toEqual({ loading: true });
    await waitFor(() => expect(result.current.of('support.reply')).toEqual({ calls: 400, errorRate: 0.08, p95: 6200, cost: 6.5 }));
    expect(result.current.of('agents.plan')).toEqual({ calls: 310, errorRate: 0, p95: 900, cost: 0.9 });
    expect(result.current.of('support.draft')).toEqual({ calls: 0, cost: 0 });
  });

  it("asks an operation's page for its names in one question, and takes the rate and the p95 of them together", async () => {
    const sent = answering((q) => rows.filter((r) => named(q).includes(r.keys[0])), [400, 0.08, 5100, 6.5]);
    const { result } = renderHook(() => useOpUse('support.reply', ['support.answer']));
    await waitFor(() => expect(result.current.use).toEqual({ calls: 400, errorRate: 0.08, p95: 5100, cost: 6.5 }));
    expect(sent.map((q) => q.where)).toEqual(['operation:support.reply,support.answer']);
  });

  it("sums a model's and a vendor's rows under its names, from one question each", async () => {
    const sent = answering((q) => [{ keys: ['fake-a'], values: [988, 7.83] }, { keys: ['fake-old'], values: [12, 0.17] }, { keys: ['fake-b'], values: [5, 1] }]
      .filter((r) => named(q).includes(r.keys[0])));
    const { result } = renderHook(() => useDayUse('vendor', 'fake-a', ['fake-old']));
    await waitFor(() => expect(result.current.use).toEqual({ calls: 1000, cost: 8 }));
    expect(sent.map((q) => [q.grain, q.where])).toEqual([['attempts', 'vendor:fake-a,fake-old']]);
  });
});

describe('useOpsUseOf', () => {
  const names = Array.from({ length: 60 }, (_, i) => `batch.step-${String(i + 1).padStart(2, '0')}`);
  const rowOf = (name: string): Row => ({ keys: [name], values: [Number(name.slice(-2)), 0, 900, 1] });

  it('asks one question after another, and says an operation is loading until its own is answered', async () => {
    const open: (() => void)[] = [];
    const sent = answering((q) => new Promise((resolve) => open.push(() => resolve(body(named(q).map(rowOf))))));
    const { result } = renderHook(() => useOpsUseOf(names));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(named(sent[0])).toEqual(names.slice(0, 50));
    expect([result.current.of('batch.step-01'), result.current.of('batch.step-60')]).toEqual([{ loading: true }, { loading: true }]);
    await act(async () => open[0]());
    // The first 50 have their numbers; the second question is out now, and its operations still load.
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(named(sent[1])).toEqual(names.slice(50));
    expect(result.current.of('batch.step-01').calls).toBe(1);
    expect(result.current.of('batch.step-60')).toEqual({ loading: true });
    await act(async () => open[1]());
    await waitFor(() => expect(result.current.of('batch.step-60').calls).toBe(60));
    expect(result.current.unread).toBe(false);
    expect(sent).toHaveLength(2);
    // An operation the list did not name was not asked for, so it is not loading either.
    expect(result.current.of('support.reply')).toEqual({});
  });

  it('keeps the numbers it read when one question fails, and says the 24 hours could not all be read', async () => {
    answering((q) => (named(q).includes('batch.step-01') ? { status: 500, body: { error: { code: 'internal', message: 'no' } } } : body(named(q).map(rowOf))));
    const { result } = renderHook(() => useOpsUseOf(names));
    await waitFor(() => expect(result.current.of('batch.step-60').calls).toBe(60));
    expect(result.current.unread).toBe(true);
    // Not loading: no answer will come.
    expect(result.current.of('batch.step-01')).toEqual({});
  });

  it("counts the calls under a name a listed operation had", async () => {
    const sent = answering((q) => [{ keys: ['support.reply'], values: [100, 0, 900, 2] }, { keys: ['support.answer'], values: [300, 0, 900, 4.5] }]
      .filter((r) => named(q).includes(r.keys[0])));
    const { result } = renderHook(() => useOpsUseOf(['support.reply'], [{ name: 'support.reply', former_names: ['support.answer'] }]));
    await waitFor(() => expect(result.current.of('support.reply').calls).toBe(400));
    expect(sent.map((q) => q.where)).toEqual(['operation:support.reply,support.answer']);
  });
});

describe('callsOf', () => {
  it('is the call list behind a number: the same operation from the same moment', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    const read = (href: string) => Object.fromEntries(new URLSearchParams(href.split('?')[1]));
    const since = daySpec(at).since;
    expect(callsOf('support.reply', {}, at).split('?')[0]).toBe('#/calls');
    expect(read(callsOf('support.reply', {}, at))).toEqual({ q: 'operation:support.reply', since });
    expect(read(callsOf('support.reply', { failed: true }, at))).toEqual({ q: 'operation:support.reply -status:ok', since });
    expect(read(callsOf('support.reply', { sort: 'duration' }, at))).toEqual({ q: 'operation:support.reply', since, sort: '-duration' });
  });

  it('narrows the list by a filter the server applies: the calls that took a time or longer, the ones that cost anything', () => {
    const at = Date.parse('2026-12-27T10:40:12Z');
    const read = (href: string) => Object.fromEntries(new URLSearchParams(href.split('?')[1]));
    const since = daySpec(at).since;
    expect(read(callsOf('support.reply', { slow: 4100 }, at))).toEqual({ q: 'operation:support.reply latency:>=4100', since });
    expect(read(callsOf('support.reply', { paid: true }, at))).toEqual({ q: 'operation:support.reply cost:>0', since });
    expect(read(callsOf('support.reply', { failed: true, slow: 250 }, at))).toEqual({ q: 'operation:support.reply -status:ok latency:>=250', since });
    // No time to filter by is no filter.
    expect(read(callsOf('support.reply', { slow: 0 }, at))).toEqual({ q: 'operation:support.reply', since });
  });
});

describe('health', () => {
  it('reads the last 24 hours as one status and what the mark says', () => {
    expect(health({ calls: 1204, errorRate: 0.048 }, false)).toEqual({ value: 'ok', label: 'Serving: 1,204 calls in the last 24 hours' });
    expect(health({ calls: 1, errorRate: 0 }, false)).toEqual({ value: 'ok', label: 'Serving: 1 call in the last 24 hours' });
    expect(health({ calls: 24, errorRate: 0.083 }, false)).toEqual({ value: 'error', label: 'Failing: 8.3% of 24 calls failed in the last 24 hours' });
    expect(health({ calls: 20, errorRate: 0.05 }, false).value).toBe('error');
    expect(health({ calls: 0 }, false)).toEqual({ value: undefined, label: 'No calls in the last 24 hours' });
    expect(health({}, false)).toEqual({ value: undefined, label: 'Loading the calls of the last 24 hours' });
    expect(health({ folded: true }, false)).toEqual({ value: undefined, label: 'Not among the 50 operations with the most calls in the last 24 hours' });
    expect(health({ calls: 9 }, true)).toEqual({ value: undefined, label: 'The calls of the last 24 hours could not be read' });
  });

  it('is slow, in amber, from a p95 of 5 s up, and failing first when it is both', () => {
    expect(health({ calls: 204, errorRate: 0.034, p95: 22_000 }, false)).toEqual({ value: undefined, tone: 'warn', label: 'Slow: a p95 of 22\u00a0s over 204 calls in the last 24 hours' });
    expect(health({ calls: 1, errorRate: 0, p95: 5000 }, false).tone).toBe('warn');
    expect(health({ calls: 204, errorRate: 0, p95: 4999 }, false)).toEqual({ value: 'ok', label: 'Serving: 204 calls in the last 24 hours' });
    expect(health({ calls: 24, errorRate: 0.083, p95: 22_000 }, false)).toEqual({ value: 'error', label: 'Failing: 8.3% of 24 calls failed in the last 24 hours' });
    expect(slow({ calls: 24, errorRate: 0.083, p95: 22_000 })).toBe(true);
    expect(slow({ calls: 24 })).toBe(false);
  });
});

describe('healthWord', () => {
  it('is the same status in a word, and nothing while the numbers load', () => {
    expect(healthWord({ calls: 1204, errorRate: 0.048 }, false)).toBe('Serving');
    expect(healthWord({ calls: 24, errorRate: 0.083 }, false)).toBe('Failing');
    expect(healthWord({ calls: 24, errorRate: 0.01, p95: 6800 }, false)).toBe('Slow');
    expect(healthWord({ calls: 24, errorRate: 0.083, p95: 6800 }, false)).toBe('Failing');
    expect(healthWord({ calls: 0 }, false)).toBe('No calls');
    expect(healthWord({}, false)).toBeUndefined();
    expect(healthWord({ calls: 9 }, true)).toBe('Calls not read');
  });
});
