// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { callQuery } from '../calls/calls';
import { ALL_TIME, byFor, counted, dayOf, failedIn, listHref, listKey, listParams, listQuery, orderOf, PAGE, RANGE_OPTIONS, rangeSince, rangeView, sortOf, summaryStatus,
  timeOf, type TraceSummary, traceDrillHref, traceTokens, viewParams, viewPath, viewQuery } from './list';

const NOW = new Date('2026-11-24T10:20:00Z');
const HOUR = 3_600_000;
const WINDOW = { since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z' };

// drilled reads a trace list address back: its q, since and until, decoded.
function drilled(link: string): { q: string | null; since: string | null; until: string | null } {
  expect(link.startsWith('#/traces?')).toBe(true);
  const q = new URLSearchParams(link.slice('#/traces?'.length));
  return { q: q.get('q'), since: q.get('since'), until: q.get('until') };
}

describe('trace list', () => {
  it('traceTokens sums the five counts', () => {
    const t = { input_tokens: 1000, cache_read_tokens: 200, cache_write_tokens: 30, reasoning_tokens: 4, output_tokens: 500 } as TraceSummary;
    expect(traceTokens(t)).toBe(1734);
  });

  it('summaryStatus reads a failed trace that did not fail itself as recovered', () => {
    const row = (over: Partial<TraceSummary>) => ({ name: 'invoke_agent support-bot', status: 'error', failed_steps: [], ...over }) as TraceSummary;
    // A step under the trace failed and the trace went on: its own name is not among the failed steps.
    expect(summaryStatus(row({ failed_steps: ['execute_tool refund'] }))).toBe('recovered');
    expect(summaryStatus(row({ failed_steps: ['chat', 'execute_tool refund'] }))).toBe('recovered');
    // The trace failed itself: its name is a failed step, alone or with the steps under it.
    expect(summaryStatus(row({ failed_steps: ['invoke_agent support-bot'] }))).toBe('error');
    expect(summaryStatus(row({ failed_steps: ['execute_tool refund', 'invoke_agent support-bot'] }))).toBe('error');
    // A failed trace that names no failed step gives no reason to say it recovered.
    expect(summaryStatus(row({ failed_steps: [] }))).toBe('error');
    // A trace that passed is what the server says, whatever else the row holds.
    expect(summaryStatus(row({ status: 'ok' }))).toBe('ok');
    expect(summaryStatus(row({ status: 'ok', failed_steps: ['execute_tool refund'] }))).toBe('ok');
  });

  it('summaryStatus takes the root\'s status from the summary when the server sends it, whatever the names say', () => {
    const row = (over: Partial<TraceSummary>) => ({ name: 'checkout', status: 'error', failed_steps: [], ...over }) as TraceSummary;
    // A trace named apart from its root span, whose root failed: by the names it recovered, and it did not.
    expect(summaryStatus(row({ failed_steps: ['invoke_agent root'], root_status: 'error' }))).toBe('error');
    // A root that went on after a failed step with its own name: by the names it failed itself, and it did not.
    expect(summaryStatus(row({ name: 'agent', failed_steps: ['agent'], root_status: 'ok' }))).toBe('recovered');
    // A root name past the list's cap of failed steps is still the root's.
    expect(summaryStatus(row({ failed_steps: ['a', 'b'], root_status: 'error' }))).toBe('error');
    expect(summaryStatus(row({ failed_steps: [], root_status: 'ok' }))).toBe('recovered');
    // A trace that passed is what the server says.
    expect(summaryStatus(row({ status: 'ok', root_status: 'ok' }))).toBe('ok');
    // An older server sends no root status: the row reads the names, as it did.
    expect(summaryStatus(row({ failed_steps: ['invoke_agent root'] }))).toBe('recovered');
    expect(summaryStatus(row({ failed_steps: ['checkout'] }))).toBe('error');
  });

  it('failedIn is the step the trace failed in and how many more failed', () => {
    const row = (over: Partial<TraceSummary>) => ({ errors: 0, failed_steps: [], ...over }) as TraceSummary;
    expect(failedIn(row({}))).toBeUndefined();
    // The server names the step: it is not the first of the names, which are in the order of the alphabet.
    expect(failedIn(row({ errors: 2, failed_steps: ['alpha', 'zeta'], first_failed_step: 'zeta' }))).toEqual({ step: 'zeta', more: 1 });
    expect(failedIn(row({ errors: 1, failed_steps: ['execute_tool refund', 'refund'], first_failed_step: 'execute_tool refund' })))
      .toEqual({ step: 'execute_tool refund', more: 0 });
    // Three steps failed, two of them with one name: the count is of steps, not of names.
    expect(failedIn(row({ errors: 3, failed_steps: ['alpha', 'zeta'], first_failed_step: 'zeta' }))).toEqual({ step: 'zeta', more: 2 });
    // An older server names no step: the first name stands in, as it did.
    expect(failedIn(row({ errors: 2, failed_steps: ['alpha', 'zeta'] }))).toEqual({ step: 'alpha', more: 1 });
  });

  it('listQuery reads the URL', () => {
    const week = listQuery(new URLSearchParams('range=7d&q=status%3Aerror&order=-cost_usd'), NOW);
    expect(Date.parse(String(week.since))).toBe(NOW.getTime() - 168 * HOUR);
    expect(week.until).toBeUndefined();
    expect(week).toMatchObject({ q: 'status:error', order: '-cost_usd', limit: 50 });

    const fixed = listQuery(new URLSearchParams('range=7d&since=2026-11-01T00:00:00Z&until=2026-11-02T00:00:00Z'), NOW);
    expect(fixed).toMatchObject({ since: '2026-11-01T00:00:00Z', until: '2026-11-02T00:00:00Z' });

    const none = listQuery(new URLSearchParams(), NOW);
    expect(Date.parse(String(none.since))).toBe(NOW.getTime() - 24 * HOUR);
    expect(none.until).toBeUndefined();
    expect(none.q).toBeUndefined();
    expect(none.order).toBe('-started_at');
    expect(none.limit).toBe(PAGE);
    expect(PAGE).toBe(50);
  });

  it('reads a date with no time as its UTC midnight, the form the server takes, as the call list does', () => {
    const day = new URLSearchParams('since=2025-03-01&until=2025-03-04');
    const window = { since: '2025-03-01T00:00:00Z', until: '2025-03-04T00:00:00Z' };
    expect(listQuery(day, NOW)).toMatchObject(window);
    expect(listParams(day)).toMatchObject(window);
    expect(callQuery({ q: '', since: '2025-03-01', until: '2025-03-04' })).toMatchObject(window);
    // A time stays as it is written.
    expect(timeOf(new URLSearchParams('since=2025-03-01T09:30:00%2B02:00'), 'since')).toBe('2025-03-01T09:30:00+02:00');
  });

  it('listQuery leaves out a since or until Date.parse cannot read', () => {
    const bad = new URLSearchParams('since=foo&until=bar&range=7d');
    expect([timeOf(bad, 'since'), timeOf(bad, 'until')]).toEqual([undefined, undefined]);
    const q = listQuery(bad, NOW);
    expect(Date.parse(String(q.since))).toBe(NOW.getTime() - 168 * HOUR); // the range's, as with no dates
    expect(q.until).toBeUndefined();
    const half = listQuery(new URLSearchParams('since=2026-11-01T00:00:00Z&until=soon'), NOW);
    expect([half.since, half.until]).toEqual(['2026-11-01T00:00:00Z', undefined]);
  });

  it('byFor keeps a dimension the measure reads, else its first', () => {
    expect(byFor('trace_cost_usd', 'user')).toBe('user');
    expect(byFor('trace_cost_usd', 'operation')).toBe('trace_name');
    expect(byFor('tool_error_rate', 'trace_name')).toBe('span_name');
    expect(byFor('cost_usd', 'vendor')).toBe('vendor');
    // Back from a trace measure, a trace dimension does not stay in the address.
    expect(byFor('cost_usd', 'trace_name')).toBe('operation');
    expect(byFor('errors', 'span_type')).toBe('operation');
  });

  it('traceDrillHref maps a traces measure row', () => {
    const link = traceDrillHref({ measure: 'trace_cost_usd', by: ['user'], keys: ['user-7'], filters: [], ...WINDOW });
    expect(drilled(link)).toEqual({ q: 'user:user-7', ...WINDOW });
  });

  it('traceDrillHref maps a spans measure row', () => {
    const link = traceDrillHref({
      measure: 'tool_error_rate', by: ['tool'], keys: ['refund'], ...WINDOW,
      filters: [{ key: 'span_name', op: 'prefix', values: ['execute_tool'], negate: false }],
    });
    expect(drilled(link)).toEqual({ q: 'step:execute_tool* tool:refund type:tool status:error', ...WINDOW });
  });

  it('keys with no trace key are left out', () => {
    const row = (by: string, key: string, measure = 'spans') => drilled(traceDrillHref({ measure, by: [by], keys: [key], filters: [], ...WINDOW })).q;
    expect(row('service', 'shop-agent')).toBeNull();
    expect(row('trace_name', '_other', 'traces')).toBeNull();
    expect(row('status', 'ok')).toBeNull();
    expect(row('status', 'error')).toBe('status:error');
    expect(row('span_type', 'tool')).toBe('type:tool');
    expect(row('environment', 'prod', 'traces')).toBe('env:prod');
    // A filter of the traces grain passes as it is; one of the spans grain without a trace key is left out.
    const filters = [{ key: 'tenant', op: 'eq' as const, values: ['acme'], negate: true }];
    expect(drilled(traceDrillHref({ measure: 'failed_traces', by: ['user'], keys: ['user-8'], filters, ...WINDOW })).q)
      .toBe('-tenant:acme user:user-8 status:error');
    const level = [{ key: 'level', op: 'eq' as const, values: ['error'] }];
    expect(drilled(traceDrillHref({ measure: 'retrievals', by: ['agent'], keys: ['shop'], filters: level, ...WINDOW })).q)
      .toBe('agent:shop type:retriever');
  });

  it('a value with a space is quoted', () => {
    const link = traceDrillHref({ measure: 'traces', by: ['trace_name'], keys: ['invoke_agent support-bot'], filters: [], ...WINDOW });
    expect(drilled(link).q).toBe('name:"invoke_agent support-bot"');
  });

  it('a chart point narrows the window to its bucket', () => {
    const link = traceDrillHref({
      measure: 'traces', by: ['user'], keys: ['user-7'], filters: [], ...WINDOW, bucket: { start: '2026-11-24T09:00:00Z', interval: 'hour' },
    });
    expect(drilled(link)).toEqual({ q: 'user:user-7', since: '2026-11-24T09:00:00Z', until: '2026-11-24T10:00:00Z' });
  });
});

describe('the trace list address', () => {
  it('reads and writes the peek keys with the list keys', () => {
    const p = listParams(new URLSearchParams('q=status%3Aerror&range=7d&peek=abc&span=s1&tab=output&junk=1'));
    expect(p).toEqual({ q: 'status:error', since: undefined, until: undefined, order: undefined, range: '7d', view: undefined, peek: 'abc', span: 's1', tab: 'output' });
    expect(listHref(p)).toBe('#/traces?q=status%3Aerror&range=7d&peek=abc&span=s1&tab=output');
    expect(listHref({})).toBe('#/traces');
  });

  it('leaves out a since or until it cannot read', () => {
    expect(listParams(new URLSearchParams('since=nonsense&until=2026-11-24T11:00:00Z'))).toMatchObject({ since: undefined, until: '2026-11-24T11:00:00Z' });
  });

  it('keeps how the open trace draws its steps, under a key of its own: view names the saved view', () => {
    const p = listParams(new URLSearchParams('view=my-errors&peek=abc&layout=graph'));
    expect([p.view, p.peek, p.layout]).toEqual(['my-errors', 'abc', 'graph']);
    expect(listHref(p)).toBe('#/traces?view=my-errors&peek=abc&layout=graph');
    // It is the open trace's, not the list's: the rows are the same with it.
    expect(listKey({ peek: 'abc', layout: 'graph' })).toBe(listKey({}));
  });
});

describe('the range of a list', () => {
  // Short dates leave the year out only in the clock's own year (ui/RangeChip.tsx, shortRange), so these tests
  // pin the clock to NOW: they read the same in any year.
  beforeEach(() => {
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('is the last hour, 24 hours, 7 days, 30 days or all time, the last 24 hours by default', () => {
    expect(RANGE_OPTIONS.map((r) => r.label)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days', 'All time']);
    expect(rangeView({}).value).toBe('24h');
    expect(rangeView({ range: '90m' }).value).toBe('24h');
    expect(rangeSince('1h', NOW)).toBe('2026-11-24T09:20:00Z');
    expect(rangeSince('nonsense', NOW)).toBe('2026-11-23T10:20:00Z');
  });

  it('all time has no start, and nothing to say after a count', () => {
    expect(rangeSince(ALL_TIME, NOW)).toBeUndefined();
    expect(listQuery(new URLSearchParams('range=all'), NOW)).toMatchObject({ since: undefined });
    expect(rangeView({ range: ALL_TIME })).toMatchObject({ dated: false, value: 'all', label: 'All time', tail: '' });
    expect(counted('trace', 'traces', rangeView({ range: ALL_TIME }).tail)).toEqual(['trace', 'traces']);
  });

  it('says a named range after a count as the chip names it', () => {
    expect(rangeView({ range: '7d' })).toMatchObject({ dated: false, value: '7d', label: 'Last 7 days', tail: 'in the last 7 days' });
    expect(counted('trace', 'traces', rangeView({}).tail)).toEqual(['trace in the last 24 hours', 'traces in the last 24 hours']);
  });

  it('dates stand in place of the range: one more row of the chip, and the footer says them short', () => {
    const week = rangeView({ range: '7d', since: '2026-11-21T00:00:00Z', until: '2026-11-28T00:00:00Z' });
    expect(week).toMatchObject({ dated: true, value: 'dates', label: 'Nov 21 to 27', tail: 'from Nov 21 to 27' });
    expect(week.options.map((o) => o.value)).toEqual(['1h', '24h', '7d', '30d', 'all', 'dates']);
    expect(week.options.at(-1)).toMatchObject({ since: '2026-11-21T00:00:00Z', until: '2026-11-28T00:00:00Z' });
    expect(rangeView({ since: '2026-11-26T00:00:00Z', until: '2026-11-27T00:00:00Z' }).tail).toBe('on Nov 26');
    expect(rangeView({ since: '2026-11-21T00:00:00Z' }).tail).toBe('since Nov 21');
    expect(rangeView({ until: '2026-11-21T00:00:00Z' }).tail).toBe('until Nov 21');
  });

  it('dates of another year than the clock\'s say their year', () => {
    vi.setSystemTime(new Date('2027-01-01T00:30:00Z'));
    expect(rangeView({ since: '2026-11-21T00:00:00Z', until: '2026-11-28T00:00:00Z' })).toMatchObject({ label: 'Nov 21 to 27, 2026', tail: 'from Nov 21 to 27, 2026' });
    expect(rangeView({ since: '2026-11-21T00:00:00Z' }).tail).toBe('since Nov 21, 2026');
    // A range over the turn of the year says both.
    expect(rangeView({ since: '2026-12-29T00:00:00Z', until: '2027-01-02T00:00:00Z' }).label).toBe('Dec 29, 2026 to Jan 1, 2027');
  });
});

describe('the trace list order', () => {
  it('shows an order as the sort of its column', () => {
    expect(sortOf(undefined)).toEqual({ key: 'started', dir: 'desc' });
    expect(sortOf('started_at')).toEqual({ key: 'started', dir: 'asc' });
    expect(sortOf('-cost_usd')).toEqual({ key: 'cost', dir: 'desc' });
    expect(sortOf('-duration_ms')).toEqual({ key: 'duration', dir: 'desc' });
    expect(sortOf('-errors')).toEqual({ key: 'errors', dir: 'desc' });
    expect(sortOf('nonsense')).toEqual({ key: 'started', dir: 'desc' });
  });

  it('asks the one order the server has for a column', () => {
    expect(orderOf({ key: 'started', dir: 'desc' })).toBeUndefined();
    expect(orderOf({ key: 'started', dir: 'asc' })).toBe('started_at');
    expect(orderOf({ key: 'cost', dir: 'asc' })).toBe('-cost_usd');
    expect(orderOf({ key: 'duration', dir: 'desc' })).toBe('-duration_ms');
    expect(orderOf({ key: 'errors', dir: 'asc' })).toBe('-errors');
    expect(orderOf({ key: 'name', dir: 'asc' })).toBeUndefined();
  });

  it('asks newest first on the first press on Started from another order', () => {
    // The table starts a column it was not sorted by at ascending: from Cost that would be oldest first.
    expect(orderOf({ key: 'started', dir: 'asc' }, '-cost_usd')).toBeUndefined();
    expect(orderOf({ key: 'started', dir: 'asc' }, '-duration_ms')).toBeUndefined();
    expect(orderOf({ key: 'started', dir: 'asc' }, '-errors')).toBeUndefined();
    // From newest first a press asks the oldest, and the next the newest again.
    expect(orderOf({ key: 'started', dir: 'asc' }, undefined)).toBe('started_at');
    expect(orderOf({ key: 'started', dir: 'asc' }, '-started_at')).toBe('started_at');
    expect(orderOf({ key: 'started', dir: 'desc' }, 'started_at')).toBeUndefined();
  });
});

describe('what the trace list shows', () => {
  it('is the filter, the order and the range, the defaults as nothing', () => {
    expect(listKey({ range: '24h', order: '-started_at' })).toBe(listKey({}));
    expect(listKey({ range: '90m' })).toBe(listKey({})); // a range the address cannot name is 24 hours
    expect(listKey({ q: 'status:error' })).not.toBe(listKey({}));
    expect(listKey({ range: '7d' })).not.toBe(listKey({}));
    expect(listKey({ order: '-cost_usd' })).not.toBe(listKey({}));
    // Fixed dates stand in place of the range.
    expect(listKey({ since: '2026-11-24T10:00:00Z', range: '7d' })).toBe(listKey({ since: '2026-11-24T10:00:00Z' }));
  });

  it('leaves out the open view and the trace open beside the list', () => {
    expect(listKey({ q: 'status:error', view: 'my-errors', peek: 'abc', span: 's1', tab: 'output' })).toBe(listKey({ q: 'status:error' }));
  });
});

describe('a day of the trace list', () => {
  it('is Today, Yesterday, then the date, in UTC', () => {
    expect(dayOf('2026-11-24T09:40:00Z', NOW)).toBe('Today, Nov 24');
    expect(dayOf('2026-11-24T00:00:00Z', NOW)).toBe('Today, Nov 24');
    expect(dayOf('2026-11-23T23:59:59Z', NOW)).toBe('Yesterday, Nov 23');
    expect(dayOf('2026-11-22T12:00:00Z', NOW)).toBe('Nov 22');
    expect(dayOf('2026-10-31T12:00:00Z', new Date('2026-11-01T00:30:00Z'))).toBe('Yesterday, Oct 31');
  });
});

describe('a saved traces view', () => {
  it('keeps the filter, the order and the range', () => {
    expect(viewQuery({ q: 'status:error', order: '-errors', range: '7d' })).toEqual({ measures: ['traces'], where: 'status:error', order: '-errors', window: '7d' });
    expect(viewQuery({})).toEqual({ measures: ['traces'], order: '-started_at', window: '24h' });
  });

  it('keeps fixed dates in place of the range', () => {
    expect(viewQuery({ since: '2026-11-24T10:00:00Z', until: '2026-11-24T11:00:00Z', range: '7d' }))
      .toEqual({ measures: ['traces'], order: '-started_at', since: '2026-11-24T10:00:00Z', until: '2026-11-24T11:00:00Z' });
  });

  it('opens as the address it was saved from', () => {
    expect(viewParams({ name: 'my-errors', query: { measures: ['traces'], where: 'status:error', order: '-errors', window: '7d' } }))
      .toEqual({ q: 'status:error', order: '-errors', range: '7d', since: undefined, until: undefined, view: 'my-errors' });
    // The defaults are written as nothing; a view saved before windows were kept opens the last 24 hours.
    expect(viewParams({ name: 'all', query: { measures: ['traces'], order: '-started_at', window: '24h' } }))
      .toEqual({ q: undefined, order: undefined, range: undefined, since: undefined, until: undefined, view: 'all' });
    expect(viewParams({ name: 'old', query: { measures: ['traces'], where: 'env:staging' } }).range).toBeUndefined();
    expect(viewParams({ name: 'odd', query: { measures: ['traces'], window: '90m' } }).range).toBeUndefined();
  });

  it('keeps the range the page has when it was saved without one', () => {
    const old = { name: 'old', query: { measures: ['traces'], where: 'env:staging' } };
    expect(viewParams(old, { q: 'status:error', range: '7d', order: '-cost_usd' }))
      .toEqual({ q: 'env:staging', order: undefined, range: '7d', since: undefined, until: undefined, view: 'old' });
    expect(viewParams(old, { since: '2026-11-24T10:00:00Z', until: '2026-11-24T11:00:00Z' }))
      .toMatchObject({ since: '2026-11-24T10:00:00Z', until: '2026-11-24T11:00:00Z', range: undefined });
    // A view with a range, or with dates, opens its own.
    expect(viewParams({ name: 'day', query: { measures: ['traces'], window: '24h' } }, { range: '7d' }).range).toBeUndefined();
    expect(viewParams({ name: 'week', query: { measures: ['traces'], window: '7d' } }, { since: '2026-11-24T10:00:00Z' }))
      .toMatchObject({ range: '7d', since: undefined });
    expect(viewParams({ name: 'fixed', query: { measures: ['traces'], since: '2026-11-01T00:00:00Z' } }, { range: '7d' }))
      .toMatchObject({ range: undefined, since: '2026-11-01T00:00:00Z' });
  });

  it('keeps all time as a start no trace is older than, since a view\'s window is a length of time', () => {
    const saved = viewQuery({ q: 'status:error', range: ALL_TIME });
    expect(saved).toEqual({ measures: ['traces'], where: 'status:error', order: '-started_at', since: '1970-01-01T00:00:00Z' });
    expect(viewParams({ name: 'ever', query: saved })).toEqual({ q: 'status:error', order: undefined, range: 'all', view: 'ever' });
    // A view saved on its own dates from then on still opens those dates.
    expect(viewParams({ name: 'fixed', query: { measures: ['traces'], since: '1970-01-01T00:00:00Z', until: '2026-11-01T00:00:00Z' } }))
      .toMatchObject({ range: undefined, since: '1970-01-01T00:00:00Z', until: '2026-11-01T00:00:00Z' });
  });

  it('is stored under its name, shared or not', () => {
    expect(viewPath('my errors', false)).toBe('/admin/v1/views/my%20errors');
    expect(viewPath('slow-runs', true)).toBe('/admin/v1/views/slow-runs?shared=true');
  });
});
