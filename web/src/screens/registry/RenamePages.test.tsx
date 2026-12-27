// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, setTransport } from '../../api/client';
import type { Change, ChangeSet } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { vendorModelRoutes } from '../inbox/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures } from './fixtures';

const demo = [...changeSetFixtures, ...fixtures];
const vendorDemo = [...changeSetFixtures, ...vendorModelRoutes(), ...fixtures, ...capacity, ...catalog, ...spend];

// rename picks the page's Rename (an item of the page's More menu, or a button on a page that has none), types the
// new name, asks for the review and applies it.
async function rename(user: UserEvent, dialogName: string, to: string, apply: string) {
  const more = screen.queryByRole('button', { name: /^More for (operation|model|vendor) / });
  if (more) {
    await user.click(more);
    await user.click(screen.getByRole('menuitem', { name: 'Rename' }));
  } else {
    await user.click(await screen.findByRole('button', { name: 'Rename' }));
  }
  const d = screen.getByRole('dialog', { name: dialogName });
  const input = within(d).getByLabelText('New name');
  await user.clear(input);
  await user.type(input, to);
  await user.click(within(d).getByRole('button', { name: 'Review changes' }));
  await within(d).findByRole('list', { name: 'What changes' });
  await user.click(within(d).getByRole('button', { name: apply }));
}

// notice is the text of the line over the page whose words match words (SetApplied's .set-done-t).
const notice = async (words: RegExp) => (await screen.findByText(words)).closest('.set-done-t')?.textContent;
// toasts is what the toasts on the page say, oldest first; toastOf is the toast that says text.
const toasts = () => [...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent);
const toastOf = async (text: string) => (await screen.findByText((_, el) => !!el?.classList.contains('toast-m') && el.textContent === text)).closest('[role="status"]') as HTMLElement;

// entryOf is the history entry whose first sentence is text.
const entryOf = async (text: string) =>
  (await screen.findByText((_, el) => el?.className === 'what' && el.textContent === text)).closest('.chg') as HTMLElement;

describe("an object's history and the sets of its changes", () => {
  const at = '2026-12-15T10:00:00Z';
  const set = (id: number, more: Partial<ChangeSet>): ChangeSet => ({
    id, project: 'demo', title: `Set ${id}`, note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: at, ...more,
  });
  const change = (id: number, of: number): Change => ({
    id, project: 'demo', kind: 'operation', name: 'agents.plan', version: id, before: { group: 'agents' } as never, after: { group: 'search' } as never,
    reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: at, change_set: of,
  }) as Change;
  // One answer for the card's list and for each set's summary (change_set=<id>&limit=1): both read change_sets.
  const history: FixtureRoute = {
    method: 'GET', path: '/admin/v1/changes',
    reply: () => ({ body: { changes: [change(62, 32), change(61, 31)], next_cursor: '', change_sets: [
      set(31, { title: 'Edit 2 objects', no_undo: true }), set(32, { title: 'Move 2 operations to search', undone_by: 40 }),
    ] } }),
  };

  it('offers Undo all for neither a set bobr never undoes nor a set already undone, and links the undo', async () => {
    await renderSettled({ routes: [history, ...demo], hash: '#/operations/agents.plan/changes' });
    const undone = (await screen.findByText('Move 2 operations to search')).closest('.chg') as HTMLElement;
    expect(undone.querySelector('.rg-set')?.textContent).toBe('Part of Move 2 operations to search, 2 changes, undone by change set 40');
    expect(within(undone).getByRole('link', { name: 'change set 40' }).getAttribute('href')).toBe('#/history?set=40');
    expect(within(undone).queryByRole('button', { name: /^Undo all/ })).toBeNull();
    const never = screen.getByText('Edit 2 objects').closest('.chg') as HTMLElement;
    expect(within(never).queryByRole('button', { name: /^Undo all/ })).toBeNull();
  });
});

describe('a page that renames its object', () => {
  it('says what a rename made alone did in one sentence, with Undo on the toast, which reverts it and follows the name back', async () => {
    const { user, calls } = await renderSettled({ routes: demo, hash: '#/operations/search.rerank' });
    await rename(user, 'Rename · operation search.rerank', 'search.rank', 'Apply 1 change');
    await waitFor(() => expect(location.hash).toBe('#/operations/search.rank'));
    const said = await toastOf('Renamed the operation search.rerank to search.rank.');
    // A rename made alone is no set: its Undo is the revert of that one change, not Undo all.
    expect(screen.queryByRole('button', { name: /^Undo all/ })).toBeNull();
    // The header's facts say the former name, and in words that calls to it still run here.
    expect(screen.getByText('Formerly').nextElementSibling?.textContent).toBe('search.rerank, which calls can still use');
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(location.hash).toBe('#/operations/search.rerank'));
    expect(calls.filter((c) => c.method === 'POST' && /^\/admin\/v1\/changes\/\d+\/revert$/.test(c.path))).toHaveLength(1);
    expect(await screen.findByRole('heading', { level: 1, name: 'search.rerank' })).toBeTruthy();
    await toastOf('Renamed the operation search.rank back to search.rerank.');
    expect(toasts()).not.toContain('Renamed the operation search.rerank to search.rank.');
    expect(screen.queryByText(/No operation named/)).toBeNull();
  });

  it('says a refused Undo in one toast, with where the revert is, and stays on the renamed page', async () => {
    // The server refuses the revert, with a sentence that ends in its own period.
    const refuse: FixtureRoute = {
      method: 'POST', path: /^\/admin\/v1\/changes\/\d+\/revert$/,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'operation billing.note was changed since.' } } }),
    };
    const { user } = await renderSettled({ routes: [refuse, ...demo], hash: '#/operations/billing.note' });
    await rename(user, 'Rename · operation billing.note', 'billing.memo', 'Apply 1 change');
    const said = await toastOf('Renamed the operation billing.note to billing.memo.');
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await toastOf('The rename was not undone: operation billing.note was changed since. Revert it on the Changes tab.');
    expect(location.hash).toBe('#/operations/billing.memo');
    expect(screen.getByRole('heading', { level: 1, name: 'billing.memo' })).toBeTruthy();
  });

  it('offers Undo all for a rename made in a set, and follows the name back after it', async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/models/embed-1' });
    await rename(user, 'Rename · model embed-1', 'embed-3', 'Apply 2 changes');
    await waitFor(() => expect(location.hash).toBe('#/models/embed-3'));
    // The one sentence the operation's rename says, with the model's article. That calls to the old name still
    // run is the header's Formerly fact.
    expect(await notice(/^Renamed the model/)).toBe('Renamed the model embed-1 to embed-3. One entry in history.');
    expect(screen.getByText('Formerly').nextElementSibling?.textContent).toBe('embed-1');
    const line = (await screen.findByText(/^Renamed the model/)).closest('[role="status"]') as HTMLElement;
    expect(within(line).queryByRole('button', { name: 'Undo' })).toBeNull();
    await user.click(within(line).getByRole('button', { name: 'Undo all 2' }));
    const dialog = await screen.findByRole('dialog', { name: 'Undo · Rename model embed-1 to embed-3' });
    await user.click(await within(dialog).findByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(location.hash).toBe('#/models/embed-1'));
    expect(await screen.findByRole('heading', { level: 1, name: 'embed-1' })).toBeTruthy();
    expect(await notice(/^Renamed the model/)).toBe('Renamed the model embed-3 back to embed-1. One entry in history.');
    expect(screen.queryByText(/No model named/)).toBeNull();
  });

  it("follows the name back after Undo all on the rename's own entry", async () => {
    const { user } = await renderSettled({ routes: demo, hash: '#/operations/support.reply/changes' });
    await rename(user, 'Rename · operation support.reply', 'support.answer', 'Apply 3 changes');
    await waitFor(() => expect(location.hash).toBe('#/operations/support.answer/changes'));
    // A rename made in a set is said with Undo all for the set, and no Undo of its own.
    expect(await notice(/^Renamed the operation/)).toBe('Renamed the operation support.reply to support.answer. One entry in history.');
    const line = (await screen.findByText(/^Renamed the operation/)).closest('[role="status"]') as HTMLElement;
    expect(within(line).getByRole('button', { name: 'Undo all 3' })).toBeTruthy();
    expect(within(line).queryByRole('button', { name: 'Undo' })).toBeNull();
    const entry = await entryOf('Renamed from support.reply.');
    await user.click(await within(entry).findByRole('button', { name: 'Undo all 3' }));
    const dialog = await screen.findByRole('dialog', { name: 'Undo · Rename operation support.reply to support.answer' });
    await user.click(await within(dialog).findByRole('button', { name: 'Undo 3 changes' }));
    await waitFor(() => expect(location.hash).toBe('#/operations/support.reply/changes'));
    expect(await screen.findByRole('heading', { level: 1, name: 'support.reply' })).toBeTruthy();
    expect(await notice(/back to/)).toBe('Renamed the operation support.answer back to support.reply.');
  });

  it('says a model renamed alone as the operation is: one sentence with Undo on the toast, which follows the name back', async () => {
    const { user, calls } = await renderSettled({ routes: demo, hash: '#/models/included-1' });
    await rename(user, 'Rename · model included-1', 'included-2', 'Apply 1 change');
    await waitFor(() => expect(location.hash).toBe('#/models/included-2'));
    const said = await toastOf('Renamed the model included-1 to included-2.');
    expect(toasts().filter((t) => t?.startsWith('Renamed'))).toEqual(['Renamed the model included-1 to included-2.']);
    expect(screen.queryByRole('button', { name: /^Undo all/ })).toBeNull();
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(location.hash).toBe('#/models/included-1'));
    expect(calls.filter((c) => c.method === 'POST' && /^\/admin\/v1\/changes\/\d+\/revert$/.test(c.path))).toHaveLength(1);
    expect(await screen.findByRole('heading', { level: 1, name: 'included-1' })).toBeTruthy();
    await toastOf('Renamed the model included-2 back to included-1.');
    expect(toasts()).not.toContain('Renamed the model included-1 to included-2.');
    expect(screen.queryByText(/No model named/)).toBeNull();
  });

  it('says a vendor renamed alone the same way, and its Undo follows the name back', async () => {
    const { user } = await renderSettled({ routes: vendorDemo, hash: '#/vendors/fake-j' });
    await rename(user, 'Rename · vendor fake-j', 'fake-k', 'Apply 1 change');
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-k'));
    const said = await toastOf('Renamed the vendor fake-j to fake-k.');
    expect(screen.queryByText(/To undo it/)).toBeNull();
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-j'));
    expect(await screen.findByRole('heading', { level: 1, name: 'fake-j' })).toBeTruthy();
    await toastOf('Renamed the vendor fake-k back to fake-j.');
    expect(screen.queryByText(/No vendor named/)).toBeNull();
  });

  it("follows a vendor back after the revert of its rename", async () => {
    const { user } = await renderSettled({ routes: vendorDemo, hash: '#/vendors/fake-j' });
    await rename(user, 'Rename · vendor fake-j', 'fake-k', 'Apply 1 change');
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-k'));
    await toastOf('Renamed the vendor fake-j to fake-k.');
    // The newest entry: the test before this one renamed the same vendor and took it back.
    const entry = (await screen.findAllByText((_, el) => el?.className === 'what' && el.textContent === 'Renamed from fake-j.'))[0].closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-j'));
    expect(await notice(/^Renamed the vendor/)).toBe('Renamed the vendor fake-k back to fake-j.');
    expect(toasts()).not.toContain('Renamed the vendor fake-j to fake-k.');
    expect(screen.queryByText(/No vendor named/)).toBeNull();
  });

  // Last of the vendor's tests: the refusal leaves the demo's vendor under its new name.
  it('says where the revert is when the Undo of a vendor rename is refused', async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: /^\/admin\/v1\/changes\/\d+\/revert$/,
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'vendor fake-k was changed since.' } } }),
    };
    const { user } = await renderSettled({ routes: [refuse, ...vendorDemo], hash: '#/vendors/fake-j' });
    await rename(user, 'Rename · vendor fake-j', 'fake-k', 'Apply 1 change');
    const said = await toastOf('Renamed the vendor fake-j to fake-k.');
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await toastOf('The rename was not undone: vendor fake-k was changed since. Revert it under History.');
    expect(location.hash).toBe('#/vendors/fake-k');
  });
});

describe('an address that names a former name', () => {
  it('opens the operation under its name now, on the same tab, and says so', async () => {
    setTransport(fixtureTransport(demo));
    await api.send('POST', '/admin/v1/objects/operation/lead.fit/rename', { to: 'lead.score' }, { reason: 'clearer name' });
    await renderSettled({ routes: demo, hash: '#/operations/lead.fit/route' });
    await waitFor(() => expect(location.hash).toBe('#/operations/lead.score/route'));
    expect(await notice(/is now called/)).toBe('Operation lead.fit is now called lead.score. Calls to lead.fit still run here.');
    expect(screen.getByText('Formerly').nextElementSibling?.textContent).toBe('lead.fit, which calls can still use');
    expect(screen.queryByText(/No operation named/)).toBeNull();
  });

  it('keeps the empty page for a name no object ever had', async () => {
    await renderSettled({ routes: demo, hash: '#/operations/never.was' });
    expect(await screen.findByText('No operation named never.was')).toBeTruthy();
    expect(location.hash).toBe('#/operations/never.was');
  });
});

describe('an address that names a former name of a model or a vendor', () => {
  it('opens the model under its name now, and says calls to the old name still run there', async () => {
    setTransport(fixtureTransport(demo));
    await api.send('POST', '/admin/v1/objects/model/mid-1/rename', { to: 'mid-2' }, { reason: 'clearer name' });
    await renderSettled({ routes: demo, hash: '#/models/mid-1' });
    await waitFor(() => expect(location.hash).toBe('#/models/mid-2'));
    expect(await notice(/is now called/)).toBe('Model mid-1 is now called mid-2. Calls to mid-1 still run here.');
    expect(screen.getByText('Formerly').nextElementSibling?.textContent).toBe('mid-1');
    expect(screen.queryByText(/No model named/)).toBeNull();
  });

  it('opens the vendor under its name now, with no word about calls', async () => {
    setTransport(fixtureTransport(vendorDemo));
    await api.send('POST', '/admin/v1/objects/vendor/fake-c/rename', { to: 'fake-d' }, { reason: 'clearer name' });
    await renderSettled({ routes: vendorDemo, hash: '#/vendors/fake-c' });
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-d'));
    expect(await notice(/is now called/)).toBe('Vendor fake-c is now called fake-d.');
    expect(screen.getByText('Formerly').nextElementSibling?.textContent).toBe('fake-c');
    expect(screen.queryByText(/No vendor named/)).toBeNull();
  });

  it('shows no Formerly row and no line for an object never renamed', async () => {
    await renderSettled({ routes: vendorDemo, hash: '#/vendors/fake-a' });
    expect(await screen.findByRole('heading', { level: 1, name: 'fake-a' })).toBeTruthy();
    expect(location.hash).toBe('#/vendors/fake-a');
    expect(screen.queryByText('Formerly')).toBeNull();
    expect(screen.queryByText(/is now called/)).toBeNull();
  });
});
