// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ApiError, type ApiRequest, type ApiResponse, setTransport } from '../../api/client';
import type { QueryResult } from '../analytics/analytics';
import type { Request } from './plan';
import { IN_FLIGHT, useClock, useDashboard } from './useDashboard';

const result = (n: number): QueryResult =>
  ({ columns: [], rows: [], totals: { keys: [], values: [n] }, filters: [], source: 'raw', approximate: false });
const ok = (n: number): ApiResponse => ({ status: 200, body: JSON.stringify(result(n)) });
const busy: ApiResponse = { status: 429, body: JSON.stringify({ error: { code: 'rate_limited', message: 'too many queries at once' } }) };
const requests = (n: number, tag = 'calls'): Request[] => Array.from({ length: n }, (_, i) => ({ id: `r${i}`, spec: { measures: [tag], limit: i + 1 } }));
const limitOf = (req: ApiRequest) => (JSON.parse(req.body ?? '{}') as { limit: number }).limit;

describe('useDashboard', () => {
  it('sends the requests in order, two at a time', async () => {
    let open = 0;
    let most = 0;
    const started: number[] = [];
    const release: (() => void)[] = [];
    setTransport((req) => new Promise((resolve) => {
      expect([req.method, req.path]).toEqual(['POST', '/admin/v1/query']);
      open++;
      most = Math.max(most, open);
      started.push(limitOf(req));
      release.push(() => {
        open--;
        resolve(ok(limitOf(req)));
      });
    }));
    const { result: hook } = renderHook(() => useDashboard(requests(5)));
    await waitFor(() => expect(started).toEqual([1, 2]));
    expect(hook.current.answerOf('r0')).toEqual({ loading: true });
    for (let done = 0; done < 5; done++) {
      await waitFor(() => expect(release.length).toBeGreaterThan(done));
      await act(async () => release[done]());
    }
    await waitFor(() => expect(hook.current.answerOf('r4').loading).toBe(false));
    expect(most).toBe(IN_FLIGHT);
    expect(started).toEqual([1, 2, 3, 4, 5]);
    expect(hook.current.answerOf('r2').data?.totals.values).toEqual([3]);
    // A request the plan does not hold is still loading, never an error.
    expect(hook.current.answerOf('nope')).toEqual({ loading: true });
  });

  it('asks once more after a 429, and gives up after a second one', async () => {
    const asked: number[] = [];
    setTransport(async (req) => {
      const n = limitOf(req);
      asked.push(n);
      // r0 is busy once; r1 is busy both times.
      if (n === 1) return asked.filter((x) => x === 1).length === 1 ? busy : ok(1);
      return busy;
    });
    const { result: hook } = renderHook(() => useDashboard(requests(2), 0));
    await waitFor(() => expect(hook.current.answerOf('r1').loading).toBe(false));
    await waitFor(() => expect(hook.current.answerOf('r0').loading).toBe(false));
    expect(hook.current.answerOf('r0').data?.totals.values).toEqual([1]);
    const error = hook.current.answerOf('r1').error;
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(429);
    expect(asked.filter((x) => x === 1)).toHaveLength(2);
    expect(asked.filter((x) => x === 2)).toHaveLength(2);
  });

  it('keeps another error as the request\'s own, without asking again', async () => {
    let asked = 0;
    setTransport(async () => {
      asked++;
      return { status: 400, body: JSON.stringify({ error: { code: 'invalid', message: 'unknown dimension "nope"' } }) };
    });
    const { result: hook } = renderHook(() => useDashboard(requests(1), 0));
    await waitFor(() => expect(hook.current.answerOf('r0').loading).toBe(false));
    expect((hook.current.answerOf('r0').error as ApiError).message).toBe('unknown dimension "nope"');
    expect(asked).toBe(1);
  });

  it('drops the answers of an older set of requests, and asks all again on reload', async () => {
    const release = new Map<string, () => void>();
    const asked: string[] = [];
    setTransport((req) => new Promise((resolve) => {
      const tag = (JSON.parse(req.body ?? '{}') as { measures: string[] }).measures[0];
      asked.push(tag);
      release.set(tag, () => resolve(ok(tag === 'calls' ? 1 : 2)));
    }));
    const { result: hook, rerender } = renderHook(({ tag }) => useDashboard(requests(1, tag), 0), { initialProps: { tag: 'calls' } });
    await waitFor(() => expect(asked).toEqual(['calls']));
    rerender({ tag: 'cost_usd' });
    await waitFor(() => expect(asked).toEqual(['calls', 'cost_usd']));
    // The old answer comes late: it is not this set's.
    await act(async () => release.get('calls')!());
    expect(hook.current.answerOf('r0')).toEqual({ loading: true });
    await act(async () => release.get('cost_usd')!());
    await waitFor(() => expect(hook.current.answerOf('r0').data?.totals.values).toEqual([2]));
    // The same requests drawn again send nothing.
    rerender({ tag: 'cost_usd' });
    expect(asked).toHaveLength(2);
    act(() => hook.current.reload());
    await waitFor(() => expect(asked).toEqual(['calls', 'cost_usd', 'cost_usd']));
    expect(hook.current.answerOf('r0')).toEqual({ loading: true });
  });

  it('sends nothing after it is gone', async () => {
    const release: (() => void)[] = [];
    let asked = 0;
    setTransport(() => new Promise((resolve) => {
      asked++;
      release.push(() => resolve(ok(asked)));
    }));
    const { unmount } = renderHook(() => useDashboard(requests(4)));
    await waitFor(() => expect(asked).toBe(2));
    unmount();
    await act(async () => release.forEach((go) => go()));
    await new Promise((r) => setTimeout(r, 10));
    expect(asked).toBe(2);
  });

  it('does not ask again after a 429 once it is gone', async () => {
    const release: (() => void)[] = [];
    let asked = 0;
    setTransport(() => new Promise((resolve) => {
      asked++;
      release.push(() => resolve(busy));
    }));
    const { unmount } = renderHook(() => useDashboard(requests(1), 0));
    await waitFor(() => expect(asked).toBe(1));
    unmount();
    await act(async () => release[0]());
    await new Promise((r) => setTimeout(r, 10));
    expect(asked).toBe(1);
  });
});

describe('useClock', () => {
  it('holds now while the key is the same, and moves it for a new key or a refresh', async () => {
    const { result: hook, rerender } = renderHook(({ key }) => useClock(key), { initialProps: { key: 'a' } });
    const first = hook.current.now;
    rerender({ key: 'a' });
    expect(hook.current.now).toBe(first);
    await new Promise((r) => setTimeout(r, 5));
    rerender({ key: 'b' });
    const second = hook.current.now;
    expect(second).not.toBe(first);
    act(() => hook.current.refresh());
    expect(hook.current.now).not.toBe(second);
  });
});
