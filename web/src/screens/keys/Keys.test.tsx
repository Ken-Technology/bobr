// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { components } from '../../api/schema';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { agentFixtures } from '../agents/fixtures';
import { authors, boundText, split, stamp, stampFull } from './Keys';
import { DEMO_KEY, keyFixtures } from './fixtures';

type APIKey = components['schemas']['APIKey'];
type Change = components['schemas']['Change'];

const me = (role: string, kind = 'user', name = 'bo@example.com'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name, kind, role } }),
});

const reads = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path);
const deletes = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'DELETE');
const card = (title: string) => screen.getByRole('heading', { level: 2, name: title }).closest('.card') as HTMLElement;
// row is the list row whose name is name, in the card titled title.
const row = (title: string, name: string) =>
  within(card(title)).getAllByText(name, { selector: '.ky-name .mono' })[0].closest('.ky-row') as HTMLElement;
const names = (title: string) => [...card(title).querySelectorAll('.ky-row:not(.th) .ky-name .mono')].map((e) => e.textContent);

// A whole key: "bobr_" and 40 base62 characters. Prefixes are 12 characters, then an ellipsis.
const WHOLE_KEY = /bobr_[A-Za-z0-9]{40}/;

describe('keys', () => {
  it('opens under Spend > Keys and agents > API keys', async () => {
    renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    const side = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(side).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { level: 1, name: 'Spend' })).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Keys and agents' }).getAttribute('aria-current')).toBe('page');
    const parts = screen.getByRole('navigation', { name: 'Keys and agents' });
    expect(within(parts).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')])).toEqual([
      ['API keys', '#/keys', 'page'],
      ['Connect an agent', '#/keys/connect', null],
    ]);
  });

  for (const role of ['read', 'change']) {
    it(`tells a ${role} role only an admin sees keys, reads none, and still offers Connect an agent`, async () => {
      const { calls } = renderWithApp({ routes: [me(role), ...keyFixtures()], hash: '#/keys' });
      expect(await screen.findByText("Only an admin can see the project's API keys.")).toBeTruthy();
      const header = document.querySelector('header.hdr') as HTMLElement;
      expect(within(header).getByRole('link', { name: 'Keys and agents' }).getAttribute('aria-current')).toBe('page');
      const parts = screen.getByRole('navigation', { name: 'Keys and agents' });
      expect(within(parts).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/keys/connect');
      expect(reads(calls, '/admin/v1/keys')).toHaveLength(0);
      expect(reads(calls, '/admin/v1/changes')).toHaveLength(0);
    });
  }

  it('is a tab of Spend', async () => {
    const { user } = renderWithApp({ routes: keyFixtures(), hash: '#/spend' });
    const tabs = await screen.findByRole('navigation', { name: 'Spend' });
    await user.click(within(tabs).getByRole('link', { name: 'Keys and agents' }));
    expect(window.location.hash).toBe('#/keys');
    expect(await screen.findByRole('heading', { level: 2, name: 'Live keys' })).toBeTruthy();
  });

  it('lists live keys newest first and revoked keys apart, with who made and revoked each, never a whole key', async () => {
    const { calls } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await screen.findByRole('heading', { level: 2, name: 'Live keys' });
    expect(names('Live keys')).toEqual(['support-bot', 'checkout-web', 'dashboard-reader', 'ci-deploy', 'admin']);
    expect(await within(row('Live keys', 'ci-deploy')).findByText(/by ana@example\.com$/, { selector: '.ky-ell' })).toBeTruthy();
    expect(names('Revoked keys')).toEqual(['triage-agent', 'old-ingest']);

    const ci = row('Live keys', 'ci-deploy');
    expect(within(ci).getByText('bobr_Zp81mKr…')).toBeTruthy();
    expect(within(ci).getByText('change')).toBeTruthy();
    expect(within(ci).getByRole('button', { name: 'Revoke key ci-deploy' })).toBeTruthy();
    expect(within(row('Live keys', 'admin')).getByText(/by bootstrap$/, { selector: '.ky-ell' })).toBeTruthy();
    // What a key is bound to: its tenant and its grants.
    expect(within(row('Live keys', 'checkout-web')).getByText('tenant tenant-a')).toBeTruthy();
    const bot = row('Live keys', 'support-bot');
    expect(within(bot).getByText('tenant_keys')).toBeTruthy();
    expect(within(bot).getByText('budget-limits:support')).toBeTruthy();

    // A revoked key says when and by whom, and has no Revoke.
    const triage = row('Revoked keys', 'triage-agent');
    expect(within(triage).getByText(/by bo@example\.com$/, { selector: '.ky-ell' })).toBeTruthy();
    expect(within(triage).queryByRole('button')).toBeNull();

    // A key from another year shows the year; the hover has the full date and time.
    const old = row('Revoked keys', 'old-ingest');
    const made = within(old).getByText(/, \d{4} by admin$/, { selector: '.ky-ell' });
    expect(made.getAttribute('title')).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{2}:\d{2} by admin$/);
    expect(within(ci).getByText(/by ana@example\.com$/, { selector: '.ky-ell' }).getAttribute('title')).toMatch(/, \d{4}, \d{2}:\d{2} by ana@example\.com$/);

    // The phone's line under the name holds what the columns show.
    expect(ci.querySelector('.ky-sub')!.textContent).toMatch(/^change · bobr_Zp81mKr… · created .+ by ana@example\.com$/);
    expect(document.body.textContent).not.toMatch(WHOLE_KEY);
    expect(reads(calls, '/admin/v1/changes')[0].query.get('kind')).toBe('key');
  });

  it('revokes a key after a confirm that names it, and the list moves it to Revoked keys', async () => {
    const { calls, user } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key ci-deploy' }));
    const panel = screen.getByRole('complementary', { name: 'Revoke key ci-deploy' });
    expect(panel.textContent).toContain('Revoking ci-deploy (bobr_Zp81mKr…, role change) stops it at once');
    expect(within(panel).queryByText(/signs you out/)).toBeNull();

    // No reason, no request.
    await user.click(within(panel).getByRole('button', { name: 'Revoke key' }));
    expect(within(panel).getByText('Say why you revoke this key.')).toBeTruthy();
    expect(deletes(calls)).toHaveLength(0);

    await user.type(within(panel).getByLabelText('Reason'), 'the deploy job moved');
    await user.click(within(panel).getByRole('button', { name: 'Revoke key' }));
    expect(await screen.findByRole('heading', { level: 2, name: 'Revoked keys' })).toBeTruthy();
    await within(card('Revoked keys')).findByText('ci-deploy');
    expect(screen.queryByRole('complementary', { name: 'Revoke key ci-deploy' })).toBeNull();
    const sent = deletes(calls);
    expect(sent).toHaveLength(1);
    expect(sent[0].path).toBe('/admin/v1/keys/key-3');
    expect(sent[0].headers['X-Bobr-Reason']).toBe('the deploy job moved');
    expect(names('Live keys')).not.toContain('ci-deploy');
    expect(names('Revoked keys')[0]).toBe('ci-deploy');
    expect(await within(row('Revoked keys', 'ci-deploy')).findByText(/just now by ana@example\.com$/, { selector: '.ky-ell' })).toBeTruthy();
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
    expect(names('Live keys')).toContain('ci-deploy');
  });

  it("shows the server's refusal and keeps the confirm open", async () => {
    const { user } = renderWithApp({ routes: keyFixtures(), hash: '#/keys' });
    await user.click(await screen.findByRole('button', { name: 'Revoke key admin' }));
    const panel = screen.getByRole('complementary', { name: 'Revoke key admin' });
    await user.type(within(panel).getByLabelText('Reason'), 'try the last admin key');
    await user.click(within(panel).getByRole('button', { name: 'Revoke key' }));
    expect(await within(panel).findByText("this is the project's last admin key")).toBeTruthy();
    expect(within(panel).getByRole('button', { name: 'Revoke key' }).hasAttribute('disabled')).toBe(false);
    expect(names('Live keys')).toContain('admin');
  });

  it('marks the key you are signed in with, and warns before revoking it', async () => {
    const { user } = renderWithApp({ routes: [me('admin', 'key', 'admin'), ...keyFixtures()], hash: '#/keys' });
    await screen.findByRole('heading', { level: 2, name: 'Live keys' });
    expect(within(row('Live keys', 'admin')).getByText('you')).toBeTruthy();
    expect(within(row('Live keys', 'ci-deploy')).queryByText('you')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Revoke key admin' }));
    expect(screen.getByText('You are signed in with this key. Revoking it signs you out.')).toBeTruthy();
  });

  it('lists a key made on Connect an agent', async () => {
    const { user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'release-bot');
    await user.type(screen.getByLabelText('Reason'), 'for the release agent');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(await screen.findByText(DEMO_KEY)).toBeTruthy();
    // No link leaves the shown-once key: the hint to Keys is back with the form after Done.
    expect(screen.queryByText(/when its agent is done\.$/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    await user.click(within(screen.getByText(/when its agent is done\.$/)).getByRole('link', { name: 'API keys' }));
    await screen.findByRole('heading', { level: 2, name: 'Live keys' });
    expect(names('Live keys')[0]).toBe('release-bot');
    expect(within(row('Live keys', 'release-bot')).getByText('bobr_DEMOdem…')).toBeTruthy();
    // Leaving Connect an agent dropped the key: Keys shows its first 12 characters only.
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('says it is loading until the keys come', async () => {
    // answer is set when the request reaches the route, which can be after the screen first says loading.
    let answer: ((r: { body: APIKey[] }) => void) | undefined;
    const slow: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => new Promise((r) => { answer = r; }) };
    renderWithApp({ routes: [slow, ...keyFixtures()], hash: '#/keys' });
    expect(await screen.findByText('Loading the keys...')).toBeTruthy();
    await waitFor(() => expect(answer).toBeDefined());
    expect(screen.getByText('Loading the keys...')).toBeTruthy(); // still loading while the request is held
    answer!({ body: [] });
    expect(await screen.findByText('No live keys.')).toBeTruthy();
    expect(screen.queryByText('Loading the keys...')).toBeNull();
  });

  it('shows an error when the keys do not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the keys did not load' } } } : { body: [] }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...keyFixtures()], hash: '#/keys' });
    expect(await screen.findByText('the keys did not load')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No live keys.')).toBeTruthy();
    expect(screen.queryByRole('heading', { level: 2, name: 'Revoked keys' })).toBeNull();
  });

  it('still lists the keys when the change log does not load, without who made them', async () => {
    const broken: FixtureRoute = {
      method: 'GET', path: '/admin/v1/changes', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no changes' } } }),
    };
    renderWithApp({ routes: [broken, ...keyFixtures()], hash: '#/keys' });
    await screen.findByRole('heading', { level: 2, name: 'Live keys' });
    expect(names('Live keys')).toHaveLength(5);
    expect(card('Live keys').textContent).not.toMatch(/ by /);
  });
});

describe('key helpers', () => {
  const key = (name: string, created: string, revoked?: string): APIKey => ({
    id: name, project: 'demo', name, role: 'read', prefix: 'bobr_abcdefg', created_at: created, ...(revoked ? { revoked_at: revoked } : {}),
  });
  const change = (name: string, before: object | null, after: object | null, actor: string): Change => ({
    id: 1, project: 'demo', kind: 'key', name, version: 1, before: before as Change['before'], after: after as Change['after'],
    reason: 'r', actor, actor_kind: 'user', created_at: '2026-11-01T00:00:00Z',
  });

  it('split puts live keys newest first, and revoked ones the last revoked first', () => {
    const { live, revoked } = split([
      key('a', '2026-01-01T00:00:00Z'), key('b', '2026-03-01T00:00:00Z'), key('c', '2026-02-01T00:00:00Z', '2026-05-01T00:00:00Z'),
      key('d', '2026-04-01T00:00:00Z', '2026-06-01T00:00:00Z'),
    ]);
    expect(live.map((k) => k.name)).toEqual(['b', 'a']);
    expect(revoked.map((k) => k.name)).toEqual(['d', 'c']);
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

  it('boundText names the tenant and the grants', () => {
    expect(boundText(key('a', 'x'))).toBe('');
    expect(boundText({ ...key('a', 'x'), tenant: 't1', grants: ['tenant_keys'] })).toBe('tenant t1, tenant_keys');
  });
});
