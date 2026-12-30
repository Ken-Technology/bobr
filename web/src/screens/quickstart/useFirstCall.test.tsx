// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../../api/client';
import type { CallRow } from '../../api/types';
import { POLL_MS, useFirstCall } from './useFirstCall';

const row = (id: string, at: string, more: Partial<CallRow> = {}): CallRow => ({
  id, call_id: id, started_at: at, operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', latency_ms: 812, cost_usd: 0.0042, ...more,
});

// ledger answers GET /admin/v1/calls from state.rows, newest first, as the server does for q=caller:<name>, since and
// limit, and keeps every read. With state.fail it answers 500.
function ledger(rows: CallRow[]) {
  const reads: ApiRequest[] = [];
  const state = { rows, fail: false };
  setTransport(async (req) => {
    reads.push(req);
    if (state.fail) return { status: 500, body: JSON.stringify({ error: { code: 'internal', message: 'ledger is down' } }) };
    const caller = /^caller:(.+)$/.exec(req.query.get('q') ?? '')?.[1];
    const since = req.query.get('since');
    const found = state.rows
      .filter((r) => !caller || r.caller === caller)
      .filter((r) => !since || Date.parse(r.started_at!) >= Date.parse(since))
      .slice(0, Number(req.query.get('limit') ?? 50));
    return { status: 200, body: JSON.stringify({ calls: found, next_cursor: '' }) };
  });
  return { reads, state };
}

const tick = (ms = POLL_MS) => act(() => vi.advanceTimersByTimeAsync(ms));
const asked = (r: ApiRequest) => [r.path, r.query.get('q'), r.query.get('since'), r.query.get('limit')];

describe('useFirstCall', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => vi.useRealTimers());

  it("with a caller, asks for that caller's newest call at once and every 3 seconds, and stops at the first one", async () => {
    const { reads, state } = ledger([row('old', '2026-11-23T11:00:00Z')]);
    const { result } = renderHook(() => useFirstCall({ caller: 'quickstart' }));
    await tick(0);
    expect(reads.map(asked)).toEqual([['/admin/v1/calls', 'caller:quickstart', null, '1']]);
    expect(result.current).toEqual({});
    await tick(POLL_MS - 1);
    expect(reads).toHaveLength(1);
    await tick(1);
    expect(reads).toHaveLength(2);
    state.rows = [row('new', '2026-11-23T12:00:05Z', { caller: 'quickstart' }), ...state.rows];
    await tick();
    expect(result.current.call?.id).toBe('new');
    expect(result.current.error).toBeUndefined();
    await tick(POLL_MS * 3);
    expect(reads).toHaveLength(3);
  });

  it('with no caller, reads the newest call once, then asks for calls since it and leaves that one out', async () => {
    const { reads, state } = ledger([row('old', '2026-11-23T11:00:00Z')]);
    const { result } = renderHook(() => useFirstCall());
    await tick(0);
    expect(reads.map(asked)).toEqual([['/admin/v1/calls', null, null, '1']]);
    await tick();
    expect(asked(reads[1])).toEqual(['/admin/v1/calls', null, '2026-11-23T11:00:00Z', '5']);
    // The ledger answered the old row again, and it is not the call.
    expect(result.current).toEqual({});
    state.rows = [row('b', '2026-11-23T12:00:07Z'), row('a', '2026-11-23T12:00:05Z'), ...state.rows];
    await tick();
    // Two landed between two polls: the first of them is the call.
    expect(result.current.call?.id).toBe('a');
    await tick(POLL_MS * 2);
    expect(reads).toHaveLength(3);
  });

  it('in a project with no call yet, the first row of a plain read is the call', async () => {
    const { reads, state } = ledger([]);
    const { result } = renderHook(() => useFirstCall());
    await tick(0);
    await tick();
    expect(reads.map(asked)).toEqual([['/admin/v1/calls', null, null, '1'], ['/admin/v1/calls', null, null, '1']]);
    expect(result.current).toEqual({});
    state.rows = [row('first', '2026-11-23T12:00:05Z')];
    await tick();
    expect(result.current.call?.id).toBe('first');
  });

  it('shows the error of a poll that failed and goes on asking', async () => {
    const { reads, state } = ledger([]);
    state.fail = true;
    const { result } = renderHook(() => useFirstCall({ caller: 'quickstart' }));
    await tick(0);
    expect(result.current.error?.message).toBe('ledger is down');
    expect(result.current.call).toBeUndefined();
    state.fail = false;
    await tick();
    expect(result.current).toEqual({});
    state.rows = [row('new', '2026-11-23T12:00:05Z', { caller: 'quickstart' })];
    await tick();
    expect(result.current.call?.id).toBe('new');
    expect(reads).toHaveLength(3);
  });

  it('goes on asking after a call that failed, keeps it on screen, and stops at the next one that went through', async () => {
    for (const caller of ['quickstart', undefined]) {
      const old = row('old', '2026-11-23T11:00:00Z');
      const { reads, state } = ledger(caller ? [] : [old]);
      const { result, unmount } = renderHook(() => useFirstCall({ caller }));
      await tick(0);
      state.rows = [row('refused', '2026-11-23T12:00:05Z', { caller, status: 'refused' }), ...state.rows];
      await tick();
      expect(result.current.call?.id).toBe('refused');
      // The same row again is the same wait: nothing is drawn anew.
      const shown = result.current;
      const asks = reads.length;
      await tick();
      expect(reads).toHaveLength(asks + 1);
      expect(result.current).toBe(shown);
      // A poll that fails keeps the call, and says why.
      state.fail = true;
      await tick();
      expect([result.current.call?.id, result.current.error?.message]).toEqual(['refused', 'ledger is down']);
      state.fail = false;
      await tick();
      expect(result.current.error).toBeUndefined();
      state.rows = [row('ok', '2026-11-23T12:01:05Z', { caller }), ...state.rows];
      await tick();
      expect(result.current.call?.id).toBe('ok');
      const last = reads.length;
      await tick(POLL_MS * 3);
      expect(reads).toHaveLength(last);
      unmount();
    }
  });

  it('takes the last attempt of a call that moved on to another vendor, not the first one that failed', async () => {
    const { state } = ledger([row('old', '2026-11-23T11:00:00Z')]);
    const { result } = renderHook(() => useFirstCall());
    await tick(0);
    state.rows = [row('other', '2026-11-23T12:00:09Z'), row('c2', '2026-11-23T12:00:06Z', { call_id: 'c1', attempt: 2, vendor: 'fake-b' }),
      row('c1', '2026-11-23T12:00:05Z', { status: 'error' }), ...state.rows];
    await tick();
    expect([result.current.call?.id, result.current.call?.status]).toEqual(['c2', 'ok']);
  });

  it('asks nothing while off, starts over for a new caller, and stops when it is gone', async () => {
    type Opts = { caller?: string; off?: boolean };
    const { reads } = ledger([row('x', '2026-11-23T12:00:05Z', { caller: 'a' })]);
    const { result, rerender, unmount } = renderHook((p: Opts) => useFirstCall(p), { initialProps: { off: true } as Opts });
    await tick(POLL_MS * 2);
    expect(reads).toHaveLength(0);
    expect(result.current).toEqual({});
    rerender({ caller: 'a' });
    await tick(0);
    expect(result.current.call?.id).toBe('x');
    rerender({ caller: 'b' });
    // The call of a is not b's: the new wait starts empty, before its first answer.
    expect(result.current).toEqual({});
    await tick(0);
    expect(reads.at(-1)!.query.get('q')).toBe('caller:b');
    const before = reads.length;
    unmount();
    await tick(POLL_MS * 2);
    expect(reads).toHaveLength(before);
  });

  it('quotes a caller the filter grammar would misread', async () => {
    const { reads } = ledger([]);
    renderHook(() => useFirstCall({ caller: 'my key' }));
    await tick(0);
    expect(reads[0].query.get('q')).toBe('caller:"my key"');
  });
});
