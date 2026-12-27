// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { Panel } from './kit';
import { ViewPicker, viewWords } from './ViewPicker';

const VIEWS = [
  { name: 'cost-by-operation', owner: '', preset: true },
  { name: 'weekly-errors', owner: '' },
  { name: 'my-costs', owner: 'ana' },
  { name: 'someone-elses', owner: 'bo' },
];

const pick = () => undefined;
const open = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(screen.getByRole('button', { name: /^(Views|View: )/ }));
  return screen.getByRole('dialog', { name: 'Saved views' });
};
// rows are a group's view names as drawn.
const rows = (panel: HTMLElement, group: string) =>
  within(within(panel).getByRole('group', { name: group })).queryAllByRole('button').filter((b) => b.classList.contains('menu-row')).map((b) => b.textContent);

describe('ViewPicker', () => {
  it('writes a view name as words', () => {
    expect(viewWords('cost-by-operation')).toBe('Cost by operation');
    expect(viewWords('ttft_by_operation')).toBe('TTFT by operation');
  });

  it('names the open view on its button, reads Views with none, and marks a changed page', () => {
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} />);
    const button = screen.getByRole('button', { name: 'Views' });
    expect([button.className, button.getAttribute('aria-haspopup'), button.querySelector('.pick-v')!.textContent]).toEqual(['btn out pick', 'dialog', 'Views']);
    expect(button.querySelector('.pick-dirty')).toBeNull();
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" />);
    expect(screen.getByRole('button', { name: 'View: My costs' }).querySelector('.pick-v')!.textContent).toBe('My costs');
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" dirty />);
    expect(screen.getByRole('button', { name: 'View: My costs, edited' }).querySelector('.pick-dirty')).not.toBeNull();
  });

  it('lists the shared views and the person\'s own, and opens the one picked', async () => {
    const user = userEvent.setup();
    const onPick = vi.fn();
    render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={onPick} current="weekly-errors" />);
    const panel = await open(user);
    expect(rows(panel, 'Presets and shared')).toEqual(['Cost by operation', 'Weekly errors']);
    // Another person's view is not listed.
    expect(rows(panel, 'Yours')).toEqual(['My costs']);
    const current = within(panel).getByRole('button', { name: 'Weekly errors' });
    expect([current.getAttribute('aria-current'), current.className, current.title]).toEqual(['true', 'menu-row on', 'weekly-errors']);
    expect(current.querySelector('svg.tick')).not.toBeNull();
    expect(document.activeElement).toBe(current);
    await user.click(within(panel).getByRole('button', { name: 'My costs' }));
    expect(onPick).toHaveBeenCalledWith('my-costs', false);
    expect(screen.queryByRole('dialog')).toBeNull();
    await open(user);
    await user.click(screen.getByRole('button', { name: 'Cost by operation' }));
    expect(onPick).toHaveBeenLastCalledWith('cost-by-operation', true);
  });

  it('marks the person\'s own view as open when a shared one has the same name', async () => {
    const user = userEvent.setup();
    render(<ViewPicker views={[...VIEWS, { name: 'weekly-errors', owner: 'ana' }]} me="ana" canChange={false} onPick={pick} current="weekly-errors" />);
    const panel = await open(user);
    const [shared, mine] = within(panel).getAllByRole('button', { name: 'Weekly errors' });
    expect([shared.getAttribute('aria-current'), mine.getAttribute('aria-current')]).toEqual([null, 'true']);
  });

  it('says so when a group is empty, and when the list did not load', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<ViewPicker views={[]} me="ana" canChange={false} onPick={pick} onSave={async () => undefined} />);
    const panel = await open(user);
    expect(within(panel).getByText('No shared views.')).toBeTruthy();
    expect(within(panel).getByText('Save the page to keep a view of your own.')).toBeTruthy();
    expect(within(panel).queryByRole('alert')).toBeNull();
    rerender(<ViewPicker views={[]} me="ana" canChange={false} onPick={pick} error={new ApiError(503, 'unavailable', 'The store is not reachable.')} />);
    expect(screen.getByRole('alert').textContent).toBe('The store is not reachable.');
    rerender(<ViewPicker views={[]} me="ana" canChange={false} onPick={pick} error={new Error('x')} />);
    expect(screen.getByRole('alert').textContent).toBe('The views did not load.');
  });

  it('offers delete only where it can work: every own view, a shared one with the change role, never a preset', async () => {
    const user = userEvent.setup();
    const onDelete = vi.fn(async () => undefined);
    const names = () => screen.queryAllByRole('button', { name: /^Delete / }).map((b) => b.getAttribute('aria-label'));
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} />);
    await open(user);
    expect(names()).toEqual([]);
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} onDelete={onDelete} />);
    expect(names()).toEqual(['Delete my-costs']);
    rerender(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onDelete={onDelete} />);
    expect(names()).toEqual(['Delete weekly-errors', 'Delete my-costs']);
  });

  it('asks before it deletes, deletes with the group, and shows a refusal', async () => {
    const user = userEvent.setup();
    const onDelete = vi.fn<(name: string, shared: boolean) => Promise<void>>(async () => undefined);
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onDelete={onDelete} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Delete weekly-errors' }));
    expect(within(panel).getByText('Delete Weekly errors?')).toBeTruthy();
    expect(onDelete).not.toHaveBeenCalled();
    // Cancel has the focus, so a second Enter does not delete.
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Cancel' }));
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(within(panel).queryByText('Delete Weekly errors?')).toBeNull();
    await user.click(within(panel).getByRole('button', { name: 'Delete weekly-errors' }));
    await user.click(within(panel).getByRole('button', { name: 'Delete' }));
    expect(onDelete).toHaveBeenCalledWith('weekly-errors', true);
    expect(await within(panel).findByRole('button', { name: 'Delete weekly-errors' })).toBeTruthy();
    onDelete.mockRejectedValueOnce(new ApiError(403, 'forbidden', 'Your role cannot delete a shared view.'));
    await user.click(within(panel).getByRole('button', { name: 'Delete my-costs' }));
    await user.click(within(panel).getByRole('button', { name: 'Delete' }));
    expect(onDelete).toHaveBeenLastCalledWith('my-costs', false);
    expect((await within(panel).findByRole('alert')).textContent).toBe('Your role cannot delete a shared view.');
    expect(screen.getByRole('dialog', { name: 'Saved views' })).toBeTruthy();
  });

  it('saves the page as a view of the person\'s own: checks the name, sends it, closes', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn(async () => undefined);
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} />);
    let panel = await open(user);
    // No way to save without onSave.
    expect(within(panel).queryByRole('button', { name: 'Save current as a view' })).toBeNull();
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} onSave={onSave} />);
    panel = screen.getByRole('dialog', { name: 'Saved views' });
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    expect(document.activeElement).toBe(name);
    // Sharing needs the change role.
    expect(within(panel).queryByRole('checkbox', { name: 'Shared' })).toBeNull();
    await user.type(name, 'My Costs');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(within(panel).getByText('A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.')).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();
    await user.clear(name);
    await user.type(name, 'p95-by-model{Enter}');
    expect(onSave).toHaveBeenCalledWith('p95-by-model', false);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('warns when the name hides or is hidden by a view of the other group, and asks before it replaces one of the same group', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn(async () => undefined);
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'weekly-errors');
    expect(within(panel).getByText('A shared view is named weekly-errors: yours will open in its place for you.')).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'my-costs');
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    expect(within(panel).getByText('A view of yours is named my-costs: it will open in place of this one for you.')).toBeTruthy();
    // Unshared again, the name is one of the person's own: saving asks first.
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(within(panel).getByText('Replace my-costs?')).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();
    await user.click(within(panel).getByRole('button', { name: 'Replace' }));
    expect(onSave).toHaveBeenCalledWith('my-costs', false);
  });

  it('keeps the form open with the server\'s refusal, and goes back to the list on Cancel', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn<(name: string, shared: boolean) => Promise<void>>().mockRejectedValueOnce(new ApiError(409, 'conflict', 'A preset has this name.'));
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    await user.type(within(panel).getByRole('textbox', { name: 'Name' }), 'errors-by-vendor');
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(onSave).toHaveBeenCalledWith('errors-by-vendor', true);
    expect((await within(panel).findByRole('alert')).textContent).toBe('A preset has this name.');
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(within(panel).getByRole('button', { name: 'Save current as a view' })).toBeTruthy();
  });

  it('keeps the keyboard in the popover when a question or the form closes', async () => {
    const user = userEvent.setup();
    // Page drops a deleted view, as a page does.
    function Page() {
      const [views, setViews] = useState(VIEWS);
      return (
        <ViewPicker views={views} me="ana" canChange onPick={pick} current="weekly-errors" onSave={async () => undefined}
          onDelete={async (name) => setViews((all) => all.filter((v) => v.name !== name))} />
      );
    }
    render(<Page />);
    const panel = await open(user);
    // Cancel of the question gives the focus back to the row's delete button.
    await user.click(within(panel).getByRole('button', { name: 'Delete my-costs' }));
    await user.keyboard('{Enter}');
    expect(within(panel).queryByText('Delete My costs?')).toBeNull();
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Delete my-costs' }));
    // The form's Cancel gives it back to the row that opened the form.
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Save current as a view' }));
    // A name of the person's own asks on the same button, which keeps the focus.
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    await user.type(within(panel).getByRole('textbox', { name: 'Name' }), 'my-costs');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Replace' }));
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(within(panel).queryByText('Replace my-costs?')).toBeNull();
    expect(within(panel).getByRole('button', { name: 'Save' })).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    // A deleted row is gone: the open view's row takes the focus, and Escape still closes the popover.
    await user.click(within(panel).getByRole('button', { name: 'Delete my-costs' }));
    await user.click(within(panel).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Weekly errors' })));
    expect(within(panel).queryByRole('button', { name: 'My costs' })).toBeNull();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('keeps Escape and the arrows after a press on a group label or the line above Save, inside a drawer that stays open', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(
      <Panel title="Calls" onClose={onClose}>
        <ViewPicker views={VIEWS} me="ana" canChange onPick={pick} current="weekly-errors" onSave={async () => undefined} />
      </Panel>,
    );
    for (const part of ['Presets and shared', 'Yours', 'separator'] as const) {
      const panel = await open(user);
      const target = part === 'separator' ? within(panel).getByRole('separator') : within(panel).getByText(part);
      await user.click(target);
      // The focus stays in the popover, on the panel itself.
      expect(document.activeElement).toBe(panel);
      await user.keyboard('{ArrowDown}');
      expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Cost by operation' }));
      await user.click(target);
      await user.keyboard('{Escape}');
      expect(screen.queryByRole('dialog', { name: 'Saved views' })).toBeNull();
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'View: Weekly errors' }));
    }
    expect(onClose).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('gives a row its full name as a title, and its text a box that ends in an ellipsis, for a 100-character name', async () => {
    const user = userEvent.setup();
    const long = `slow-${'support-reply-'.repeat(6)}over-2s-now`;
    expect(long).toHaveLength(100);
    render(<ViewPicker views={[...VIEWS, { name: long, owner: 'ana' }]} me="ana" canChange onPick={pick} onDelete={async () => undefined} current={long} />);
    const panel = await open(user);
    const row = within(panel).getByRole('button', { name: viewWords(long) });
    expect(row.title).toBe(long);
    expect(row.querySelector('.views-name')!.textContent).toBe(viewWords(long));
    // The question that takes the row's place names the view in full too.
    await user.click(within(panel).getByRole('button', { name: `Delete ${long}` }));
    expect(within(panel).getByText(`Delete ${viewWords(long)}?`).title).toBe(long);
  });
});
