// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import { DataTable } from '../../ui/DataTable';
import { groupCalls } from './calls';
import { cacheOf, callColumns, callDay, callId, callTokens, tierOf, ttftOf, whyOf } from './columns';

const NOW = new Date('2026-11-23T12:00:00Z');
const A = '0193a1b2-0000-7000-8000-00000000000a';

function row(over: Partial<CallRow>): CallRow {
  return {
    id: A, call_id: A, attempt: 1, started_at: '2026-11-20T14:03:27Z', operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', tier: 0,
    usage: { input_tokens: 1200, cache_read_tokens: 800, cache_write_tokens: 10, cache_write_long_tokens: 5, reasoning_tokens: 300, output_tokens: 210 },
    cost_usd: 0.0123, latency_ms: 1530, ...over,
  };
}

describe('the call columns, for any page that lists calls', () => {
  it('reads a call: its id, its tokens, its tier, its cache word, its first token and its day', () => {
    const [g] = groupCalls([row({})]);
    expect(callId(g)).toBe(A);
    expect(callId(groupCalls([row({ call_id: '', id: 'r1' })])[0])).toBe('r1');
    expect(callId(groupCalls([row({ call_id: '', id: '' })])[0])).toBe('');
    expect(callTokens(g.latest)).toBe(2525);                  // the six counts
    expect(callTokens(row({ usage: undefined }))).toBe(0);
    expect([tierOf(row({ tier: 2 })), tierOf(row({ tier: undefined }))]).toEqual([2, 0]);
    expect([cacheOf(row({ cache_status: 'hit' })), cacheOf(row({ cache_status: 'off' })), cacheOf(row({}))]).toEqual(['hit', '-', '-']);
    expect([ttftOf(row({ ttft_ms: 420 })), ttftOf(row({ ttft_ms: 0 })), ttftOf(row({}))]).toEqual(['420 ms', '-', '-']);
    expect(callDay(g, NOW)).toBe('Nov 20');
    expect(callDay(groupCalls([row({ started_at: '2026-11-23T08:00:00Z' })])[0], NOW)).toBe('Today, Nov 23');
    expect(callDay(groupCalls([row({ started_at: undefined })])[0], NOW)).toBe('');
  });

  it('says why an attempt did not answer: the error kind in words, red for an error and amber for a refusal', () => {
    expect(whyOf(row({}))).toBeUndefined();
    expect(whyOf(row({ status: 'error', error_kind: 'timeout' }))).toEqual({ tone: 'fail', text: 'Timeout' });
    expect(whyOf(row({ status: 'error' }))).toEqual({ tone: 'fail', text: 'Error' });
    expect(whyOf(row({ status: 'refused', error_kind: 'limited' }))).toEqual({ tone: 'warn', text: "Over bobr's limit" });
    expect(whyOf(row({ status: 'refused' }))).toEqual({ tone: 'warn', text: 'Refused' });
    // A kind it has no words for stays as the ledger writes it.
    expect(whyOf(row({ status: 'error', error_kind: 'new_kind' as CallRow['error_kind'] }))?.text).toBe('new_kind');
  });

  it('without day rows writes the date with the time, and without onToggle draws no attempts button', () => {
    const rows = groupCalls([row({ attempt: 2, id: 'a2' }), row({})]);
    const columns = callColumns({ now: NOW, href: (id) => `#/calls/${id}` });
    expect(columns.map((c) => c.key)).toEqual(['status', 'operation', 'started', 'duration', 'tokens', 'cost', 'model', 'vendor', 'caller', 'tier', 'attempt', 'cache', 'ttft']);
    expect(columns.find((c) => c.key === 'attempt')!.hideable).toBeUndefined();   // nothing in it to lose
    expect(columns.filter((c) => c.hidden).map((c) => c.key)).toEqual(['cache', 'ttft']);   // off until a person turns them on
    render(<DataTable label="Calls" rows={rows} columns={columns} rowKey={callId} />);
    const table = screen.getByRole('table', { name: 'Calls' });
    expect(within(table).getByTitle('Nov 20, 14:03:27 UTC').textContent).toBe('Nov 20, 14:03:27');
    expect(within(table).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe(`#/calls/${A}`);
    expect(within(table).queryByRole('button', { name: 'Show attempts' })).toBeNull();
    // With it, the button is there and the column stays.
    expect(callColumns({ now: NOW, href: () => '', onToggle: () => undefined }).find((c) => c.key === 'attempt')!.hideable).toBe(false);
  });
});
