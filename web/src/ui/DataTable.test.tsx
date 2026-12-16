// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useRef, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type Column, DataTable, type Sort } from './DataTable';

interface Op { name: string; calls: number; group: string }

const OPS: Op[] = [
  { name: 'support.reply', calls: 120, group: 'support' },
  { name: 'docs.summarize', calls: 40, group: 'docs' },
  { name: 'search.rerank', calls: 900, group: 'search' },
  { name: 'agents.plan', calls: 7, group: 'agents' },
  { name: 'support.triage', calls: 300, group: 'support' },
];

const COLUMNS: Column<Op>[] = [
  { key: 'name', header: 'Operation', cell: (r) => r.name, sort: (a, b) => a.name.localeCompare(b.name), mono: true },
  { key: 'calls', header: 'Calls', cell: (r) => r.calls, sort: (a, b) => a.calls - b.calls, align: 'right' },
  { key: 'group', header: 'Group', cell: (r) => r.group, hidePhone: true },
];

const key = (r: Op) => r.name;

// names reads the operation names in the order the table draws them.
function names(): string[] {
  return screen.getAllByRole('rowheader').map((c) => c.textContent ?? '');
}

// Selectable keeps the selection the way a screen does, and reports each change.
function Selectable({ rows = OPS, onSelect, canSelect }: { rows?: Op[]; onSelect?: (keys: Set<string>) => void; canSelect?: (r: Op) => boolean }) {
  const [selected, setSelected] = useState(new Set<string>());
  return (
    <DataTable rows={rows} columns={COLUMNS} rowKey={key} label="Operations" selected={selected} canSelect={canSelect}
      onSelect={(keys) => { setSelected(keys); onSelect?.(keys); }} />
  );
}

describe('DataTable', () => {
  it('draws an empty cell as the faint en dash, never a hyphen', () => {
    const cols: Column<Op>[] = [COLUMNS[0], { key: 'group', header: 'Group', cell: (r) => (r.calls > 100 ? r.group : r.calls > 10 ? '-' : undefined) }];
    render(<DataTable rows={OPS.slice(0, 2).concat(OPS[3])} columns={cols} rowKey={key} label="Operations" />);
    const cells = screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell').at(-1)!);
    expect(cells.map((c) => c.querySelector('.none')?.textContent ?? null)).toEqual([null, '\u2013', '\u2013']);
    expect(cells[0].textContent).toContain('support');
  });

  it('marks a phoneAside cell for the title line, with its header beside the value', () => {
    const cols: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], phoneAside: true }, COLUMNS[2]];
    render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    const [calls, group] = within(screen.getAllByRole('row')[1]).getAllByRole('cell');
    expect(calls.classList.contains('dtbl-aside')).toBe(true);
    expect(calls.querySelector('.dtbl-lbl')?.textContent).toBe('Calls');
    expect(calls.textContent).toContain('120');
    expect(group.classList.contains('dtbl-aside')).toBe(false);
  });

  it('is a real table, labelled, with a header for each column', () => {
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" />);
    const table = screen.getByRole('table', { name: 'Operations' });
    expect(table.tagName).toBe('TABLE');
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Operation', 'Calls', 'Group']);
    expect(names()).toEqual(OPS.map((o) => o.name));
    // only a column with a sort function has a sort button
    expect(screen.queryByRole('button', { name: 'Group' })).toBeNull();
  });

  it('sorts by a header click, and flips on the second click', async () => {
    const user = userEvent.setup();
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" />);
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(names()).toEqual(['agents.plan', 'docs.summarize', 'support.reply', 'support.triage', 'search.rerank']);
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('ascending');
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(names()).toEqual(['search.rerank', 'support.triage', 'support.reply', 'docs.summarize', 'agents.plan']);
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    expect(screen.getByRole('columnheader', { name: 'Operation' }).getAttribute('aria-sort')).toBeNull();
  });

  it('sorts by keyboard', async () => {
    const user = userEvent.setup();
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" />);
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Operation' }));
    await user.keyboard('{Enter}');
    expect(names()).toEqual(['agents.plan', 'docs.summarize', 'search.rerank', 'support.reply', 'support.triage']);
    await user.keyboard(' ');
    expect(names()[0]).toBe('support.triage');
  });

  it('starts from a given sort, and leaves the sort to the caller when it passes onSort too', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" sort={{ key: 'calls', dir: 'desc' }} />);
    expect(names()[0]).toBe('search.rerank');

    const onSort = vi.fn();
    const asc: Sort = { key: 'name', dir: 'asc' };
    rerender(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" sort={asc} onSort={onSort} />);
    expect(names()[0]).toBe('agents.plan');
    await user.click(screen.getByRole('button', { name: 'Operation' }));
    expect(onSort).toHaveBeenCalledWith({ key: 'name', dir: 'desc' });
    // the caller has not changed sort, so the order stays
    expect(names()[0]).toBe('agents.plan');
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(onSort).toHaveBeenLastCalledWith({ key: 'calls', dir: 'asc' });
  });

  it('selects one row, all shown rows, and none again', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<Selectable onSelect={onSelect} />);
    await user.click(screen.getByRole('checkbox', { name: 'Select docs.summarize' }));
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['docs.summarize']));
    expect(screen.getByRole('checkbox', { name: 'Select docs.summarize' })).toHaveProperty('checked', true);

    const all = screen.getByRole('checkbox', { name: 'Select all shown rows' }) as HTMLInputElement;
    expect(all.indeterminate).toBe(true);
    await user.click(all);
    expect(onSelect).toHaveBeenLastCalledWith(new Set(OPS.map(key)));
    expect(all.checked).toBe(true);
    expect(all.indeterminate).toBe(false);
    await user.click(all);
    expect(onSelect).toHaveBeenLastCalledWith(new Set());
  });

  it('selects a span with Shift+click, in the order the rows are drawn', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<Selectable onSelect={onSelect} />);
    await user.click(screen.getByRole('button', { name: 'Calls' })); // agents, docs, reply, triage, rerank
    await user.click(screen.getByRole('checkbox', { name: 'Select docs.summarize' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select support.triage' }));
    await user.keyboard('{/Shift}');
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['docs.summarize', 'support.reply', 'support.triage']));

    // a Shift+click on a selected row clears it and every row up to the last one clicked (support.triage)
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select support.reply' }));
    await user.keyboard('{/Shift}');
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['docs.summarize']));
  });

  it('selects a span across tables that share a range, and within one table in its own order', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const first = OPS.slice(0, 2); // support.reply, docs.summarize
    const second = OPS.slice(2); // search.rerank, agents.plan, support.triage
    function Two() {
      const [selected, setSelected] = useState(new Set<string>());
      const anchor = useRef<string | undefined>(undefined);
      const range = { keys: [...first, ...second].map(key), anchor };
      const pick = (keys: Set<string>) => { setSelected(keys); onSelect(keys); };
      return (
        <>
          <DataTable rows={first} columns={COLUMNS} rowKey={key} label="First" selected={selected} onSelect={pick} range={range} />
          <DataTable rows={second} columns={COLUMNS} rowKey={key} label="Second" selected={selected} onSelect={pick} range={range} />
        </>
      );
    }
    render(<Two />);
    await user.click(screen.getByRole('checkbox', { name: 'Select docs.summarize' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select agents.plan' }));
    await user.keyboard('{/Shift}');
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['docs.summarize', 'search.rerank', 'agents.plan']));
    // Inside one table the span follows that table's own order, here after sorting it by calls.
    const second2 = screen.getByRole('table', { name: 'Second' });
    await user.click(within(second2).getByRole('button', { name: 'Calls' })); // agents.plan 7, support.triage 300, search.rerank 900
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select search.rerank' }));
    await user.keyboard('{/Shift}');
    // From agents.plan (ticked) to search.rerank (ticked), clicking a ticked row clears the span in drawn order.
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['docs.summarize']));
  });

  it('keeps a span inside its own table when tables share no range', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const first = OPS.slice(0, 2); // support.reply, docs.summarize
    const second = OPS.slice(2); // search.rerank, agents.plan, support.triage
    function Two() {
      const [selected, setSelected] = useState(new Set<string>());
      const pick = (keys: Set<string>) => {
        setSelected(keys);
        onSelect(keys);
      };
      return (
        <>
          <DataTable rows={first} columns={COLUMNS} rowKey={key} label="First" selected={selected} onSelect={pick} />
          <DataTable rows={second} columns={COLUMNS} rowKey={key} label="Second" selected={selected} onSelect={pick} />
        </>
      );
    }
    render(<Two />);
    await user.click(screen.getByRole('checkbox', { name: 'Select docs.summarize' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select agents.plan' }));
    await user.keyboard('{/Shift}');
    // Each table keeps its own last click: from another table, Shift+click ticks the one row.
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['docs.summarize', 'agents.plan']));
  });

  it('leaves out the rows canSelect refuses: their box is off, and select all and a span skip them', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<Selectable onSelect={onSelect} canSelect={(r) => r.group !== 'docs'} />);
    const off = screen.getByRole('checkbox', { name: 'Select docs.summarize' }) as HTMLInputElement;
    expect(off.disabled).toBe(true);
    await user.click(off);
    expect(onSelect).not.toHaveBeenCalled();

    const all = screen.getByRole('checkbox', { name: 'Select all shown rows' }) as HTMLInputElement;
    await user.click(all);
    const others = new Set(OPS.map(key).filter((k) => k !== 'docs.summarize'));
    expect(onSelect).toHaveBeenLastCalledWith(others);
    expect(all.checked).toBe(true);
    expect(all.indeterminate).toBe(false);
    await user.click(all);
    expect(onSelect).toHaveBeenLastCalledWith(new Set());

    // support.reply, docs.summarize, search.rerank as drawn: a span over the refused row ticks the rows around it.
    await user.click(screen.getByRole('checkbox', { name: 'Select support.reply' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select search.rerank' }));
    await user.keyboard('{/Shift}');
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['support.reply', 'search.rerank']));
  });

  it('keeps keys it does not show when selecting all', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations"
      selected={new Set(['hidden.op'])} onSelect={onSelect} />);
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(onSelect).toHaveBeenLastCalledWith(new Set(['hidden.op', 'support.reply', 'docs.summarize']));
  });

  it('opens a row by click, Enter and Space, and marks the open one', async () => {
    const user = userEvent.setup();
    const onRowClick = vi.fn();
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={onRowClick}
      activeKey="search.rerank" selected={new Set()} onSelect={() => undefined} />);
    const row = screen.getByRole('rowheader', { name: 'docs.summarize' }).closest('tr')!;
    await user.click(within(row).getByText('docs'));
    expect(onRowClick).toHaveBeenLastCalledWith(OPS[1]);

    row.focus();
    await user.keyboard('{Enter}');
    await user.keyboard(' ');
    expect(onRowClick).toHaveBeenCalledTimes(3);

    // the checkbox selects; it does not open the row
    await user.click(within(row).getByRole('checkbox'));
    expect(onRowClick).toHaveBeenCalledTimes(3);

    const open = screen.getByRole('rowheader', { name: 'search.rerank' }).closest('tr')!;
    expect(open.getAttribute('aria-current')).toBe('true');
    expect(row.getAttribute('aria-current')).toBeNull();
  });

  it('moves between rows with the arrow keys', async () => {
    const user = userEvent.setup();
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined} />);
    const row = (name: string) => screen.getByRole('rowheader', { name }).closest('tr');
    row('support.reply')!.focus();
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(row('docs.summarize'));
    await user.keyboard('{ArrowUp}{ArrowUp}');
    expect(document.activeElement).toBe(row('support.reply'));
  });

  it('reaches rows by Tab only when they open', async () => {
    const { container, rerender } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" />);
    expect(container.querySelector('tbody tr[tabindex]')).toBeNull();
    rerender(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined} />);
    expect(container.querySelectorAll('tbody tr[tabindex="0"]')).toHaveLength(OPS.length);
  });

  it('puts a shared header over the columns of a group', () => {
    const grouped: Column<Op>[] = [
      { key: 'name', header: 'Operation', cell: (r) => r.name },
      { key: 'on', header: 'On', cell: () => 'yes', group: 'Response cache' },
      { key: 'hit', header: 'Hit rate', cell: () => '22%', group: 'Response cache' },
      { key: 'pon', header: 'On', cell: () => 'no', group: 'Prompt cache' },
    ];
    render(<DataTable rows={OPS} columns={grouped} rowKey={key} label="Cache" />);
    const response = screen.getByRole('columnheader', { name: 'Response cache' });
    expect(response.getAttribute('colspan')).toBe('2');
    expect(response.getAttribute('scope')).toBe('colgroup');
    expect(screen.getByRole('columnheader', { name: 'Prompt cache' }).getAttribute('colspan')).toBe('1');
    const [groups, heads] = screen.getAllByRole('rowgroup')[0].querySelectorAll('tr');
    // the ungrouped first column gets an empty cell above it, not a header
    expect(groups.children[0].tagName).toBe('TD');
    expect(heads.children).toHaveLength(4);
  });

  it('draws the first 200 of 5,000 rows and 200 more on request', async () => {
    const user = userEvent.setup();
    const many: Op[] = Array.from({ length: 5000 }, (_, i) => ({ name: `demo.op-${i}`, calls: i, group: 'demo' }));
    render(<DataTable rows={many} columns={COLUMNS} rowKey={key} label="Operations" />);
    expect(screen.getAllByRole('rowheader')).toHaveLength(200);
    expect(screen.getByText('200 of 5,000 shown')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Show 200 more' }));
    expect(screen.getAllByRole('rowheader')).toHaveLength(400);
    // sorting sorts all 5,000, not only the rows drawn
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(names()[0]).toBe('demo.op-4999');
  });

  it('offers only the rows left when fewer than 200 are', async () => {
    const user = userEvent.setup();
    const some: Op[] = Array.from({ length: 230 }, (_, i) => ({ name: `demo.op-${i}`, calls: i, group: 'demo' }));
    render(<DataTable rows={some} columns={COLUMNS} rowKey={key} label="Operations" />);
    await user.click(screen.getByRole('button', { name: 'Show 30 more' }));
    expect(screen.getAllByRole('rowheader')).toHaveLength(230);
    expect(screen.queryByRole('button', { name: /more/ })).toBeNull();
  });

  it('says when there is nothing to show', () => {
    const { rerender } = render(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Operations" />);
    expect(screen.getByText('Nothing to show.')).toBeTruthy();
    rerender(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Operations" empty="No operations match the filter." />);
    expect(screen.getByText('No operations match the filter.')).toBeTruthy();
    expect(screen.getAllByRole('columnheader')).toHaveLength(3);
  });

  it('draws a footer under the rows', () => {
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" footer="5 operations" />);
    expect(screen.getByText('5 operations').closest('tfoot')).not.toBeNull();
  });

  it('turns each row into a card on a phone', () => {
    // jsdom applies no stylesheet, so this reads the classes datatable.css lays the phone cards out by.
    const { container } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" stickyHeader />);
    expect(container.querySelector('table')!.classList.contains('sticky')).toBe(true);
    const row = container.querySelector('tbody tr')!;
    const [title, calls, group] = row.children;
    expect(title.tagName).toBe('TH');
    expect(title.classList.contains('mono')).toBe(true);
    expect(title.querySelector('.dtbl-lbl')).toBeNull();
    expect(calls.querySelector('.dtbl-lbl')?.textContent).toBe('Calls');
    expect(calls.classList.contains('r')).toBe(true);
    expect(group.classList.contains('hide-phone')).toBe(true);
    expect(container.querySelector('thead th.hide-phone')?.textContent).toBe('Group');
  });

  it('keeps the checkbox in a phone card\'s left gutter when the card has an aside', async () => {
    // On a phone a card with an aside is a grid whose rule spans every cell across it. A positioned cell
    // placed on grid lines is positioned inside the card's padding, which put the checkbox over the title.
    // jsdom lays nothing out, so this reads the stylesheet: the checkbox cell takes back an auto placement.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.dtbl .dtbl-row:has(> .dtbl-aside) > *{grid-column:1 / -1}');
    expect(phone).toContain('.dtbl .dtbl-row:has(> .dtbl-aside) > .dtbl-ck{grid-column:auto;grid-row:auto}');
  });

  it('draws a box canSelect refuses as off, not as one that takes a tick', async () => {
    // A native box that is off looks the same as one that is on in the dark theme, so a row it refuses read as
    // one a click would tick. jsdom applies no stylesheet, so this reads it: the box fades and the cell takes no
    // pointer.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.dtbl .dtbl-ck input:disabled{opacity:.35;cursor:default}');
    expect(css).toContain('.dtbl .dtbl-ck:has(input:disabled){cursor:default}');
  });
});
