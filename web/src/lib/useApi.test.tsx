// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../api/client';
import { useApi } from './useApi';

// held answers each request when the test calls release, so the test picks the order.
function held() {
  const waiting: { req: ApiRequest; done: (body: unknown) => void }[] = [];
  setTransport((req) => new Promise((resolve) => {
    waiting.push({ req, done: (body) => resolve({ status: 200, body: JSON.stringify(body) }) });
  }));
  return waiting;
}

describe('useApi', () => {
  it('skips a null path', () => {
    const waiting = held();
    const { result } = renderHook(() => useApi(null));
    expect(result.current.loading).toBe(false);
    expect(waiting).toHaveLength(0);
  });

  it('refetches on a new query and drops a stale answer', async () => {
    const waiting = held();
    const { result, rerender } = renderHook(({ q }) => useApi<{ n: number }>('/admin/v1/calls', { q }), { initialProps: { q: 'a' } });
    expect(result.current.loading).toBe(true);
    rerender({ q: 'b' });
    expect(waiting.map((w) => w.req.query.get('q'))).toEqual(['a', 'b']);
    await act(async () => waiting[1].done({ n: 2 }));
    await act(async () => waiting[0].done({ n: 1 }));
    expect(result.current).toMatchObject({ data: { n: 2 }, loading: false });
  });

  it('keeps the data while it reloads', async () => {
    const waiting = held();
    const { result } = renderHook(() => useApi<{ n: number }>('/admin/v1/status'));
    await act(async () => waiting[0].done({ n: 1 }));
    act(() => result.current.reload());
    expect(result.current).toMatchObject({ data: { n: 1 }, loading: true });
    await act(async () => waiting[1].done({ n: 3 }));
    await waitFor(() => expect(result.current).toMatchObject({ data: { n: 3 }, loading: false }));
  });

  it('gives the error', async () => {
    setTransport(async () => ({ status: 409, body: '{"error":{"code":"conflict","message":"it changed"}}' }));
    const { result } = renderHook(() => useApi('/admin/v1/status'));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect((result.current.error as Error).message).toBe('it changed');
  });
});
