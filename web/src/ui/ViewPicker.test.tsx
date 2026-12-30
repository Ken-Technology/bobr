// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { Panel } from './kit';
import { ToastHost } from './Toast';
import { type OpenView, type SaveHow, useOpenView, ViewPicker, ViewRefused, viewSlug, viewWords } from './ViewPicker';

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

  it('writes what a person types as the name the store keeps', () => {
    expect(viewSlug('Failed traces')).toBe('failed-traces');
    expect(viewSlug('  Failed, last 24 hours! ')).toBe('failed-last-24-hours');
    expect(viewSlug('Café über 2s')).toBe('cafe-uber-2s');
    // A name the store takes as it is stays as it is.
    for (const kept of ['my-costs', 'p95.by_model', 'a--b']) expect(viewSlug(kept)).toBe(kept);
    // It starts with a letter or a digit and is 128 characters at most, without a dash at its end.
    expect(viewSlug('...-_draft')).toBe('draft');
    expect(viewSlug(`${'a'.repeat(127)} bcd`)).toBe('a'.repeat(127));
    expect(viewSlug('a'.repeat(200))).toHaveLength(128);
    // Nothing to keep: no letter and no digit.
    expect([viewSlug(''), viewSlug('  '), viewSlug('?!')]).toEqual(['', '', '']);
    // The words it is shown as are the ones typed.
    expect(viewWords(viewSlug('Failed traces'))).toBe('Failed traces');
  });

  it('names the open view on its button, and the default view the screen passes when none is open', () => {
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} defaultLabel="All traces" />);
    const button = screen.getByRole('button', { name: 'View: All traces' });
    expect([button.className, button.getAttribute('aria-haspopup'), button.querySelector('.pick-v')!.textContent]).toEqual(['btn out pick', 'dialog', 'All traces']);
    expect(button.textContent).not.toContain('Views');
    expect(button.querySelector('.pick-dirty')).toBeNull();
    // The button hides beside an open peek, as the rest of a toolbar but its search.
    expect(button.parentElement!.className).toBe('pop-wrap pk-hide');
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" defaultLabel="All traces" />);
    expect(screen.getByRole('button', { name: 'View: My costs' }).querySelector('.pick-v')!.textContent).toBe('My costs');
    // A screen that passes no default keeps the old word, for the tests that find the button by it.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} />);
    expect(screen.getByRole('button', { name: 'Views' }).querySelector('.pick-dirty')).toBeNull();
    // It still says the page was changed.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} dirty />);
    const bare = screen.getByRole('button', { name: 'Views, changed' });
    expect([bare.querySelector('.pick-v')!.textContent, bare.querySelector('.pick-dirty')!.textContent]).toEqual(['Views', 'changed']);
  });

  it('holds the name it shows in the closed button\'s tooltip, for a name the button cuts', () => {
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="weekly-errors" defaultLabel="All traces" />);
    expect(screen.getByRole('button', { name: 'View: Weekly errors' }).title).toBe('Weekly errors');
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} defaultLabel="All traces" />);
    expect(screen.getByRole('button', { name: 'View: All traces' }).title).toBe('All traces');
    // The bare word is never cut and says nothing more.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} />);
    expect(screen.getByRole('button', { name: 'Views' }).hasAttribute('title')).toBe(false);
  });

  it('keeps the open view lit after a change, with the word changed on the button and on its row', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" dirty defaultLabel="All traces" />);
    const button = screen.getByRole('button', { name: 'View: My costs, changed' });
    expect([button.querySelector('.pick-v')!.textContent, button.querySelector('.pick-dirty')!.textContent]).toEqual(['My costs', 'changed']);
    const panel = await open(user);
    const row = within(panel).getByRole('button', { name: 'My costs, changed' });
    expect([row.className, row.getAttribute('aria-current'), row.querySelector('.views-chg')!.textContent]).toEqual(['menu-row on', 'true', 'changed']);
    expect(row.querySelector('svg.tick')).not.toBeNull();
    // No other row carries the word.
    expect(panel.querySelectorAll('.views-chg')).toHaveLength(1);
    await user.keyboard('{Escape}');
    // The default view changed: the same mark, and nothing to overwrite.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} dirty defaultLabel="All traces" onSave={async () => undefined} />);
    expect(screen.getByRole('button', { name: 'View: All traces, changed' }).querySelector('.pick-dirty')!.textContent).toBe('changed');
    await open(user);
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Save current as a view' })).toBeTruthy();
  });

  it('saves the changes over the open view without asking its name again, or as a new view', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn<(name: string, shared: boolean, how?: SaveHow) => Promise<void>>(async () => undefined);
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" dirty onSave={onSave} />);
    let panel = await open(user);
    // The two take the place of "Save current as a view".
    expect(within(panel).queryByRole('button', { name: 'Save current as a view' })).toBeNull();
    expect(within(panel).getByRole('button', { name: 'Save as new' })).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Save changes' }));
    // No form, no question: the view's own name and group, and that it is the open view written over.
    expect(onSave.mock.calls).toEqual([['my-costs', false, 'changes']]);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'View: My costs, changed' }));

    // Save as new opens the form, empty.
    panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save as new' }));
    expect((within(panel).getByRole('textbox', { name: 'Name' }) as HTMLInputElement).value).toBe('');
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Save as new' }));

    // A refusal stays in the menu, which stays open.
    onSave.mockRejectedValueOnce(new ApiError(403, 'forbidden', 'Your role cannot change this view.'));
    await user.click(within(panel).getByRole('button', { name: 'Save changes' }));
    expect((await within(panel).findByRole('alert')).textContent).toBe('Your role cannot change this view.');
    expect(screen.getByRole('dialog', { name: 'Saved views' })).toBeTruthy();
    await user.keyboard('{Escape}');

    // A shared view is changed with the change role, by its own group; a preset by no one.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="weekly-errors" dirty onSave={onSave} />);
    panel = await open(user);
    expect(within(panel).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(within(panel).getByRole('button', { name: 'Save as new' })).toBeTruthy();
    await user.keyboard('{Escape}');
    rerender(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} current="weekly-errors" dirty onSave={onSave} />);
    await user.click(within(await open(user)).getByRole('button', { name: 'Save changes' }));
    expect(onSave).toHaveBeenLastCalledWith('weekly-errors', true, 'changes');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    rerender(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} current="cost-by-operation" dirty onSave={onSave} />);
    panel = await open(user);
    expect(within(panel).queryByRole('button', { name: 'Save changes' })).toBeNull();
    // Without a change the menu offers the one row it always had.
    await user.keyboard('{Escape}');
    rerender(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} current="my-costs" onSave={onSave} />);
    panel = await open(user);
    expect([within(panel).queryByRole('button', { name: 'Save changes' }), within(panel).queryByRole('button', { name: 'Save as new' })]).toEqual([null, null]);
    expect(within(panel).getByRole('button', { name: 'Save current as a view' })).toBeTruthy();
  });

  it('lists the default view first when the screen can open it, ticked while no view is open', async () => {
    const user = userEvent.setup();
    const onDefault = vi.fn();
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} defaultLabel="All traces" onDefault={onDefault} />);
    let panel = await open(user);
    const first = within(panel).getAllByRole('button')[0];
    expect([first.textContent, first.className, first.getAttribute('aria-current')]).toEqual(['All traces', 'menu-row on', 'true']);
    expect(first.querySelector('svg.tick')).not.toBeNull();
    expect(document.activeElement).toBe(first);
    await user.keyboard('{Escape}');
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" defaultLabel="All traces" onDefault={onDefault} />);
    panel = await open(user);
    const row = within(panel).getByRole('button', { name: 'All traces' });
    expect([row.className, row.getAttribute('aria-current')]).toEqual(['menu-row', null]);
    await user.click(row);
    expect(onDefault).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
    // A screen with no way to open it lists no such row.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} current="my-costs" defaultLabel="All traces" />);
    expect(within(await open(user)).queryByRole('button', { name: 'All traces' })).toBeNull();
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
    expect([current.getAttribute('aria-current'), current.className, current.title]).toEqual(['true', 'menu-row on', 'Weekly errors']);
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

  it('goes by the owner the page gives for the open view, not by the name: a view the list does not hold in that group is no row and is not written', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn((_name: string, _shared: boolean, _how?: SaveHow) => Promise.resolve());
    const both = [...VIEWS, { name: 'weekly-errors', owner: 'ana' }];
    const { rerender } = render(<ViewPicker views={both} me="ana" canChange onPick={pick} onSave={onSave} current="weekly-errors" currentOwner="" dirty />);
    const panel = await open(user);
    // The page opened the project's view: that row is the open one, though the person has one of its name.
    const lit = () => within(panel).getAllByRole('button', { name: /^Weekly errors/ }).map((b) => b.getAttribute('aria-current'));
    expect(lit()).toEqual(['true', null]);
    await user.click(within(panel).getByRole('button', { name: 'Save changes' }));
    expect(onSave).toHaveBeenLastCalledWith('weekly-errors', true, 'changes');
    // The page opened the person's own, and the list holds only the project's of that name: nothing is lit, and
    // the one save left is as a new view.
    rerender(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} current="weekly-errors" currentOwner="ana" dirty />);
    const again = await open(user);
    expect(within(again).getAllByRole('button', { name: /^Weekly errors/ }).map((b) => b.getAttribute('aria-current'))).toEqual([null]);
    expect(within(again).queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(within(again).getByRole('button', { name: 'Save current as a view' })).toBeTruthy();
    expect(onSave).toHaveBeenCalledTimes(1);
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
    // The button says the words the row shows, not the stored name.
    expect(names()).toEqual(['Delete My costs']);
    rerender(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onDelete={onDelete} />);
    expect(names()).toEqual(['Delete Weekly errors', 'Delete My costs']);
  });

  it('asks before it deletes, deletes with the group, and shows a refusal', async () => {
    const user = userEvent.setup();
    const onDelete = vi.fn<(name: string, shared: boolean) => Promise<void>>(async () => undefined);
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onDelete={onDelete} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Delete Weekly errors' }));
    expect(within(panel).getByText('Delete Weekly errors?')).toBeTruthy();
    expect(onDelete).not.toHaveBeenCalled();
    // Cancel has the focus, so a second Enter does not delete.
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Cancel' }));
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(within(panel).queryByText('Delete Weekly errors?')).toBeNull();
    await user.click(within(panel).getByRole('button', { name: 'Delete Weekly errors' }));
    await user.click(within(panel).getByRole('button', { name: 'Delete' }));
    expect(onDelete).toHaveBeenCalledWith('weekly-errors', true);
    expect(await within(panel).findByRole('button', { name: 'Delete Weekly errors' })).toBeTruthy();
    onDelete.mockRejectedValueOnce(new ApiError(403, 'forbidden', 'Your role cannot delete a shared view.'));
    await user.click(within(panel).getByRole('button', { name: 'Delete My costs' }));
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
    // A plain field for a plain name: no code font, no slug to type.
    expect([name.className, name.getAttribute('placeholder')]).toEqual(['input', 'Failed traces']);
    // Nothing a name can be made of is refused, in words a person can act on: an empty name, signs alone, and
    // a name in letters the stored name cannot hold, which "a letter" alone would not explain.
    const NO_NAME = 'A view name needs at least one letter a to z or a digit: it is stored as a short name.';
    for (const typed of ['', '?!', 'Ошибки', '日本語']) {
      if (typed) await user.type(name, typed);
      await user.click(within(panel).getByRole('button', { name: 'Save' }));
      expect(within(panel).getByText(NO_NAME), typed).toBeTruthy();
      expect(name.getAttribute('aria-invalid'), typed).toBe('true');
      await user.clear(name);
      await user.type(name, 'a');
      expect(within(panel).queryByText(NO_NAME), typed).toBeNull();
      await user.clear(name);
    }
    expect(onSave).not.toHaveBeenCalled();
    // What a person types is sent as the name the store keeps, and shown back as typed.
    await user.type(name, 'Failed traces{Enter}');
    // The list has no view of the name: it is saved as new, which the page stores only if none is there.
    expect(onSave).toHaveBeenCalledWith('failed-traces', false, 'new');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    rerender(<ViewPicker views={[...VIEWS, { name: 'failed-traces', owner: 'ana' }]} me="ana" canChange={false} onPick={pick} onSave={onSave} current="failed-traces" />);
    expect(screen.getByRole('button', { name: 'View: Failed traces' })).toBeTruthy();
  });

  it('says how a name will read when it cannot be kept as typed', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn(async () => undefined);
    render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'failed traces');
    // The same words: nothing to say.
    expect(panel.querySelector('.field-hint')).toBeNull();
    await user.clear(name);
    await user.type(name, 'Failed, last 24 hours');
    expect(panel.querySelector('.field-hint')!.textContent).toBe('It will read "Failed last 24 hours".');
    await user.keyboard('{Enter}');
    expect(onSave).toHaveBeenCalledWith('failed-last-24-hours', false, 'new');
  });

  it('refuses a name another page\'s view has, with the sentence the screen gives', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn(async () => undefined);
    const taken = vi.fn((name: string) => (name === 'cost-by-vendor' ? 'Cost by vendor is a dashboard. Pick another name.' : undefined));
    render(<ViewPicker views={VIEWS} me="ana" canChange={false} onPick={pick} onSave={onSave} taken={taken} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'Cost by vendor{Enter}');
    // It is asked with the name the store would keep.
    expect(taken).toHaveBeenLastCalledWith('cost-by-vendor');
    expect(within(panel).getByText('Cost by vendor is a dashboard. Pick another name.')).toBeTruthy();
    expect(name.getAttribute('aria-invalid')).toBe('true');
    expect(onSave).not.toHaveBeenCalled();
    // Another name saves.
    await user.clear(name);
    await user.type(name, 'Cost by tenant{Enter}');
    expect(onSave).toHaveBeenCalledWith('cost-by-tenant', false, 'new');
  });

  it('warns when the name hides or is hidden by a view of the other group, and asks before it replaces one of the same group', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn(async () => undefined);
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'Weekly errors');
    expect(within(panel).getByText('A shared view is named Weekly errors: yours will open in its place for you.')).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'my-costs');
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    expect(within(panel).getByText('A view of yours is named My costs: it will open in place of this one for you.')).toBeTruthy();
    // Unshared again, the name is one of the person's own: saving asks first.
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(within(panel).getByText('Replace My costs?')).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();
    await user.click(within(panel).getByRole('button', { name: 'Replace' }));
    // Asked and agreed: the one save that replaces.
    expect(onSave.mock.calls).toEqual([['my-costs', false, 'replace']]);
  });

  it('says a view was saved under the name since the list was read, and asks to replace it only on a press once the list holds it', async () => {
    const user = userEvent.setup();
    const taken = new ApiError(409, 'conflict', 'view errors-by-vendor exists already: a write with expected_absent only creates; read the view, or pick another name');
    const onSave = vi.fn<(name: string, shared: boolean, how?: SaveHow) => Promise<void>>(async (_name, _shared, how) => {
      if (how === 'new') throw taken;
    });
    const { rerender } = render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'Errors by vendor');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    // Not the server's words: what happened, and the two ways on.
    const since = 'A view named Errors by vendor was saved since this page read the list: pick another name or replace it.';
    expect((await within(panel).findByRole('alert')).textContent).toBe(since);
    // The list the picker has still holds no such view, so nothing here replaces one: a second press saves as new again.
    expect(within(panel).queryByText('Replace Errors by vendor?')).toBeNull();
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(onSave.mock.calls).toEqual([['errors-by-vendor', false, 'new'], ['errors-by-vendor', false, 'new']]);
    expect((await within(panel).findByRole('alert')).textContent).toBe(since);
    // Another name, or the other group, is another view: the sentence goes, and comes back with the name.
    await user.type(name, ' 2');
    expect(within(panel).queryByRole('alert')).toBeNull();
    await user.type(name, '{Backspace}{Backspace}');
    expect(within(panel).getByRole('alert').textContent).toBe(since);
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    expect(within(panel).queryByRole('alert')).toBeNull();
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    // The page read the list again and it holds the view. Nothing changes by itself: the button a press may be on
    // its way to is still Save, and no question is asked yet.
    const save = within(panel).getByRole('button', { name: 'Save' });
    rerender(<ViewPicker views={[...VIEWS, { name: 'errors-by-vendor', owner: 'ana' }]} me="ana" canChange onPick={pick} onSave={onSave} />);
    expect(within(panel).queryByText('Replace Errors by vendor?')).toBeNull();
    expect(save.textContent).toBe('Save');
    expect(within(panel).getByRole('alert').textContent).toBe(since);
    // Pressed, it asks, as for any name the list holds, and sends nothing. The sentence stays beside the question,
    // whose Replace is another button than the one pressed.
    await user.click(save);
    expect(within(panel).getByText('Replace Errors by vendor?')).toBeTruthy();
    expect(save.isConnected).toBe(false);
    expect(within(panel).getByRole('button', { name: 'Replace' })).toBeTruthy();
    expect(within(panel).getByRole('alert').textContent).toBe(since);
    expect(onSave).toHaveBeenCalledTimes(2);
    // Cancel takes the question back and keeps the form.
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(within(panel).queryByText('Replace Errors by vendor?')).toBeNull();
    expect((name as HTMLInputElement).value).toBe('Errors by vendor');
    expect(onSave).toHaveBeenCalledTimes(2);
    // Asked and agreed, Replace is the one save that replaces.
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    await user.click(within(panel).getByRole('button', { name: 'Replace' }));
    expect(onSave.mock.calls.at(-1)).toEqual(['errors-by-vendor', false, 'replace']);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('never replaces a view on two fast presses: the question is a confirm of its own, with Cancel where Save was', async () => {
    const user = userEvent.setup();
    // The save stays unanswered, as a request on its way does.
    const onSave = vi.fn<(name: string, shared: boolean, how?: SaveHow) => Promise<void>>(() => new Promise(() => undefined));
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    const name = within(panel).getByRole('textbox', { name: 'Name' });
    // Enter twice in the name field, on a name of the person's own: the first asks, the second is not a yes.
    await user.type(name, 'my-costs{Enter}{Enter}');
    expect(onSave).not.toHaveBeenCalled();
    // A double-click on Save: the second press lands where the first one was.
    await user.clear(name);
    await user.type(name, 'my-costs');
    const save = within(panel).getByRole('button', { name: 'Save' });
    await user.dblClick(save);
    expect(onSave).not.toHaveBeenCalled();
    // One press asks. The question has its own two buttons: Replace is not the button that was pressed, the last
    // one, where Save was, is Cancel, and the focus is on it.
    if (!within(panel).queryByText('Replace My costs?')) await user.click(within(panel).getByRole('button', { name: 'Save' }));
    const question = within(panel).getByRole('group', { name: 'Replace My costs?' });
    expect(question.textContent).toBe('Replace My costs?ReplaceCancel');
    expect(within(question).getAllByRole('button').map((b) => b.textContent)).toEqual(['Replace', 'Cancel']);
    expect(within(panel).queryByRole('button', { name: 'Save' })).toBeNull();
    expect(save.isConnected).toBe(false);
    expect(document.activeElement).toBe(within(question).getByRole('button', { name: 'Cancel' }));
    // Enter in the name field is the form's Save, which only asks: with the question open it sends nothing.
    name.focus();
    await user.keyboard('{Enter}');
    expect(within(panel).getByText('Replace My costs?')).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();
    // Only a press on Replace replaces, and a second press while the save runs sends no second one.
    await user.dblClick(within(question).getByRole('button', { name: 'Replace' }));
    expect(onSave.mock.calls).toEqual([['my-costs', false, 'replace']]);
  });

  it('shows a refusal the page words itself as it is: a view changed or deleted since the page read it', async () => {
    const user = userEvent.setup();
    const changed = 'Someone changed the view My costs since this page read it. Save changes again to replace what it holds now, or save this page as a new view.';
    const kept = 'Someone changed the view Weekly errors since this page read it. Look at what it holds now, then delete it again.';
    const onSave = vi.fn<(name: string, shared: boolean, how?: SaveHow) => Promise<void>>().mockRejectedValueOnce(new ViewRefused(changed));
    const onDelete = vi.fn<(name: string, shared: boolean) => Promise<void>>().mockRejectedValueOnce(new ViewRefused(kept));
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} current="my-costs" dirty onSave={onSave} onDelete={onDelete} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save changes' }));
    expect((await within(panel).findByRole('alert')).textContent).toBe(changed);
    await user.click(within(panel).getByRole('button', { name: 'Delete Weekly errors' }));
    await user.click(within(panel).getByRole('button', { name: 'Delete' }));
    expect((await within(panel).findByRole('alert')).textContent).toBe(kept);
    // The question is closed: a second press is a second question.
    expect(within(panel).queryByText('Delete Weekly errors?')).toBeNull();
    // Anything else that went wrong in the page is not shown as a sentence for the person.
    onDelete.mockRejectedValueOnce(new TypeError('views is undefined'));
    await user.click(within(panel).getByRole('button', { name: 'Delete Weekly errors' }));
    await user.click(within(panel).getByRole('button', { name: 'Delete' }));
    expect((await within(panel).findByRole('alert')).textContent).toBe('The view was not deleted.');
  });

  it('keeps the form open with the server\'s refusal, and goes back to the list on Cancel', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn<(name: string, shared: boolean, how?: SaveHow) => Promise<void>>().mockRejectedValueOnce(new ApiError(403, 'forbidden', 'presets cannot be changed'));
    render(<ViewPicker views={VIEWS} me="ana" canChange onPick={pick} onSave={onSave} />);
    const panel = await open(user);
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    await user.type(within(panel).getByRole('textbox', { name: 'Name' }), 'errors-by-vendor');
    await user.click(within(panel).getByRole('checkbox', { name: 'Shared' }));
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(onSave).toHaveBeenCalledWith('errors-by-vendor', true, 'new');
    expect((await within(panel).findByRole('alert')).textContent).toBe('presets cannot be changed');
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
    await user.click(within(panel).getByRole('button', { name: 'Delete My costs' }));
    await user.keyboard('{Enter}');
    expect(within(panel).queryByText('Delete My costs?')).toBeNull();
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Delete My costs' }));
    // The form's Cancel gives it back to the row that opened the form.
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Save current as a view' }));
    // A name of the person's own asks, with the focus on the question's Cancel, which gives it back to Save.
    await user.click(within(panel).getByRole('button', { name: 'Save current as a view' }));
    await user.type(within(panel).getByRole('textbox', { name: 'Name' }), 'my-costs');
    await user.click(within(panel).getByRole('button', { name: 'Save' }));
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Cancel' }));
    await user.keyboard('{Enter}');
    expect(within(panel).queryByText('Replace My costs?')).toBeNull();
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Save' }));
    // Typing in the name closes the question too, and keeps the focus in the name.
    await user.keyboard('{Enter}');
    expect(within(panel).getByText('Replace My costs?')).toBeTruthy();
    await user.type(within(panel).getByRole('textbox', { name: 'Name' }), ' 2');
    expect(within(panel).queryByText('Replace My costs?')).toBeNull();
    expect(document.activeElement).toBe(within(panel).getByRole('textbox', { name: 'Name' }));
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }));
    // A deleted row is gone: the open view's row takes the focus, and Escape still closes the popover.
    await user.click(within(panel).getByRole('button', { name: 'Delete My costs' }));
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
    // The tooltip says the words the row shows, whole: never the stored name.
    expect(row.title).toBe(viewWords(long));
    expect(row.querySelector('.views-name')!.textContent).toBe(viewWords(long));
    // The question that takes the row's place names the view in full too.
    await user.click(within(panel).getByRole('button', { name: `Delete ${viewWords(long)}` }));
    expect(within(panel).getByText(`Delete ${viewWords(long)}?`).title).toBe(viewWords(long));
  });
});

// The page's memory of its open view: by owner and name, so a list read again never puts the other view of that
// name in its place.
describe('useOpenView', () => {
  type V = { name: string; owner: string };
  const MINE: V = { name: 'errors', owner: 'ana' };
  const PROJECTS: V = { name: 'errors', owner: '' };
  // found is what a page resolves: the person's own before the project's.
  const found = (name: string | undefined, views: V[]) => views.find((v) => v.name === name && v.owner !== '') ?? views.find((v) => v.name === name && v.owner === '');
  // A page: its address is name, and letGo takes the name out of it. One page is drawn at a time, so each line
  // that was said is on the screen once.
  let drawn: { unmount(): void } | undefined;
  function page(start: { name?: string; views?: V[] }) {
    drawn?.unmount();
    const state = { name: start.name, views: start.views as V[] | undefined, letGo: 0, held: undefined as OpenView<V> | undefined };
    function Page() {
      const [, draw] = useState(0);
      state.held = useOpenView({
        name: state.name, found: found(state.name, state.views ?? []), list: state.views,
        letGo: () => {
          state.letGo++;
          state.name = undefined;
          draw((n) => n + 1);
        },
      });
      return <ToastHost />;
    }
    const { rerender, unmount } = render(<Page />);
    drawn = { unmount };
    const set = (next: { name?: string; views?: V[] }) => {
      if ('name' in next) state.name = next.name;
      if ('views' in next) state.views = next.views;
      act(() => rerender(<Page />));
    };
    return { state, set, open: () => [state.held!.name, state.held!.owner, state.held!.view] as const };
  }

  it('opens the view the list holds under the name and remembers whose it is', () => {
    const p = page({ name: 'errors', views: [MINE, PROJECTS] });
    expect(p.open()).toEqual(['errors', 'ana', MINE]);
    // The same views read again: nothing moves.
    p.set({ views: [{ ...MINE }, PROJECTS] });
    expect(p.open()[1]).toBe('ana');
    expect(p.state.letGo).toBe(0);
    // With no view of their own the project's is the one opened.
    const q = page({ name: 'errors', views: [PROJECTS] });
    expect(q.open()).toEqual(['errors', '', PROJECTS]);
  });

  it("lets go of the name when the list read again holds only the other owner's view, and says which way it went", () => {
    const p = page({ name: 'errors', views: [MINE, PROJECTS] });
    p.set({ views: [PROJECTS] });
    expect(p.open()).toEqual([undefined, undefined, undefined]);
    expect(p.state.letGo).toBe(1);
    expect(screen.getByText('Your own view errors was deleted.')).toBeTruthy();
    // The other way: the project's was open, and the person's own was made since.
    const q = page({ name: 'errors', views: [PROJECTS] });
    q.set({ views: [PROJECTS, MINE] });
    expect(q.open()).toEqual([undefined, undefined, undefined]);
    expect(q.state.letGo).toBe(1);
    expect(screen.getByText("Your own view errors now opens in place of the project's.")).toBeTruthy();
  });

  it('lets go of a view it had and the list no longer holds with one line, and of a name it never had a view under without a word', () => {
    const p = page({ name: 'errors', views: [MINE] });
    p.set({ views: [] });
    expect(p.state.letGo).toBe(1);
    expect(screen.getAllByText('The view errors was deleted.')).toHaveLength(1);
    const q = page({ name: 'gone', views: [MINE] });
    expect(q.state.letGo).toBe(1);
    expect(screen.queryByText(/view gone/)).toBeNull();
    // Until the views answered, or while they are read again, nothing is let go.
    const r = page({ name: 'gone' });
    expect([r.state.letGo, r.open()[0]]).toEqual([0, 'gone']);
  });

  it('starts again under another name, and when the same name is opened anew', () => {
    const p = page({ name: 'errors', views: [MINE, PROJECTS] });
    // The address names no view, the person's own is deleted elsewhere, then they open the project's of that name.
    p.set({ name: undefined });
    p.set({ views: [PROJECTS] });
    p.set({ name: 'errors' });
    expect(p.open()).toEqual(['errors', '', PROJECTS]);
    expect(p.state.letGo).toBe(0);
    expect(screen.queryByText(/view errors/)).toBeNull();
  });

  it('holds a view the page stored itself as open before a list holds it, as its owner, and only until the list is read again', () => {
    const before = [PROJECTS];
    const p = page({ views: before });
    // Stored as the person's own under the project's name: the open view is theirs, which the list does not hold yet.
    act(() => p.state.held!.saved(MINE));
    p.set({ name: 'errors' });
    expect(p.open()).toEqual(['errors', 'ana', undefined]);
    expect(p.state.letGo).toBe(0);
    // The list comes back with it.
    p.set({ views: [PROJECTS, MINE] });
    expect(p.open()).toEqual(['errors', 'ana', MINE]);
    // Stored as the project's while the person has their own of that name: their own still opens before it.
    const q = page({ views: [MINE] });
    act(() => q.state.held!.saved(PROJECTS));
    q.set({ name: 'errors' });
    expect(q.open()).toEqual(['errors', 'ana', MINE]);
    q.set({ views: [MINE, PROJECTS] });
    expect(q.open()).toEqual(['errors', 'ana', MINE]);
    expect(q.state.letGo).toBe(0);
    // Deleted elsewhere before the list was read after the save: that list decides, and one line says it.
    const r = page({ views: before });
    act(() => r.state.held!.saved(MINE));
    r.set({ views: [PROJECTS] });
    r.set({ name: 'errors' });
    expect(r.open()).toEqual([undefined, undefined, undefined]);
    expect(r.state.letGo).toBe(1);
    expect(screen.getByText('Your own view errors was deleted.')).toBeTruthy();
  });

  it('says nothing when the page deleted the open view itself', () => {
    const p = page({ name: 'errors', views: [MINE, PROJECTS] });
    act(() => p.state.held!.forget());
    p.set({ views: [PROJECTS] });
    expect(p.state.letGo).toBe(0);
    expect(screen.queryByText(/view errors/)).toBeNull();
  });

  it('names the view in its lines the way the page does', () => {
    const state = { views: [MINE] as V[] };
    function Page() {
      useOpenView({ name: 'errors', found: found('errors', state.views), list: state.views, letGo: () => undefined, words: viewWords });
      return <ToastHost />;
    }
    const { rerender } = render(<Page />);
    state.views = [];
    act(() => rerender(<Page />));
    expect(screen.getByText('The view Errors was deleted.')).toBeTruthy();
  });
});
