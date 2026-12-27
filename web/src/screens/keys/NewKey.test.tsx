// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { agentFixtures } from '../agents/fixtures';
import { DEMO_KEY } from './fixtures';
import { ROLES, roleLabel } from './NewKey';

// agentFixtures is the key store and the skills Connect an agent reads.
const routes = () => [...agentFixtures(), ...analyticsFixtures()];

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// roleMade is the sentence of the card that says a made key's role: its line and what the role may do.
const roleMade = (dialog: HTMLElement) => [...dialog.querySelectorAll('.rp-made p')].map((el) => el.textContent).join(' ');

// The toasts' own box: a list's footer count is a status too.
const toasts = () => document.querySelector('.toasts') as HTMLElement;

const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/keys');
// A tab's table is named as the tab. New key opens over API keys here.
const table = (tab = 'API keys') => screen.getByRole('table', { name: tab });
// openTab opens another tab of the section from its header; a tab's count follows its name.
const openTab = (user: { click(e: Element): Promise<void> }, name: string) =>
  user.click(within(screen.getByRole('navigation', { name: 'Agents' })).getByRole('link', { name: new RegExp(`^${name}`) }));

describe('new key', () => {
  it('makes a key of the chosen role, with no note, shows it once, and says so when the sheet closes', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    // A sheet of sections, with one filled button: the app's one label for making a key. The tenant of a call
    // key is a section of its own, after the role it belongs to.
    expect(dialog.classList.contains('sht')).toBe(true);
    expect(within(dialog).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Key', 'Role', 'Tenant']);
    expect([...dialog.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Create a key']);
    // Four roles, least to most, as the kit's stacked cards, each its word over its line; call is the default.
    const roles = within(dialog).getByRole('radiogroup', { name: 'Role' });
    expect(roles.className).toBe('rcards');
    expect(within(roles).getAllByRole('radio').map((r) => [(r as HTMLInputElement).value, (r as HTMLInputElement).checked])).toEqual([
      ['call', true], ['read', false], ['change', false], ['admin', false],
    ]);
    expect(within(roles).getByRole('radio', { name: 'Change' }).getAttribute('aria-describedby')).toBe(
      within(roles).getByText('Also change the registry: models, operations, prompts, experiments, evals and alerts.').id,
    );
    expect(within(roles).getByText('Make AI calls only. For an app that calls models through bobr.')).toBeTruthy();
    expect(within(roles).getByText('Everything, including vendors, keys, secrets, project settings and members.')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('Key name'), 'ci-runner');
    await user.click(within(dialog).getByRole('radio', { name: 'Read' }));
    // Only a call key is bound to a tenant: the section goes with the field.
    expect(within(dialog).queryByLabelText('Tenant (optional)')).toBeNull();
    expect(within(dialog).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Key', 'Role']);
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    // Shown once, as Connect an agent and the quickstart show a key: a read-only field, Copy key and the amber note.
    const key = (await within(dialog).findByRole('textbox', { name: 'Key' })) as HTMLInputElement;
    expect([key.value, key.readOnly]).toEqual([DEMO_KEY, true]);
    expect(within(dialog).getByText('This key is shown once. Copy it now.').closest('p')!.className).toBe('note warn');
    expect(within(dialog).getByRole('button', { name: 'Copy key' })).toBeTruthy();
    expect(within(dialog).getByRole('img', { name: 'Created' })).toBeTruthy();
    const sent = posts(calls);
    expect(sent).toHaveLength(1);
    expect(JSON.parse(sent[0].body!)).toEqual({ name: 'ci-runner', role: 'read' });
    expect(sent[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(within(dialog).queryByRole('button', { name: 'Create a key' })).toBeNull();
    // The role is the key's now: the cards and the fields that went with them are gone.
    expect(within(dialog).queryByRole('radiogroup', { name: 'Role' })).toBeNull();
    expect(roleMade(dialog)).toBe("This key's role is Read. Also read everything: the registry, spend, calls and the audit trail.");
    expect(within(dialog).queryByLabelText('Note (optional)')).toBeNull();
    // Nothing is left to cancel: the outline button reads Close, as the chevron does, and the filled one Done.
    expect(within(dialog).queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(within(dialog).getAllByRole('button', { name: 'Close' }).map((b) => b.classList.contains('out'))).toContain(true);
    expect([...dialog.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Done']);
    // Nothing is said in a toast while the sheet itself says "Created".
    expect(toasts().textContent).toBe('');

    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect((await within(toasts()).findByRole('status')).textContent).toContain('Created the key ci-runner.');
    // A key that may read the project is an agent's: it lists under Agents.
    await openTab(user, 'Agents');
    await waitFor(() => expect(within(table('Agents')).getByText('ci-runner')).toBeTruthy());
    // The table shows the key's first 12 characters, never the whole key.
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('has one word and one sentence for each role, least to most', () => {
    expect(ROLES.map((r) => [r.role, r.label])).toEqual([['call', 'Call'], ['read', 'Read'], ['change', 'Change'], ['admin', 'Admin']]);
    expect(ROLES.every((r) => r.text.endsWith('.'))).toBe(true);
    expect([roleLabel('change'), roleLabel('owner')]).toEqual(['Change', 'owner']);
  });

  it('holds its sheet in the address: ?new opens it, also after a reload, beside the list\'s filter', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys?show=revoked' });
    await user.click(within(document.querySelector('header.hdr') as HTMLElement).getByRole('button', { name: 'New key' }));
    expect(location.hash).toBe('#/keys?show=revoked&new');
    expect(screen.getByRole('dialog', { name: 'New key' })).toBeTruthy();
    // Escape puts the list's address back in the sheet's place, filter and all.
    await user.keyboard('{Escape}');
    expect(location.hash).toBe('#/keys?show=revoked');
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
  });

  it('opens from the address alone, on any tab of the section', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?new' });
    const dialog = await screen.findByRole('dialog', { name: 'New key' });
    expect(document.activeElement).toBe(within(dialog).getByLabelText('Key name'));
    expect(table('Agents')).toBeTruthy();
  });

  it('Back closes the open sheet, and Back after Cancel, Close or Done never reopens it', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const open = () => user.click(within(document.querySelector('header.hdr') as HTMLElement).getByRole('button', { name: 'New key' }));
    const back = async () => {
      act(() => history.back());
      await waitFor(() => expect(location.hash).toBe('#/keys'));
    };
    // Opening is a step of the history: Back is one more way to close.
    await open();
    expect(location.hash).toBe('#/keys?new');
    await back();
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    // Cancel goes back to the list the sheet was opened from: no copy of the list is left in the history.
    await open();
    await user.click(within(screen.getByRole('dialog', { name: 'New key' })).getByRole('button', { name: 'Cancel' }));
    expect(location.hash).toBe('#/keys');
    await back();
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    // And so does Done, once a key is made.
    await open();
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ci-runner');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Done' }));
    expect(location.hash).toBe('#/keys');
    await back();
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('does not open from the address for someone who is not an admin', async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...routes()], hash: '#/keys?new' });
    expect(screen.getByRole('link', { name: 'Connect an agent' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(posts(calls)).toHaveLength(0);
  });

  it('waits for a name before it can create', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    const create = within(dialog).getByRole('button', { name: 'Create a key' }) as HTMLButtonElement;
    expect(create.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('Key name'), '  ');
    expect(create.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('Key name'), 'first-key');
    expect(create.disabled).toBe(false);
    expect(posts(calls)).toHaveLength(0);
  });

  it('binds a call key to a tenant and sends the note', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'shop-web');
    const tenant = within(dialog).getByLabelText('Tenant (optional)');
    // Its own section, which says what a tenant does to the key; it does not hang under the role cards.
    const section = within(dialog).getByRole('region', { name: 'Tenant' });
    expect(section.contains(tenant)).toBe(true);
    expect(within(dialog).getByRole('region', { name: 'Role' }).contains(tenant)).toBe(false);
    expect(within(section).getAllByText('Binds the key to one tenant: it then calls for that tenant only.')).toHaveLength(1);
    expect(tenant.getAttribute('placeholder')).toBe('tenant-a');
    await user.type(tenant, 'tenant-a');
    const note = within(dialog).getByLabelText('Note (optional)');
    expect(note.getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.type(note, 'new storefront');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    const sent = posts(calls);
    expect(JSON.parse(sent[0].body!)).toEqual({ name: 'shop-web', role: 'call', tenant: 'tenant-a' });
    expect(sent[0].headers['X-Bobr-Reason']).toBe('new storefront');
    // Close says the key was created too: the write happened whichever button closes the sheet.
    await within(dialog).findByRole('textbox', { name: 'Key' });
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(await within(toasts()).findByText('Created the key shop-web.')).toBeTruthy();
    await waitFor(() => expect(within(table()).getByText('shop-web')).toBeTruthy());
  });

  it('sends no tenant for a role other than call', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'release-bot');
    await user.type(within(dialog).getByLabelText('Tenant (optional)'), 'tenant-a');
    await user.click(within(dialog).getByRole('radio', { name: 'Change' }));
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    expect(JSON.parse(posts(calls)[0].body!)).toEqual({ name: 'release-bot', role: 'change' });
  });

  it('refuses a bad name before sending, and a taken one after', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'Bad Name');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    expect(within(dialog).getByText('Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
    await user.clear(within(dialog).getByLabelText('Key name'));
    await user.type(within(dialog).getByLabelText('Key name'), 'support-bot');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    const taken = await within(dialog).findByText('A key named support-bot already exists. Choose another name.');
    // The message is the Name field's own.
    expect(within(dialog).getByLabelText('Key name').getAttribute('aria-describedby')).toBe(taken.id);
    expect(within(dialog).getByRole('button', { name: 'Create a key' }).hasAttribute('disabled')).toBe(false);
    expect(within(dialog).queryByRole('alert')).toBeNull();
  });

  it("says when the name is another key's former name", async () => {
    const former: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'key ci is a former name of key ci-2, and its calls count there; pick another name' } } }),
    };
    const { user } = await renderSettled({ routes: [former, ...routes()], hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ci');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    expect(await within(dialog).findByText('Key ci is a former name of key ci-2, and its calls count there. Choose another name.')).toBeTruthy();
  });

  it('refuses a note on two lines before sending', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ci-runner');
    const note = within(dialog).getByLabelText('Note (optional)');
    await user.type(note, 'line one');
    note.focus();
    await user.paste('\tline two');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    expect(within(dialog).getByText('Keep the note under 1000 bytes, on one line.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });

  it("shows any other refusal in the form, and Cancel sends nothing more and says nothing", async () => {
    const refused: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this key cannot create keys' } } }),
    };
    const { calls, user } = await renderSettled({ routes: [refused, ...routes()], hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ci-runner');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('this key cannot create keys');
    expect(within(dialog).getByLabelText('Key name').getAttribute('aria-invalid')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(posts(calls)).toHaveLength(1);
    expect(toasts().textContent).toBe('');
  });

  it('moves the focus to Copy key once the key is shown, and Escape there closes it and reads the table', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const opener = screen.getByRole('button', { name: 'New key' });
    await user.click(opener);
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    expect(document.activeElement).toBe(within(dialog).getByLabelText('Key name'));
    await user.type(within(dialog).getByLabelText('Key name'), 'ci-runner');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    // Create a key, which had the focus, is gone: the focus is on the next thing to press, inside the sheet.
    const copy = await within(dialog).findByRole('button', { name: 'Copy key' });
    expect(document.activeElement).toBe(copy);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(document.activeElement).toBe(opener);
    await waitFor(() => expect(within(table()).getByText('ci-runner')).toBeTruthy());
  });

  it('refuses a note over 1,000 bytes before sending', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ci-runner');
    within(dialog).getByLabelText('Note (optional)').focus();
    await user.paste('x'.repeat(1001));
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    expect(within(dialog).getByText('Keep the note under 1000 bytes, on one line.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });

  it('lists a key the server made after the dialog was closed while it was creating', async () => {
    // answer is set when the request reaches the route, which can be after the click returns; it lets the
    // demo store make the key.
    let answer: (() => void) | undefined;
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(create.reply(req, m)); }),
    };
    const { user } = await renderSettled({ routes: [held, ...store], hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'late-key');
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(toasts().textContent).toBe('');
    answer!();
    // The key exists on the server, so the table lists it: another try would only find its name taken. Nothing
    // showed it as created, so a toast says so.
    await waitFor(() => expect(within(table()).getByText('late-key')).toBeTruthy());
    expect(await within(toasts()).findByText('Created the key late-key.')).toBeTruthy();
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('names the role the key was made with, not a card pressed while the create ran', async () => {
    let answer: (() => void) | undefined;
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(create.reply(req, m)); }),
    };
    const { calls, user } = await renderSettled({ routes: [held, ...store], hash: '#/keys?new' });
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ops-admin');
    await user.click(within(dialog).getByRole('radio', { name: 'Admin' }));
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(answer).toBeDefined());
    // The request is on its way with the role it was sent with: a press on another card changes nothing.
    await user.click(within(dialog).getByRole('radio', { name: 'Call' }));
    await act(async () => answer!());
    expect(JSON.parse(posts(calls)[0].body!)).toEqual({ name: 'ops-admin', role: 'admin' });
    await waitFor(() => expect(roleMade(dialog)).toBe("This key's role is Admin. Everything, including vendors, keys, secrets, project settings and members."));
    expect(within(dialog).queryByText(/This key's role is Call/)).toBeNull();
  });

  it('names the role the server answered for the key, whatever the form holds', async () => {
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    // A server that made the key with another role than the one asked for: the line says what the key is.
    const asRead: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: async (req, m) => {
        const made = await create.reply(req, m);
        const body = made.body as { key: string; api_key: Record<string, unknown> };
        return { ...made, body: { ...body, api_key: { ...body.api_key, role: 'read' } } };
      },
    };
    const { user } = await renderSettled({ routes: [asRead, ...store], hash: '#/keys?new' });
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Key name'), 'ops-admin');
    await user.click(within(dialog).getByRole('radio', { name: 'Admin' }));
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(roleMade(dialog)).toBe("This key's role is Read. Also read everything: the registry, spend, calls and the audit trail."));
  });

  it('turns the name, the tenant and the role cards off while the create runs, and on again after a refusal', async () => {
    let answer: (() => void) | undefined;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: () => new Promise((r) => { answer = () => r({ status: 403, body: { error: { code: 'forbidden', message: 'this key cannot create keys' } } }); }),
    };
    const { user } = await renderSettled({ routes: [held, ...routes()], hash: '#/keys?new' });
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    const name = within(dialog).getByLabelText('Key name') as HTMLInputElement;
    const tenant = within(dialog).getByLabelText('Tenant (optional)') as HTMLInputElement;
    const cards = () => within(dialog).getAllByRole('radio').map((r) => (r as HTMLInputElement).disabled);
    await user.type(name, 'ci-runner');
    expect([name.readOnly, tenant.readOnly, cards()]).toEqual([false, false, [false, false, false, false]]);
    await user.click(within(dialog).getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await waitFor(() => expect(cards()).toEqual([true, true, true, true]));
    expect([name.readOnly, tenant.readOnly]).toEqual([true, true]);
    // The picked card stays the picked one, and each card keeps its sentence.
    expect((within(dialog).getByRole('radio', { name: 'Call' }) as HTMLInputElement).checked).toBe(true);
    expect(within(dialog).getByText('Make AI calls only. For an app that calls models through bobr.')).toBeTruthy();
    await user.type(name, '-2');
    await user.type(tenant, 'tenant-a');
    expect([name.value, tenant.value]).toEqual(['ci-runner', '']);
    await act(async () => answer!());
    expect((await within(dialog).findByRole('alert')).textContent).toBe('this key cannot create keys');
    expect([name.readOnly, tenant.readOnly, cards()]).toEqual([false, false, [false, false, false, false]]);
  });

  it('Escape closes the dialog and leaves the table', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    expect(screen.getByRole('dialog', { name: 'New key' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(table()).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });
});

describe('connect an agent', () => {
  it('is a link of the API keys tab to the flow of its own, beside New key', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    // One row of tabs, the section's: the header holds the two actions.
    expect(screen.getAllByRole('navigation').filter((n) => n.getAttribute('aria-label') === 'Agents')).toHaveLength(1);
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/agents?connect=');
    expect(within(header).getByRole('button', { name: 'New key' })).toBeTruthy();
    await user.click(within(header).getByRole('link', { name: 'Connect an agent' }));
    // The flow is a page: the grid of clients, with no table under it and no panel over one.
    expect(await screen.findByRole('heading', { level: 1, name: 'Connect an agent' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Start from a client' })).toBeTruthy();
    expect(screen.queryByRole('complementary', { name: 'Connect an agent' })).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('opens from the filled button of #/agents, which is the list of agents', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(table('Agents')).toBeTruthy();
    expect(window.location.hash).toBe('#/agents');
    const header = document.querySelector('header.hdr') as HTMLElement;
    const link = within(header).getByRole('link', { name: 'Connect an agent' });
    expect(link.classList.contains('pri')).toBe(true);
    await user.click(link);
    expect(window.location.hash).toBe('#/agents?connect=');
    expect(await screen.findByRole('group', { name: 'Start from a client' })).toBeTruthy();
  });

  it('lists an agent key the server made after the panel was closed while it was creating', async () => {
    // answer is set when the request reaches the route, which can be after the click returns; it lets the
    // demo store make the key.
    let answer: (() => void) | undefined;
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(create.reply(req, m)); }),
    };
    const { user } = await renderSettled({ routes: [held, ...store], hash: '#/agents?connect=cursor' });
    // The panel is a client's sheet now, over the grid of clients.
    const sheet = await screen.findByRole('dialog', { name: 'Connect Cursor' });
    const name = await within(sheet).findByLabelText('Key name');
    await user.clear(name);
    await user.type(name, 'late-agent');
    await user.click(within(sheet).getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await user.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Connect Cursor' })).toBeNull());
    // Closing lands on Agents, which has read its keys before the server made this one.
    await waitFor(() => expect(within(table('Agents')).getAllByRole('row').length).toBeGreaterThan(1));
    expect(within(table('Agents')).queryByText('late-agent')).toBeNull();
    answer!();
    // A change key made for a client is an agent's: Agents lists it at once, with no reload by hand.
    await waitFor(() => expect(within(table('Agents')).getByText('late-agent')).toBeTruthy());
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('shows no New key to someone who is not an admin', async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/keys' });
    expect(screen.queryByRole('button', { name: 'New key' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Connect an agent' })).toBeTruthy();
  });
});
