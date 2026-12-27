// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { stored, useStored } from './stored';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('stored', () => {
  it('reads the fallback until a value is set, then the value, kept in localStorage as JSON', () => {
    const s = stored<string[]>('t-read', []);
    expect(s.get()).toEqual([]);
    s.set(['cost', 'model']);
    expect(s.get()).toEqual(['cost', 'model']);
    expect(localStorage.getItem('t-read')).toBe('["cost","model"]');
    // Another reader of the key sees it too.
    expect(stored<string[]>('t-read', []).get()).toEqual(['cost', 'model']);
  });

  it('tells every subscriber of the key, and none of another key, until they leave', () => {
    const a = vi.fn();
    const b = vi.fn();
    const other = vi.fn();
    const leave = stored('t-tell', 0).subscribe(a);
    stored('t-tell', 0).subscribe(b);
    stored('t-tell-other', 0).subscribe(other);
    stored('t-tell', 0).set(1);
    expect([a.mock.calls.length, b.mock.calls.length, other.mock.calls.length]).toEqual([1, 1, 0]);
    leave();
    stored('t-tell', 0).set(2);
    expect([a.mock.calls.length, b.mock.calls.length]).toEqual([1, 2]);
  });

  it('returns the same value until the key changes, so a component can read it while it draws', () => {
    const s = stored<string[]>('t-same', []);
    expect(s.get()).toBe(s.get());
    s.set(['a']);
    const first = s.get();
    expect(s.get()).toBe(first);
    s.set(['a', 'b']);
    expect(s.get()).not.toBe(first);
  });

  it('hears another tab: a storage event for the key tells its subscribers, and the new value is read', () => {
    const s = stored<string[]>('t-tab', []);
    const heard = vi.fn();
    s.subscribe(heard);
    localStorage.setItem('t-tab', '["took"]');
    window.dispatchEvent(new StorageEvent('storage', { key: 't-tab' }));
    expect(heard).toHaveBeenCalledTimes(1);
    expect(s.get()).toEqual(['took']);
    // key is null when the other tab cleared the storage: everyone is told.
    localStorage.clear();
    window.dispatchEvent(new StorageEvent('storage', { key: null }));
    expect(heard).toHaveBeenCalledTimes(2);
    expect(s.get()).toEqual([]);
  });

  it('reads the fallback when the text under the key is not JSON', () => {
    localStorage.setItem('t-bad', '{not json');
    expect(stored('t-bad', 7).get()).toBe(7);
  });

  it('keeps the value for the page when the browser blocks storage', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked'); });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked'); });
    const s = stored('t-blocked', 'light');
    expect(s.get()).toBe('light');
    s.set('dark');
    expect(s.get()).toBe('dark');
    expect(stored('t-blocked', 'light').get()).toBe('dark');
  });

  it('keeps a value the storage refused to write (it is full), until a write goes through again', () => {
    localStorage.setItem('t-full', '"light"');
    const s = stored('t-full', 'light');
    const full = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('full'); });
    s.set('dark');
    expect(s.get()).toBe('dark');
    full.mockRestore();
    s.set('auto');
    expect(s.get()).toBe('auto');
    expect(localStorage.getItem('t-full')).toBe('"auto"');
  });

  it('keeps two components that read one key in step', () => {
    const a = renderHook(() => useStored<string[]>('t-hook', []));
    const b = renderHook(() => useStored<string[]>('t-hook', []));
    expect(a.result.current[0]).toEqual([]);
    act(() => a.result.current[1](['model']));
    expect(a.result.current[0]).toEqual(['model']);
    expect(b.result.current[0]).toEqual(['model']);
  });
});
