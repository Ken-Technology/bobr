// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The rows of a DataTable under the keyboard: the focus goes with the open row, a row is one tab stop, a column
// can keep its cells on one line, and a group row can fold and can stand for a group with no rows.
import { type ReactElement, type ReactNode, useState } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../api/client';
import { baseFixtures } from '../fixtures/base';
import { fixtureTransport } from '../fixtures/transport';
import { SessionProvider, useSession } from '../session/session';
import { BulkBar } from './BulkBar';
import { type Column, DataTable, type RowGroup } from './DataTable';

interface Op { name: string; model: string; group: string }

const OPS: Op[] = [
  { name: 'agents.plan', model: 'large-1', group: 'agents' },
  { name: 'search.embed', model: 'embed-1', group: 'search' },
  { name: 'support.classify', model: 'small-1', group: 'support' },
  { name: 'support.reply', model: 'large-1', group: 'support' },
];

const COLUMNS: Column<Op>[] = [
  { key: 'name', header: 'Operation', cell: (r) => r.name },
  { key: 'model', header: 'Model', cell: (r) => <a href={`#/models/${r.model}`}>{r.model}</a> },
  { key: 'more', header: '', cell: (r) => <button type="button">More of {r.name}</button> },
];

const key = (r: Op) => r.name;
const row = (name: string) => screen.getByRole('rowheader', { name }).closest('tr')!;

async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

afterEach(() => localStorage.clear());

// Opens is a list that keeps its open row, with a button outside the table that opens the next one, as a peek's
// Next does.
function Opens({ start }: { start?: string }) {
  const [open, setOpen] = useState(start);
  const at = OPS.findIndex((o) => o.name === open);
  return (
    <>
      <DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" activeKey={open} onRowClick={(r) => setOpen(r.name)} />
      <button type="button" onClick={() => setOpen(OPS[at + 1]?.name)}>Next</button>
      <button type="button" onClick={() => document.dispatchEvent(new CustomEvent('open-next'))}>Other</button>
      <Key onNext={() => setOpen(OPS[at + 1]?.name)} />
    </>
  );
}

// Key opens the next row on J, wherever the focus is, as a peek does.
function Key({ onNext }: { onNext(): void }) {
  return <span data-testid="keys" ref={(el) => {
    if (!el) return undefined;
    const press = (e: KeyboardEvent) => e.key === 'j' && onNext();
    document.addEventListener('keydown', press);
    return () => document.removeEventListener('keydown', press);
  }} />;
}

describe('DataTable, the focus and the open row', () => {
  it('moves the focus with the open row when it was on a row, so one row is marked', async () => {
    const user = userEvent.setup();
    render(<Opens />);
    await user.click(within(row('agents.plan')).getByText('agents.plan'));
    expect(row('agents.plan').getAttribute('aria-current')).toBe('true');
    row('agents.plan').focus();
    await user.keyboard('j');
    expect(row('search.embed').getAttribute('aria-current')).toBe('true');
    expect(document.activeElement).toBe(row('search.embed'));
    // From a control inside another row too: the focus is in the list, so it goes with the open row.
    within(row('agents.plan')).getByRole('link', { name: 'large-1' }).focus();
    await user.keyboard('j');
    expect(document.activeElement).toBe(row('support.classify'));
  });

  it('leaves the focus where it is when it is not in the list: on a button of the peek', async () => {
    const user = userEvent.setup();
    render(<Opens start="agents.plan" />);
    const next = screen.getByRole('button', { name: 'Next' });
    next.focus();
    await user.keyboard('{Enter}');
    expect(row('search.embed').getAttribute('aria-current')).toBe('true');
    expect(document.activeElement).toBe(next);
  });
});

describe('DataTable, one tab stop a row', () => {
  it('makes the row the only stop of a row that opens in place: Tab goes from row to row', async () => {
    const user = userEvent.setup();
    render(
      <>
        <DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={() => undefined}
          rowHref={(r) => `#/operations/${r.name}`} selected={new Set()} onSelect={() => undefined} />
        <button type="button">After the list</button>
      </>,
    );
    const stops = [...document.querySelectorAll<HTMLElement>('tbody a, tbody button, tbody input')];
    expect(stops).toHaveLength(8);
    expect(stops.every((el) => el.tabIndex === -1)).toBe(true);
    row('agents.plan').focus();
    await user.tab();
    expect(document.activeElement).toBe(row('search.embed'));
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'After the list' }));
  });

  it('reaches what is inside a row with the right and left arrows, and the rows above and below from there', async () => {
    const user = userEvent.setup();
    const opened: string[] = [];
    render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" onRowClick={(r) => opened.push(r.name)}
      rowHref={(r) => `#/operations/${r.name}`} />);
    const first = row('agents.plan');
    first.focus();
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(within(first).getByRole('link', { name: 'agents.plan' }));
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(within(first).getByRole('link', { name: 'large-1' }));
    await user.keyboard('{ArrowRight}{ArrowRight}');
    expect(document.activeElement).toBe(within(first).getByRole('button', { name: 'More of agents.plan' }));
    // Enter on a control is the control's, not the row's.
    await user.keyboard('{Enter}');
    expect(opened).toEqual([]);
    await user.keyboard('{ArrowLeft}{ArrowLeft}{ArrowLeft}');
    expect(document.activeElement).toBe(first);
    await user.keyboard('{ArrowLeft}');
    expect(document.activeElement).toBe(first);
    await user.keyboard('{ArrowRight}{ArrowDown}');
    expect(document.activeElement).toBe(row('search.embed'));
  });

  it('makes the link the only stop of a row that goes to a page, with the other controls beside it on the arrows', async () => {
    const user = userEvent.setup();
    render(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" rowHref={(r) => `#/operations/${r.name}`}
      selected={new Set()} onSelect={() => undefined} />);
    const first = row('agents.plan');
    const link = within(first).getByRole('link', { name: 'agents.plan' });
    expect(first.hasAttribute('tabindex')).toBe(false);
    expect([...first.querySelectorAll<HTMLElement>('a, button, input')].map((el) => el.tabIndex)).toEqual([-1, 0, -1, -1]);
    link.focus();
    await user.keyboard('{ArrowLeft}');
    expect(document.activeElement).toBe(within(first).getByRole('checkbox'));
    await user.keyboard('{ArrowRight}{ArrowRight}');
    expect(document.activeElement).toBe(within(first).getByRole('link', { name: 'large-1' }));
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(within(row('search.embed')).getByRole('link', { name: 'search.embed' }));
    await user.tab();
    expect(document.activeElement).toBe(document.body);
  });

  it('leaves a table whose rows do not open as it is, and a text field in a row its arrows', async () => {
    const user = userEvent.setup();
    const cols: Column<Op>[] = [...COLUMNS.slice(0, 2), { key: 'note', header: 'Note', cell: () => <input aria-label="Note" defaultValue="ab" /> }];
    const { unmount } = render(<DataTable rows={OPS.slice(0, 2)} columns={cols} rowKey={key} label="Operations" />);
    expect([...document.querySelectorAll<HTMLElement>('tbody a, tbody input')].every((el) => el.tabIndex === 0)).toBe(true);
    unmount();
    render(<DataTable rows={OPS.slice(0, 2)} columns={cols} rowKey={key} label="Operations" onRowClick={() => undefined} />);
    const field = within(row('agents.plan')).getByRole('textbox', { name: 'Note' });
    field.focus();
    await user.keyboard('{ArrowLeft}{ArrowDown}');
    expect(document.activeElement).toBe(field);
  });
});

describe('DataTable, a column on one line', () => {
  it('marks the cells of a nowrap column, and the sheet keeps them on one line on a wide screen only', async () => {
    const cols: Column<Op>[] = [{ ...COLUMNS[0], nowrap: true }, { ...COLUMNS[1], nowrap: true }, COLUMNS[2]];
    const { container } = render(<DataTable rows={OPS.slice(0, 1)} columns={cols} rowKey={key} label="Operations" />);
    expect([...container.querySelectorAll('tbody tr > *')].map((c) => c.classList.contains('dtbl-nw'))).toEqual([true, true, false]);
    const css = await sheet();
    const wide = css.slice(css.indexOf('@media (min-width:768px)'), css.indexOf('@media (max-width:767px)'));
    expect(wide).toContain('.dtbl .dtbl-nw{white-space:nowrap}');
    expect(css.split('.dtbl .dtbl-nw{').length).toBe(2);
  });
});

describe('DataTable, a group that folds', () => {
  const GROUPS: RowGroup[] = [
    { key: 'agents', label: 'agents', count: 1 },
    { key: 'billing', label: 'billing', count: 0 },
    { key: 'search', label: 'search', count: 1 },
    { key: 'support', label: 'support', count: 2 },
    { key: 'zeta', label: 'zeta', count: 0 },
  ];
  const band = (name: string) => [...document.querySelectorAll<HTMLElement>('tr.dtbl-band')].find((b) => b.querySelector('.dtbl-band-l')!.textContent === name)!;
  const names = () => screen.queryAllByRole('rowheader').map((c) => c.textContent);

  it('draws no chevron unless the list asks for the fold', () => {
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} />);
    expect(document.querySelector('.dtbl-fold')).toBeNull();
    expect(document.querySelector('tr.dtbl-band td')!.textContent).toBe('agents');
  });

  // The demo's person, signed in: the folds are kept under their project and name.
  const MINE = 'bobr-folds:demo:ana%40example.com';
  function SignedIn({ children }: { children: ReactNode }) {
    return useSession().status === 'signed-in' ? children : null;
  }
  // signedIn draws a table as the app does, for someone signed in, and waits for it.
  async function signedIn(ui: ReactElement) {
    history.replaceState(null, '', '/');
    setTransport(fixtureTransport(baseFixtures()));
    const view = render(<SessionProvider><SignedIn>{ui}</SignedIn></SessionProvider>);
    await screen.findByRole('table');
    return view;
  }

  it('folds a group with the chevron of its row, named by the group, and keeps the fold under the list for the person', async () => {
    const user = userEvent.setup();
    const table = () => <DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold="t-ops" />;
    const { unmount } = await signedIn(table());
    const fold = within(band('support')).getByRole('button', { name: 'support' });
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    await user.click(fold);
    expect(within(band('support')).getByRole('button', { name: 'support' }).getAttribute('aria-expanded')).toBe('false');
    expect(band('support').classList.contains('folded')).toBe(true);
    expect(names()).toEqual(['agents.plan', 'search.embed']);
    expect(localStorage.getItem(MINE)).toBe('{"t-ops":["support"]}');
    // Still folded when the list is drawn again; another list is not.
    unmount();
    const again = await signedIn(table());
    expect(names()).toEqual(['agents.plan', 'search.embed']);
    again.unmount();
    const other = await signedIn(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold="t-other" />);
    expect(names()).toHaveLength(4);
    other.unmount();
    await signedIn(table());
    await user.click(within(band('support')).getByRole('button', { name: 'support' }));
    expect(names()).toHaveLength(4);
    // Nothing folded leaves nothing in the browser.
    expect(localStorage.getItem(MINE)).toBeNull();
  });

  it('folds for as long as the table is drawn, and keeps nothing in the browser, with nobody signed in', async () => {
    const user = userEvent.setup();
    const table = () => <DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold="t-alone" />;
    const { unmount } = render(table());
    await user.click(within(band('support')).getByRole('button', { name: 'support' }));
    expect(names()).toEqual(['agents.plan', 'search.embed']);
    expect(Object.keys(localStorage)).toEqual([]);
    unmount();
    render(table());
    expect(names()).toHaveLength(4);
  });

  it('removes what the list kept under its old key, the same for everyone on the browser, and folds nothing from it', async () => {
    localStorage.setItem('bobr-folds:t-old', '["support"]');
    await signedIn(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold="t-old" />);
    expect(names()).toHaveLength(4);
    expect(localStorage.getItem('bobr-folds:t-old')).toBeNull();
  });

  it('drops a stored group the list no longer has on the next fold, when the list names its groups', async () => {
    const user = userEvent.setup();
    // billing-old was folded and then deleted: the list has no such group any more.
    localStorage.setItem(MINE, '{"t-gone":["billing-old","search"]}');
    await signedIn(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupFold="t-gone" groups={GROUPS}
      groupBy={(r) => GROUPS.find((g) => g.key === r.group)!} />);
    expect(names()).toEqual(['agents.plan', 'support.classify', 'support.reply']);
    await user.click(within(band('agents')).getByRole('button', { name: 'agents' }));
    expect(localStorage.getItem(MINE)).toBe('{"t-gone":["search","agents"]}');
  });

  it('keeps every stored group when the list does not name its groups: it may be showing a part of them', async () => {
    const user = userEvent.setup();
    localStorage.setItem(MINE, '{"t-part":["support"]}');
    // A filtered list: the rows of support are not among the rows it was given.
    await signedIn(<DataTable rows={OPS.slice(0, 2)} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold="t-part" />);
    await user.click(within(band('agents')).getByRole('button', { name: 'agents' }));
    expect(localStorage.getItem(MINE)).toBe('{"t-part":["support","agents"]}');
  });

  it('leaves the rows of a folded group out of what the header box ticks', async () => {
    const user = userEvent.setup();
    localStorage.setItem(MINE, '{"t-sel":["support"]}');
    let picked = new Set<string>();
    await signedIn(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold="t-sel"
      selected={picked} onSelect={(s) => { picked = s; }} />);
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect([...picked]).toEqual(['agents.plan', 'search.embed']);
  });

  // Folded is a list that keeps its ticked rows and says how many under a bulk bar, as a screen does.
  function Folded({ fold, rows = OPS }: { fold: string; rows?: Op[] }) {
    const [picked, setPicked] = useState(new Set<string>());
    return (
      <>
        <BulkBar count={picked.size} noun="operations" actions={[{ key: 'delete', label: 'Delete', run: () => undefined }]} onClear={() => setPicked(new Set())} />
        <p data-testid="picked">{[...picked].sort().join(' ')}</p>
        <DataTable rows={rows} columns={COLUMNS} rowKey={key} label="Operations" groupBy={(r) => r.group} groupFold={fold} selected={picked} onSelect={setPicked} />
      </>
    );
  }
  const bar = () => screen.queryByRole('group', { name: 'Selected operations' });
  const tick = (name: string) => within(row(name)).getByRole('checkbox');

  it('drops the ticked rows of a group when it folds: the bar counts, and acts on, only rows that are drawn', async () => {
    const user = userEvent.setup();
    await signedIn(<Folded fold="t-drop" />);
    await user.click(tick('agents.plan'));
    await user.click(tick('support.classify'));
    await user.click(tick('support.reply'));
    expect(bar()!.textContent).toContain('3 selected');
    await user.click(within(band('support')).getByRole('button', { name: 'support' }));
    // The two rows of the folded group are no longer drawn, and no longer ticked.
    expect(names()).toEqual(['agents.plan', 'search.embed']);
    expect(screen.getByTestId('picked').textContent).toBe('agents.plan');
    expect(bar()!.textContent).toContain('1 selected');
    expect(bar()!.textContent).not.toContain('3 selected');
    // The header box reads what is ticked of what is drawn: one of two.
    const all = screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select all shown rows' });
    expect([all.checked, all.indeterminate]).toEqual([false, true]);
    // Opened again, its rows come back unticked.
    await user.click(within(band('support')).getByRole('button', { name: 'support' }));
    expect(names()).toHaveLength(4);
    expect([tick('support.classify'), tick('support.reply')].map((b) => (b as HTMLInputElement).checked)).toEqual([false, false]);
    expect(bar()!.textContent).toContain('1 selected');
  });

  it('drops them as well when the fold comes from another table of the same list, and hides the bar with nothing left ticked', async () => {
    const user = userEvent.setup();
    // Two tables, so signedIn's wait for the one table does not fit: the same sign-in, and a wait for both.
    history.replaceState(null, '', '/');
    setTransport(fixtureTransport(baseFixtures()));
    render(
      <SessionProvider>
        <SignedIn>
          <Folded fold="t-shared" />
          <DataTable rows={[OPS[3]]} columns={[COLUMNS[0]]} rowKey={key} label="Pinned" groupBy={(r) => r.group} groupFold="t-shared" />
        </SignedIn>
      </SessionProvider>,
    );
    expect(await screen.findAllByRole('table')).toHaveLength(2);
    const first = screen.getByRole('table', { name: 'Operations' });
    await user.click(within(within(first).getByRole('rowheader', { name: 'support.reply' }).closest('tr')!).getByRole('checkbox'));
    expect(screen.getByTestId('picked').textContent).toBe('support.reply');
    // The other table folds the group: the fold is the list's, so the first table's rows go too.
    const pinned = screen.getByRole('table', { name: 'Pinned' });
    await user.click(within(pinned).getByRole('button', { name: 'support' }));
    expect(within(first).queryByRole('rowheader', { name: 'support.reply' })).toBeNull();
    expect(screen.getByTestId('picked').textContent).toBe('');
    expect(bar()).toBeNull();
  });

  it('draws the row of a group with no rows where the list\'s order puts it, with no chevron', () => {
    render(<DataTable rows={OPS} columns={COLUMNS} rowKey={key} label="Operations" groupFold="t-none" groups={GROUPS}
      groupBy={(r) => GROUPS.find((g) => g.key === r.group)!} />);
    const bands = [...document.querySelectorAll<HTMLElement>('tr.dtbl-band')];
    expect(bands.map((b) => b.querySelector('.dtbl-band-l')!.textContent)).toEqual(['agents', 'billing', 'search', 'support', 'zeta']);
    expect(bands.map((b) => b.querySelector('.dtbl-band-n')!.textContent)).toEqual(['1', '0', '1', '2', '0']);
    expect(bands.map((b) => !!within(b).queryByRole('button'))).toEqual([true, false, true, true, false]);
    expect(bands.map((b) => b.classList.contains('dtbl-band-none'))).toEqual([false, true, false, false, true]);
    // The labels still line up: a group with no rows keeps the chevron's room.
    expect(bands[1].querySelector('.dtbl-band-in > .dtbl-fold')!.tagName).toBe('SPAN');
  });

  it('draws the groups alone, and no empty line, when the list has groups and no rows', () => {
    render(<DataTable rows={[]} columns={COLUMNS} rowKey={key} label="Operations" groups={GROUPS.slice(0, 2)} groupBy={(r) => r.group} empty="No operations" />);
    expect([...document.querySelectorAll('tr.dtbl-band .dtbl-band-l')].map((b) => b.textContent)).toEqual(['agents', 'billing']);
    expect(document.querySelector('.dtbl-empty')).toBeNull();
  });

  it('styles the chevron as a small quiet button', async () => {
    const css = await sheet();
    expect(css).toContain('.dtbl-fold{display:inline-flex;align-items:center;justify-content:center;width:20px;height:20px;');
    expect(css).toContain('.dtbl-fold:focus-visible{outline:2px solid var(--focus);outline-offset:1px}');
  });
});
