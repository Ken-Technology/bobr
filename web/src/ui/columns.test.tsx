// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useColumns } from './columns';
import type { Column } from './DataTable';

interface Row { name: string }

// The wider type is what task 02 adds to Column; the hook reads it before and after that lands.
type Col = Column<Row> & { label?: string; hideable?: boolean; icon?: boolean };

const cell = () => null;
const COLS: Col[] = [
  { key: 'state', header: <i />, label: 'Status', icon: true, cell },
  { key: 'name', header: 'Name', cell },
  { key: 'model', header: 'Model', cell },
  { key: 'took', header: <b>Took</b>, cell },
  { key: 'cost', header: 'Cost', hideable: false, cell },
];

const keys = (cols: Column<Row>[]) => cols.map((c) => c.key);

describe('useColumns', () => {
  it('draws every column at first, and names each for the menu: its label, else its text header, else its key', () => {
    const { result } = renderHook(() => useColumns('t-first', COLS));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'took', 'cost']);
    expect(result.current.menu.columns).toEqual([
      { key: 'state', label: 'Status', fixed: false },
      { key: 'name', label: 'Name', fixed: true }, // the title: the first column that is not an icon
      { key: 'model', label: 'Model', fixed: false },
      { key: 'took', label: 'took', fixed: false },
      { key: 'cost', label: 'Cost', fixed: true }, // hideable: false
    ]);
    expect([...result.current.menu.hidden]).toEqual([]);
  });

  it('hides and shows a column, keeps it in localStorage under the list, and resets', () => {
    const { result } = renderHook(() => useColumns('t-hide', COLS));
    act(() => result.current.menu.onToggle('model'));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'took', 'cost']);
    expect([...result.current.menu.hidden]).toEqual(['model']);
    expect(localStorage.getItem('bobr-cols:t-hide')).toBe('["model"]');
    act(() => result.current.menu.onToggle('state'));
    act(() => result.current.menu.onToggle('model'));
    expect(keys(result.current.columns)).toEqual(['name', 'model', 'took', 'cost']);
    act(() => result.current.menu.onReset());
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'took', 'cost']);
    expect(localStorage.getItem('bobr-cols:t-hide')).toBe('[]');
  });

  it('never hides the title or a column that is not hideable, whatever storage says', () => {
    localStorage.setItem('bobr-cols:t-fixed', '["name","cost","took"]');
    const { result } = renderHook(() => useColumns('t-fixed', COLS));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'cost']);
    act(() => result.current.menu.onToggle('name'));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'cost']);
  });

  it('keeps several tables that share a list in step, also one that mounts later, and leaves other lists alone', () => {
    const a = renderHook(() => useColumns('t-shared', COLS));
    const b = renderHook(() => useColumns('t-shared', COLS.slice(1)));
    const other = renderHook(() => useColumns('t-other', COLS));
    act(() => a.result.current.menu.onToggle('took'));
    expect(keys(a.result.current.columns)).toEqual(['state', 'name', 'model', 'cost']);
    expect(keys(b.result.current.columns)).toEqual(['name', 'model', 'cost']);
    expect(keys(other.result.current.columns)).toEqual(['state', 'name', 'model', 'took', 'cost']);
    const late = renderHook(() => useColumns('t-shared', COLS));
    expect(keys(late.result.current.columns)).toEqual(['state', 'name', 'model', 'cost']);
  });

  it('reads a stored value that is not a list of keys as nothing hidden', () => {
    localStorage.setItem('bobr-cols:t-odd', '{"model":true}');
    const { result } = renderHook(() => useColumns('t-odd', COLS));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'took', 'cost']);
  });
});
