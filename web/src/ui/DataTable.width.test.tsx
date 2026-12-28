// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, renderHook, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { windowOf } from '../test/window';
import { useColumns } from './columns';
import { ColumnsMenu } from './ColumnsMenu';
import { type Column, DataTable } from './DataTable';
import { useListSorts } from './listSort';

interface Op { name: string; model: string; calls: number }

const OPS: Op[] = [
  { name: 'support.reply', model: 'large-1', calls: 3 },
  { name: 'support.triage', model: 'small-1', calls: 9 },
  { name: 'docs.search', model: 'large-1', calls: 1 },
];

const COLUMNS: Column<Op>[] = [
  { key: 'name', header: 'Name', cell: (r) => r.name },
  { key: 'model', header: 'Model', from: 1280, cell: (r) => r.model },
  { key: 'calls', header: 'Calls', from: 1100, sort: (a, b) => a.calls - b.calls, cell: (r) => r.calls },
];
const key = (r: Op) => r.name;

const heads = () => screen.getAllByRole('columnheader').map((h) => h.textContent);
const names = () => screen.getAllByRole('rowheader').map((h) => h.textContent);
const cellsOf = (name: string) => within(screen.getByRole('row', { name: new RegExp(name.replace('.', '\\.')) })).queryAllByRole('cell').map((c) => c.querySelector('.dtbl-v')?.textContent);

describe('a column drawn from a window width (from)', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('is left out, header and cells, under its width and drawn from it: absent at 1279px and present at 1280px', () => {
    const w = windowOf(1279);
    render(<DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={key} />);
    expect(heads()).toEqual(['Name', 'Calls']);
    expect(cellsOf('support.reply')).toEqual(['3']);
    w.resize(1280);
    expect(heads()).toEqual(['Name', 'Model', 'Calls']);
    expect(cellsOf('support.reply')).toEqual(['large-1', '3']);
    w.resize(1024);
    expect(heads()).toEqual(['Name']);
    expect(cellsOf('support.reply')).toEqual([]);
  });

  it('is drawn at every width by a table that names none, and where the window cannot be asked', () => {
    render(<DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={key} />);
    expect(heads()).toEqual(['Name', 'Model', 'Calls']);
  });

  it("stays in a phone's card: a phone has its own layout", () => {
    windowOf(390);
    render(<DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={key} />);
    expect(heads()).toEqual(['Name', 'Model', 'Calls']);
    expect(cellsOf('support.reply')).toEqual(['large-1', '3']);
  });

  it('never leaves out the title, the row\'s name', () => {
    windowOf(1024);
    render(<DataTable label="Operations" rows={OPS} columns={[{ ...COLUMNS[0], from: 1280 }, COLUMNS[1]]} rowKey={key} />);
    expect(heads()).toEqual(['Name']);
    expect(names()).toEqual(['support.reply', 'support.triage', 'docs.search']);
  });

  it('keeps the rows in the order of a sort whose column the width leaves out, and still says the sort to the sort control', () => {
    const w = windowOf(1280);
    const said = renderHook(() => useListSorts());
    render(<DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={key} sort={{ key: 'calls', dir: 'desc' }} />);
    expect(names()).toEqual(['support.triage', 'support.reply', 'docs.search']);
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    w.resize(1024);
    expect(heads()).toEqual(['Name']);
    expect(names()).toEqual(['support.triage', 'support.reply', 'docs.search']);
    const sorts = said.result.current.find((s) => s.label === 'Operations');
    expect(sorts?.columns.map((c) => [c.key, c.on, c.desc])).toEqual([['calls', true, true]]);
    // A press on the control still sorts by the column the window has no room for.
    act(() => sorts?.sortBy('calls'));
    expect(names()).toEqual(['docs.search', 'support.reply', 'support.triage']);
    w.resize(1280);
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('ascending');
  });
});

function Picked() {
  const cols = useColumns('t-width', COLUMNS);
  return (
    <>
      <ColumnsMenu {...cols.menu} />
      <DataTable label="Operations" rows={OPS} columns={cols.columns} rowKey={key} />
    </>
  );
}

describe('the columns menu of a list with a column drawn from a width', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it('says "Hidden at this width" on the row of a column the window leaves out, and its box cannot be ticked', async () => {
    const user = userEvent.setup();
    const w = windowOf(1152);
    render(<Picked />);
    expect(heads()).toEqual(['Name', 'Calls']);
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const panel = screen.getByRole('dialog', { name: 'Columns' });
    const rows = () => (within(panel).getAllByRole('checkbox') as HTMLInputElement[]).map((b) => [b.labels![0].textContent, b.checked, b.disabled]);
    expect(rows()).toEqual([['Name', true, true], ['ModelHidden at this width', false, true], ['Calls', true, false]]);
    await user.click(within(panel).getByText('Model'));
    expect(heads()).toEqual(['Name', 'Calls']);
    expect(localStorage.getItem('bobr-cols:t-width')).toBeNull();
    // With the room back the row is a column's own again, ticked as the person left it.
    w.resize(1280);
    expect(rows()).toEqual([['Name', true, true], ['Model', true, false], ['Calls', true, false]]);
    expect(heads()).toEqual(['Name', 'Model', 'Calls']);
    await user.click(within(panel).getByRole('checkbox', { name: 'Model' }));
    expect(heads()).toEqual(['Name', 'Calls']);
  });
});
