// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import type { QueryResult } from '../analytics/analytics';
import { analyticsFixtures } from '../analytics/fixtures';
import { keyFixtures } from './fixtures';

const routes = () => [...keyFixtures(), ...analyticsFixtures()];
const table = () => screen.getByRole('table', { name: 'Keys and agents' });
// names are the rows' names, top to bottom; the first cell of a row is its header.
const names = () => within(table()).queryAllByRole('rowheader').map((h) => h.querySelector('.mono')?.textContent);
// row is the text of the row named name.
const row = (name: string) => within(table()).getAllByRole('rowheader').find((h) => h.querySelector('.mono')?.textContent === name)!.closest('tr')!;
const cell = (name: string, header: string) => {
  const headers = within(table()).getAllByRole('columnheader').map((h) => h.textContent);
  return row(name).children[headers.indexOf(header)] as HTMLElement;
};
const value = (name: string, header: string) => cell(name, header).querySelector('.dtbl-v')?.textContent ?? cell(name, header).textContent;

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// answer is a by-caller answer of the given rows, for whichever spec asks.
const answer = (rows: [string, number, number][]): FixtureRoute => ({
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    const spec = JSON.parse(req.body ?? '{}') as { measures: string[] };
    const body: QueryResult = {
      columns: [{ name: 'caller', kind: 'key' }, ...spec.measures.map((m) => ({ name: m, kind: 'measure' as const }))],
      rows: rows.map(([k, cost, calls]) => ({ keys: [k], values: spec.measures.map((m) => (m === 'cost_usd' ? cost : calls)) })),
      totals: { keys: [], values: [] }, filters: [], source: 'raw', approximate: false,
    };
    return { body };
  },
});

describe('keys and agents', () => {
  it('lists every key and person that can spend, with spend and calls', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const rows = within(table()).getAllByRole('row').slice(1).map((r) => r.textContent ?? '');
    expect(rows.find((r) => r.startsWith('checkout-web'))).toMatch(/API key.*\$[\d,.]+/);
    expect(rows.find((r) => r.startsWith('support-bot'))).toMatch(/Agent/);
    expect(rows.find((r) => r.startsWith('ana@example.com'))).toMatch(/Person/);
    expect(names()).not.toContain('old-ingest');
    expect(names()).not.toContain('triage-agent');
    expect(screen.getByText('2 revoked keys are under Revoked.')).toBeTruthy();

    // Highest spend first; the keys nobody called this month spent $0.00 with no calls.
    expect(names().slice(0, 3)).toEqual(['checkout-web', 'support-bot', 'ana@example.com']);
    expect(names().slice(3).sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader']);
    expect(value('admin', 'Spend this month')).toBe('$0.00');
    expect(value('admin', 'Calls, 7 days')).toBe('0');
    expect(value('checkout-web', 'Calls, 7 days')).toMatch(/^[\d,]+$/);

    // Kind, role and who created a key; a person has none of them.
    expect(value('dashboard-reader', 'Kind')).toBe('Agent');
    expect(value('ci-deploy', 'Role')).toBe('change');
    expect(value('checkout-web', 'Role')).toBe('calltenant tenant-a');
    expect(value('ci-deploy', 'Created')).toMatch(/by ana@example\.com$/);
    expect(value('ana@example.com', 'Role')).toBe('–');
    expect(value('ana@example.com', 'Created')).toBe('–');
    expect(within(row('ana@example.com')).queryByRole('button')).toBeNull();

    // The line under the table: how many callers spent how much.
    expect(screen.getByText(/^3 callers spent \$[\d,.]+ this month\.$/)).toBeTruthy();
    expect(screen.queryByText(/top 50/)).toBeNull();
    // Never a whole key: "bobr_" and 40 base62 characters.
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{40}/);
  });

  it('narrows to one kind', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const show = screen.getByRole('group', { name: 'Show' });
    expect(within(show).getAllByRole('button').map((b) => b.textContent)).toEqual(['All', 'API keys', 'Agents', 'People', 'Revoked']);
    await user.click(within(show).getByRole('button', { name: 'API keys' }));
    expect(names()).toEqual(['checkout-web']);
    await user.click(within(show).getByRole('button', { name: 'Agents' }));
    expect(names().sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'support-bot']);
    await user.click(within(show).getByRole('button', { name: 'People' }));
    expect(names()).toEqual(['ana@example.com']);
    await user.click(within(show).getByRole('button', { name: 'Revoked' }));
    expect(names()).toEqual(expect.arrayContaining(['old-ingest', 'triage-agent']));
    expect(names()).toHaveLength(2);
    // A revoked key says when and by whom, and has no Revoke.
    expect(value('triage-agent', '')).toMatch(/^Revoked .+ by bo@example\.com$/);
    expect(within(row('triage-agent')).queryByRole('button')).toBeNull();
    expect(screen.queryByText(/under Revoked/)).toBeNull();
  });

  it('resorts by a column head', async () => {
    const { user } = await renderSettled({ routes: [answer([['checkout-web', 40, 10], ['support-bot', 5, 300], ['ana@example.com', 20, 70]]), ...keyFixtures()], hash: '#/keys' });
    expect(names().slice(0, 3)).toEqual(['checkout-web', 'ana@example.com', 'support-bot']);
    const head = (name: string) => within(within(table()).getByRole('columnheader', { name: new RegExp(name) })).getByRole('button');
    await user.click(head('Calls, 7 days'));
    await user.click(head('Calls, 7 days'));
    expect(names().slice(0, 3)).toEqual(['support-bot', 'ana@example.com', 'checkout-web']);
    await user.click(head('Name'));
    expect(names()).toEqual(['admin', 'ana@example.com', 'checkout-web', 'ci-deploy', 'dashboard-reader', 'support-bot']);
  });

  it('filters in place: the API keys filter is not the API keys sub-tab', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'API keys' }));
    expect(window.location.hash).toBe('#/keys');
    const parts = screen.getByRole('navigation', { name: 'Keys and agents' });
    expect(within(parts).getByRole('link', { name: 'API keys' }).getAttribute('aria-current')).toBe('page');
    expect(within(parts).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/keys/connect');
    expect(names()).toEqual(['checkout-web']);
  });

  it('asks for this month and the last 7 days by caller', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const asked = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as {
      grain?: string; by?: string[]; measures?: string[]; since?: string; limit?: number;
    });
    expect(asked.some((b) => b.grain === 'calls' && b.by?.[0] === 'caller' && b.measures?.includes('cost_usd') && b.limit === 50
      && /^\d{4}-\d{2}-01T00:00:00Z$/.test(b.since ?? ''))).toBe(true);
    const week = asked.find((b) => b.measures?.length === 1 && b.measures[0] === 'calls');
    expect(week?.by).toEqual(['caller']);
    expect(week?.limit).toBe(50);
    expect(Date.now() - Date.parse(week!.since!)).toBeGreaterThan(6 * 86_400_000);
    expect(Date.now() - Date.parse(week!.since!)).toBeLessThanOrEqual(7 * 86_400_000);
    // Asked once each, however often the table draws.
    expect(asked).toHaveLength(2);
  });

  it('still revokes a key from its row', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(within(row('ci-deploy')).getByRole('button', { name: 'Revoke key ci-deploy' }));
    const panel = screen.getByRole('complementary', { name: 'Revoke key ci-deploy' });
    await user.type(within(panel).getByLabelText('Reason'), 'the deploy job moved');
    await user.click(within(panel).getByRole('button', { name: 'Revoke key' }));
    expect(await screen.findByText('3 revoked keys are under Revoked.')).toBeTruthy();
    expect(names()).not.toContain('ci-deploy');
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Revoked' }));
    expect(names()).toContain('ci-deploy');
  });

  it('lets a revoked date wrap, so the Revoked table fits its card', async () => {
    // Under Revoked a row has two dates with a name each. Both kept to one line made the table wider than
    // its card at 1280 px, and the card cut the revoked date off. jsdom lays nothing out, so this reads the
    // stylesheet and the cells' classes: the revoked date neither keeps to one line nor ellipsizes.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/keys.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const when = [...css.matchAll(/\.ky \.ky-when\{([^}]*)\}/g)].map((m) => m[1]);
    expect(when.length).toBeGreaterThan(0);
    expect(when.join(';')).not.toMatch(/nowrap|ellipsis/);

    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Revoked' }));
    const revoked = [...table().querySelectorAll('.ky-when')].filter((d) => d.textContent?.startsWith('Revoked '));
    expect(revoked.map((d) => d.textContent)).toEqual(expect.arrayContaining([expect.stringMatching(/^Revoked .+ by bo@example\.com$/)]));
    expect(revoked.filter((d) => d.classList.contains('ky-ell'))).toEqual([]);
  });

  it('shows someone who is not an admin the callers and their spend, without kinds', async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...routes()], hash: '#/keys' });
    expect(names().sort()).toEqual(['ana@example.com', 'checkout-web', 'support-bot']);
    expect(value('checkout-web', 'Kind')).toBe('–');
    expect(value('checkout-web', 'Spend this month')).toMatch(/^\$[\d,.]+$/);
    expect(within(screen.getByRole('group', { name: 'Show' })).getAllByRole('button').map((b) => b.textContent)).toEqual(['All']);
    expect(screen.getByText('Only an admin sees which callers are keys.')).toBeTruthy();
    expect(within(table()).queryByRole('button', { name: /Revoke/ })).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/keys' || c.path === '/admin/v1/changes')).toHaveLength(0);
  });

  it('shows the rows without spend when the query fails, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req, m) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'no spend' } } } : answer([['checkout-web', 4.5, 30]]).reply(req, m)),
    };
    const { user } = await renderSettled({ routes: [flaky, ...keyFixtures()], hash: '#/keys' });
    expect(names()).toHaveLength(5);
    expect(value('checkout-web', 'Spend this month')).toBe('–');
    expect(value('checkout-web', 'Calls, 7 days')).toBe('–');
    expect(screen.getByText(/Could not read spend\./)).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('1 caller spent $4.50 this month.')).toBeTruthy();
    expect(screen.queryByText(/Could not read spend\./)).toBeNull();
  });

  it('tells someone who is not an admin when the callers could not be read', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no spend' } } }) };
    await renderSettled({ routes: [me('read'), broken, ...keyFixtures()], hash: '#/keys' });
    expect(names()).toEqual([]);
    expect(screen.getByText('Could not read the callers.')).toBeTruthy();
    expect(screen.getByText(/Could not read spend\./)).toBeTruthy();
  });

  it('says nobody made calls only once spend is read', async () => {
    // A project with no live keys: an empty All or People list says nobody made calls only when the
    // answers say so, not while they load and not when they fail.
    const noKeys: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: [] }) };
    let release: (() => void) | undefined;
    const held = new Promise<void>((r) => { release = r; });
    let fail = false;
    const query: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: async (req, m) => {
        await held;
        return fail ? { status: 500, body: { error: { code: 'internal', message: 'no spend' } } } : answer([]).reply(req, m);
      },
    };
    const { user } = await renderSettled({ routes: [noKeys, query, ...keyFixtures()], hash: '#/keys' });
    expect(await screen.findByText('Reading spend...')).toBeTruthy();
    expect(screen.queryByText(/nobody made calls/)).toBeNull();

    fail = true;
    release!();
    expect(await screen.findByText('Could not read the callers.')).toBeTruthy();
    expect(screen.getByText(/Could not read spend\./)).toBeTruthy();
    expect(screen.queryByText(/nobody made calls/)).toBeNull();
    const show = screen.getByRole('group', { name: 'Show' });
    await user.click(within(show).getByRole('button', { name: 'People' }));
    expect(screen.getByText('Could not read the callers.')).toBeTruthy();
    // The keys are known: an empty key filter still says so.
    await user.click(within(show).getByRole('button', { name: 'API keys' }));
    expect(screen.getByText('No live API keys.')).toBeTruthy();

    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await user.click(within(show).getByRole('button', { name: 'All' }));
    expect(await screen.findByText('No live keys, and nobody made calls this month.')).toBeTruthy();
  });

  it('does not know the spend of a key folded past the top 50, and says so', async () => {
    await renderSettled({ routes: [answer([['checkout-web', 40, 300], ['_other', 2, 10]]), ...keyFixtures()], hash: '#/keys' });
    expect(value('checkout-web', 'Spend this month')).toBe('$40.00');
    expect(value('ci-deploy', 'Spend this month')).toBe('–');
    expect(names()).not.toContain('_other');
    expect(screen.getByText('Spend of callers past the top 50 is summed into one row.')).toBeTruthy();
    expect(screen.getByText('More than 1 caller spent $42.00 this month.')).toBeTruthy();
  });

  it('shows an error when the keys do not load, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the keys did not load' } } } : { body: [] }),
    };
    const { user } = await renderSettled({ routes: [flaky, ...routes()], hash: '#/keys' });
    expect(screen.getByText('the keys did not load')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Keys and agents' })).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    // With no keys every caller is a person.
    expect(await screen.findByRole('table', { name: 'Keys and agents' })).toBeTruthy();
    expect(names().sort()).toEqual(['ana@example.com', 'checkout-web', 'support-bot']);
    expect(value('checkout-web', 'Kind')).toBe('Person');
  });
});
