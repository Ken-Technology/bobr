// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { components } from '../../api/schema';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { agentFixtures } from '../agents/fixtures';
import { DEMO_KEY, keyFixtures } from './fixtures';
import { authors, stamp, stampFull } from './KeysTable';

type APIKey = components['schemas']['APIKey'];
type Change = components['schemas']['Change'];

const me = (role: string, kind = 'user', name = 'bo@example.com'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name, kind, role } }),
});

const reads = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path);
const deletes = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'DELETE');
const table = () => screen.getByRole('table', { name: 'Keys and agents' });
const shown = () => screen.findByRole('table', { name: 'Keys and agents' });
// names are the table's rows by name, top to bottom; a row's first cell is its header.
const names = () => within(table()).queryAllByRole('rowheader').map((h) => h.querySelector('.mono')?.textContent);
// row is the table row whose name is name.
const row = (name: string) => within(table()).getAllByRole('rowheader').find((h) => h.querySelector('.mono')?.textContent === name)!.closest('tr')!;
// filter shows the rows of one filter: All, API keys, Agents, People or Revoked.
const filter = (user: { click(e: Element): Promise<void> }, name: string) =>
  user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name }));

// noCalls answers the spend reads: nobody made calls.
const noCalls: FixtureRoute = { method: 'GET', path: '/admin/v1/spend', reply: () => ({ body: { rows: [], total: { calls: 0, cost_usd: 0 } } }) };

// A whole key: "bobr_" and 40 base62 characters. Prefixes are 12 characters, then an ellipsis.
const WHOLE_KEY = /bobr_[A-Za-z0-9]{40}/;

describe('keys', () => {
  it('opens under Spend > Keys and agents, with Connect an agent and New key in the header', async () => {
    renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    const side = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(side).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { level: 1, name: 'Spend' })).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Keys and agents' }).getAttribute('aria-current')).toBe('page');
    expect(within(header).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/keys/connect');
    expect(within(header).getByRole('button', { name: 'New key' })).toBeTruthy();
    // No sub-tabs: the table is the whole page.
    expect(screen.queryByRole('navigation', { name: 'Keys and agents' })).toBeNull();
  });

  for (const role of ['read', 'change']) {
    it(`shows a ${role} role the callers without reading keys, says only an admin sees kinds, and still offers Connect an agent`, async () => {
      const { calls } = renderWithApp({ routes: [me(role), ...keyFixtures()], hash: '#/keys' });
      expect(await screen.findByText('Only an admin sees which callers are keys.')).toBeTruthy();
      expect(screen.getByRole('table', { name: 'Keys and agents' })).toBeTruthy();
      const header = document.querySelector('header.hdr') as HTMLElement;
      expect(within(header).getByRole('link', { name: 'Keys and agents' }).getAttribute('aria-current')).toBe('page');
      expect(within(header).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/keys/connect');
      expect(within(header).queryByRole('button', { name: 'New key' })).toBeNull();
      expect(reads(calls, '/admin/v1/keys')).toHaveLength(0);
      expect(reads(calls, '/admin/v1/changes')).toHaveLength(0);
    });
  }

  it('is a tab of Spend', async () => {
    const { user } = renderWithApp({ routes: keyFixtures(), hash: '#/spend' });
    const tabs = await screen.findByRole('navigation', { name: 'Spend' });
    await user.click(within(tabs).getByRole('link', { name: 'Keys and agents' }));
    expect(window.location.hash).toBe('#/keys');
    expect(await shown()).toBeTruthy();
  });

  it('lists live keys, and revoked keys under Revoked, with who made and revoked each, never a whole key', async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await shown();
    expect([...names()].sort()).toEqual(['admin', 'checkout-web', 'ci-deploy', 'dashboard-reader', 'support-bot']);
    expect(await within(row('ci-deploy')).findByText('by ana@example.com', { selector: '.ky-by' })).toBeTruthy();

    const ci = row('ci-deploy');
    // The key's first 12 characters are on the name's hover.
    expect(within(ci).getByText('ci-deploy').getAttribute('title')).toBe('ci-deploy, bobr_Zp81mKr…');
    expect(within(ci).getByText('change')).toBeTruthy();
    expect(within(ci).getByText('Agent')).toBeTruthy();
    expect(within(ci).getByRole('button', { name: 'Revoke key ci-deploy' })).toBeTruthy();
    expect(within(row('admin')).getByText('by bootstrap', { selector: '.ky-by' })).toBeTruthy();
    // What a key is bound to: its tenant and its grants, beside its role.
    expect(within(row('checkout-web')).getByText('tenant tenant-a')).toBeTruthy();
    expect(within(row('checkout-web')).getByText('API key')).toBeTruthy();
    const bot = row('support-bot');
    expect(within(bot).getByText('tenant_keys')).toBeTruthy();
    expect(within(bot).getByText('budget-limits:support')).toBeTruthy();
    expect(screen.getByText('2 revoked keys are under Revoked.')).toBeTruthy();

    // A key from another year shows the year; the hover has the full date and time.
    expect(within(ci).getByText('by ana@example.com', { selector: '.ky-by' }).closest('.ky-when')!.getAttribute('title')).toMatch(/, \d{4}, \d{2}:\d{2} by ana@example\.com$/);

    await filter(user, 'Revoked');
    expect(names()).toEqual(expect.arrayContaining(['triage-agent', 'old-ingest']));
    expect(names()).toHaveLength(2);
    // A revoked key says when and by whom, and has no Revoke.
    const triage = row('triage-agent');
    expect(within(triage).getByText(/^Revoked .+ by bo@example\.com$/, { selector: '.ky-when' })).toBeTruthy();
    expect(within(triage).queryByRole('button')).toBeNull();
    const old = row('old-ingest');
    // The date over who made the key.
    const made = within(old).getByText('by admin', { selector: '.ky-by' }).closest('.ky-when')!;
    expect(made.textContent).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4} by admin$/);
    expect(made.getAttribute('title')).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{2}:\d{2} by admin$/);

    expect(document.body.textContent).not.toMatch(WHOLE_KEY);
    expect(reads(calls, '/admin/v1/changes')[0].query.get('kind')).toBe('key');
  });

  it('revokes a key after a confirm that names it, and the table moves it under Revoked', async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key ci-deploy' }));
    const panel = screen.getByRole('complementary', { name: 'Revoke key ci-deploy' });
    expect(panel.textContent).toContain('Revoking ci-deploy (bobr_Zp81mKr…, role change) stops it at once');
    expect(within(panel).queryByText(/signs you out/)).toBeNull();

    // The note is optional: an empty one is sent as no header.
    expect(within(panel).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.click(within(panel).getByRole('button', { name: 'Revoke key' }));
    expect(await screen.findByText('3 revoked keys are under Revoked.')).toBeTruthy();
    expect(screen.queryByRole('complementary', { name: 'Revoke key ci-deploy' })).toBeNull();
    const sent = deletes(calls);
    expect(sent).toHaveLength(1);
    expect(sent[0].path).toBe('/admin/v1/keys/key-3');
    expect(sent[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect(names()).not.toContain('ci-deploy');
    await filter(user, 'Revoked');
    expect(names()).toContain('ci-deploy');
    expect(await within(row('ci-deploy')).findByText(/^Revoked just now by ana@example\.com$/, { selector: '.ky-when' })).toBeTruthy();
  });

  it('Cancel and Escape close the confirm and send nothing', async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key ci-deploy' }));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('complementary', { name: 'Revoke key ci-deploy' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Revoke key dashboard-reader' }));
    expect(screen.getByRole('complementary', { name: 'Revoke key dashboard-reader' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary', { name: 'Revoke key dashboard-reader' })).toBeNull();
    expect(deletes(calls)).toHaveLength(0);
    expect(names()).toContain('ci-deploy');
  });

  it("sends a note that is given, shows the server's refusal and keeps the confirm open", async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key admin' }));
    const panel = screen.getByRole('complementary', { name: 'Revoke key admin' });
    await user.type(within(panel).getByLabelText('Note (optional)'), 'try the last admin key');
    await user.click(within(panel).getByRole('button', { name: 'Revoke key' }));
    expect(await within(panel).findByText("this is the project's last admin key")).toBeTruthy();
    expect(deletes(calls)[0].headers['X-Bobr-Reason']).toBe('try the last admin key');
    expect(within(panel).getByRole('button', { name: 'Revoke key' }).hasAttribute('disabled')).toBe(false);
    expect(names()).toContain('admin');
  });

  it('marks the key you are signed in with, and warns before revoking it', async () => {
    const { user } = renderWithApp({ routes: [me('admin', 'key', 'admin'), ...keyFixtures()], hash: '#/keys' });
    await shown();
    expect(within(row('admin')).getByText('you')).toBeTruthy();
    expect(within(row('ci-deploy')).queryByText('you')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Revoke key admin' }));
    expect(screen.getByText('You are signed in with this key. Revoking it signs you out.')).toBeTruthy();
  });

  it('lists a key made on Connect an agent', async () => {
    const { user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'release-bot');
    await user.type(screen.getByLabelText('Note (optional)'), 'for the release agent');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(await screen.findByText(DEMO_KEY)).toBeTruthy();
    // The table under the panel reads the keys again at once.
    await waitFor(() => expect(names()).toContain('release-bot'));
    // No link leaves the shown-once key: the hint to the table is back with the form after Done.
    expect(screen.queryByText(/when its agent is done\.$/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await user.click(within(screen.getByText(/when its agent is done\.$/)).getByRole('link', { name: 'Keys and agents' }));
    expect(window.location.hash).toBe('#/keys');
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Connect an agent' })).toBeNull());
    expect(names()).toContain('release-bot');
    expect(within(row('release-bot')).getByText('release-bot').getAttribute('title')).toBe('release-bot, bobr_DEMOdem…');
    // Leaving Connect an agent dropped the key: Keys shows its first 12 characters only.
    expect(document.body.innerHTML).not.toContain(DEMO_KEY);
  });

  it('says it is loading until the keys come', async () => {
    // answer is set when the request reaches the route, which can be after the screen first says loading.
    let answer: ((r: { body: APIKey[] }) => void) | undefined;
    const slow: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => new Promise((r) => { answer = r; }) };
    renderWithApp({ routes: [slow, noCalls, ...keyFixtures()], hash: '#/keys' });
    expect(await screen.findByText('Loading the keys...')).toBeTruthy();
    await waitFor(() => expect(answer).toBeDefined());
    expect(screen.getByText('Loading the keys...')).toBeTruthy(); // still loading while the request is held
    answer!({ body: [] });
    expect(await screen.findByText('No live keys, and nobody made calls this month.')).toBeTruthy();
    expect(screen.queryByText('Loading the keys...')).toBeNull();
  });

  it('shows an error when the keys do not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the keys did not load' } } } : { body: [] }),
    };
    const { user } = renderWithApp({ routes: [flaky, noCalls, ...keyFixtures()], hash: '#/keys' });
    expect(await screen.findByText('the keys did not load')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No live keys, and nobody made calls this month.')).toBeTruthy();
    expect(screen.queryByText(/under Revoked/)).toBeNull();
  });

  it('still lists the keys when the change log does not load, without who made them', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no changes' } } }),
    };
    renderWithApp({ routes: [broken, ...keyFixtures()], hash: '#/keys' });
    await shown();
    expect(names()).toHaveLength(5);
    expect(table().textContent).not.toMatch(/ by /);
  });
});

describe('key helpers', () => {
  const change = (name: string, before: object | null, after: object | null, actor: string): Change => ({
    id: 1, project: 'demo', kind: 'key', name, version: 1, before: before as Change['before'], after: after as Change['after'],
    reason: 'r', actor, actor_kind: 'user', created_at: '2026-11-01T00:00:00Z',
  });

  it('authors reads who created and who revoked each key, and skips other kinds', () => {
    const got = authors([
      change('a', { name: 'a' }, null, 'bo@example.com'),
      change('a', null, { name: 'a' }, 'ana@example.com'),
      change('b', null, { name: 'b' }, 'admin'),
      { ...change('c', null, {}, 'x'), kind: 'operation' },
    ]);
    expect(got.get('a')).toEqual({ created: 'ana@example.com', revoked: 'bo@example.com' });
    expect(got.get('b')).toEqual({ created: 'admin' });
    expect(got.has('c')).toBe(false);
  });

  it('stamp shows the year only for a date from another year, and stampFull always has it, with the time', () => {
    const now = new Date(2026, 11, 2, 12, 0);
    const at = (y: number, mo: number, d: number, h = 9, mi = 30) => new Date(y, mo, d, h, mi).toISOString();
    expect(stamp(at(2026, 11, 2, 9, 0), now)).toBe('3 h ago');
    expect(stamp(at(2026, 10, 26), now)).toBe('Nov 26');
    expect(stamp(at(2025, 10, 26), now)).toBe('Nov 26, 2025');
    // Within a day it is "ago", even across a new year.
    expect(stamp(at(2026, 11, 31, 23, 0), new Date(2027, 0, 1, 1, 0))).toBe('2 h ago');
    expect(stamp(at(2026, 11, 30), new Date(2027, 0, 1, 1, 0))).toBe('Dec 30, 2026');
    expect(stampFull(at(2026, 10, 26, 14, 3))).toBe('Nov 26, 2026, 14:03');
  });
});
