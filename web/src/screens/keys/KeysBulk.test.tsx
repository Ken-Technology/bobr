// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { keyFixtures } from './fixtures';

const routes = () => [...keyFixtures(), ...spendFixtures];
const table = () => screen.getByRole('table', { name: 'Keys and agents' });
// names are the rows' names, top to bottom; the first cell of a row is its header.
const names = () => within(table()).queryAllByRole('rowheader').map((h) => h.querySelector('.mono')?.textContent);
const row = (name: string) => within(table()).getAllByRole('rowheader').find((h) => h.querySelector('.mono')?.textContent === name)!.closest('tr')!;
const value = (name: string, header: string) => {
  const headers = within(table()).getAllByRole('columnheader').map((h) => h.textContent);
  const cell = row(name).children[headers.indexOf(header)] as HTMLElement;
  return cell.querySelector('.dtbl-v')?.textContent ?? cell.textContent;
};
const tick = (user: UserEvent, name: string) => user.click(within(row(name)).getByRole('checkbox'));
const bar = () => screen.getByRole('group', { name: 'Selected keys and agents' });
const action = (name: string) => within(bar()).getByRole('button', { name }) as HTMLButtonElement;
const posts = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'POST' && c.path === path);
const me = (role: string, kind = 'user', name = 'bo@example.com'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name, kind, role } }),
});

describe('keys and agents in bulk', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same rows.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('has no per-row Revoke: the bar holds the actions', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(within(table()).queryAllByRole('button', { name: /Revoke/ })).toEqual([]);
    expect(screen.queryByRole('group', { name: 'Selected keys and agents' })).toBeNull();
  });

  it('changes the role of the keys ticked, and leaves one already at it', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ci-deploy');
    await tick(user, 'dashboard-reader');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect([...bar().querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Set quota', 'Remove quota', 'Change role', 'Rename', 'Revoke', 'Clear']);

    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · 2 keys' });
    expect(within(dialog).getByText('Pick a role.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.selectOptions(within(dialog).getByLabelText('New role'), 'read');
    expect(within(dialog).getByText('Also every admin read: the registry, the ledger, spend and the audit trail.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('ci-deploy')).toBeTruthy();
    expect(list.textContent).toContain('Role change → read.');
    expect(within(list).queryByText('dashboard-reader')).toBeNull();
    expect(within(dialog).getByText(/Already as asked/).textContent).toContain('dashboard-reader');
    expect(within(dialog).getByText('Role changes are one entry in history; change them back by hand.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));

    expect((await screen.findByRole('status')).textContent).toContain('Changed the role of 1 key to read.');
    expect(screen.queryByRole('dialog')).toBeNull();
    // The list reads the keys again after the apply.
    await waitFor(() => expect(within(row('ci-deploy')).getByText('read')).toBeTruthy());
    expect(screen.queryByRole('group', { name: 'Selected keys and agents' })).toBeNull();
    const sent = posts(calls, '/admin/v1/keys/update');
    expect(sent.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(JSON.parse(sent[1].body!)).toEqual({ ids: ['key-3', 'key-4'], role: 'read' });
  });

  it('revokes the keys ticked as one set, with no undo, and lists them under Revoked', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ci-deploy');
    await tick(user, 'support-bot');
    await user.click(action('Revoke'));
    const dialog = screen.getByRole('dialog', { name: 'Revoke · 2 keys' });
    expect(dialog.textContent).toContain('Revoking stops each key at once: its next request gets 401.');
    expect(within(dialog).queryByText(/signs you out/)).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getAllByText('Revoked.')).toHaveLength(2);
    expect(within(dialog).getByText('Revoking cannot be undone.')).toBeTruthy();
    const apply = within(dialog).getByRole('button', { name: 'Revoke 2 keys' });
    expect(apply.className).toContain('danger');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'the deploy job moved');
    await user.click(apply);

    const done = await screen.findByRole('status');
    expect(done.textContent).toContain('Revoked 2 keys. One entry in history.');
    expect(within(done).queryByRole('button', { name: /undo/i })).toBeNull();
    expect(await screen.findByText(/(^| )4 revoked keys are under Revoked\.$/)).toBeTruthy();
    expect(names()).not.toContain('ci-deploy');
    expect(names()).not.toContain('support-bot');
    const last = posts(calls, '/admin/v1/keys/revoke').at(-1)!;
    expect(last.query.get('dry_run')).toBeNull();
    expect(last.headers['X-Bobr-Reason']).toBe('the deploy job moved');
    expect(JSON.parse(last.body!)).toEqual({ ids: ['key-3', 'key-7'] });

    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Revoked' }));
    expect(names()).toEqual(expect.arrayContaining(['ci-deploy', 'support-bot']));
    await waitFor(() => expect(value('ci-deploy', '')).toMatch(/^Revoked just now by ana@example\.com$/));
    // A revoked key takes no action: no boxes under Revoked.
    expect(within(table()).queryAllByRole('checkbox')).toEqual([]);
  });

  it('changes the role of two keys as one set, and its banner has no Undo', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ci-deploy');
    await tick(user, 'dashboard-reader');
    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · 2 keys' });
    await user.selectOptions(within(dialog).getByLabelText('New role'), 'call');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Role change → call.');
    expect(list.textContent).toContain('Role read → call.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));

    const done = await screen.findByRole('status');
    expect(done.textContent).toContain('Changed the role of 2 keys to call. One entry in history.');
    expect(within(done).queryByRole('button', { name: /undo/i })).toBeNull();
    await waitFor(() => expect(within(row('dashboard-reader')).getByText('call')).toBeTruthy());
    expect(JSON.parse(posts(calls, '/admin/v1/keys/update').at(-1)!.body!)).toEqual({ ids: ['key-3', 'key-4'], role: 'call' });
  });

  it('ticks a range with Shift+click, and every row shown from the header', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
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
    // A person is among them: the key actions are greyed.
    expect(action('Revoke').title).toBe('Only keys can be revoked');
  });

  it('writes nothing when a review is left: the keys keep their roles', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ci-deploy');
    await user.click(action('Change role'));
    const dialog = screen.getByRole('dialog', { name: 'Change role · 1 key' });
    await user.selectOptions(within(dialog).getByLabelText('New role'), 'admin');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Back' }));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
    expect(posts(calls, '/admin/v1/keys/update').map((c) => c.query.get('dry_run'))).toEqual(['true']);
    await waitFor(() => expect(within(row('ci-deploy')).getByText('change')).toBeTruthy());
    expect(within(row('ci-deploy')).queryByText('admin')).toBeNull();
  });

  it("shows the server's refusal for the last admin key, and writes nothing", async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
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
    const { user } = await renderSettled({ routes: [me('admin', 'key', 'admin'), ...routes()], hash: '#/keys' });
    await tick(user, 'admin');
    await user.click(action('Revoke'));
    expect(screen.getByRole('dialog').textContent).toContain('You are signed in with admin. Revoking it signs you out.');
  });

  it('greys what a person cannot take, and Rename with more than one row ticked', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ana@example.com');
    expect([action('Change role'), action('Rename'), action('Revoke')].map((b) => [b.disabled, b.title])).toEqual([
      [true, 'Only keys have a role'], [true, 'Only keys can be renamed'], [true, 'Only keys can be revoked'],
    ]);
    await tick(user, 'ci-deploy');
    expect(action('Rename').title).toBe('Rename one at a time');
    await user.click(action('Clear'));
    await tick(user, 'ci-deploy');
    expect([action('Change role').disabled, action('Rename').disabled, action('Revoke').disabled]).toEqual([false, false, false]);
  });

  it('starts from nothing on another filter', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ci-deploy');
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Agents' }));
    expect(screen.queryByRole('group', { name: 'Selected keys and agents' })).toBeNull();
    expect((within(row('ci-deploy')).getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
  });

  it('shows someone who is not an admin no boxes', async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/keys' });
    expect(within(table()).queryAllByRole('checkbox')).toEqual([]);
  });

  it('renames one key, and its row keeps its spend under the new name', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const spent = value('checkout-web', 'Spend this month');
    await tick(user, 'checkout-web');
    await user.click(action('Rename'));
    const dialog = screen.getByRole('dialog', { name: 'Rename · key checkout-web' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'checkout-app');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));

    const done = await screen.findByRole('status');
    expect(done.textContent).toContain('Renamed key checkout-web to checkout-app.');
    expect([...done.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['checkout-web', 'checkout-app']);
    expect(within(done).queryByRole('button', { name: /undo/i })).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The keys and the spend are read again: the row has the new name and the same spend, and the old name
    // does not come back as a person, since spend counts the key's calls under its new name.
    await waitFor(() => expect(value('checkout-app', 'Spend this month')).toBe(spent));
    expect(names()).not.toContain('checkout-web');
    expect(posts(calls, '/admin/v1/keys/key-5/rename').length).toBeGreaterThan(0);
  });
});
