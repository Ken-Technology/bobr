// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import { recentCalls, RecentCalls } from './RecentCalls';

const NOW = new Date('2026-12-15T12:00:00Z');
const call = (n: number, over: Partial<CallRow> = {}): CallRow => ({
  id: `r${n}`, call_id: `c${n}`, operation: 'support.reply', model: 'large-1', vendor: 'fake-a', caller: 'support-bot', status: 'ok', attempt: 1,
  started_at: `2026-12-15T11:5${9 - n}:00Z`, latency_ms: 420, cost_usd: 0.0021, usage: { input_tokens: 90, output_tokens: 30 }, ...over,
} as CallRow);
const bodyRows = () => screen.getAllByRole('row').filter((r) => r.querySelector('td'));

afterEach(() => {
  cleanup();
  window.location.hash = '';
});

describe('recentCalls', () => {
  it('is the first five calls as the ledger sends them, newest first', () => {
    const rows = Array.from({ length: 8 }, (_, i) => call(i));
    expect(recentCalls(rows).map((g) => g.latest.call_id)).toEqual(['c0', 'c1', 'c2', 'c3', 'c4']);
    expect(recentCalls(rows, 2).map((g) => g.latest.call_id)).toEqual(['c0', 'c1']);
    expect(recentCalls([])).toEqual([]);
  });

  it('counts a call that took two attempts once', () => {
    const rows = [call(0, { attempt: 2 }), call(0, { id: 'r0a', attempt: 1, status: 'error', cost_usd: 0 }), call(1)];
    const found = recentCalls(rows);
    expect(found.map((g) => [g.latest.call_id, g.rows.length])).toEqual([['c0', 2], ['c1', 1]]);
  });
});

describe('RecentCalls', () => {
  it('lists each call with its status, its operation as the link to the call, and what it took', () => {
    render(<RecentCalls calls={[call(0), call(1, { status: 'error', error_kind: 'timeout', cost_usd: 0 })]} now={NOW} />);
    const table = screen.getByRole('table', { name: 'Recent calls' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Tokens', 'Cost', 'Model']);
    const rows = bodyRows();
    expect(rows).toHaveLength(2);
    expect(within(rows[0]).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/calls/c0');
    expect(within(rows[0]).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(within(rows[1]).getByRole('img', { name: 'Error' })).toBeTruthy();
    expect(rows[0].textContent).toContain('420\u00a0ms');
    expect(rows[0].textContent).toContain('large-1');
    // The cells are the call list's, drawn under its class.
    expect(table.closest('.calls-page')).toBeTruthy();
  });

  it('opens the call on a press of its row, by mouse or with Enter', () => {
    render(<RecentCalls calls={[call(0), call(1)]} now={NOW} />);
    fireEvent.click(bodyRows()[1]);
    expect(window.location.hash).toBe('#/calls/c1');
    fireEvent.keyDown(bodyRows()[0], { key: 'Enter' });
    expect(window.location.hash).toBe('#/calls/c0');
  });

  it('is a table of two-line phone rows by default, and of one-line rows in a brief card', () => {
    render(<RecentCalls calls={[call(0)]} now={NOW} />);
    expect(screen.getByRole('table', { name: 'Recent calls' }).classList.contains('brief')).toBe(false);
    cleanup();
    render(<RecentCalls calls={[call(0)]} now={NOW} brief />);
    expect(screen.getByRole('table', { name: 'Recent calls' }).classList.contains('brief')).toBe(true);
  });

  it('takes another name and another length from the page that draws it', () => {
    render(<RecentCalls calls={Array.from({ length: 6 }, (_, i) => call(i))} now={NOW} label="Latest calls" rows={3} />);
    expect(screen.getByRole('table', { name: 'Latest calls' })).toBeTruthy();
    expect(bodyRows()).toHaveLength(3);
  });
});
