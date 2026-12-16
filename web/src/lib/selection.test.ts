// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useSelection } from './selection';

describe('useSelection', () => {
  it('keeps what was ticked, and empties when the scope changes', () => {
    const { result, rerender } = renderHook(({ scope }) => useSelection(scope), { initialProps: { scope: 'group=support' } });
    act(() => result.current.onSelect(new Set(['support.reply', 'support.classify'])));
    expect([...result.current.selected]).toEqual(['support.reply', 'support.classify']);
    expect(result.current.size).toBe(2);
    rerender({ scope: 'group=search' });
    expect(result.current.size).toBe(0);
  });

  it('keeps only keys that are still listed', () => {
    const { result, rerender } = renderHook(({ live }) => useSelection('all', live), { initialProps: { live: ['a', 'b', 'c'] as readonly string[] } });
    act(() => result.current.onSelect(new Set(['a', 'c'])));
    rerender({ live: ['a', 'b'] });
    expect([...result.current.selected]).toEqual(['a']);
    expect(result.current.size).toBe(1);
  });

  it('clear empties it', () => {
    const { result } = renderHook(() => useSelection('all'));
    act(() => result.current.onSelect(new Set(['a'])));
    act(() => result.current.clear());
    expect(result.current.size).toBe(0);
  });

  it('hands back the same set while the list holds the same keys', () => {
    const { result, rerender } = renderHook(({ live }) => useSelection('all', live), { initialProps: { live: ['a', 'b'] as readonly string[] } });
    act(() => result.current.onSelect(new Set(['a'])));
    const first = result.current.selected;
    rerender({ live: ['a', 'b'] });
    expect(result.current.selected).toBe(first);
  });

  it('starts from nothing when the filter comes back', () => {
    const { result, rerender } = renderHook(({ scope }) => useSelection(scope), { initialProps: { scope: 'group=support' } });
    act(() => result.current.onSelect(new Set(['support.reply'])));
    rerender({ scope: 'group=search' });
    rerender({ scope: 'group=support' });
    expect(result.current.size).toBe(0);
  });
});
