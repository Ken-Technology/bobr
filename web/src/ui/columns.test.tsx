// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, render, renderHook, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useColumns, useDensity, useFolds } from './columns';
import { ColumnsMenu } from './ColumnsMenu';
import { type Column, DataTable } from './DataTable';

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

  it('names a column with an empty header by its key, and never hides it: it holds a row\'s actions', () => {
    const cols: Col[] = [
      { key: 'name', header: 'Name', cell },
      { key: 'model', header: 'Model', cell },
      { key: 'more', header: '', cell },
      { key: 'edit', header: '  ', cell },
      { key: 'open', header: null, cell },
      { key: 'copy', header: '', label: 'Copy', cell },
      { key: 'pin', header: <i />, label: '', cell },
    ];
    localStorage.setItem('bobr-cols:t-blank', '["more","edit","open","copy"]');
    const { result } = renderHook(() => useColumns('t-blank', cols));
    expect(result.current.menu.columns).toEqual([
      { key: 'name', label: 'Name', fixed: true },
      { key: 'model', label: 'Model', fixed: false },
      { key: 'more', label: 'more', fixed: true },
      { key: 'edit', label: 'edit', fixed: true },
      { key: 'open', label: 'open', fixed: true },
      { key: 'copy', label: 'Copy', fixed: false }, // named, so it can hide
      { key: 'pin', label: 'pin', fixed: false }, // an icon header draws something
    ]);
    expect(keys(result.current.columns)).toEqual(['name', 'model', 'more', 'edit', 'open', 'pin']);
    act(() => result.current.menu.onToggle('more'));
    expect(keys(result.current.columns)).toEqual(['name', 'model', 'more', 'edit', 'open', 'pin']);
  });

  it('counts every toggle of one update, each on what the one before it stored', () => {
    const { result } = renderHook(() => useColumns('t-twice', COLS));
    act(() => {
      result.current.menu.onToggle('model');
      result.current.menu.onToggle('took');
    });
    expect(localStorage.getItem('bobr-cols:t-twice')).toBe('["model","took"]');
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'cost']);
    act(() => {
      result.current.menu.onToggle('model');
      result.current.menu.onToggle('state');
      result.current.menu.onToggle('state');
    });
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'cost']);
  });
});

describe('useColumns, columns that start hidden', () => {
  const START: Col[] = [...COLS.slice(0, 4), { key: 'tokens', header: 'Tokens', hidden: true, cell }, { key: 'trace', header: 'Trace', hidden: true, cell }, COLS[4]];
  const DEFAULT = ['state', 'name', 'model', 'took', 'cost'];

  it('leaves such a column off until a person turns it on in the menu, and keeps that choice', () => {
    const { result } = renderHook(() => useColumns('t-start', START));
    expect(keys(result.current.columns)).toEqual(DEFAULT);
    // the menu lists it, unticked, and nothing is a choice yet
    expect(result.current.menu.columns.map((c) => c.key)).toEqual(['state', 'name', 'model', 'took', 'tokens', 'trace', 'cost']);
    expect([...result.current.menu.hidden]).toEqual(['tokens', 'trace']);
    expect(result.current.menu.changed).toBe(false);
    expect(localStorage.getItem('bobr-cols:t-start')).toBeNull();
    act(() => result.current.menu.onToggle('tokens'));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'took', 'tokens', 'cost']);
    expect([...result.current.menu.hidden]).toEqual(['trace']);
    expect(result.current.menu.changed).toBe(true);
    // another table of the list, mounted later (a reload), shows it too
    expect(keys(renderHook(() => useColumns('t-start', START)).result.current.columns)).toContain('tokens');
    // turned off again, the list is as it started and nothing is a choice
    act(() => result.current.menu.onToggle('tokens'));
    expect(keys(result.current.columns)).toEqual(DEFAULT);
    expect(result.current.menu.changed).toBe(false);
  });

  it('brings the defaults back on Reset: what a person hid shows, what they turned on is off again', () => {
    const { result } = renderHook(() => useColumns('t-start-reset', START));
    act(() => result.current.menu.onToggle('model'));
    act(() => result.current.menu.onToggle('trace'));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'took', 'trace', 'cost']);
    expect(result.current.menu.changed).toBe(true);
    act(() => result.current.menu.onReset());
    expect(keys(result.current.columns)).toEqual(DEFAULT);
    expect([...result.current.menu.hidden]).toEqual(['tokens', 'trace']);
    expect(result.current.menu.changed).toBe(false);
  });

  it('keeps a choice stored before the list had such columns: what was hidden stays hidden', () => {
    localStorage.setItem('bobr-cols:t-start-old', JSON.stringify(['model']));
    const { result } = renderHook(() => useColumns('t-start-old', START));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'took', 'cost']);
    expect([...result.current.menu.hidden].sort()).toEqual(['model', 'tokens', 'trace']);
    act(() => result.current.menu.onToggle('trace'));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'took', 'trace', 'cost']);
    // the stored value is still a list of keys the older reader takes: it hides model, and passes over the rest
    expect(JSON.parse(localStorage.getItem('bobr-cols:t-start-old')!)).toEqual(['model', '+trace']);
  });

  it('turns on a column that starts hidden and that a person had hidden before it did', () => {
    // "tokens" was a column a person hid; the list now starts it hidden. The old key says nothing new.
    localStorage.setItem('bobr-cols:t-start-was', JSON.stringify(['tokens']));
    const { result } = renderHook(() => useColumns('t-start-was', START));
    expect(keys(result.current.columns)).toEqual(DEFAULT);
    expect(result.current.menu.changed).toBe(false);
    act(() => result.current.menu.onToggle('tokens'));
    expect(keys(result.current.columns)).toEqual(['state', 'name', 'model', 'took', 'tokens', 'cost']);
    expect(result.current.menu.hidden.has('tokens')).toBe(false);
    act(() => result.current.menu.onToggle('tokens'));
    expect(keys(result.current.columns)).toEqual(DEFAULT);
  });

  it('never starts the title or a column that cannot be hidden off, and a list with no such column has no change to say', () => {
    const cols: Col[] = [{ ...COLS[1], hidden: true }, { ...COLS[4], hidden: true }, COLS[2]];
    const { result } = renderHook(() => useColumns('t-start-fixed', cols));
    expect(keys(result.current.columns)).toEqual(['name', 'cost', 'model']);
    expect([...result.current.menu.hidden]).toEqual([]);
    expect(renderHook(() => useColumns('t-first-again', COLS)).result.current.menu.changed).toBe(false);
  });
});

describe('a list sorted by a column a person hides', () => {
  interface Op { name: string; calls: number }
  const OPS: Op[] = [{ name: 'b', calls: 2 }, { name: 'a', calls: 1 }, { name: 'c', calls: 3 }];
  const OP_COLS: Column<Op>[] = [
    { key: 'name', header: 'Name', cell: (o) => o.name, sort: (a, b) => a.name.localeCompare(b.name) },
    { key: 'calls', header: 'Calls', cell: (o) => o.calls, sort: (a, b) => a.calls - b.calls },
  ];
  function List({ id, server }: { id: string; server?: boolean }) {
    const cols = useColumns(id, OP_COLS);
    return (
      <>
        <ColumnsMenu {...cols.menu} />
        <DataTable label="Operations" rows={OPS} columns={cols.columns} rowKey={(o) => o.name} serverSort={server} />
      </>
    );
  }
  const order = () => screen.getAllByRole('rowheader').map((r) => r.textContent);
  const tick = async (user: ReturnType<typeof userEvent.setup>, name: string) => {
    await user.click(screen.getByRole('button', { name: /^Columns/ }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name }));
    await user.keyboard('{Escape}');
  };

  it('keeps the rows in that order, and shows the sort again when the column is back', async () => {
    const user = userEvent.setup();
    render(<List id="t-sorted" />);
    expect(order()).toEqual(['b', 'a', 'c']);
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(order()).toEqual(['a', 'b', 'c']);
    await tick(user, 'Calls');
    expect(screen.queryByRole('columnheader', { name: 'Calls' })).toBeNull();
    expect(order()).toEqual(['a', 'b', 'c']);
    // no header claims a sort that is not its own
    expect(screen.getByRole('columnheader', { name: 'Name' }).getAttribute('aria-sort')).toBeNull();
    await tick(user, 'Calls');
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('ascending');
    expect(order()).toEqual(['a', 'b', 'c']);
    // a press on its header goes on from there: highest first
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(order()).toEqual(['c', 'b', 'a']);
  });

  it('sorts by another column from a press on its header while the first is hidden', async () => {
    const user = userEvent.setup();
    render(<List id="t-sorted-other" />);
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(order()).toEqual(['c', 'b', 'a']);
    await tick(user, 'Calls');
    expect(order()).toEqual(['c', 'b', 'a']);
    await user.click(screen.getByRole('button', { name: 'Name' }));
    expect(order()).toEqual(['a', 'b', 'c']);
    expect(screen.getByRole('columnheader', { name: 'Name' }).getAttribute('aria-sort')).toBe('ascending');
  });
});

describe('useDensity', () => {
  it('is comfortable at first, keeps the pick in localStorage under the list, and leaves other lists alone', () => {
    const { result } = renderHook(() => useDensity('d-first'));
    const other = renderHook(() => useDensity('d-other'));
    expect(result.current[0]).toBe('comfortable');
    act(() => result.current[1]('compact'));
    expect(result.current[0]).toBe('compact');
    expect(localStorage.getItem('bobr-density:d-first')).toBe('"compact"');
    expect(other.result.current[0]).toBe('comfortable');
    // A second table of the list, mounted later, has the same height.
    expect(renderHook(() => useDensity('d-first')).result.current[0]).toBe('compact');
    act(() => result.current[1]('comfortable'));
    expect(result.current[0]).toBe('comfortable');
  });

  it('reads a stored value that is no row height as comfortable', () => {
    localStorage.setItem('bobr-density:d-odd', '"tiny"');
    expect(renderHook(() => useDensity('d-odd')).result.current[0]).toBe('comfortable');
    localStorage.setItem('bobr-density:d-bad', '{not json');
    expect(renderHook(() => useDensity('d-bad')).result.current[0]).toBe('comfortable');
  });
});

describe('useFolds', () => {
  it("is ui/folds.ts's, handed on to the lists beside their columns", () => {
    const { result } = renderHook(() => useFolds('f-own'));
    act(() => result.current[1]('support', true));
    expect([...result.current[0]]).toEqual(['support']);
  });
});
