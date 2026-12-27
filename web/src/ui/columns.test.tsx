// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, render, renderHook, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { FixtureRoute } from '../fixtures/transport';
import { renderWithApp } from '../test/render';
import { forgetFolds, useColumns, useDensity, useFolds } from './columns';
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
  const ANA = { project: 'demo', who: 'ana@example.com' };
  const BO = { project: 'demo', who: 'bo@example.com' };
  const ANA_KEY = 'bobr-folds:demo:ana%40example.com';
  const BO_KEY = 'bobr-folds:demo:bo%40example.com';
  const folds = () => Object.fromEntries(Object.keys(localStorage).filter((k) => k.startsWith('bobr-folds:')).sort().map((k) => [k, localStorage.getItem(k)]));

  it('keeps the folded groups per project and person, as Recently viewed keeps its pages', () => {
    const { result } = renderHook(() => useFolds('operations', ANA));
    expect([...result.current[0]]).toEqual([]);
    act(() => result.current[1]('support', true));
    expect([...result.current[0]]).toEqual(['support']);
    expect(folds()).toEqual({ [ANA_KEY]: '{"operations":["support"]}' });
    // A second table of the list, mounted later, folds the same groups; another list of the same person does not.
    expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual(['support']);
    const other = renderHook(() => useFolds('agents', ANA));
    expect([...other.result.current[0]]).toEqual([]);
    act(() => other.result.current[1]('claude-code', true));
    expect(folds()).toEqual({ [ANA_KEY]: '{"operations":["support"],"agents":["claude-code"]}' });
    // The next person on the browser, and the same person in another project, start with nothing folded.
    expect([...renderHook(() => useFolds('operations', BO)).result.current[0]]).toEqual([]);
    expect([...renderHook(() => useFolds('operations', { project: 'other', who: ANA.who })).result.current[0]]).toEqual([]);
  });

  it('takes its key out of the browser when the last group is opened again', () => {
    const { result } = renderHook(() => useFolds('operations', ANA));
    act(() => result.current[1]('support', true));
    act(() => result.current[1]('search', true));
    act(() => result.current[1]('support', false));
    expect(folds()).toEqual({ [ANA_KEY]: '{"operations":["search"]}' });
    act(() => result.current[1]('search', false));
    expect([...result.current[0]]).toEqual([]);
    // The key holds the person's name: nothing folded leaves nothing behind.
    expect(folds()).toEqual({});
  });

  it('removes what the old key held on the first read, and folds nothing from it', () => {
    localStorage.setItem('bobr-folds:operations', '["support"]');
    localStorage.setItem('bobr-folds:other-list', '["search"]');
    const { result } = renderHook(() => useFolds('operations', ANA));
    expect([...result.current[0]]).toEqual([]);
    // Only this list's: the old entry of another list goes when that list is read.
    expect(folds()).toEqual({ 'bobr-folds:other-list': '["search"]' });
  });

  it('drops a stored group the list no longer has on the next write, when the write names the list\'s groups', () => {
    localStorage.setItem(ANA_KEY, '{"operations":["gone","support"],"agents":["old-agent"]}');
    const { result } = renderHook(() => useFolds('operations', ANA));
    // A read drops nothing: the group may only be out of what the list shows now.
    expect([...result.current[0]]).toEqual(['gone', 'support']);
    // Nor does a write that does not say which groups the list has.
    act(() => result.current[1]('search', true));
    expect(folds()).toEqual({ [ANA_KEY]: '{"agents":["old-agent"],"operations":["gone","support","search"]}' });
    // One that does drops the names not among them, of this list alone.
    act(() => result.current[1]('agents', true, ['agents', 'search', 'support']));
    expect([...result.current[0]]).toEqual(['support', 'search', 'agents']);
    expect(folds()).toEqual({ [ANA_KEY]: '{"agents":["old-agent"],"operations":["support","search","agents"]}' });
    act(() => result.current[1]('agents', false, ['agents']));
    expect(folds()).toEqual({ [ANA_KEY]: '{"agents":["old-agent"]}' });
  });

  it('forgets one person\'s folds in one project and leaves every other', () => {
    localStorage.setItem(BO_KEY, '{"operations":["search"]}');
    localStorage.setItem('bobr-folds:other:ana%40example.com', '{"operations":["agents"]}');
    const { result } = renderHook(() => useFolds('operations', ANA));
    act(() => result.current[1]('support', true));
    forgetFolds(ANA.project, ANA.who);
    expect(folds()).toEqual({ [BO_KEY]: '{"operations":["search"]}', 'bobr-folds:other:ana%40example.com': '{"operations":["agents"]}' });
    expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual([]);
  });

  it('keeps nothing in the browser when it is not told whose the folds are: they last as long as the table', () => {
    const { result, unmount } = renderHook(() => useFolds('operations'));
    act(() => result.current[1]('support', true));
    act(() => result.current[1]('search', true));
    act(() => result.current[1]('support', false, ['search', 'support']));
    expect([...result.current[0]]).toEqual(['search']);
    expect(folds()).toEqual({});
    unmount();
    expect([...renderHook(() => useFolds('operations')).result.current[0]]).toEqual([]);
  });

  it('folds nothing and keeps nothing for a list with no id', () => {
    const { result } = renderHook(() => useFolds(undefined, ANA));
    act(() => result.current[1]('support', true));
    expect([...result.current[0]]).toEqual([]);
    expect(folds()).toEqual({});
  });

  it('reads what it did not write as nothing folded, and a list id like constructor as only an id', () => {
    for (const raw of ['["support"]', '"support"', '{"operations":"support"}', '{"operations":{"support":true}}', '{not json', 'null']) {
      localStorage.setItem(ANA_KEY, raw);
      expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual([]);
    }
    localStorage.setItem(ANA_KEY, '{"operations":["support",7,null]}');
    expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual(['support']);
    expect([...renderHook(() => useFolds('constructor', ANA)).result.current[0]]).toEqual([]);
  });

  it('are the signer\'s own in the app, and go from the browser when that person signs out', async () => {
    // A registry of two groups, as the Operations list reads it.
    const object = (kind: string, name: string, spec: unknown) => ({ project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com' });
    const registry: Record<string, unknown[]> = {
      operation: [object('operation', 'search.embed', { group: 'search', type: 'embedding' }), object('operation', 'support.reply', { group: 'support', type: 'chat' })],
      group: [object('group', 'search', {}), object('group', 'support', {})],
    };
    const objects: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: registry[m![1]] ?? [] }) };
    const { user } = renderWithApp({ hash: '#/operations', routes: [objects] });
    // What the app left before folds had an owner, and what another person folded on this browser.
    localStorage.setItem('bobr-folds:operations', '["support"]');
    localStorage.setItem(BO_KEY, '{"operations":["search"]}');
    const table = await screen.findByRole('table', { name: 'Operations' });
    const open = await within(table).findAllByRole('button', { expanded: true });
    // Neither folds a group for Ana, and the old entry is gone once the list was read.
    expect(within(table).queryAllByRole('button', { expanded: false })).toEqual([]);
    await waitFor(() => expect(Object.keys(folds())).toEqual([BO_KEY]));
    await user.click(open[0]);
    await waitFor(() => expect(within(table).getAllByRole('button', { expanded: false })).toHaveLength(1));
    expect(Object.keys(folds())).toEqual([ANA_KEY, BO_KEY]);
    expect(JSON.parse(localStorage.getItem(ANA_KEY)!)).toEqual({ operations: [expect.any(String)] });
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(localStorage.getItem(ANA_KEY)).toBeNull();
    expect(localStorage.getItem(BO_KEY)).toBe('{"operations":["search"]}');
  });
});
