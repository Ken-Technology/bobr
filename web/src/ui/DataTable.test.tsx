// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type ReactNode, useRef, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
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

// ICON is a status column: one icon, before the title.
const ICON: Column<Op> = {
  key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true,
  cell: (r) => <span role="img" aria-label={r.calls > 100 ? 'Success' : 'Error'} />,
};

// names reads the operation names in the order the table draws them.
function names(): string[] {
  return screen.getAllByRole('rowheader').map((c) => c.textContent ?? '');
}

// sheet reads datatable.css without its comments: jsdom applies no stylesheet, so a test of the look reads the rules.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

// tokens reads tokens.css as it is.
async function tokens(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/tokens.css`, 'utf8');
}

// PEEK is a table beside an open peek that has a kept column; HIDE is what the stylesheet hides in it, and TOP the
// header cells it gives the top line back to. The tests below run the selectors themselves against a drawn table.
const PEEK = '.peek-layout[data-peek] .peek-list .dtbl:has(> colgroup > [data-keep])';
const HIDE = `${PEEK} > * > col:not([data-keep]),${PEEK} > * > tr > :not([data-keep])`;
const TOP = `${PEEK} > thead > .dtbl-grp:not(:has(> [data-keep])) + .dtbl-hd > *`;

// BesidePeek draws its children as the list beside an open peek.
function BesidePeek({ children }: { children: ReactNode }) {
  return <div className="peek-layout" data-peek=""><div className="peek-list">{children}</div></div>;
}

// tags reads elements as their tag and text, to say which cells a selector reached.
const tags = (els: Iterable<Element>) => [...els].map((el) => `${el.tagName} ${el.textContent}`.trim());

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

  it("draws a column's help beside its header, outside the sort button: a press on the name sorts, a press on the mark explains", async () => {
    const user = userEvent.setup();
    const columns = COLUMNS.map((c) => (c.key === 'calls' ? { ...c, help: 'Calls in the last 7 days.' } : c));
    render(<DataTable rows={OPS} columns={columns} rowKey={key} label="Operations" />);
    const header = screen.getByRole('columnheader', { name: /Calls/ });
    const sort = within(header).getByRole('button', { name: 'Calls' });
    // The mark is the kit's Flag, after the button and not in it: the button holds the name and the arrow alone.
    const mark = header.querySelector('.dtbl-help')!;
    expect(mark.classList.contains('flag')).toBe(true);
    expect(sort.contains(mark)).toBe(false);
    expect(sort.nextElementSibling).toBe(mark);
    expect(sort.querySelector('.term')).toBeNull();
    const word = mark.querySelector<HTMLElement>('.term')!;
    const tip = document.getElementById(word.getAttribute('aria-describedby')!)!;
    expect([tip.textContent, tip.hidden]).toEqual(['Calls in the last 7 days.', true]);
    // A press on the mark explains and sorts nothing.
    await user.click(word);
    expect(tip.hidden).toBe(false);
    expect(header.getAttribute('aria-sort')).toBeNull();
    // A press on the name sorts.
    await user.click(sort);
    expect(header.getAttribute('aria-sort')).toBe('ascending');
    // A phone row's label is the name alone, and a column with no help has no mark.
    expect(document.querySelector('.dtbl-lbl .term, .dtbl-lbl .dtbl-help')).toBeNull();
    expect(screen.getByRole('columnheader', { name: 'Operation' }).querySelector('.dtbl-help')).toBeNull();
    cleanup();
    // A column that does not sort has the mark after its name.
    render(<DataTable rows={OPS} columns={columns.map(({ sort: _sort, ...c }) => c)} rowKey={key} label="Operations" />);
    const plain = screen.getByRole('columnheader', { name: /Calls/ });
    expect(plain.querySelector('button')).toBeNull();
    expect(plain.querySelector('.dtbl-help [role="tooltip"]')!.textContent).toBe('Calls in the last 7 days.');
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

  it('a span across tables that share a range skips the rows another table refuses or does not draw', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const many: Op[] = Array.from({ length: 250 }, (_, i) => ({ name: `demo.op-${i}`, calls: i, group: 'demo' }));
    const tables = [OPS.slice(0, 2), many, OPS.slice(2)]; // support.reply, docs.summarize | 250, 200 drawn | search.rerank, agents.plan, support.triage
    function Three() {
      const [selected, setSelected] = useState(new Set<string>());
      const anchor = useRef<string | undefined>(undefined);
      const range = { keys: tables.flat().map(key), anchor };
      const pick = (keys: Set<string>) => { setSelected(keys); onSelect(keys); };
      return (
        <>
          {tables.map((rows, i) => (
            <DataTable key={i} rows={rows} columns={COLUMNS} rowKey={key} label={`Table ${i}`} selected={selected} onSelect={pick} range={range}
              canSelect={(r) => r.group !== 'docs' && r.name !== 'demo.op-3'} />
          ))}
        </>
      );
    }
    render(<Three />);
    // From the first table to the last, over the one between: the span is in the range's order.
    await user.click(screen.getByRole('checkbox', { name: 'Select support.reply' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select agents.plan' }));
    await user.keyboard('{/Shift}');
    const got = onSelect.mock.lastCall![0] as Set<string>;
    // the first table refuses docs.summarize and the middle one demo.op-3: their boxes are off, and stay unticked
    expect(got.has('docs.summarize')).toBe(false);
    expect(got.has('demo.op-3')).toBe(false);
    // the middle table draws 200 of its 250: a row nobody sees is not ticked
    expect(got.has('demo.op-199')).toBe(true);
    expect(got.has('demo.op-200')).toBe(false);
    expect(got.has('demo.op-249')).toBe(false);
    expect(got.size).toBe(1 + 199 + 2);
    expect([...got].filter((k) => !k.startsWith('demo.'))).toEqual(['support.reply', 'search.rerank', 'agents.plan']);
    // every ticked row has a ticked box on the page
    expect(screen.getAllByRole('checkbox', { checked: true, name: /^Select (?!all shown rows)/ })).toHaveLength(got.size);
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

  it('says when there is nothing to show: "No" and its label, or what the caller gives', () => {
    const { rerender } = render(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Operations" />);
    const title = screen.getByText('No operations');
    expect(title.className).toBe('empty-t');
    expect(title.closest('.empty')!.closest('tr')!.className).toBe('dtbl-empty');
    rerender(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Operations" empty="No operations match the filter." />);
    expect(screen.getByText('No operations match the filter.')).toBeTruthy();
    expect(screen.queryByText('No operations')).toBeNull();
    expect(screen.getAllByRole('columnheader')).toHaveLength(3);
  });

  it('falls back to a small whole empty state, and warns the developer whose table has none of its own', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    function QuotaList() {
      return <DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Tenant quotas" />;
    }
    const { container, rerender } = render(<QuotaList />);
    // An icon, the title and one sentence with the list's name: not a bare "No tenant quotas".
    const empty = container.querySelector('.dtbl-empty .empty')!;
    expect(empty.className).toBe('empty sm');
    expect(empty.querySelector('.empty-i svg')).not.toBeNull();
    expect(empty.querySelector('.empty-t')!.textContent).toBe('No tenant quotas');
    expect(empty.querySelector('.empty-b')!.textContent).toBe('Nothing is listed under Tenant quotas yet.');
    // The warning names the table, once: a second draw says nothing new.
    expect(warn).toHaveBeenCalledTimes(1);
    // (Which component drew it is read in DataTable.fallback.test.tsx, a file small enough for React to know.)
    expect(String(warn.mock.calls[0][0])).toMatch(/^DataTable "Tenant quotas" has no rows and no empty state of its own/);
    rerender(<QuotaList />);
    expect(warn).toHaveBeenCalledTimes(1);

    // A table with no name says so without one.
    warn.mockClear();
    rerender(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="" />);
    expect(container.querySelector('.empty-t')!.textContent).toBe('Nothing here yet');
    expect(container.querySelector('.empty-b')!.textContent).toBe('This list is empty.');

    // One with its own empty state, or with rows, warns nothing.
    warn.mockClear();
    rerender(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Budget buckets" empty="No buckets yet." />);
    rerender(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Fresh operations" />);
    expect(warn).not.toHaveBeenCalled();
    warn.mockRestore();
  });

  it('draws a footer under the rows', () => {
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" footer="5 operations" />);
    expect(screen.getByText('5 operations').closest('tfoot')).not.toBeNull();
  });

  it('marks each cell for its place in a phone row', () => {
    // jsdom applies no stylesheet, so this reads the classes datatable.css lays the phone rows out by.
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

  it('draws an unticked box in the dark theme as an empty box with the outline colour as its edge, as the light theme does', async () => {
    // A browser fills an unticked box with grey in the dark theme: a filled square, which reads as a mark. There
    // the box is drawn here: nothing in it, the outline's colour around it. A ticked or half-ticked box is the
    // browser's in both themes, and the light theme's unticked box is too.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.dark .dtbl .dtbl-ck input:not(:checked,:indeterminate){-webkit-appearance:none;appearance:none;border:1px solid var(--line-strong);border-radius:3px;background:transparent}');
    // No rule takes the browser's box from the light theme or from a ticked one.
    expect(css.match(/appearance:none/g)).toHaveLength(2);
  });

  it('shows the sort and reports a click, and never reorders rows the server ordered', async () => {
    const user = userEvent.setup();
    const onSort = vi.fn();
    const byCalls = vi.fn(() => 0);
    const cols: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], sort: byCalls }, COLUMNS[2]];
    render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" serverSort sort={{ key: 'calls', dir: 'desc' }} onSort={onSort} />);
    expect(names()).toEqual(OPS.map((o) => o.name));
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(onSort).toHaveBeenCalledWith({ key: 'calls', dir: 'asc' });
    await user.click(screen.getByRole('button', { name: 'Operation' }));
    expect(onSort).toHaveBeenLastCalledWith({ key: 'name', dir: 'asc' });
    expect(names()).toEqual(OPS.map((o) => o.name));
    expect(byCalls).not.toHaveBeenCalled();
  });

  it('draws what subRows gives under its row, across the table, and steps over it with the arrow keys', async () => {
    const user = userEvent.setup();
    render(<DataTable rows={OPS.slice(0, 3)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined}
      subRows={(r) => (r.name === 'support.reply' ? <p>2 child calls</p> : undefined)} />);
    const rows = screen.getAllByRole('row').slice(1);
    expect(rows.map((r) => r.className)).toEqual(['dtbl-row click', 'dtbl-sub', 'dtbl-row click', 'dtbl-row click']);
    const cell = within(rows[1]).getByRole('cell');
    expect([cell.getAttribute('colspan'), cell.textContent]).toEqual(['3', '2 child calls']);
    rows[0].focus();
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(rows[2]);
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(rows[0]);
  });

  it('makes the name of a row a real link when rowHref gives one, and a plain click anywhere on the row goes there', async () => {
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/operations');
    const { container } = render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations"
      rowHref={(r) => (r.name === 'support.reply' ? '#/operations/support.reply' : undefined)} />);
    const link = screen.getByRole('link', { name: 'support.reply' });
    expect([link.className, link.getAttribute('href'), link.parentElement!.tagName, link.hasAttribute('tabindex')])
      .toEqual(['dtbl-link', '#/operations/support.reply', 'TH', false]);
    expect(container.querySelector('table')!.classList.contains('click')).toBe(true);
    // The link is the keyboard's way in: the row itself takes no focus.
    const [first, second] = screen.getAllByRole('row').slice(1);
    expect(first.hasAttribute('tabindex')).toBe(false);
    // A row with no address has no link and goes nowhere.
    expect(within(second).queryByRole('link')).toBeNull();
    await user.click(within(second).getByText('40'));
    expect(location.hash).toBe('#/operations');
    // With Ctrl held the row stands down: the link itself is what opens a new tab.
    await user.keyboard('{Control>}');
    await user.click(within(first).getByText('120'));
    await user.keyboard('{/Control}');
    expect(location.hash).toBe('#/operations');
    await user.click(within(first).getByText('120'));
    expect(location.hash).toBe('#/operations/support.reply');
    history.replaceState(null, '', '/');
  });

  it('opens the row in place on a plain click of its link when the table has onRowClick too, and leaves a Ctrl click to the browser', async () => {
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/operations');
    const onRowClick = vi.fn();
    render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={onRowClick}
      rowHref={(r) => `#/operations/${r.name}`} />);
    const link = screen.getByRole('link', { name: 'support.reply' });
    const row = screen.getAllByRole('row')[1];
    // The row is the keyboard's target here, so the link inside it is not a second stop.
    expect([row.getAttribute('tabindex'), link.getAttribute('tabindex')]).toEqual(['0', '-1']);
    await user.click(link);
    expect(onRowClick).toHaveBeenCalledTimes(1);
    expect(onRowClick.mock.calls[0][0]).toBe(OPS[0]);
    expect(location.hash).toBe('#/operations');
    await user.click(within(row).getByText('120'));
    expect(onRowClick).toHaveBeenCalledTimes(2);
    expect(location.hash).toBe('#/operations');
    await user.keyboard('{Control>}');
    await user.click(link);
    await user.keyboard('{/Control}');
    expect(onRowClick).toHaveBeenCalledTimes(2);
    history.replaceState(null, '', '/');
  });

  it('draws an icon column before the title without taking its place: the title is still the row header and names the checkbox', () => {
    const cols: Column<Op>[] = [ICON, COLUMNS[0], { ...COLUMNS[1], phoneAside: true }, COLUMNS[2]];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" selected={new Set()} onSelect={() => undefined} />);
    const row = screen.getAllByRole('row')[1];
    expect([...row.children].map((c) => `${c.tagName}.${c.className}`)).toEqual(['TD.dtbl-ck', 'TD.dtbl-ic', 'TH.dtbl-title mono dtbl-cut', 'TD.r dtbl-aside', 'TD.hide-phone']);
    expect(within(row).getByRole('rowheader').textContent).toBe('support.reply');
    expect(within(row).getByRole('checkbox', { name: 'Select support.reply' })).toBeTruthy();
    // An icon cell is the icon alone: no label for a phone or a screen reader.
    expect(row.children[1].querySelector('.dtbl-lbl')).toBeNull();
    expect(within(row.children[1] as HTMLElement).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(container.querySelector('thead th.dtbl-ic')!.getAttribute('scope')).toBe('col');
    expect(container.querySelectorAll('col.dtbl-iccol')).toHaveLength(1);
  });

  it('marks what stays beside a peek: kept columns, the title, an icon, the checkbox and the lines that span the table', () => {
    const cols: Column<Op>[] = [ICON, COLUMNS[0], { ...COLUMNS[1], keep: true }, COLUMNS[2]];
    const marks = (c: HTMLElement, sel: string) => [...c.querySelectorAll(sel)].map((el) => el.getAttribute('data-keep'));
    const a = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" selected={new Set()} onSelect={() => undefined}
      subRows={() => 'more'} footer="1 operation" />);
    expect(marks(a.container, 'thead .dtbl-hd > *')).toEqual(['', '', '', '', null]);
    expect(marks(a.container, 'tbody .dtbl-row > *')).toEqual(['', '', '', '', null]);
    expect(marks(a.container, 'col')).toEqual(['', '', '', '', null]);
    expect(marks(a.container, '.dtbl-sub > td, tfoot td')).toEqual(['', '']);
    a.unmount();
    const b = render(<DataTable rows={[]} columns={cols} rowKey={key} label="Operations" />);
    expect(marks(b.container, '.dtbl-empty > td')).toEqual(['']);
    b.unmount();
    // With no kept column the table marks nothing, so beside a peek it keeps every column.
    const c = render(<DataTable rows={OPS.slice(0, 1)} columns={[ICON, ...COLUMNS]} rowKey={key} label="Operations" selected={new Set()} onSelect={() => undefined} />);
    expect(c.container.querySelector('[data-keep]')).toBeNull();
  });

  it('tints the header, keeps a row 44px high, and beside a peek hides what is not marked', async () => {
    // jsdom applies no stylesheet, so this reads it.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(css).toContain('.dtbl thead th,.dtbl thead td{height:36px;font-size:12px;font-weight:500;color:var(--muted);white-space:nowrap;background:var(--well);border-top:1px solid var(--line);border-bottom:1px solid var(--line)}');
    expect(css).toContain('.dtbl tbody th,.dtbl tbody td{height:44px;padding-top:5px;padding-bottom:5px;border-bottom:1px solid var(--line)}');
    expect(css).toContain('.dtbl th:first-child,.dtbl td:first-child{padding-left:20px}');
    // The 20px is the wide table's: a phone's bar and footer keep the cards' 16px.
    expect(phone).toContain('.dtbl th:first-child,.dtbl td:first-child{padding-left:16px}');
    expect(css).not.toContain('uppercase');
    // The phone bar is not tinted: the rule that clears a header cell there also clears its background, and no
    // sticky rule outranks it.
    expect(phone).toContain('.dtbl .dtbl-hd > *{display:none;height:auto;padding:0;border:0;background:transparent}');
    expect(css).not.toContain('.dtbl.sticky thead th');
    // In a card the first cell keeps the card's 16px, on a wide screen only: on a phone a card's cells have no padding.
    expect(css).toContain('@media (min-width:768px){');
    expect(css.slice(css.indexOf('@media (min-width:768px){'), css.indexOf('@media (max-width:767px)'))).toContain('.card .dtbl th:first-child,.card .dtbl td:first-child{padding-left:16px}');
    expect(css).toContain(`${HIDE}{display:none}`);
    // A status icon sits in a phone row's left gutter; when the checkbox has the gutter, it starts the first line.
    expect(phone).toContain('.dtbl.can-sel .dtbl-row,.dtbl .dtbl-row:has(> .dtbl-ic){padding-left:44px}');
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-ic{position:absolute;top:11px;left:16px;display:flex;align-items:center;width:auto;height:21px}');
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-ck + .dtbl-ic{position:static;order:0;padding-left:0}');
  });

  it.each([false, true, '', 0, null, undefined])('draws no sub-row when subRows gives %j', (nothing) => {
    // A caller writes subRows={(r) => cond && <X />}: what React would draw as nothing is no row at all.
    const { container } = render(<DataTable rows={OPS.slice(0, 3)} columns={COLUMNS} rowKey={key} label="Operations" subRows={() => nothing} />);
    expect(container.querySelectorAll('tr.dtbl-sub')).toHaveLength(0);
    expect(screen.getAllByRole('row')).toHaveLength(4);
  });

  it.each([
    ['Operations', 'No operations'],
    ['Load now', 'No load now'],
    ['API keys', 'No API keys'],
    ['iOS builds', 'No iOS builds'],
    ['A/B runs', 'No A/B runs'],
    ['traces', 'No traces'],
    ['', 'Nothing here yet'],
    ['  ', 'Nothing here yet'],
  ])('says nothing is there without mangling the label: %j reads %j', (label, line) => {
    render(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label={label} />);
    expect(document.querySelector('.dtbl-empty .empty-t')!.textContent).toBe(line);
  });

  it('gives the pointer and the hover only to the rows that open: every row with onRowClick, else the rows rowHref gives an address', () => {
    const cls = () => screen.getAllByRole('row').slice(1).map((r) => r.className);
    const a = render(<DataTable rows={OPS.slice(0, 3)} columns={COLUMNS} rowKey={key} label="Operations"
      rowHref={(r) => (r.name === 'support.reply' ? '#/operations/support.reply' : r.name === 'docs.summarize' ? '' : undefined)} />);
    expect(cls()).toEqual(['dtbl-row click', 'dtbl-row', 'dtbl-row']);
    a.unmount();
    const b = render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined} rowHref={() => undefined} />);
    expect(cls()).toEqual(['dtbl-row click', 'dtbl-row click']);
    b.unmount();
    render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" />);
    expect(cls()).toEqual(['dtbl-row', 'dtbl-row']);
  });

  it('styles the pointer and the hover by the row, not by the table', async () => {
    const css = await sheet();
    expect(css).toContain('.dtbl .dtbl-row.click{cursor:pointer}');
    expect(css).toContain('.dtbl .dtbl-row.click:hover{background:var(--hover)}');
    expect(css).not.toContain('.dtbl.click');
  });

  it('treats an empty address from rowHref as no link: no anchor, and a click on the row leaves the page where it is', async () => {
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/operations');
    render(<DataTable rows={OPS.slice(0, 1)} columns={COLUMNS} rowKey={key} label="Operations" rowHref={() => ''} />);
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByRole('rowheader').textContent).toBe('support.reply');
    await user.click(screen.getByText('120'));
    expect(location.hash).toBe('#/operations');
    history.replaceState(null, '', '/');
  });

  it.each(['Shift', 'Meta', 'Alt', 'Control'])('leaves a %s click on the row\'s link to the browser, and the row stands down', async (mod) => {
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/operations');
    const onRowClick = vi.fn();
    // prevented is whether the table took each click from the browser, read where the click ends, at the document.
    const prevented: boolean[] = [];
    const seen = (e: MouseEvent) => {
      prevented.push(e.defaultPrevented);
      e.preventDefault(); // jsdom would follow the link
    };
    document.addEventListener('click', seen);
    const a = render(<DataTable rows={OPS.slice(0, 1)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={onRowClick}
      rowHref={(r) => `#/operations/${r.name}`} />);
    await user.keyboard(`{${mod}>}`);
    await user.click(screen.getByRole('link', { name: 'support.reply' }));
    await user.keyboard(`{/${mod}}`);
    expect(onRowClick).not.toHaveBeenCalled();
    expect(prevented).toEqual([false]);
    // Without the key the same click opens the row in place.
    await user.click(screen.getByRole('link', { name: 'support.reply' }));
    expect(onRowClick).toHaveBeenCalledTimes(1);
    expect(prevented).toEqual([false, true]);
    a.unmount();

    // With rowHref alone the row goes to the address on a plain click, and with the key held it does not.
    render(<DataTable rows={OPS.slice(0, 1)} columns={COLUMNS} rowKey={key} label="Operations" rowHref={(r) => `#/operations/${r.name}`} />);
    await user.keyboard(`{${mod}>}`);
    await user.click(screen.getByText('120'));
    await user.click(screen.getByRole('link', { name: 'support.reply' }));
    await user.keyboard(`{/${mod}}`);
    expect(location.hash).toBe('#/operations');
    expect(prevented.slice(2)).toEqual([false, false]);
    document.removeEventListener('click', seen);
    history.replaceState(null, '', '/');
  });

  it('beside a peek hides only its own cells: not a table inside a cell or a sub-row, and not for a kept column of a table inside', async () => {
    expect(await sheet()).toContain(`${HIDE}{display:none}`);
    const inner = <table><tbody><tr><td>inner cell</td></tr></tbody></table>;
    const cols: Column<Op>[] = [
      { ...COLUMNS[0], cell: (r) => <>{r.name}{inner}</> },
      { ...COLUMNS[1], keep: true },
      COLUMNS[2],
    ];
    const a = render(
      <BesidePeek>
        <DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations"
          subRows={() => <DataTable rows={OPS.slice(1, 2)} columns={COLUMNS} rowKey={key} label="Children" />} />
      </BesidePeek>,
    );
    // The table's own Group column goes: its col, its header, its cell. Nothing of the two tables inside it does.
    expect(tags(a.container.querySelectorAll(HIDE))).toEqual(['COL', 'TH Group', 'TD Groupsupport']);
    a.unmount();

    // A table that keeps every column stays whole when a table inside it has a kept column; the inner one hides its own.
    const b = render(
      <BesidePeek>
        <DataTable rows={OPS.slice(0, 1)} columns={COLUMNS} rowKey={key} label="Operations"
          subRows={() => <DataTable rows={OPS.slice(1, 2)} columns={cols.map((c, i) => (i ? c : COLUMNS[0]))} rowKey={key} label="Children" />} />
      </BesidePeek>,
    );
    expect(tags(b.container.querySelectorAll(HIDE))).toEqual(['COL', 'TH Group', 'TD Groupdocs']);
    b.unmount();

    // Away from a peek nothing is hidden.
    const c = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    expect(c.container.querySelectorAll(HIDE)).toHaveLength(0);
  });

  it('beside a peek keeps a group\'s header when one of its columns is kept, and the header row never loses its top line', async () => {
    const grouped = (keep: string): Column<Op>[] => [
      { key: 'name', header: 'Operation', cell: (r) => r.name },
      { key: 'calls', header: 'Calls', cell: (r) => r.calls, keep: keep === 'calls' },
      { key: 'on', header: 'On', cell: () => 'yes', group: 'Response cache', keep: keep === 'on' },
      { key: 'hit', header: 'Hit rate', cell: () => '22%', group: 'Response cache' },
      { key: 'pon', header: 'Prompt', cell: () => 'no', group: 'Prompt cache' },
    ];
    const marks = (c: HTMLElement) => [...c.querySelectorAll('.dtbl-grp > *')].map((el) => el.getAttribute('data-keep'));
    const css = await sheet();
    expect(css).toContain(`${TOP}{border-top:1px solid var(--line)}`);

    // A kept column in a group: the box, the cell over the title and that group's header stay; the cell over Calls
    // and the other group's header go.
    const a = render(<BesidePeek><DataTable rows={OPS.slice(0, 1)} columns={grouped('on')} rowKey={key} label="Cache" selected={new Set()} onSelect={() => undefined} /></BesidePeek>);
    expect(marks(a.container)).toEqual(['', '', null, '', null]);
    expect(tags(a.container.querySelectorAll(`.dtbl-grp > :not(${HIDE})`))).toEqual(['TD', 'TD', 'TH Response cache']);
    expect(a.container.querySelectorAll(TOP)).toHaveLength(0);
    a.unmount();

    // No kept column in any group: the group row has nothing to show, so none of it stays and the header row under
    // it takes the top line back.
    const b = render(<BesidePeek><DataTable rows={OPS.slice(0, 1)} columns={grouped('calls')} rowKey={key} label="Cache" /></BesidePeek>);
    expect(marks(b.container)).toEqual([null, null, null, null]);
    expect(tags(b.container.querySelectorAll(TOP))).toEqual(['TH Operation', 'TH Calls', 'TH On', 'TH Hit rate', 'TH Prompt']);
    b.unmount();

    // A grouped table that keeps every column is left alone: its group row shows, so the header row has no line of its own.
    const c = render(<BesidePeek><DataTable rows={OPS.slice(0, 1)} columns={grouped('')} rowKey={key} label="Cache" /></BesidePeek>);
    expect(c.container.querySelectorAll(`${TOP},${HIDE}`)).toHaveLength(0);
  });

  it('holds the full name in the title cell\'s tooltip when it is text, for the name a peek cuts short', async () => {
    const cols: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], keep: true }];
    const a = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" rowHref={(r) => `#/operations/${r.name}`} />);
    expect(screen.getByRole('rowheader').getAttribute('title')).toBe('support.reply');
    // Only the title cell: a value that is not text (a number, a chip) has no tooltip of its own.
    expect(a.container.querySelectorAll('tbody [title]')).toHaveLength(1);
    a.unmount();
    // A name that is not plain text, or an empty one, has none.
    const drawn: Column<Op>[] = [{ ...COLUMNS[0], cell: (r) => (r.calls > 100 ? <b>{r.name}</b> : '') }, COLUMNS[1]];
    render(<DataTable rows={OPS.slice(0, 2)} columns={drawn} rowKey={key} label="Operations" />);
    expect(screen.getAllByRole('rowheader').map((h) => h.hasAttribute('title'))).toEqual([false, false]);
  });

  it('cuts a long name with an ellipsis beside a peek at the room the list has, and on a phone at the room the first line has', async () => {
    // The name takes what the kept columns leave (width:100% over a max-width of 0), so it never widens the table
    // past the list; a fixed 320px would, in a list narrower than that plus its kept columns.
    const css = await sheet();
    const wide = css.slice(css.indexOf('@media (min-width:768px){'), css.indexOf('@media (max-width:767px)'));
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    const rules = [
      `${PEEK} > tbody > .dtbl-row > .dtbl-title{width:100%;min-width:120px;max-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}`,
      // the kept values stay on one line, and the box and the icon keep their widths
      `${PEEK} > tbody > .dtbl-row > td{white-space:nowrap}`,
      `${PEEK} > * > tr > .dtbl-ck{min-width:36px}`,
      `${PEEK} > * > tr > .dtbl-ck + .dtbl-ic{min-width:30px}`,
    ];
    for (const rule of rules) {
      expect(wide).toContain(rule);
      expect(css.split(rule)).toHaveLength(2);
    }
    // On a phone the name is the first line of the row: one line, cut with an ellipsis, never wrapped.
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-title{display:block;order:1;flex:1 1 0;font-size:14px;font-weight:500;overflow:hidden;text-overflow:ellipsis}');

    // The rule reaches the name and the kept values of the table's own rows only.
    const cols: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], keep: true }, COLUMNS[2]];
    const { container } = render(
      <BesidePeek>
        <DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations"
          subRows={() => <DataTable rows={OPS.slice(1, 2)} columns={COLUMNS} rowKey={key} label="Children" />} />
      </BesidePeek>,
    );
    expect(tags(container.querySelectorAll(`${PEEK} > tbody > .dtbl-row > .dtbl-title`))).toEqual(['TH support.reply']);
  });

  it('puts the box, the icon and the name where the design has them: a 36px checkbox column, then a 30px icon column', async () => {
    // Border-box cells: the box sits 20px in, the icon at 36 + 8 = 44px, and the name at 36 + 30 + 10 = 76px.
    const css = await sheet();
    expect(css).toContain('.dtbl .dtbl-ckcol{width:36px}');
    expect(css).toContain('.dtbl .dtbl-ck{width:36px;padding-right:0;cursor:pointer;user-select:none}');
    expect(css).toContain('.dtbl .dtbl-ck + .dtbl-ic{width:30px;padding-left:8px}');
    // Without a checkbox the icon column is as narrow as its icon, as before.
    expect(css).toContain('.dtbl .dtbl-ic{width:1px;padding-right:0}');
  });
});

// The refreshed row: the phone's two lines, cut text, density, group rows and the open row kept in view.
describe('DataTable, the refreshed row', () => {
  // WIDE is eight columns: a status icon, the name, and six values.
  const v = (k: string, more: Partial<Column<Op>> = {}): Column<Op> => ({ key: k, header: k[0].toUpperCase() + k.slice(1), cell: (r) => `${k} of ${r.name}`, ...more });
  const classes = (row: Element) => [...row.children].map((c) => c.className);

  it('lays a phone row out as a card: the icon, the title and one end cell, then the other cells, each on a line after its column\'s name', async () => {
    const act: Column<Op> = { key: 'act', header: '', cell: () => <button type="button">Edit</button> };
    const cols: Column<Op>[] = [ICON, COLUMNS[0], { ...COLUMNS[1], phone: 'end' }, v('model'), v('steps', { phoneLabel: false }), act];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    const [icon, title, calls, model, steps, edit] = container.querySelector('tbody tr')!.children;
    expect(icon.classList.contains('dtbl-ic')).toBe(true);
    expect(title.classList.contains('dtbl-title')).toBe(true);
    // The end cell is the one beside the title; the others follow on the second line.
    expect(calls.classList.contains('dtbl-aside')).toBe(true);
    // Every value carries its column's name, for a screen reader.
    expect([calls, model, steps].map((c) => c.querySelector('.dtbl-lbl')!.textContent)).toEqual(['Calls', 'Model', 'Steps']);
    // A second-line cell shows that name before the value unless its column says no ("Model large-1"): a column
    // whose cell says what it is (a chip, a status mark) opts out. The end cell and a column with no header show none.
    expect(model.className).toBe('dtbl-named');
    expect(steps.classList.contains('dtbl-named')).toBe(false);
    expect(calls.classList.contains('dtbl-named')).toBe(false);
    expect(edit.classList.contains('dtbl-named')).toBe(false);
    cleanup();
    // The end cell shows its name only when its column asks.
    const b = render(<DataTable rows={OPS.slice(0, 1)} columns={[COLUMNS[0], { ...COLUMNS[1], phone: 'end', phoneLabel: true }]} rowKey={key} label="Operations" />);
    expect(b.container.querySelector('tbody td')!.className).toBe('r dtbl-aside dtbl-named');

    // jsdom lays nothing out, so the rest reads the stylesheet's phone block.
    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.dtbl .dtbl-row{position:relative;display:flex;flex-wrap:wrap;align-items:center;gap:6px 8px;padding:11px 16px 12px;border-bottom:1px solid var(--line)}');
    expect(phone).toContain('.dtbl .dtbl-row > th,.dtbl .dtbl-row > td{display:inline-flex;align-items:center;gap:5px;order:4;height:auto;min-width:0;max-width:100%;padding:0;border:0;font-size:13px;text-align:left}');
    // Text is one line (dtbl-cut); a name or a value a screen drew itself, a sentence or a stack of chips, wraps inside the row.
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-title:not(.dtbl-cut),.dtbl .dtbl-v:not(.dtbl-cut){overflow-wrap:anywhere}');
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-aside{order:2;');
    // the break between the two lines
    expect(phone).toContain('.dtbl .dtbl-row::before{content:"";order:3;flex-basis:100%;height:0;margin-top:-6px}');
    // A label is hidden from the eye, not from a screen reader: never display:none on a phone.
    // The wide screen's display:none would hide it from a screen reader too, so the phone takes it back.
    expect(css).toContain('.dtbl .dtbl-lbl{display:none}');
    expect(phone).toContain('.dtbl .dtbl-lbl{display:block;position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
    expect(phone).toContain('.dtbl .dtbl-named > .dtbl-lbl{position:static;width:auto;height:auto;overflow:visible;clip-path:none;');
    // A cell that shows its name is a line of two columns, the name at the left and the value in the rest: the
    // values of a card start at one x.
    expect(phone).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-named:not(.dtbl-nil){display:grid;grid-template-columns:minmax(0,124px) minmax(0,1fr);column-gap:12px;align-items:baseline;flex:0 0 100%}');
  });

  it('draws a phone label in the text font on the first line of its value, also in a mono column and beside a value of several lines', async () => {
    // jsdom lays nothing out and applies no sheet: the label is a child of the cell, and the cell's class is the column's.
    const cols: Column<Op>[] = [COLUMNS[0], v('folder', { mono: true }), v('quota', { cell: () => <><i className="bar" /><span>12 of 40</span></> })];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    const [, folder, quota] = container.querySelector('tbody tr')!.children;
    expect(folder.className).toBe('mono dtbl-named');
    expect(folder.firstElementChild!.className).toBe('dtbl-lbl');
    expect(quota.querySelector('.dtbl-lbl')!.nextElementSibling!.className).toBe('dtbl-v');
    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    const label = /\.dtbl \.dtbl-named > \.dtbl-lbl\{([^}]*)\}/.exec(phone)![1];
    // "Folder" and "Newest" took the code font of td.mono beside "Labels" in the text font: the label names its
    // own face, spacing, weight and figures, whatever its cell's are.
    expect(label).toContain('font-family:var(--sans)');
    expect(label).toContain('letter-spacing:normal');
    expect(label).toContain('font-weight:400');
    expect(label).toContain('font-variant-numeric:normal');
    // .mono's rule is as heavy as one class; the label's rule outweighs it wherever the sheets load.
    expect((await tokens()).replace(/\/\*[\s\S]*?\*\//g, '')).toContain('.mono{font-family:var(--mono);font-size:.93em;letter-spacing:-.01em;font-variant-numeric:normal}');
    // "Quota" sat between the bar and its text, "Created" between "Dec 5" and "by ana@...": a cell that shows its
    // label lines the label up with the value's first line of text, where every other cell centres.
    const line = '.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-named:not(.dtbl-nil){display:grid;grid-template-columns:minmax(0,124px) minmax(0,1fr);column-gap:12px;align-items:baseline;flex:0 0 100%}';
    expect(phone).toContain(line);
    expect(phone.indexOf(line)).toBeGreaterThan(phone.indexOf('.dtbl .dtbl-row > th,.dtbl .dtbl-row > td{display:inline-flex;align-items:center;'));
    // brief hides the label again, so its one line stays centred.
    expect(phone).toContain('.dtbl.brief .dtbl-row > .dtbl-named{align-items:center}');
  });

  it('lets a column ride inline on a phone card\'s second line, its name before its value, and draws the lines of their own after it', async () => {
    // A list of seven labelled lines is a card 265px high, two to a screen. A column that says phoneInline rides
    // in the line of chips under the name ("Vendor fake-a"), so the card is two or three lines.
    const cols: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], phone: 'end' }, v('took', { phoneLabel: false }), v('note'), v('vendor', { phoneInline: true })];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    const [, calls, took, note, vendor] = container.querySelector('tbody tr')!.children;
    // The inline cell still shows its name and still carries it for a screen reader.
    expect(vendor.className).toBe('dtbl-named dtbl-inl');
    expect(vendor.querySelector('.dtbl-lbl')!.textContent).toBe('Vendor');
    // Nothing else is marked: the end cell, the chip and the labelled line are as they were.
    expect([calls.className, took.className || '', note.className]).toEqual(['r dtbl-aside', '', 'dtbl-named']);
    expect(container.querySelector('table')!.classList.contains('has-inl')).toBe(true);
    cleanup();
    // A list that sets nothing is as it was: no cell and no table is marked.
    const plain = render(<DataTable rows={OPS.slice(0, 1)} columns={[COLUMNS[0], v('took', { phoneLabel: false }), v('note')]} rowKey={key} label="Operations" />);
    expect(plain.container.querySelector('.dtbl-inl')).toBeNull();
    expect(plain.container.querySelector('table')!.classList.contains('has-inl')).toBe(false);
    cleanup();
    // The flag is for a cell on the second line that shows its name: it does nothing to the end cell, to a cell
    // a phone leaves off, or to one that shows no name (a chip is in that line already).
    const off: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], phone: 'end', phoneInline: true }, v('a', { phone: 'hide', phoneInline: true }), v('b', { phoneLabel: false, phoneInline: true })];
    const none = render(<DataTable rows={OPS.slice(0, 1)} columns={off} rowKey={key} label="Operations" />);
    expect(none.container.querySelector('.dtbl-inl')).toBeNull();
    expect(none.container.querySelector('table')!.classList.contains('has-inl')).toBe(false);

    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    const own = '.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-named:not(.dtbl-nil){display:grid;';
    // A bar keeps its line, as wide as the card, whatever its column says.
    const inline = '.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-named.dtbl-inl:not(.dtbl-nil):not(:has([role="meter"])){display:inline-flex;align-items:center;column-gap:5px;flex:0 1 auto}';
    // The inline cell takes back the line of chips: its rule comes after the labelled line's and outweighs it.
    expect(phone).toContain(inline);
    expect(phone.indexOf(inline)).toBeGreaterThan(phone.indexOf(own));
    // Its name stays whole beside its value.
    expect(phone).toContain('.dtbl .dtbl-inl > .dtbl-lbl{white-space:nowrap}');
    // In a table with an inline column the cells that keep a line of their own (a labelled one, a bar) come after
    // the second line, so a labelled line between two inline cells does not break it in two.
    // The end cell that shows its name stays on the first line.
    expect(phone).toContain('.dtbl.has-inl:is(:not(.brief),.two) .dtbl-row > :is(.dtbl-named:not(.dtbl-inl):not(.dtbl-aside),td:has([role="meter"])){order:5}');
    // Nothing about it reaches a wide screen.
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('dtbl-inl');
  });

  it("orders a header that sorts and has help as name, mark, arrow: the mark stands 4px after the name and the arrow after the mark", async () => {
    const columns = COLUMNS.map((c) => (c.key === 'name' ? { ...c, help: 'What a call is made for.' } : c.key === 'calls' ? { ...c, help: 'Calls in the last 7 days.' } : c));
    render(<DataTable rows={OPS} columns={columns} rowKey={key} label="Operations" />);
    // The parts are the same in every header: the button, with the name and then the arrow in it, and the mark
    // after the button. jsdom lays nothing out, so where each is drawn is read from the sheet.
    const left = screen.getByRole('columnheader', { name: /Operation/ });
    expect(left.classList.contains('r')).toBe(false);
    expect([...left.children].map((c) => c.className)).toEqual(['dtbl-sort', 'term-w flag flag-c dtbl-help']);
    expect([...left.querySelector('.dtbl-sort')!.childNodes].map((n) => n.nodeName)).toEqual(['#text', 'svg']);
    const css = await sheet();
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    // The mark is the kit's 12px icon, 4px after the name wherever it follows one: a header with no sort, and a
    // right-aligned one, whose button ends at its name.
    expect(wide).toContain('.dtbl thead .dtbl-help{margin-left:4px}');
    expect(/\.dtbl-sort\{([^}]*)\}/.exec(wide)![1]).toContain('gap:3px;');
    // In a left-aligned header that sorts, the button keeps room between its name and its arrow for the mark and
    // 4px on each side of it (4 + 12 + 4), and the mark moves back into it: the button ends 20px of gap and the
    // arrow's 12px after the name (its 4px of padding and of margin cancel), and the mark starts 28px before that
    // end, 4px after the name. Its 16px at the right (4px and the arrow) keep the cell as wide as its parts.
    expect(wide).toContain('.dtbl thead th:not(.r) > .dtbl-sort:has(+ .dtbl-help){gap:20px}');
    expect(wide).toContain('.dtbl thead th:not(.r) > .dtbl-sort + .dtbl-help{margin:0 16px 0 -28px}');
    // A phone's bar of sort buttons is not this header: both rules are a wide screen's.
    const at = wide.indexOf('.dtbl thead th:not(.r) > .dtbl-sort:has(');
    expect(wide.lastIndexOf('@media (min-width:768px){', at)).toBeGreaterThan(wide.lastIndexOf('\n}\n', at));
    // A right-aligned header keeps its arrow before the name, so its mark is the last thing in it, at the edge.
    const right = screen.getByRole('columnheader', { name: /Calls/ });
    expect([right.classList.contains('r'), [...right.children].map((c) => c.className)]).toEqual([true, ['dtbl-sort', 'term-w flag flag-c dtbl-help']]);
  });

  it('puts the sort arrow before the name of a right-aligned column, inside the column, and after the name of any other', async () => {
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" sort={{ key: 'calls', dir: 'desc' }} />);
    // The arrow is in the button with the name, so it is inside the header cell whichever side it is on.
    const calls = screen.getByRole('columnheader', { name: 'Calls' });
    expect(calls.className).toBe('r can-sort');
    expect(calls.querySelector('.dtbl-sort svg')).not.toBeNull();
    const css = await sheet();
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    // After the name it would hang past the numbers under it ("Saved" over "$38.81"): the name ends where they end.
    expect(wide).toContain('.dtbl .r .dtbl-sort{flex-direction:row-reverse}');
    // The button reaches 4px past the name on each side and no further, so the arrow never sits in the cell's padding.
    expect(/\.dtbl-sort\{([^}]*)\}/.exec(wide)![1]).toContain('margin:0 -4px;padding:0 4px');
    // No screen's sheet moves the arrow: one that put it after a right-aligned name hung it over the page's edge.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string; readdirSync(path: string, options: { recursive: true }): string[] };
    const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
    const moved = fs.readdirSync(src, { recursive: true }).filter((f) => f.endsWith('.css') && f.replaceAll('\\', '/') !== 'styles/datatable.css')
      .filter((f) => /\.dtbl-sort[^{}]*\{[^}]*(flex-direction|margin)/.test(fs.readFileSync(`${src}/${f}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')));
    expect(moved).toEqual([]);
  });

  it('gives the title line one end cell: the first column that asks, by phone or by the older phoneAside', () => {
    const cols: Column<Op>[] = [COLUMNS[0], v('model', { phoneAside: true }), v('steps', { phone: 'end' })];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    expect(classes(container.querySelector('tbody tr')!)).toEqual(['dtbl-title mono dtbl-cut', 'dtbl-aside', 'dtbl-named']);
    // phone outranks phoneAside and hidePhone on the same column
    const b = render(<DataTable rows={OPS.slice(0, 1)} columns={[COLUMNS[0], v('model', { phoneAside: true, phone: 'line' }), v('steps', { hidePhone: true, phone: 'end' })]} rowKey={key} label="Others" />);
    expect(classes(b.container.querySelector('tbody tr')!)).toEqual(['dtbl-title mono dtbl-cut', 'dtbl-named', 'dtbl-aside']);
  });

  it('leaves a column past the sixth off a phone unless it says where it goes, counting no icon column and never dropping a column with no header, in a table that places its columns', () => {
    const cols: Column<Op>[] = [
      ICON, COLUMNS[0], v('a'), v('b', { phone: 'hide' }), v('c'), v('d'),
      v('e'), v('f'), v('g', { phone: 'line' }), v('h', { hidePhone: true }), { key: 'act', header: '', cell: () => <button type="button">Edit</button> },
    ];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    const hidden = (els: HTMLCollection) => [...els].map((c) => c.classList.contains('hide-phone'));
    // The icon is no column of the six: e is the sixth after it and stays, f is the seventh and goes.
    //                                                          icon   name   a      b     c      d      e      f     g      h     act
    expect(hidden(container.querySelector('tbody tr')!.children)).toEqual([false, false, false, true, false, false, false, true, false, true, false]);
    // its header goes with it, so a phone offers no sort for a column it does not show
    expect(hidden(container.querySelector('thead tr')!.children)).toEqual([false, false, false, true, false, false, false, true, false, true, false]);
    cleanup();
    // A list that predates phone (hidePhone and phoneAside only) says itself what a phone drops: it keeps the rest.
    const old = render(<DataTable rows={OPS.slice(0, 1)} columns={cols.map(({ phone: _, ...c }) => c)} rowKey={key} label="Operations" />);
    expect(hidden(old.container.querySelector('tbody tr')!.children)).toEqual([false, false, false, false, false, false, false, false, false, true, false]);
  });

  it('puts select all on the line of the sort control on a phone, and wraps the sort buttons so none is cut at the right', async () => {
    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.dtbl .dtbl-hd{display:flex;flex-wrap:wrap;align-items:center;gap:6px;padding:8px 16px;border-bottom:1px solid var(--line)}');
    // No sideways scroll in the bar: a button past the right edge was cut there with nothing to say so.
    expect(phone).not.toMatch(/\.dtbl-hd[^{]*\{[^}]*overflow-x/);
    // With no sort the box is not alone on its line: the line says what it ticks.
    expect(phone).toContain('.dtbl.can-sel:not(.has-sort) .dtbl-hd::after{content:"Select all";font-size:12.5px;color:var(--muted)}');
    const a = render(<DataTable rows={OPS} columns={COLUMNS.map((c) => ({ ...c, sort: undefined }))} rowKey={key} label="Operations" selected={new Set()} onSelect={() => undefined} />);
    expect(a.container.querySelector('table.can-sel:not(.has-sort)')).not.toBeNull();
    a.unmount();
    const b = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" selected={new Set()} onSelect={() => undefined} />);
    expect(b.container.querySelector('table.can-sel.has-sort')).not.toBeNull();
  });

  it('cuts a long name to one line, and another text value only when its column says so (maxWidth or cut), with all of it in the tooltip', async () => {
    const long = 'invoke_agent support-bot.escalations.reply-with-order-history-and-refund-policy';
    const cols: Column<Op>[] = [
      { ...COLUMNS[0], cell: () => long },
      { key: 'gives', header: 'What it gives', cell: () => long },
      { key: 'note', header: 'Note', cell: () => long, maxWidth: '180px' },
      { key: 'one', header: 'One line', cell: () => long, cut: true },
      { key: 'chip', header: 'Chip', cell: () => <b>{long}</b>, maxWidth: '180px', cut: true },
      COLUMNS[1],
    ];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    const [title, gives, note, one, chip, calls] = container.querySelector('tbody tr')!.children as unknown as HTMLElement[];
    expect(title.classList.contains('dtbl-cut')).toBe(true);
    expect(title.title).toBe(long);
    // A sentence in another column wraps, as it did before a text cell was one line.
    expect(gives.querySelector('.dtbl-cut')).toBeNull();
    expect(gives.querySelector('[title]')).toBeNull();
    expect(gives.style.getPropertyValue('--cut')).toBe('');
    // maxWidth cuts it inside that width; cut alone inside the sheet's 260px.
    const text = note.querySelector<HTMLElement>('.dtbl-v')!;
    expect(text.classList.contains('dtbl-cut')).toBe(true);
    expect(text.title).toBe(long);
    expect(note.style.getPropertyValue('--cut')).toBe('180px');
    expect(one.querySelector<HTMLElement>('.dtbl-v.dtbl-cut')!.title).toBe(long);
    expect(one.style.getPropertyValue('--cut')).toBe('');
    // What is not text draws as the caller made it: a chip, a link, a number.
    expect(chip.querySelector('.dtbl-cut')).toBeNull();
    expect(chip.querySelector('[title]')).toBeNull();
    expect(calls.querySelector('.dtbl-cut')).toBeNull();
    const css = await sheet();
    expect(css).toContain('.dtbl .dtbl-cut{max-width:var(--cut,260px);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.dtbl .dtbl-title.dtbl-cut{max-width:var(--cut,320px)}');
    // On a phone a value has the row's width at most.
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.dtbl .dtbl-row .dtbl-cut,.dtbl .dtbl-row .dtbl-held{max-width:100%}');
    cleanup();
    // A name that is a sentence can wrap too: cut false. Its tooltip stays, for the name a peek cuts short.
    const b = render(<DataTable rows={OPS.slice(0, 1)} columns={[{ ...COLUMNS[0], cell: () => long, cut: false }, COLUMNS[1]]} rowKey={key} label="Operations" />);
    const name = b.container.querySelector<HTMLElement>('tbody th')!;
    expect(name.classList.contains('dtbl-cut')).toBe(false);
    expect(name.title).toBe(long);
  });

  it('draws 44px rows, or 36px ones when compact', async () => {
    const a = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" />);
    expect(a.container.querySelector('table')!.classList.contains('compact')).toBe(false);
    a.unmount();
    const b = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" density="comfortable" />);
    expect(b.container.querySelector('table')!.classList.contains('compact')).toBe(false);
    b.unmount();
    const c = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" density="compact" />);
    expect(c.container.querySelector('table')!.classList.contains('compact')).toBe(true);
    const css = await sheet();
    expect(css).toContain('.dtbl:where(.compact) tbody th,.dtbl:where(.compact) tbody td{height:36px;padding-top:3px;padding-bottom:3px}');
  });

  it('draws a muted group row above each run of rows with the same value, and steps over it with the arrow keys', async () => {
    const user = userEvent.setup();
    const { container } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} onRowClick={() => undefined} />);
    const lines = () => [...container.querySelectorAll('tbody tr')].map((r) => (r.classList.contains('dtbl-band') ? `[${r.textContent}]` : r.querySelector('th')!.textContent));
    // support comes twice: a run is rows that follow each other, in the order drawn
    expect(lines()).toEqual(['[support]', 'support.reply', '[docs]', 'docs.summarize', '[search]', 'search.rerank', '[agents]', 'agents.plan', '[support]', 'support.triage']);
    const band = container.querySelector('tr.dtbl-band > td')!;
    expect(band.getAttribute('colspan')).toBe('3');
    // A group row is no row of the list: the arrows pass it.
    const rows = screen.getAllByRole('row').filter((r) => r.classList.contains('dtbl-row'));
    rows[0].focus();
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(rows[1]);
    // Sorted, the runs follow the new order; a row with no group value has no group row.
    cleanup();
    const again = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" sort={{ key: 'name', dir: 'asc' }} groupBy={(r) => (r.group === 'support' ? 'support' : '')} />);
    const drawn = [...again.container.querySelectorAll('tbody tr')].map((r) => (r.classList.contains('dtbl-band') ? `[${r.textContent}]` : r.querySelector('th')!.textContent));
    expect(drawn).toEqual(['agents.plan', 'docs.summarize', 'search.rerank', '[support]', 'support.reply', 'support.triage']);
    const css = await sheet();
    expect(css).toContain('.dtbl tbody .dtbl-band > td{height:28px;padding:0 16px 0 20px;background:var(--well);font-size:12px;font-weight:500;color:var(--muted);border-bottom:1px solid var(--line)}');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.dtbl tbody .dtbl-band > td{display:flex;align-items:center;padding:0 16px}');
  });

  it('keeps a group row beside a peek, across the kept columns', () => {
    const cols: Column<Op>[] = [COLUMNS[0], { ...COLUMNS[1], keep: true }, COLUMNS[2]];
    const { container } = render(<BesidePeek><DataTable rows={OPS.slice(0, 2)} columns={cols} rowKey={key} label="Operations" groupBy={(r) => r.group} /></BesidePeek>);
    expect(tags(container.querySelectorAll(HIDE))).toEqual(['COL', 'TH Group', 'TD Groupsupport', 'TD Groupdocs']);
    expect(container.querySelector('tr.dtbl-band > td')!.hasAttribute('data-keep')).toBe(true);
  });

  describe('the open row', () => {
    // A list 200px high under a 36px header, with 44px rows: jsdom lays nothing out, so the boxes are given.
    const TOP = 100;
    function lay(box: HTMLElement) {
      Object.defineProperty(box, 'clientHeight', { configurable: true, value: 200 });
      Object.defineProperty(box, 'scrollHeight', { configurable: true, value: 36 + 44 * OPS.length });
      const rect = (top: number, height: number) => ({ top, bottom: top + height, height, left: 0, right: 300, width: 300, x: 0, y: top, toJSON: () => ({}) });
      return vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
        if (this === box) return rect(TOP, 200);
        if (this.tagName === 'THEAD') return rect(TOP, 36);
        const at = [...box.querySelectorAll('tbody tr')].indexOf(this as HTMLTableRowElement);
        return rect(TOP + 36 + 44 * at - box.scrollTop, 44);
      });
    }
    function List({ active, sticky }: { active?: string; sticky?: boolean }) {
      return (
        <div data-testid="box" style={{ overflowY: 'auto' }}>
          <DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined} activeKey={active} stickyHeader={sticky} />
        </div>
      );
    }

    it('scrolls into view inside the box the table scrolls in when activeKey changes: by the least, at once, and never the page', () => {
      const into = vi.fn();
      Element.prototype.scrollIntoView = into;
      const page = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
      try {
        const { rerender } = render(<List active="support.reply" />);
        const box = screen.getByTestId('box');
        const rects = lay(box);
        // the last row ends at 100 + 36 + 5 * 44 = 356, the box at 300: 56px down
        rerender(<List active="support.triage" />);
        expect(box.scrollTop).toBe(56);
        // a row in view moves nothing
        rerender(<List active="agents.plan" />);
        expect(box.scrollTop).toBe(56);
        // the first row starts at 136 - 56 = 80, above the box's 100: back to the top
        rerender(<List active="support.reply" />);
        expect(box.scrollTop).toBe(36);
        // closing the peek moves nothing
        rerender(<List />);
        expect(box.scrollTop).toBe(36);
        expect(into).not.toHaveBeenCalled();
        expect(page).not.toHaveBeenCalled();
        rects.mockRestore();
      } finally {
        delete (Element.prototype as Partial<Element>).scrollIntoView;
        page.mockRestore();
      }
    });

    it('stops under a sticky header, and above what the box keeps clear at its foot', () => {
      const { rerender } = render(<List active="support.triage" sticky />);
      const box = screen.getByTestId('box');
      box.style.setProperty('scroll-padding-bottom', '48px');
      const rects = lay(box);
      box.scrollTop = 100;
      // the first row is at 136 - 100 = 36; under the sticky header it starts at 136: all the way back
      rerender(<List active="support.reply" sticky />);
      expect(box.scrollTop).toBe(0);
      // the last row ends at 356; the box's clear height ends at 300 - 48 = 252
      rerender(<List active="support.triage" sticky />);
      expect(box.scrollTop).toBe(104);
      rects.mockRestore();
    });

    it('leaves a page that scrolls as a whole where it is', () => {
      const { rerender } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined} activeKey="support.reply" />);
      const page = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
      rerender(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined} activeKey="support.triage" />);
      expect(document.documentElement.scrollTop).toBe(0);
      expect(page).not.toHaveBeenCalled();
      page.mockRestore();
    });
  });

  it('gives a row the class rowClass answers, and the kit draws dtbl-dim rows muted', async () => {
    const { container } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined}
      rowClass={(r) => (r.calls < 50 ? 'dtbl-dim' : undefined)} />);
    const dim = [...container.querySelectorAll('tr.dtbl-row.dtbl-dim')].map((r) => r.querySelector('th')!.textContent);
    expect(dim).toEqual(['docs.summarize', 'agents.plan']);
    // its own classes stay: the row still opens
    expect(container.querySelector('tr.dtbl-dim')!.className).toBe('dtbl-row click dtbl-dim');
    expect(container.querySelector('tr.dtbl-row:not(.dtbl-dim)')!.className).toBe('dtbl-row click');
    const css = await sheet();
    // every cell and all that is drawn in it in the text's color: the link, a chip, an icon. A status mark is a fill.
    expect(css).toContain('.dtbl .dtbl-row.dtbl-dim > *,.dtbl .dtbl-row.dtbl-dim > * *{color:var(--muted)}');
  });

  it('sorts highest first on the first press of a column that says sortFirst desc, then lowest first', async () => {
    const user = userEvent.setup();
    const onSort = vi.fn();
    const cols = COLUMNS.map((c) => (c.key === 'calls' ? { ...c, sortFirst: 'desc' as const } : c));
    render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" onSort={onSort} />);
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(onSort).toHaveBeenLastCalledWith({ key: 'calls', dir: 'desc' });
    expect(names()).toEqual(['search.rerank', 'support.triage', 'support.reply', 'docs.summarize', 'agents.plan']);
    expect(screen.getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    await user.click(screen.getByRole('button', { name: 'Calls' }));
    expect(onSort).toHaveBeenLastCalledWith({ key: 'calls', dir: 'asc' });
    expect(names()[0]).toBe('agents.plan');
    // a column that says nothing still starts lowest first
    await user.click(screen.getByRole('button', { name: 'Operation' }));
    expect(onSort).toHaveBeenLastCalledWith({ key: 'name', dir: 'asc' });
  });

  it("says what a group row's count counts when the group names its rows, one or many", () => {
    const sizes: Record<string, number> = { support: 2, docs: 1, search: 1204, agents: 1 };
    const { container } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" sort={{ key: 'name', dir: 'asc' }}
      groupBy={(r) => ({ key: r.group, label: r.group, count: sizes[r.group], noun: r.group === 'docs' ? undefined : ['operation', 'operations'] })} />);
    const counts = [...container.querySelectorAll('tr.dtbl-band')].map((b) => `${b.querySelector('.dtbl-band-l')!.textContent}: ${b.querySelector('.dtbl-band-n')!.textContent}`);
    // A bare number says nothing of what it counts; with the noun it is read as the footer's count is.
    expect(counts).toEqual(['agents: 1 operation', 'docs: 1', 'search: 1,204 operations', 'support: 2 operations']);
  });

  it('moves between the rows of a list whose rows open a page with J and K, and with the arrows, from a row\'s link', async () => {
    const user = userEvent.setup();
    render(<DataTable rows={OPS.slice(0, 3)} columns={COLUMNS} rowKey={key} label="Operations" rowHref={(r) => `#/operations/${r.name}`} />);
    const link = (name: string) => screen.getByRole('link', { name });
    link('support.reply').focus();
    await user.keyboard('j');
    expect(document.activeElement).toBe(link('docs.summarize'));
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(link('search.rerank'));
    // The last row has none after it: the focus stays.
    await user.keyboard('j');
    expect(document.activeElement).toBe(link('search.rerank'));
    await user.keyboard('k');
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(link('support.reply'));
    // With Ctrl, Cmd or Alt the key is the browser's.
    await user.keyboard('{Control>}j{/Control}');
    expect(document.activeElement).toBe(link('support.reply'));
  });

  it('leaves J and K to the page on a list whose rows open in place: the panel beside the list moves with them', async () => {
    const user = userEvent.setup();
    const open = vi.fn();
    render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={open} rowHref={(r) => `#/operations/${r.name}`} />);
    const rows = screen.getAllByRole('row').slice(1);
    rows[0].focus();
    await user.keyboard('j');
    expect(document.activeElement).toBe(rows[0]);
  });

  it('draws a group row with a label, a count and something at its end when groupBy answers an object', async () => {
    const run = vi.fn();
    const sizes: Record<string, number> = { support: 2, docs: 1, search: 1204, agents: 1 };
    const { container } = render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" sort={{ key: 'name', dir: 'asc' }}
      groupBy={(r) => (r.group === 'docs' ? { key: '', label: 'never drawn' } : {
        key: r.group, label: <b>{r.group}</b>, count: r.group === 'agents' ? undefined : sizes[r.group],
        end: r.group === 'support' ? <button type="button" onClick={run}>Rename</button> : undefined,
      })} />);
    const bands = [...container.querySelectorAll('tr.dtbl-band')];
    // one band per run of rows with the same key, in the order drawn; a key of '' draws none
    expect(bands.map((b) => b.querySelector('.dtbl-band-l')!.textContent)).toEqual(['agents', 'search', 'support']);
    expect(bands.map((b) => b.querySelector('.dtbl-band-n')?.textContent)).toEqual([undefined, '1,204', '2']);
    expect(bands.map((b) => b.querySelector('.dtbl-band-end')?.textContent)).toEqual([undefined, undefined, 'Rename']);
    expect(bands[2].querySelector('td')!.getAttribute('colspan')).toBe('3');
    await userEvent.setup().click(within(bands[2] as HTMLElement).getByRole('button', { name: 'Rename' }));
    expect(run).toHaveBeenCalledTimes(1);
    const css = await sheet();
    expect(css).toContain('.dtbl-band-in{display:flex;align-items:center;gap:8px;min-height:28px}');
    expect(css).toContain('.dtbl-band-n{font-weight:400;color:var(--faint);font-variant-numeric:tabular-nums}');
    expect(css).toContain('.dtbl-band-end{display:flex;align-items:center;gap:4px;margin-left:auto}');
  });

  it('keeps a string group row as it was: the text alone in the cell', () => {
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} />);
    expect(container.querySelector('tr.dtbl-band > td')!.innerHTML).toBe('support');
  });

  it('draws what a title column puts after the name outside the row link, on its line, and never cuts it', async () => {
    const cols: Column<Op>[] = [ICON, { ...COLUMNS[0], after: (r) => (r.calls < 50 ? <span className="chip">quiet</span> : undefined) }, ...COLUMNS.slice(1)];
    const { container } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" rowHref={(r) => `#/operations/${r.name}`}
      selected={new Set<string>()} onSelect={() => undefined} />);
    const title = within(screen.getByRole('row', { name: /docs\.summarize/ })).getByRole('rowheader');
    const link = within(title).getByRole('link', { name: 'docs.summarize' });
    // the link holds the name alone; the chip is its neighbour, inside the same line box
    expect(link.textContent).toBe('docs.summarize');
    const line = title.querySelector('.dtbl-name')!;
    expect([...line.children].map((c) => c.className)).toEqual(['dtbl-link dtbl-n', 'dtbl-after']);
    expect(line.querySelector('.dtbl-after')!.textContent).toBe('quiet');
    expect(link.getAttribute('title')).toBe('docs.summarize');
    // the cell itself is not the cut box, or the chip would be cut with the name
    expect(title.className).toBe('dtbl-title mono dtbl-has-after');
    expect(title.hasAttribute('title')).toBe(false);
    // the row's checkbox is named by the name, not by the name and the chip
    expect(within(screen.getByRole('row', { name: /docs\.summarize/ })).getByRole('checkbox').getAttribute('aria-labelledby')!.split(' ')[1]).toBe(link.id);
    // a row whose after is nothing is drawn as before
    const plain = within(screen.getByRole('row', { name: /support\.reply/ })).getByRole('rowheader');
    expect(plain.className).toBe('dtbl-title mono dtbl-cut');
    expect(plain.querySelector('.dtbl-name')).toBeNull();
    expect(plain.getAttribute('title')).toBe('support.reply');
    // without a link the name is a span, and the chip still follows it
    cleanup();
    render(<DataTable rows={OPS.slice(1, 2)} columns={cols} rowKey={key} label="Operations" />);
    expect([...document.querySelector('.dtbl-name')!.children].map((c) => `${c.tagName} ${c.className}`)).toEqual(['SPAN dtbl-n', 'SPAN dtbl-after']);
    void container;
    const css = await sheet();
    expect(css).toContain('.dtbl .dtbl-name{display:flex;align-items:center;gap:6px;min-width:0;max-width:var(--cut,320px)}');
    expect(css).toContain('.dtbl .dtbl-n{flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.dtbl .dtbl-after{display:inline-flex;align-items:center;gap:6px;flex:none}');
  });

  it('draws a brief table\'s own last line when given one: where the whole list is, under the rows', async () => {
    const cols: Column<Op>[] = [ICON, { ...COLUMNS[0], phone: 'title' }, { ...COLUMNS[1], phone: 'end' }];
    const all = <a className="link" href="#/operations">All 12 operations</a>;
    const { container, rerender } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" brief briefFooter={all} footer="5 operations" />);
    // One cell across the table, after the rows: the list's own footer (footer) is still not a brief table's.
    const foot = container.querySelector('table.dtbl.brief > tfoot.dtbl-bfoot')!;
    expect(container.querySelectorAll('tfoot')).toHaveLength(1);
    expect([foot.querySelectorAll('td').length, foot.querySelector('td')!.colSpan, foot.textContent]).toEqual([1, cols.length, 'All 12 operations']);
    expect(screen.getByRole('link', { name: 'All 12 operations' }).getAttribute('href')).toBe('#/operations');
    // A table with no rows says so and draws no line under that; a table that is not brief has its footer.
    rerender(<DataTable rows={[]} columns={cols} rowKey={key} label="Operations" brief briefFooter={all} empty="None yet" />);
    expect(container.querySelector('tfoot')).toBeNull();
    rerender(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" briefFooter={all} footer="5 operations" />);
    expect([...container.querySelectorAll('tfoot')].map((f) => [f.className, f.textContent])).toEqual([['', '5 operations']]);
    rerender(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" brief briefFooter={false} />);
    expect(container.querySelector('tfoot')).toBeNull();
    const css = await sheet();
    // The line is ruled off as a footer is, and starts where the rows' first cell does: it sets no left padding of
    // its own on a wide screen, so the first cell's is its own, on the page and in a card.
    expect(css).toContain('.dtbl.brief > .dtbl-bfoot td{height:40px;padding-top:0;padding-bottom:0}');
    expect(css).toContain('.dtbl tfoot td{padding:12px 16px;border-top:1px solid var(--line);font-size:12.5px;color:var(--muted)}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.dtbl.brief > .dtbl-bfoot td{display:flex;align-items:center;padding-left:14px;padding-right:12px}');
  });

  it('is a brief table in a card: no header and one line a row on a phone, no sticky header, no footer', async () => {
    const cols: Column<Op>[] = [ICON, { ...COLUMNS[0], phone: 'title' }, { ...COLUMNS[2], phone: 'line' }, { ...COLUMNS[1], phone: 'end' }];
    const { container } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" brief stickyHeader footer="5 operations" />);
    const table = screen.getByRole('table', { name: 'Operations' });
    expect(table.className).toBe('dtbl brief has-sort');
    expect(container.querySelector('tfoot')).toBeNull();
    // the wrapper scrolls a wide table sideways, as a table with no sticky header does
    expect(container.querySelector('.dtbl-wrap')!.className).toBe('dtbl-wrap x');
    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.dtbl.brief thead{display:none}');
    expect(phone).toContain('.dtbl.brief .dtbl-row{flex-wrap:nowrap;min-height:44px;padding:0 12px 0 14px;gap:6px}');
    expect(phone).toContain('.dtbl.brief .dtbl-row:has(> .dtbl-ic){padding-left:40px}');
    expect(phone).toContain('.dtbl.brief .dtbl-row::before{display:none}');
    // a second-line cell sits between the name and the end cell, without its label
    expect(phone).toContain('.dtbl.brief .dtbl-row > td{order:2}');
    expect(phone).toContain('.dtbl.brief .dtbl-row > .dtbl-aside{order:3;color:var(--text);font-size:13px}');
    expect(phone).toContain('.dtbl.brief .dtbl-named > .dtbl-lbl{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}');
    // a row with something after its name drops its middle cells, so the name is not cut for them
    expect(phone).toContain('.dtbl.brief .dtbl-row:has(.dtbl-after) > td:not(.dtbl-ic):not(.dtbl-aside){display:none}');
    // a wide screen: the mock's Home tables, 44px rows with tighter gutters between the columns
    expect(css).toContain('.dtbl.brief th:not(:first-child):not(:last-child),.dtbl.brief td:not(:first-child):not(:last-child){padding-left:6px;padding-right:6px}');
    // A number at the right keeps 20px clear of the words before it (the cell's 6px and 14px of its own): the 12px
    // between two cells let a name run into the number after it. The rule outranks the two above.
    expect(css.slice(css.indexOf('@media (min-width:768px)'), css.indexOf('@media (max-width:767px)'))).toContain('.dtbl.brief > * > tr > :is(th,td):not(.r) + :is(th,td).r{padding-left:14px}');
  });

  it('gives a row a second line beside an open peek when asked (twoLine and the title column\'s under)', async () => {
    const cols: Column<Op>[] = [ICON, { ...COLUMNS[0], keep: true, under: (o) => (o.name === OPS[1].name ? null : `operation · ${o.name}`) }, COLUMNS[1], COLUMNS[2]];
    const { rerender } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" twoLine rowHref={(o) => `#/operations/${o.name}`} selected={new Set()} onSelect={() => undefined} />);
    const row = screen.getAllByRole('row').find((r) => r.textContent!.includes(OPS[0].name))!;
    const under = row.querySelector('.dtbl-title > .dtbl-under')!;
    expect(under.textContent).toBe(`operation · ${OPS[0].name}`);
    // The line is the row's, not the name's: outside the row's link, and the checkbox is named by the name alone.
    expect(row.querySelector('a.dtbl-link')!.textContent).toBe(OPS[0].name);
    expect(within(row).getByRole('checkbox').getAttribute('aria-labelledby')!.split(' ').map((i) => document.getElementById(i)!.textContent).join(' ')).not.toContain('operation ·');
    // A row with nothing to say there has no second line, and a table that does not ask has none at all.
    expect(screen.getAllByRole('row').find((r) => r.textContent!.includes(OPS[1].name))!.querySelector('.dtbl-under')).toBeNull();
    rerender(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" />);
    expect(document.querySelector('.dtbl-under')).toBeNull();
    const css = await sheet();
    // Off everywhere but beside an open peek on a wide screen, where the dropped columns' cells are gone: on a
    // phone the peek covers its list and the row's own second line says them.
    expect(css).toContain('.dtbl .dtbl-under{display:none}');
    const wide = css.slice(css.indexOf('@media (min-width:768px)'), css.indexOf('@media (max-width:767px)'));
    expect(wide).toContain('.peek-layout[data-peek] .peek-list .dtbl .dtbl-under{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:12px;font-weight:400;line-height:1.4;color:var(--muted)}');
  });

  it('keeps the second line of a brief table\'s phone row when asked (twoLine)', async () => {
    const cols: Column<Op>[] = [ICON, { ...COLUMNS[0], phone: 'title' }, { ...COLUMNS[2], phone: 'line' }, { ...COLUMNS[1], phone: 'end' }];
    const { rerender } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" brief twoLine />);
    expect(screen.getByRole('table', { name: 'Operations' }).className).toBe('dtbl brief two has-sort');
    // Only a brief table has the one-line row to take back: another table is left as it is.
    rerender(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" twoLine />);
    expect(screen.getByRole('table', { name: 'Operations' }).className).toBe('dtbl has-sort');
    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // A row whose cells have no other page to be read on (a tenant's keys): the row wraps again, as every other
    // table's phone row does, its cells come back after the break, also in a row with something after its name,
    // and each says its label. The header stays off, as in any brief table.
    expect(phone).toContain('.dtbl.brief.two .dtbl-row{flex-wrap:wrap;min-height:0;padding:11px 16px 12px;gap:6px 8px}');
    expect(phone).toContain('.dtbl.brief.two.can-sel .dtbl-row,.dtbl.brief.two .dtbl-row:has(> .dtbl-ic){padding-left:44px}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-row::before{display:block}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-row > .dtbl-ic{top:11px;bottom:auto;left:16px;height:21px}');
    // Not the end cell: it stays at the right of the first line (a key's Calls), where its own rule puts it.
    expect(phone).toContain('.dtbl.brief.two .dtbl-row > td:not(.dtbl-ic):not(.dtbl-aside){order:4}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-row > .dtbl-aside{order:2;color:var(--muted);font-size:12.5px}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-row > .dtbl-aside{order:2;color:var(--muted);font-size:12.5px}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-row:has(.dtbl-after) > td:not(.dtbl-ic):not(.dtbl-aside):not(.dtbl-nil){display:inline-flex}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-named > .dtbl-lbl{position:static;width:auto;height:auto;overflow:visible;clip-path:none}');
    expect(phone).toContain('.dtbl.brief.two .dtbl-row > .dtbl-named{align-items:baseline}');
    // After the one-line rules they take back, and only on a phone: a wide brief table is the same with it.
    expect(phone.indexOf('.dtbl.brief.two .dtbl-row{')).toBeGreaterThan(phone.indexOf('.dtbl.brief .dtbl-row:has(.dtbl-after) > td:not(.dtbl-ic):not(.dtbl-aside){display:none}'));
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('.dtbl.brief.two');
    expect(phone).toContain('.dtbl.brief thead{display:none}');
  });

  it('leaves a cell with no value out of a phone row, with its label; the wide table keeps the dash', async () => {
    // "Chunk –" said nothing: on a phone the row holds only what has a value.
    const cols: Column<Op>[] = [
      { ...COLUMNS[0], cell: (r) => (r.calls > 100 ? r.name : '') },
      v('chunk', { cell: (r) => (r.calls > 100 ? 'chunk-1' : undefined) }),
      v('note', { phoneLabel: false, cell: (r) => (r.calls > 100 ? 'kept' : '-') }),
      { ...COLUMNS[1], phone: 'end', cell: (r) => (r.calls > 100 ? r.calls : null) },
    ];
    const { container } = render(<DataTable rows={OPS.slice(0, 2)} columns={cols} rowKey={key} label="Operations" />);
    const [full, bare] = [...container.querySelectorAll('tbody tr')].map(classes);
    expect(full).toEqual(['dtbl-title mono dtbl-cut', 'dtbl-named', '', 'r dtbl-aside']);
    // Every cell with no value is marked, with or without a label, the end cell too. The row's name never is.
    expect(bare).toEqual(['dtbl-title mono', 'dtbl-named dtbl-nil', 'dtbl-nil', 'r dtbl-aside dtbl-nil']);
    // The dash is still drawn: a wide table shows it under the column's header.
    expect([...container.querySelectorAll('tbody tr')[1].children].map((c) => c.querySelector('.none')?.textContent)).toEqual(['\u2013', '\u2013', '\u2013', '\u2013']);
    const css = await sheet();
    const at = css.indexOf('@media (max-width:767px)');
    const phone = css.slice(at);
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-nil{display:none}');
    // after the rule that lays every cell out, which it has to outrank
    expect(phone.indexOf('.dtbl .dtbl-row > .dtbl-nil{display:none}')).toBeGreaterThan(phone.indexOf('.dtbl .dtbl-row > th,.dtbl .dtbl-row > td{display:inline-flex;'));
    expect(css.slice(0, at)).not.toContain('dtbl-nil');
  });

  it('gives the row\'s link the title rowTitle answers, so a name the cell cuts can be read on hover', () => {
    const drawn: Column<Op> = { ...COLUMNS[0], cell: (r) => <b>{r.name}</b> };
    const a = render(<DataTable rows={OPS.slice(0, 2)} columns={[drawn, COLUMNS[1]]} rowKey={key} label="Operations"
      rowHref={(r) => `#/operations/${r.name}`} rowTitle={(r) => (r.calls > 100 ? `${r.name} (support)` : undefined)} />);
    const [first, second] = screen.getAllByRole('link');
    expect(first.getAttribute('title')).toBe('support.reply (support)');
    // No title for a row is none: a name that is not text has no tooltip of its own.
    expect(second.hasAttribute('title')).toBe(false);
    a.unmount();
    // A text name is its own tooltip on the cell; a row title takes its place, on the link, so a pointer meets one.
    const b = render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations"
      rowHref={(r) => `#/operations/${r.name}`} rowTitle={(r) => (r.calls > 100 ? 'Reply to a support ticket' : undefined)} />);
    const heads = screen.getAllByRole('rowheader');
    expect(heads.map((h) => [h.getAttribute('title'), within(h).getByRole('link').getAttribute('title')])).toEqual([[null, 'Reply to a support ticket'], ['docs.summarize', null]]);
    b.unmount();
    // With something after the name the link is the name's box, and the title is on it as the name's own was.
    const after: Column<Op> = { ...COLUMNS[0], after: () => <span className="chip">quiet</span> };
    const c = render(<DataTable rows={OPS.slice(0, 2)} columns={[after, COLUMNS[1]]} rowKey={key} label="Operations"
      rowHref={(r) => `#/operations/${r.name}`} rowTitle={(r) => (r.calls > 100 ? 'Reply to a support ticket' : undefined)} />);
    expect(screen.getAllByRole('link').map((l) => l.getAttribute('title'))).toEqual(['Reply to a support ticket', 'docs.summarize']);
    c.unmount();
    // A row with no address has no link: the title is the name's.
    render(<DataTable rows={OPS.slice(0, 1)} columns={[drawn, COLUMNS[1]]} rowKey={key} label="Operations" rowTitle={() => 'Reply to a support ticket'} />);
    expect(screen.getByRole('rowheader').getAttribute('title')).toBe('Reply to a support ticket');
  });

  it('holds a cell that draws its own link to its column\'s maxWidth too, and the name\'s line with what follows it', async () => {
    const own = (r: Op) => <a className="ent mono" href={`#/operations/${r.name}`}>{r.name}</a>;
    const cols: Column<Op>[] = [
      { ...COLUMNS[0], cell: own, maxWidth: '480px', after: (r) => (r.calls < 50 ? <span className="chip">quiet</span> : undefined) },
      { key: 'model', header: 'Model', cell: own, maxWidth: '180px' },
      { key: 'vendor', header: 'Vendor', cell: own },
      { key: 'none', header: 'None', cell: () => undefined, maxWidth: '180px' },
    ];
    const { container } = render(<DataTable rows={OPS.slice(0, 2)} columns={cols} rowKey={key} label="Operations" />);
    const [plain, withAfter] = [...container.querySelectorAll('tbody tr')].map((r) => [...r.children] as HTMLElement[]);
    // The name and its chip share the line of 320px unless the column says how wide: the cell hands the width on.
    expect(withAfter[0].className).toBe('dtbl-title mono dtbl-has-after');
    expect(withAfter[0].style.getPropertyValue('--cut')).toBe('480px');
    // With nothing after the name the cell itself is the box that is held; it is not cut as text is.
    expect(plain[0].className).toBe('dtbl-title mono dtbl-held');
    expect(plain[0].style.getPropertyValue('--cut')).toBe('480px');
    // Another column's cell: its value is the box.
    expect(plain[1].style.getPropertyValue('--cut')).toBe('180px');
    expect(plain[1].querySelector('.dtbl-v')!.className).toBe('dtbl-v dtbl-held');
    // No maxWidth, nothing held; and a cell with no value is not a box to hold.
    expect(plain[2].querySelector('.dtbl-held')).toBeNull();
    expect(plain[2].style.getPropertyValue('--cut')).toBe('');
    expect(plain[3].querySelector('.dtbl-held')).toBeNull();
    const css = await sheet();
    expect(css).toContain('.dtbl .dtbl-held{max-width:var(--cut)}');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.dtbl .dtbl-row .dtbl-cut,.dtbl .dtbl-row .dtbl-held{max-width:100%}');
  });

  it('sets tabular figures in a number column alone, so a name in any other cell keeps the narrow hyphen', async () => {
    // Tabular figures also widen a hyphen: "held-out" read "held - out" in a cell that names something. Only a
    // number column, at the right, has them (tokens.css names .dtbl .r, and not a table's every cell or .dtbl-v),
    // whatever a cell draws: text, or a node of its own.
    const cols: Column<Op>[] = [
      COLUMNS[0],
      { key: 'chunk', header: 'Chunk', cell: (r) => (r.calls > 100 ? 'chunk-2' : 'chunk 2') },
      { key: 'left', header: 'Left', cell: (r) => `${r.calls}-1`, align: 'right' },
      { key: 'node', header: 'Node', cell: () => <b>needs 11 more held-out labels</b> },
    ];
    const { container } = render(<DataTable rows={OPS.slice(0, 2)} columns={cols} rowKey={key} label="Operations" />);
    const cells = [...container.querySelectorAll('tbody tr')].map((r) => [...r.querySelectorAll(':scope > td')].map((c) => c.classList.contains('r')));
    expect(cells).toEqual([[false, true, false], [false, true, false]]);
    // No cell is marked as a word any longer: there is nothing to undo where no figures are set.
    expect(container.querySelector('.dtbl-word')).toBeNull();
    const numeric = /\n([^{}\n]*)\{font-variant-numeric:tabular-nums\}/.exec(await tokens())![1].split(',');
    expect(numeric).toContain('.dtbl .r');
    for (const sel of ['table td', 'table th', '.dtbl-v']) expect(numeric, sel).not.toContain(sel);
    expect(await sheet()).not.toContain('dtbl-word');
    // A record's link is a name wherever it stands in a row, in a number column too.
    expect(await sheet()).toContain('.dtbl .ent{font-variant-numeric:normal}');
    expect((await tokens()).replace(/\/\*[\s\S]*?\*\//g, '')).toContain('table .dtbl-title,table .pill{font-variant-numeric:normal}');
  });

  it('keeps its header in view inside the list beside a peek: nothing between the table and that list scrolls', async () => {
    const { container } = render(<BesidePeek><DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" stickyHeader /></BesidePeek>);
    // With stickyHeader the wrapper is no scroll box, so the header sticks to the list, which is one.
    expect(container.querySelector('.peek-list > .dtbl-wrap')!.className).toBe('dtbl-wrap');
    const css = await sheet();
    expect(css).toContain('.dtbl-wrap{min-width:0}');
    expect(css).toContain('.dtbl.sticky thead{position:sticky;top:0;z-index:2}');
    expect(css).not.toMatch(/\.dtbl-wrap\{[^}]*overflow/);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const peek = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/peek.css`, 'utf8');
    expect(peek).toMatch(/\.peek-list\{[^}]*overflow:auto/);
  });

  it('tints a ticked row and the open row violet under the pointer too, in every table', async () => {
    const css = await sheet();
    // A row that opens turns grey under the pointer. That rule is one class heavier than the tint's, so a row
    // ticked by a click, with the pointer still on it, drew grey where the row ticked before it drew violet.
    expect(css).toContain('.dtbl .dtbl-row.click:hover{background:var(--hover)}');
    expect(css).toContain('.dtbl .dtbl-row.sel,.dtbl .dtbl-row.sel.click:hover{background:var(--violet-row)}');
    expect(css).toContain('.dtbl .dtbl-row.on,.dtbl .dtbl-row.on.click:hover{background:var(--violet-row)}');
    // The tint's rules come after the pointer's, and no rule paints a ticked row with another color.
    expect(css.indexOf('.dtbl-row.sel.click:hover')).toBeGreaterThan(css.indexOf('.dtbl .dtbl-row.click:hover{'));
    expect(css.match(/\.dtbl-row\.(?:sel|on)[^{]*\{[^}]*background:[^;}]*/g)!.every((r) => r.endsWith('var(--violet-row)'))).toBe(true);
  });
});
