// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { BulkResult } from '../lib/changeSets';
import { useSelection } from '../lib/selection';
import { type ActionProps, BulkBar, type ListAction, useBulk } from './BulkBar';
import { DataTable } from './DataTable';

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
});

const APPLIED: BulkResult = { change_set: { id: 12, project: 'demo', title: 'Edit 2 operations', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: '2026-12-15T10:00:00Z' }, changes: [] };

// FakeDrawer has its own state, to prove the list re-rendering does not remount it.
function FakeDrawer({ picked, onClose, onApplied }: ActionProps<string>) {
  const [text, setText] = useState('');
  return (
    <div role="dialog" aria-label="Fake">
      <p>{picked.length} picked</p>
      <input aria-label="Text" value={text} onChange={(e) => setText(e.target.value)} />
      <button onClick={() => onApplied(APPLIED, 'Moved 2 operations to search.')}>Done</button>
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
    const { rerender } = render(<List picked={['support.reply', 'agents.plan']} onClear={onClear} reload={reload} />);
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    expect(screen.getByText('2 picked')).toBeTruthy();
    await user.type(screen.getByLabelText('Text'), 'abc');
    rerender(<List picked={['support.reply']} onClear={onClear} reload={reload} />);
    await user.click(screen.getByRole('button', { name: 'Render again' }));
    expect((screen.getByLabelText('Text') as HTMLInputElement).value).toBe('abc');
    expect(screen.getByText('2 picked')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('status').textContent).toContain('Moved 2 operations to search.');
    expect(screen.getByRole('status').textContent).toContain('One entry in history.');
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

  it('dismisses the banner, and a new action hides the last one', async () => {
    const user = userEvent.setup();
    render(<List picked={['support.reply']} onClear={() => undefined} reload={() => undefined} />);
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(screen.getByRole('status')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    expect(screen.queryByRole('status')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByRole('status')).toBeNull();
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
