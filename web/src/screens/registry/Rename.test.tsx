// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures } from './fixtures';

const demo = [...changeSetFixtures, ...fixtures];
const signedInAs = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// open picks the page's Rename (an item of the page's More menu, or a button on a page that has none), types the
// new name and asks for the review; it answers the dialog.
async function open(user: UserEvent, dialogName: string, to: string): Promise<HTMLElement> {
  const more = screen.queryByRole('button', { name: /^More for (operation|model) / });
  if (more) {
    await user.click(more);
    await user.click(screen.getByRole('menuitem', { name: 'Rename' }));
  } else {
    await user.click(screen.getByRole('button', { name: 'Rename' }));
  }
  const d = screen.getByRole('dialog', { name: dialogName });
  const input = within(d).getByLabelText('New name');
  await user.clear(input);
  await user.type(input, to);
  await user.click(within(d).getByRole('button', { name: 'Review changes' }));
  return d;
}


// The name each reviewed object is listed under, in order.
const reviewed = (list: HTMLElement) => [...list.children].map((li) => li.querySelector('.bulk-obj .mono')?.textContent);

describe('Rename from an object page', () => {
  it('renames an operation and opens it under its new name, on the same tab', async () => {
    const { calls, user } = await renderSettled({ routes: demo, hash: '#/operations/support.classify/changes' });
    const d = await open(user, 'Rename · operation support.classify', 'support.triage');
    expect(d.textContent).toContain('Callers that still use support.classify keep working');
    const list = await within(d).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Renames it from support.classify.');
    // The override tenant-a.support.classify names the operation, so the rename rewrites it too.
    expect(reviewed(list)).toEqual(['support.triage', 'tenant-a.support.classify']);
    await user.click(within(d).getByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(location.hash).toBe('#/operations/support.triage/changes'));
    expect(await screen.findByRole('heading', { level: 1, name: 'support.triage' })).toBeTruthy();
    expect(screen.queryByText(/No operation named/)).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/objects/operation/support.classify/rename')).toHaveLength(2);
  });

  it('renames a model and each operation that runs it, in one change set', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/models/small-2' });
    const d = await open(user, 'Rename · model small-2', 'small-3');
    const list = await within(d).findByRole('list', { name: 'What changes' });
    // support.triage is support.classify, renamed by the test above: its variant small runs small-2, as does
    // the override tenant-a.support.classify.
    expect(reviewed(list)).toEqual(['small-3', 'support.reply', 'search.rerank', 'tenant-a.support.classify', 'support.triage']);
    expect(within(d).getByText('One entry in history, undone in one step')).toBeTruthy();
    await user.click(within(d).getByRole('button', { name: 'Apply 5 changes' }));
    await waitFor(() => expect(location.hash).toBe('#/models/small-3'));
    expect(await screen.findByRole('heading', { level: 1, name: 'small-3' })).toBeTruthy();
    expect(screen.queryByText(/No model named/)).toBeNull();
    // Only the set's undo renames it back, as it also puts back the operations: the entry offers no Revert.
    const entry = (await screen.findByText((_, el) => el?.className === 'what' && el.textContent === 'Renamed from small-2.')).closest('.chg') as HTMLElement;
    expect(await within(entry).findByRole('button', { name: 'Undo all 5' })).toBeTruthy();
    expect(within(entry).queryByRole('button', { name: 'Revert' })).toBeNull();
    // An operation the rename rewrote, in the same set, still reverts on its own.
    await act(async () => {
      location.hash = '#/operations/support.reply/changes';
    });
    const rewritten = (await screen.findByText((_, el) => el?.className === 'what' && /small-3/.test(el.textContent ?? ''))).closest('.chg') as HTMLElement;
    expect(await within(rewritten).findByRole('button', { name: 'Undo all 5' })).toBeTruthy();
    expect(within(rewritten).getByRole('button', { name: 'Revert' })).toBeTruthy();
  });

  it('opens the new name on the overview tab with no tab in the address', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/operations/search.rerank' });
    const d = await open(user, 'Rename · operation search.rerank', 'search.rank');
    await within(d).findByRole('list', { name: 'What changes' });
    await user.click(within(d).getByRole('button', { name: 'Apply 1 change' }));
    await waitFor(() => expect(location.hash).toBe('#/operations/search.rank'));
    expect(await screen.findByRole('heading', { level: 1, name: 'search.rank' })).toBeTruthy();
  });

  it('reverts a rename made alone by renaming it back, and follows it there', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/models/included-1' });
    const d = await open(user, 'Rename · model included-1', 'included-2');
    await within(d).findByRole('list', { name: 'What changes' });
    await user.click(within(d).getByRole('button', { name: 'Apply 1 change' }));
    await waitFor(() => expect(location.hash).toBe('#/models/included-2'));
    const entry = (await screen.findByText((_, el) => el?.className === 'what' && el.textContent === 'Renamed from included-1.')).closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(entry.textContent).toContain('Renames model included-2 back to included-1.');
    expect(entry.textContent).not.toContain('Nothing to change');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(location.hash).toBe('#/models/included-1'));
    expect(await screen.findByRole('heading', { level: 1, name: 'included-1' })).toBeTruthy();
    expect(screen.queryByText(/No model named/)).toBeNull();
    // The first rename now names the model it renamed from: it reads as renamed back, and reverting it writes its spec back, renaming nothing.
    const first = (await screen.findByText((_, el) => el?.className === 'what' && el.textContent === 'Renamed, and later renamed back.')).closest('.chg') as HTMLElement;
    await user.click(within(first).getByRole('button', { name: 'Revert' }));
    expect(first.textContent).not.toContain('back to');
  });

  it('puts Rename in the More menu on an operation page, before Edit', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/operations/agents.plan' });
    const acts = document.querySelector('header.hdr .acts') as HTMLElement;
    expect([...acts.querySelectorAll('button')].map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['More for operation agents.plan', 'Edit']);
    await user.click(screen.getByRole('button', { name: 'More for operation agents.plan' }));
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Rename', 'Delete']);
  });

  it('puts Rename first in the More menu on a model page', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/models/embed-1' });
    await user.click(screen.getByRole('button', { name: 'More for model embed-1' }));
    // Replace everywhere is the header's third rare action, and Delete ends the menu: the page keeps one filled
    // button, Edit.
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Rename', 'Duplicate', 'Replace everywhere', 'Delete']);
  });

  it('says the change was a rename, on the page and in the history', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/operations/lead.fit/changes' });
    const d = await open(user, 'Rename · operation lead.fit', 'lead.score');
    await within(d).findByRole('list', { name: 'What changes' });
    await user.click(within(d).getByRole('button', { name: 'Apply 1 change' }));
    await waitFor(() => expect(location.hash).toBe('#/operations/lead.score/changes'));
    const newest = (await screen.findAllByText((_, el) => el?.className === 'what' && el.textContent === 'Renamed from lead.fit.'));
    expect(newest).toHaveLength(1);
    expect(screen.queryByText('Saved again with no change to its settings.')).toBeNull();
    await act(async () => {
      location.hash = '#/history';
    });
    // History's row leads with the same sentence, on its one line.
    expect(await screen.findAllByText((_, el) => el?.className === 'hs-line' && el.textContent === 'Renamed from lead.fit.')).toHaveLength(1);
  });

  it('shows the refusal when the new name is taken', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/models/large-1' });
    const d = await open(user, 'Rename · model large-1', 'mid-1');
    expect((await within(d).findByRole('alert')).textContent).toBe('model mid-1 already exists');
  });

  it('closes without a rename on Cancel', async () => {
    const { calls, user } = await renderSettled({ routes: demo, hash: '#/operations/search.embed' });
    await user.click(screen.getByRole('button', { name: 'More for operation search.embed' }));
    await user.click(screen.getByRole('menuitem', { name: 'Rename' }));
    const d = screen.getByRole('dialog', { name: 'Rename · operation search.embed' });
    await user.click(within(d).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(location.hash).toBe('#/operations/search.embed');
    expect(calls.some((c) => c.path.endsWith('/rename'))).toBe(false);
  });

  it('offers a reader no Rename', async () => {
    await renderSettled({ routes: [signedInAs('read'), ...demo], hash: '#/operations/support.reply' });
    expect(screen.getByRole('heading', { level: 1, name: 'support.reply' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^More for operation/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Rename' })).toBeNull();
  });
});
