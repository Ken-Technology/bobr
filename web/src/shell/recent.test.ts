// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { recent, remember, useRecent } from './recent';

describe('recently viewed', () => {
  it('keeps the eight newest, newest first', () => {
    for (let i = 1; i <= 10; i++) remember('p-eight', { href: `#/operations/op-${i}`, label: `op-${i}` }, i);
    expect(recent('p-eight').map((r) => r.label)).toEqual(['op-10', 'op-9', 'op-8', 'op-7', 'op-6', 'op-5', 'op-4', 'op-3']);
    expect(JSON.parse(localStorage.getItem('bobr-recent:p-eight')!)).toHaveLength(8);
  });

  it('keeps an address once, moving it to the front with its newest name', () => {
    remember('p-once', { href: '#/models/large-1', label: 'large-1' }, 1);
    remember('p-once', { href: '#/vendors/fake-a', label: 'fake-a' }, 2);
    remember('p-once', { href: '#/models/large-1', label: 'large-1 (renamed)' }, 3);
    expect(recent('p-once')).toEqual([
      { href: '#/models/large-1', label: 'large-1 (renamed)', at: 3 },
      { href: '#/vendors/fake-a', label: 'fake-a', at: 2 },
    ]);
  });

  it('does not write again for the page already first', () => {
    remember('p-same', { href: '#/models/large-1', label: 'large-1' }, 1);
    remember('p-same', { href: '#/models/large-1', label: 'large-1' }, 9);
    expect(recent('p-same')).toEqual([{ href: '#/models/large-1', label: 'large-1', at: 1 }]);
  });

  it('keeps each project apart', () => {
    remember('p-a', { href: '#/models/large-1', label: 'large-1' }, 1);
    expect(recent('p-b')).toEqual([]);
  });

  it('ignores a page with no name or no address in the app', () => {
    remember('p-none', { href: '#/models/large-1', label: '  ' }, 1);
    remember('p-none', { href: 'https://example.com/', label: 'elsewhere' }, 2);
    expect(recent('p-none')).toEqual([]);
  });

  it('reads nothing from a store that holds something else', () => {
    localStorage.setItem('bobr-recent:p-odd', JSON.stringify([{ href: 7 }, 'x', { href: '#/models/large-1', label: 'large-1', at: 4 }]));
    expect(recent('p-odd')).toEqual([{ href: '#/models/large-1', label: 'large-1', at: 4 }]);
    localStorage.setItem('bobr-recent:p-odd', JSON.stringify({ href: '#/models/large-1' }));
    expect(recent('p-odd')).toEqual([]);
  });

  it('tells a mounted reader when a page is viewed', () => {
    const { result } = renderHook(() => useRecent('p-live'));
    expect(result.current).toEqual([]);
    act(() => remember('p-live', { href: '#/budget/support', label: 'support' }, 5));
    expect(result.current).toEqual([{ href: '#/budget/support', label: 'support', at: 5 }]);
  });
});
