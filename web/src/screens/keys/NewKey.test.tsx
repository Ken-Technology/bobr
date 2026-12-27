// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { agentFixtures } from '../agents/fixtures';
import { DEMO_KEY } from './fixtures';

// agentFixtures is the key store and the skills the connect panel reads.
const routes = () => [...agentFixtures(), ...analyticsFixtures()];

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/keys');
// A tab's table is named as the tab. New key opens over API keys here.
const table = (tab = 'API keys') => screen.getByRole('table', { name: tab });
// openTab opens another tab of the section from its header; a tab's count follows its name.
const openTab = (user: { click(e: Element): Promise<void> }, name: string) =>
  user.click(within(screen.getByRole('navigation', { name: 'Agents' })).getByRole('link', { name: new RegExp(`^${name}`) }));

describe('new key', () => {
  it('makes a key of the chosen role, with no note, and shows it once', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    // A sheet of two sections, with one filled button.
    expect(dialog.classList.contains('sht')).toBe(true);
    expect(within(dialog).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Key', 'Role']);
    expect([...dialog.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Create key']);
    // Four roles, least to most, each with its line; call is the default.
    const roles = within(dialog).getByRole('group', { name: 'Role' });
    expect(within(roles).getAllByRole('radio').map((r) => [(r as HTMLInputElement).value, (r as HTMLInputElement).checked])).toEqual([
      ['call', true], ['read', false], ['change', false], ['admin', false],
    ]);
    expect(within(roles).getByRole('radio', { name: /^change/ }).getAttribute('aria-describedby')).toBeTruthy();
    expect(within(roles).getByText('Most agents')).toBeTruthy();
    expect(within(roles).getByText('Make AI calls only. For an app that calls models through bobr.')).toBeTruthy();
    expect(within(roles).getByText('Everything, including vendors, keys, secrets, project settings and members.')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('Name'), 'ci-runner');
    await user.click(within(dialog).getByRole('radio', { name: /^read/i }));
    expect(within(dialog).queryByLabelText('Tenant (optional)')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    const sent = posts(calls);
    expect(sent).toHaveLength(1);
    expect(JSON.parse(sent[0].body!)).toEqual({ name: 'ci-runner', role: 'read' });
    expect(sent[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(await within(dialog).findByText('bobr shows a key once. Copy it now.')).toBeTruthy();
    expect(within(dialog).getByText(DEMO_KEY)).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: 'Copy the new key' })).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: 'Create key' })).toBeNull();
    // Nothing is left to cancel: the outline button reads Close, as the chevron does, and the filled one Done.
    expect(within(dialog).queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(within(dialog).getAllByRole('button', { name: 'Close' }).map((b) => b.classList.contains('out'))).toContain(true);
    expect([...dialog.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Done']);

    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    // A key that may read the project is an agent's: it lists under Agents.
    await openTab(user, 'Agents');
    await waitFor(() => expect(within(table('Agents')).getByText('ci-runner')).toBeTruthy());
    // The table shows the key's first 12 characters, never the whole key.
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('waits for a name before it can create', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    const create = within(dialog).getByRole('button', { name: 'Create key' }) as HTMLButtonElement;
    expect(create.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('Name'), '  ');
    expect(create.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('Name'), 'first-key');
    expect(create.disabled).toBe(false);
    expect(posts(calls)).toHaveLength(0);
  });

  it('binds a call key to a tenant and sends the note', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'shop-web');
    const tenant = within(dialog).getByLabelText('Tenant (optional)');
    expect(tenant.getAttribute('placeholder')).toBe('tenant-a');
    await user.type(tenant, 'tenant-a');
    const note = within(dialog).getByLabelText('Note (optional)');
    expect(note.getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.type(note, 'new storefront');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    const sent = posts(calls);
    expect(JSON.parse(sent[0].body!)).toEqual({ name: 'shop-web', role: 'call', tenant: 'tenant-a' });
    expect(sent[0].headers['X-Bobr-Reason']).toBe('new storefront');
    await user.click(await within(dialog).findByRole('button', { name: 'Done' }));
    await waitFor(() => expect(within(table()).getByText('shop-web')).toBeTruthy());
  });

  it('sends no tenant for a role other than call', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'release-bot');
    await user.type(within(dialog).getByLabelText('Tenant (optional)'), 'tenant-a');
    await user.click(within(dialog).getByRole('radio', { name: /^change/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    expect(JSON.parse(posts(calls)[0].body!)).toEqual({ name: 'release-bot', role: 'change' });
  });

  it('refuses a bad name before sending, and a taken one after', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'Bad Name');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    expect(within(dialog).getByText('Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
    await user.clear(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'support-bot');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    const taken = await within(dialog).findByText('A key named support-bot already exists. Choose another name.');
    // The message is the Name field's own.
    expect(within(dialog).getByLabelText('Name').getAttribute('aria-describedby')).toBe(taken.id);
    expect(within(dialog).getByRole('button', { name: 'Create key' }).hasAttribute('disabled')).toBe(false);
  });

  it("says when the name is another key's former name", async () => {
    const former: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'key ci is a former name of key ci-2, and its calls count there; pick another name' } } }),
    };
    const { user } = await renderSettled({ routes: [former, ...routes()], hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'ci');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    expect(await within(dialog).findByText('Key ci is a former name of key ci-2, and its calls count there. Choose another name.')).toBeTruthy();
  });

  it('refuses a note on two lines before sending', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'ci-runner');
    const note = within(dialog).getByLabelText('Note (optional)');
    await user.type(note, 'line one');
    note.focus();
    await user.paste('\tline two');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    expect(within(dialog).getByText('Keep the note under 1000 bytes, on one line.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });

  it("shows any other refusal above the buttons, and Cancel sends nothing more", async () => {
    const refused: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this key cannot create keys' } } }),
    };
    const { calls, user } = await renderSettled({ routes: [refused, ...routes()], hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'ci-runner');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('this key cannot create keys');
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(posts(calls)).toHaveLength(1);
  });

  it('moves the focus to Done once the key is shown, and Escape there closes it and reads the table', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const opener = screen.getByRole('button', { name: 'New key' });
    await user.click(opener);
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    expect(document.activeElement).toBe(within(dialog).getByLabelText('Name'));
    await user.type(within(dialog).getByLabelText('Name'), 'ci-runner');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    const done = await within(dialog).findByRole('button', { name: 'Done' });
    expect(document.activeElement).toBe(done);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    expect(document.activeElement).toBe(opener);
    await waitFor(() => expect(within(table()).getByText('ci-runner')).toBeTruthy());
  });

  it('refuses a note over 1,000 bytes before sending', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const dialog = screen.getByRole('dialog', { name: 'New key' });
    await user.type(within(dialog).getByLabelText('Name'), 'ci-runner');
    within(dialog).getByLabelText('Note (optional)').focus();
    await user.paste('x'.repeat(1001));
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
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
    await user.type(within(dialog).getByLabelText('Name'), 'late-key');
    await user.click(within(dialog).getByRole('button', { name: 'Create key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'New key' })).toBeNull();
    answer!();
    // The key exists on the server, so the table lists it: another try would only find its name taken.
    await waitFor(() => expect(within(table()).getByText('late-key')).toBeTruthy());
    expect(document.body.textContent).not.toContain(DEMO_KEY);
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
  it('opens over the table from its button, and Escape goes back to #/keys', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    // One row of tabs, the section's: the header holds the two actions.
    expect(screen.getAllByRole('navigation').filter((n) => n.getAttribute('aria-label') === 'Agents')).toHaveLength(1);
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/keys/connect');
    expect(within(header).getByRole('button', { name: 'New key' })).toBeTruthy();
    await user.click(within(header).getByRole('link', { name: 'Connect an agent' }));
    const panel = await screen.findByRole('complementary', { name: 'Connect an agent' });
    expect(await within(panel).findByText(`${location.origin}/mcp`)).toBeTruthy();
    expect(within(panel).getByText('Skills')).toBeTruthy();
    expect(within(panel).getByText('Create an agent key')).toBeTruthy();
    expect(table()).toBeTruthy();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(window.location.hash).toBe('#/keys'));
    expect(screen.queryByRole('complementary', { name: 'Connect an agent' })).toBeNull();
    expect(table()).toBeTruthy();
  });

  it('closes from its close button', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys/connect' });
    const panel = await screen.findByRole('complementary', { name: 'Connect an agent' });
    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(window.location.hash).toBe('#/keys'));
    expect(screen.queryByRole('complementary', { name: 'Connect an agent' })).toBeNull();
  });

  it('lists an agent key the server made after the panel was closed while it was creating', async () => {
    let answer: (() => void) | undefined;
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(create.reply(req, m)); }),
    };
    const { user } = await renderSettled({ routes: [held, ...store], hash: '#/keys/connect' });
    const panel = await screen.findByRole('complementary', { name: 'Connect an agent' });
    await user.type(within(panel).getByLabelText('Name'), 'late-agent');
    await user.type(within(panel).getByLabelText('Note (optional)'), 'for the release agent');
    await user.click(within(panel).getByRole('button', { name: 'Create key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Connect an agent' })).toBeNull());
    answer!();
    // A change key is an agent's: Agents lists it once the server has made it.
    await openTab(user, 'Agents');
    await waitFor(() => expect(within(table('Agents')).getByText('late-agent')).toBeTruthy());
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('opens from the filled button of #/agents, which is the list of agents now and no move to the panel', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    expect(table('Agents')).toBeTruthy();
    expect(window.location.hash).toBe('#/agents');
    expect(screen.queryByRole('complementary', { name: 'Connect an agent' })).toBeNull();
    const header = document.querySelector('header.hdr') as HTMLElement;
    await user.click(within(header).getByRole('link', { name: 'Connect an agent' }));
    expect(await screen.findByRole('complementary', { name: 'Connect an agent' })).toBeTruthy();
    expect(window.location.hash).toBe('#/keys/connect');
  });

  it('shows no New key to someone who is not an admin', async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/keys' });
    expect(screen.queryByRole('button', { name: 'New key' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Connect an agent' })).toBeTruthy();
  });

  it('still tells someone who is not an admin to ask one for a key, with no New key under it', async () => {
    const { calls } = await renderSettled({ routes: [me('change'), ...routes()], hash: '#/keys/connect' });
    const panel = await screen.findByRole('complementary', { name: 'Connect an agent' });
    expect(await within(panel).findByText(`${location.origin}/mcp`)).toBeTruthy();
    expect(within(panel).getByText(/Ask an admin for a/).textContent).toBe('Ask an admin for a change key for your agent.');
    expect(within(panel).queryByText('Create an agent key')).toBeNull();
    expect(screen.queryByRole('button', { name: 'New key' })).toBeNull();
    // The callers' table under it reads spend only: the keys stay an admin's.
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/keys')).toBe(false);
  });
});
