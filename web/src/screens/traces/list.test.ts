// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { byFor, listQuery, PAGE, timeOf, type TraceSummary, traceDrillHref, traceTokens } from './list';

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
