// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { keyFixtures } from './fixtures';

const routes = () => [...keyFixtures(), ...spendFixtures];
// A tab's table is named as the tab: Agents, API keys or People.
// headText is a column header's word. A header with help (Quota) holds its mark and its sentence too, after the
// sort button: the word is what a person reads in the header, the button's text.
const headText = (h: Element) => (h.querySelector('.dtbl-sort') ?? h).textContent;
const table = (tab = 'Agents') => screen.getByRole('table', { name: tab });
// names are the rows' names, top to bottom; the first cell of a row is its header.
const names = (tab = 'Agents') => within(table(tab)).queryAllByRole('rowheader').map((h) => h.querySelector('a.ent')?.textContent);
const row = (name: string, tab = 'Agents') => within(table(tab)).getAllByRole('rowheader').find((h) => h.querySelector('a.ent')?.textContent === name)!.closest('tr')!;
const value = (name: string, header: string, tab = 'Agents') => {
  const headers = within(table(tab)).getAllByRole('columnheader').map(headText);
  const cell = row(name, tab).children[headers.indexOf(header)] as HTMLElement;
  return cell.querySelector('.dtbl-v')?.textContent ?? cell.textContent;
};
const tick = (user: UserEvent, name: string, tab = 'Agents') => user.click(within(row(name, tab)).getByRole('checkbox'));
// The bar is named by the tab's noun: agents, keys, people.
const bar = (noun = 'agents') => screen.getByRole('group', { name: `Selected ${noun}` });
const action = (name: string, noun = 'agents') => within(bar(noun)).getByRole('button', { name }) as HTMLButtonElement;
// toast is the toast that says what was applied. The list's footer is a status too, so the role alone finds two.
const toast = () => waitFor(() => {
  const t = document.querySelector<HTMLElement>('.toast[role="status"]');
  if (!t) throw new Error('No toast yet.');
  return t;
});
const posts = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'POST' && c.path === path);
const me = (role: string, kind = 'user', name = 'bo@example.com'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name, kind, role } }),
});

describe('agents, API keys and people in bulk', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same rows.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('has no per-row Revoke: the bar holds the actions', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(within(table()).queryAllByRole('button', { name: /Revoke/ })).toEqual([]);
    expect(screen.queryByRole('group', { name: 'Selected agents' })).toBeNull();
  });

  it('docks the bar of ticked rows under the list, as the other lists do', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    // The kit's docked bar (dock "foot"), drawn right after the list body.
    expect(bar().className).toBe('bulk-bar foot');
    expect(bar().previousElementSibling?.classList.contains('lbody')).toBe(true);
    expect(bar().parentElement?.className).toBe('ky');
  });

  it('names one ticked key by its name in each drawer, on its button and in what the toast says', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await user.click(action('Change role'));
    await user.click(within(screen.getByRole('dialog', { name: 'Change role · ci-deploy' })).getByRole('button', { name: 'Cancel' }));
    await user.click(action('Set quota'));
    await user.click(within(screen.getByRole('dialog', { name: 'Set quota · ci-deploy' })).getByRole('button', { name: 'Cancel' }));
    await user.click(action('Revoke'));
    const dialog = screen.getByRole('dialog', { name: 'Revoke ci-deploy' });
    expect(screen.queryByRole('dialog', { name: /1 key/ })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Revoke ci-deploy' }));
    expect((await toast()).textContent).toContain('Revoked the agent ci-deploy.');
  });

  it('changes the role of the keys ticked, and leaves one already at it', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await tick(user, 'dashboard-reader');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect([...bar().querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Set quota', 'Remove quota', 'Change role', 'Rename', 'Revoke', 'Clear']);

    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · 2 agents' });
    expect(within(dialog).getByText('Pick a role.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.selectOptions(within(dialog).getByLabelText('New role'), 'read');
    expect(within(dialog).getByText('Also read everything: the registry, spend, calls and the audit trail.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('ci-deploy')).toBeTruthy();
    expect(list.textContent).toContain('Role Change → Read.');
    expect(within(list).queryByText('dashboard-reader')).toBeNull();
    expect(within(dialog).getByText(/Already as asked/).textContent).toContain('dashboard-reader');
    expect(within(dialog).getByText('Role changes are one entry in history; change them back by hand.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));

    // One key changed, so the toast names it.
    expect((await toast()).textContent).toContain('Changed the role of ci-deploy to Read.');
    expect(screen.queryByRole('dialog')).toBeNull();
    // The list reads the keys again after the apply.
    await waitFor(() => expect(within(row('ci-deploy')).getByText('Read')).toBeTruthy());
    expect(screen.queryByRole('group', { name: 'Selected agents' })).toBeNull();
    const sent = posts(calls, '/admin/v1/keys/update');
    expect(sent.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(JSON.parse(sent[1].body!)).toEqual({ ids: ['key-3', 'key-4'], role: 'read' });
  });

  it('revokes the keys ticked as one set, with no undo, and lists them under Revoked', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await tick(user, 'support-bot');
    await user.click(action('Revoke'));
    const dialog = screen.getByRole('dialog', { name: 'Revoke · 2 agents' });
    expect(dialog.textContent).toContain('Revoking stops each key at once: its next request gets 401.');
    expect(within(dialog).queryByText(/signs you out/)).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getAllByText('Revokes it.')).toHaveLength(2);
    expect(within(dialog).getByText('Revoking cannot be undone.')).toBeTruthy();
    const apply = within(dialog).getByRole('button', { name: 'Revoke 2 agents' });
    expect(apply.className).toContain('danger');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'the deploy job moved');
    await user.click(apply);

    const done = await toast();
    expect(done.textContent).toContain('Revoked 2 agents. One entry in history.');
    expect(within(done).queryByRole('button', { name: /undo/i })).toBeNull();
    // The tab counts its own revoked keys: these two, and triage-agent from before.
    expect((await screen.findByRole('link', { name: '3 revoked' })).getAttribute('href')).toBe('#/agents?show=revoked');
    expect(names()).not.toContain('ci-deploy');
    expect(names()).not.toContain('support-bot');
    const last = posts(calls, '/admin/v1/keys/revoke').at(-1)!;
    expect(last.query.get('dry_run')).toBeNull();
    expect(last.headers['X-Bobr-Reason']).toBe('the deploy job moved');
    expect(JSON.parse(last.body!)).toEqual({ ids: ['key-3', 'key-7'] });

    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Revoked' }));
    expect(names()).toEqual(expect.arrayContaining(['ci-deploy', 'support-bot']));
    await waitFor(() => expect(value('ci-deploy', 'Revoked')).toBe('just now by ana'));
    expect(row('ci-deploy').querySelector('.ky-nw[title^="Revoked "]')!.getAttribute('title')).toMatch(/^Revoked .+ by ana@example\.com$/);
    // A revoked key takes no action: no boxes under Revoked.
    expect(within(table()).queryAllByRole('checkbox')).toEqual([]);
  });

  it('changes the role of two keys as one set, and its banner has no Undo', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await tick(user, 'dashboard-reader');
    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · 2 agents' });
    await user.selectOptions(within(dialog).getByLabelText('New role'), 'call');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Role Change → Call.');
    expect(list.textContent).toContain('Role Read → Call.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));

    const done = await toast();
    expect(done.textContent).toContain('Changed the role of 2 agents to Call. One entry in history.');
    expect(within(done).queryByRole('button', { name: /undo/i })).toBeNull();
    // ci-deploy was made for a client, so it stays an agent's key. dashboard-reader, a key for no client that only
    // calls now, is an API key: it leaves this tab.
    await waitFor(() => expect(within(row('ci-deploy')).getByText('Call')).toBeTruthy());
    expect(names()).not.toContain('dashboard-reader');
    expect(JSON.parse(posts(calls, '/admin/v1/keys/update').at(-1)!.body!)).toEqual({ ids: ['key-3', 'key-4'], role: 'call' });
  });

  it('ticks a range with Shift+click, and every row shown from the header', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'admin');
    await user.keyboard('{Shift>}');
    await tick(user, 'dashboard-reader');
    await user.keyboard('{/Shift}');
    expect(within(bar()).getByText('3 selected')).toBeTruthy();
    expect(['admin', 'ci-deploy', 'dashboard-reader'].map((n) => (within(row(n)).getByRole('checkbox') as HTMLInputElement).checked)).toEqual([true, true, true]);
    expect(action('Revoke').disabled).toBe(false);

    await user.click(action('Clear'));
    const header = within(table()).getAllByRole('checkbox')[0];
    await user.click(header);
    expect(within(bar()).getByText(`${names().length} selected`)).toBeTruthy();
    // Every row of this tab is a key: the key actions stay.
    expect(action('Revoke').disabled).toBe(false);
  });

  it('writes nothing when a review is left: the keys keep their roles', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · ci-deploy' });
    await user.selectOptions(within(dialog).getByLabelText('New role'), 'admin');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Back' }));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.querySelector('.toast')).toBeNull();
    expect(posts(calls, '/admin/v1/keys/update').map((c) => c.query.get('dry_run'))).toEqual(['true']);
    await waitFor(() => expect(within(row('ci-deploy')).getByText('Change')).toBeTruthy());
    expect(within(row('ci-deploy')).queryByText('Admin')).toBeNull();
  });

  it("shows the server's refusal for the last admin key, and writes nothing", async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'admin');
    await user.click(action('Revoke'));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('alert')).textContent).toContain('this would leave the project with no admin key');
    expect(screen.getByRole('button', { name: 'Review changes' })).toBeTruthy();
    expect(posts(calls, '/admin/v1/keys/revoke').every((c) => c.query.get('dry_run') === 'true')).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(names()).toContain('admin');
  });

  it('warns before you revoke the key you are signed in with', async () => {
    const { user } = await renderSettled({ routes: [me('admin', 'key', 'admin'), ...routes()], hash: '#/agents' });
    await tick(user, 'admin');
    await user.click(action('Revoke'));
    expect(screen.getByRole('dialog').textContent).toContain('You are signed in with admin. Revoking it signs you out.');
  });

  it('greys what a person cannot take, and Rename with more than one row ticked', async () => {
    const people = await renderSettled({ routes: routes(), hash: '#/people' });
    await tick(people.user, 'ana@example.com', 'People');
    expect(['Change role', 'Rename', 'Revoke'].map((name) => action(name, 'people')).map((b) => [b.disabled, b.title])).toEqual([
      [true, 'Only keys have a role'], [true, 'Only keys can be renamed'], [true, 'Only keys can be revoked'],
    ]);
    // A person still takes a quota.
    expect([action('Set quota', 'people').disabled, [...bar('people').querySelectorAll('button')].map((b) => b.textContent)])
      .toEqual([false, ['Set quota', 'Remove quota', 'Change role', 'Rename', 'Revoke', 'Clear']]);
    cleanup();
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'admin');
    await tick(user, 'ci-deploy');
    expect(action('Rename').title).toBe('Rename one at a time');
    await user.click(action('Clear'));
    await tick(user, 'ci-deploy');
    expect([action('Change role').disabled, action('Rename').disabled, action('Revoke').disabled]).toEqual([false, false, false]);
  });

  it('starts from nothing on another scope or filter', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    const show = within(screen.getByRole('group', { name: 'Show' }));
    await user.click(show.getByRole('button', { name: 'Revoked' }));
    await user.click(show.getByRole('button', { name: 'Live' }));
    expect(screen.queryByRole('group', { name: 'Selected agents' })).toBeNull();
    expect((within(row('ci-deploy')).getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
    await tick(user, 'ci-deploy');
    await user.type(screen.getByPlaceholderText('Search agents'), 'ci');
    expect(screen.queryByRole('group', { name: 'Selected agents' })).toBeNull();
    expect((within(row('ci-deploy')).getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
  });

  it('shows someone who is not an admin no boxes', async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/agents' });
    expect(within(table()).queryAllByRole('checkbox')).toEqual([]);
  });

  it('renames one key, and its row keeps its spend under the new name', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const spent = value('checkout-web', 'Spend this month', 'API keys');
    await tick(user, 'checkout-web', 'API keys');
    await user.click(action('Rename', 'keys'));
    const dialog = screen.getByRole('dialog', { name: 'Rename · key checkout-web' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'checkout-app');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));

    const done = await toast();
    expect(done.textContent).toContain('Renamed key checkout-web to checkout-app.');
    // A key's name is a name: the text face.
    expect([...done.querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['checkout-web', 'checkout-app']);
    expect(done.querySelector('.mono')).toBeNull();
    expect(within(done).queryByRole('button', { name: /undo/i })).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The keys and the spend are read again: the row has the new name and the same spend, and the old name
    // does not come back as a person, since spend counts the key's calls under its new name.
    await waitFor(() => expect(value('checkout-app', 'Spend this month', 'API keys')).toBe(spent));
    expect(names('API keys')).not.toContain('checkout-web');
    expect(posts(calls, '/admin/v1/keys/key-5/rename').length).toBeGreaterThan(0);
  });

  it("names several ticked rows by the tab's noun: the drawers, Revoke's button and the toasts", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await tick(user, 'dashboard-reader');
    await user.click(action('Set quota'));
    await user.click(within(screen.getByRole('dialog', { name: 'Set quota · 2 agents' })).getByRole('button', { name: 'Cancel' }));
    await user.click(action('Change role'));
    const role = screen.getByRole('dialog', { name: 'Change role · 2 agents' });
    await user.selectOptions(within(role).getByRole('combobox', { name: 'New role' }), 'Admin');
    await user.click(within(role).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(role).findByRole('button', { name: 'Apply 2 changes' }));
    expect((await toast()).textContent).toContain('Changed the role of 2 agents to Admin.');
    await tick(user, 'ci-deploy');
    await tick(user, 'dashboard-reader');
    await user.click(action('Revoke'));
    const revoke = screen.getByRole('dialog', { name: 'Revoke · 2 agents' });
    await user.click(within(revoke).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(revoke).findByRole('button', { name: 'Revoke 2 agents' }));
    expect((await toast()).textContent).toContain('Revoked 2 agents.');
    cleanup();
    // People take a quota, and are people there, not callers.
    const people = await renderSettled({ routes: routes(), hash: '#/people' });
    await tick(people.user, 'ana@example.com', 'People');
    await tick(people.user, 'evals', 'People');
    await people.user.click(action('Set quota', 'people'));
    const quota = screen.getByRole('dialog', { name: 'Set quota · 2 people' });
    await people.user.type(within(quota).getByLabelText('Quota'), '20');
    await people.user.click(within(quota).getByRole('button', { name: 'Review changes' }));
    await people.user.click(await within(quota).findByRole('button', { name: /^Apply / }));
    expect((await toast()).textContent).toMatch(/^Set a quota of \$[\d,.]+ a month on 2 people\./);
    await tick(people.user, 'ana@example.com', 'People');
    await tick(people.user, 'evals', 'People');
    await people.user.click(action('Remove quota', 'people'));
    expect(screen.getByRole('dialog', { name: 'Remove quota · 2 people' })).toBeTruthy();
  });

  it('says a role change in words, in the review and the toast', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · ci-deploy' });
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'New role' }), 'Read');
    // The hint is the role's one sentence, the one New key shows.
    expect(dialog.textContent).toContain('Also read everything: the registry, spend, calls and the audit trail.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('list', { name: 'What changes' })).textContent).toContain('Role Change → Read.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect((await toast()).textContent).toContain('Changed the role of ci-deploy to Read.');
  });
});

