// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../api/client';
import type { Change } from '../api/types';
import { fixtureTransport } from '../fixtures/transport';
import type { BulkResult } from '../lib/changeSets';
import { useSelection } from '../lib/selection';
import { type ActionProps, BulkBar, type ListAction, useBulk } from './BulkBar';
import { DataTable } from './DataTable';
import { ToastHost } from './Toast';

describe('BulkBar', () => {
  it('shows nothing with nothing selected', () => {
    const { container } = render(<BulkBar count={0} noun="operations" actions={[]} onClear={() => undefined} />);
    expect(container.textContent).toBe('');
  });

  it('shows the count, the actions and Clear; a reason greys an action', async () => {
    const run = vi.fn();
    const onClear = vi.fn();
    render(<BulkBar count={4} noun="operations" onClear={onClear} actions={[
      { key: 'move', label: 'Move to group', run },
      { key: 'rename', label: 'Rename', disabled: 'Rename one at a time', run },
    ]} />);
    const bar = screen.getByRole('group', { name: 'Selected operations' });
    expect(within(bar).getByText('4 selected')).toBeTruthy();
    const rename = within(bar).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(true);
    expect(rename.title).toBe('Rename one at a time');
    await userEvent.click(within(bar).getByRole('button', { name: 'Move to group' }));
    expect(run).toHaveBeenCalledTimes(1);
    await userEvent.click(within(bar).getByRole('button', { name: 'Clear' }));
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  it('counts with commas and draws a danger action red', () => {
    render(<BulkBar count={1204} noun="operations" onClear={() => undefined} actions={[{ key: 'delete', label: 'Delete', icon: 'trash', danger: true, run: () => undefined }]} />);
    const bar = screen.getByRole('group', { name: 'Selected operations' });
    expect(within(bar).getByText('1,204 selected')).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Delete' }).className).toContain('bulk-danger');
  });

  it('draws a danger action with the fill and ring of the others, so a disabled one keeps its shape', () => {
    render(<BulkBar count={3} noun="keys" onClear={() => undefined} actions={[
      { key: 'role', label: 'Change role', disabled: 'Pick only API keys and agents to change a role', run: () => undefined },
      { key: 'revoke', label: 'Revoke', danger: true, disabled: 'Pick only keys to revoke', run: () => undefined },
    ]} />);
    const bar = screen.getByRole('group', { name: 'Selected keys' });
    expect(within(bar).getByRole('button', { name: 'Change role' }).className).toBe('btn out sm');
    expect(within(bar).getByRole('button', { name: 'Revoke' }).className).toBe('btn out sm bulk-danger');
  });
});

// sheetOf reads a stylesheet without its comments: jsdom applies none, so a test of the look reads the rules.
async function sheetOf(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('BulkBar, docked at the foot of its list', () => {
  it('sticks to the bottom with its border on top, on one line, only when asked', async () => {
    const { rerender } = render(<BulkBar count={2} noun="operations" actions={[]} onClear={() => undefined} dock="foot" />);
    expect(screen.getByRole('group', { name: 'Selected operations' }).className).toBe('bulk-bar foot');
    rerender(<BulkBar count={2} noun="operations" actions={[]} onClear={() => undefined} />);
    expect(screen.getByRole('group', { name: 'Selected operations' }).className).toBe('bulk-bar');
    const css = await sheetOf('bulk.css');
    // today's bar is as it was: above the table, its border under it
    expect(css).toMatch(/\.bulk-bar\{[^}]*border-bottom:1px solid var\(--line\)\}/);
    const foot = /\.bulk-bar\.foot\{([^}]*)\}/.exec(css)![1];
    expect(foot).toContain('position:sticky;bottom:0;z-index:3');
    expect(foot).toContain('border-top:1px solid var(--line);border-bottom:0');
    // one line, 48px high whatever it holds, so the toast's lift is right: more actions than fit scroll sideways
    expect(foot).toContain('flex-wrap:nowrap;height:48px;overflow-x:auto');
    // rows scroll under it: the tint is drawn over the surface, as the tint alone is see-through in the dark theme
    expect(foot).toContain('background:linear-gradient(var(--violet-tint),var(--violet-tint)),var(--surface)');
  });

  it('lifts a toast over the docked bar, on a wide screen and over the bottom bar of a phone', async () => {
    const css = await sheetOf('toast.css');
    // the page's card ends 8px over the window's foot and the bar is 48px: 72px leaves 16px between them
    expect(css).toContain('body:has(.bulk-bar.foot) .toasts:not(.static){bottom:72px}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // the bottom bar's 60px, the bar's 48px and 12px between
    expect(phone).toContain('body:has(.bulk-bar.foot) .toasts:not(.static){bottom:calc(120px + env(safe-area-inset-bottom))}');
    // a bar that is not docked moves no toast
    expect(css).not.toMatch(/has\(\.bulk-bar[^.]/);
  });

  it('is docked by useBulk when the list asks', () => {
    function List({ dock }: { dock?: 'foot' }) {
      const bulk = useBulk({ noun: 'operations', actions: [], picked: ['support.reply'], onClear: () => undefined, dock });
      return <>{bulk.bar}</>;
    }
    const { rerender } = render(<List dock="foot" />);
    expect(screen.getByRole('group', { name: 'Selected operations' }).className).toBe('bulk-bar foot');
    rerender(<List />);
    expect(screen.getByRole('group', { name: 'Selected operations' }).className).toBe('bulk-bar');
  });
});

const APPLIED: BulkResult = { change_set: { id: 12, project: 'demo', title: 'Edit 2 operations', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: '2026-12-15T10:00:00Z' }, changes: [] };

// FakeDrawer has its own state, to prove the list re-rendering does not remount it.
function FakeDrawer({ picked, onClose, onApplied }: ActionProps<string>) {
  const [text, setText] = useState('');
  return (
    <div role="dialog" aria-label="Fake">
      <p>{picked.length} picked</p>
      <input aria-label="Text" value={text} onChange={(e) => setText(e.target.value)} />
      <button onClick={() => onApplied({ ...APPLIED }, 'Moved 2 operations to search.')}>Done</button>
      <button onClick={onClose}>Close</button>
    </div>
  );
}

function List({ picked, onClear, reload, why }: { picked: string[]; onClear(): void; reload(): void; why?(picked: string[]): string | undefined }) {
  const [tick, setTick] = useState(0);
  // A new action object on every render, as a factory like opsActions(r) makes.
  const actions: ListAction<string>[] = [{ key: 'move', label: 'Move to group', why, Drawer: (p) => <FakeDrawer {...p} /> }];
  const bulk = useBulk({ noun: 'operations', actions, picked, onClear, reload });
  return (
    <div>
      <button onClick={() => setTick(tick + 1)}>Render again</button>
      {bulk.banner}{bulk.bar}{bulk.drawer}
    </div>
  );
}

describe('useBulk', () => {
  it('opens the drawer on the rows ticked at the click, keeps it through re-renders, then shows the banner', async () => {
    const user = userEvent.setup();
    const onClear = vi.fn();
    const reload = vi.fn();
    const { rerender } = render(<><ToastHost /><List picked={['support.reply', 'agents.plan']} onClear={onClear} reload={reload} /></>);
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    expect(screen.getByText('2 picked')).toBeTruthy();
    await user.type(screen.getByLabelText('Text'), 'abc');
    rerender(<><ToastHost /><List picked={['support.reply']} onClear={onClear} reload={reload} /></>);
    await user.click(screen.getByRole('button', { name: 'Render again' }));
    expect((screen.getByLabelText('Text') as HTMLInputElement).value).toBe('abc');
    expect(screen.getByText('2 picked')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect((await screen.findByText(/^Moved 2 operations/)).textContent).toBe('Moved 2 operations to search. One entry in history.');
    expect(onClear).toHaveBeenCalledTimes(1);
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('reads the list again when a drawer closes without applying', async () => {
    const reload = vi.fn();
    render(<List picked={['support.reply']} onClear={() => undefined} reload={reload} />);
    await userEvent.click(screen.getByRole('button', { name: 'Move to group' }));
    await userEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('greys an action with the reason why gives for the rows ticked', () => {
    render(<List picked={['a', 'b']} onClear={() => undefined} reload={() => undefined} why={(p) => (p.length > 1 ? 'Move one at a time' : undefined)} />);
    const move = screen.getByRole('button', { name: 'Move to group' }) as HTMLButtonElement;
    expect(move.disabled).toBe(true);
    expect(move.title).toBe('Move one at a time');
  });

  it('says an apply in a toast, and a new action takes the last toast away as its drawer opens', async () => {
    const user = userEvent.setup();
    render(<><ToastHost /><List picked={['support.reply']} onClear={() => undefined} reload={() => undefined} /></>);
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(await screen.findByText(/^Moved/)).toBeTruthy();
    // The last answer does not lie over the new drawer; its undo is in History.
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    expect(screen.queryByText(/^Moved/)).toBeNull();
    // The next apply is said as its own toast.
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(await screen.findAllByText(/^Moved/)).toHaveLength(1);
  });
});

// A list as the next tasks build one: DataTable rows, useSelection keyed by the filter, useBulk's bar.
const OPS = ['agents.plan', 'search.embed', 'support.classify', 'support.reply'];

function Table({ filter }: { filter: string }) {
  const rows = OPS.filter((n) => n.startsWith(filter));
  const sel = useSelection(filter, rows);
  const bulk = useBulk({ noun: 'operations', actions: [], picked: rows.filter((n) => sel.selected.has(n)), onClear: sel.clear });
  return (
    <>
      {bulk.bar}
      <DataTable label="Operations" rows={rows} rowKey={(n) => n} selected={sel.selected} onSelect={sel.onSelect}
        columns={[{ key: 'name', header: 'Operation', cell: (n) => n }]} />
    </>
  );
}

describe('useBulk with DataTable and useSelection', () => {
  it('counts ticked rows, a Shift+click range included, and a new filter starts from nothing', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<Table filter="" />);
    expect(screen.queryByRole('group', { name: 'Selected operations' })).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: 'Select agents.plan' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select support.classify' }));
    await user.keyboard('{/Shift}');
    expect(within(screen.getByRole('group', { name: 'Selected operations' })).getByText('3 selected')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(screen.queryByRole('group', { name: 'Selected operations' })).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(screen.getByRole('group', { name: 'Selected operations' })).getByText('4 selected')).toBeTruthy();
    rerender(<Table filter="support" />);
    expect(screen.queryByRole('group', { name: 'Selected operations' })).toBeNull();
    expect((screen.getByRole('checkbox', { name: 'Select support.reply' }) as HTMLInputElement).checked).toBe(false);
  });
});

describe('useBulk and the banner\'s undo', () => {
  it('reads the list again after Undo all from the banner', async () => {
    const at = '2026-12-15T10:00:00Z';
    const op = (id: number, name: string, before: unknown, after: unknown) => ({ id, project: 'demo', kind: 'operation', name, version: 6, before, after, reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: at, change_set: 12 }) as Change;
    const stored: BulkResult = { ...APPLIED, changes: [op(201, 'support.reply', { group: 'support' }, { group: 'search' }), op(202, 'agents.plan', { group: 'agents' }, { group: 'search' })] };
    setTransport(fixtureTransport([{
      method: 'POST', path: '/admin/v1/change-sets/12/revert',
      reply: (req) => ({ body: {
        change_set: { ...APPLIED.change_set!, id: req.query.get('dry_run') === 'true' ? 0 : 15, title: 'Undo: Edit 2 operations', revert_of: 12 },
        changes: stored.changes.map((c) => ({ ...c, before: c.after, after: c.before, revert_of: c.id })), unchanged: [], warnings: [],
      } }),
    }]));
    const reload = vi.fn();
    const actions: ListAction<string>[] = [{ key: 'move', label: 'Move to group', Drawer: ({ onApplied }) => <button onClick={() => onApplied(stored, 'Moved 2 operations to search.')}>Done</button> }];
    function Undoable() {
      const bulk = useBulk({ noun: 'operations', actions, picked: ['support.reply', 'agents.plan'], onClear: () => undefined, reload });
      return <div>{bulk.banner}{bulk.bar}{bulk.drawer}</div>;
    }
    const user = userEvent.setup();
    render(<><ToastHost /><Undoable /></>);
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(reload).toHaveBeenCalledTimes(1);
    await user.click(await screen.findByRole('button', { name: 'Undo all 2' }));
    await user.click(await screen.findByRole('button', { name: 'Undo 2 changes' }));
    expect((await screen.findByText(/^Undid/)).textContent).toBe('Undid 2 changes. One entry in history.');
    expect(reload).toHaveBeenCalledTimes(2);
  });
});
