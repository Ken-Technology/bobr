// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, NONE } from '../../lib/format';
import { renderSettled } from '../../test/render';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { keyFixtures } from './fixtures';
import { quotaBudgetName } from './quotaFixtures';

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const routes = () => [...keyFixtures(), ...spendFixtures];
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

// NO_QUOTAS answers no quotas, for a test of the callers spend names alone: a caller with a quota has a row
// whatever spend says.
const NO_QUOTAS: FixtureRoute = { method: 'GET', path: '/admin/v1/quotas', reply: () => ({ body: { quotas: [] } }) };

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// spendRow is a by-caller row; '_other' stands for the row that sums the callers past the limit.
const spendRow = (key: string, cost_usd: number, calls: number) => ({
  key: key === '_other' ? '' : key, ...(key === '_other' ? { others: true } : {}), calls, cost_usd,
  wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
  cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0,
});
// answer is a by-caller spend answer of the given rows, for both reads.
const answer = (rows: [string, number, number][]): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/spend',
  reply: () => ({ body: { rows: rows.map(([k, cost, calls]) => spendRow(k, cost, calls)), total: { calls: 0, cost_usd: 0 } } }),
});

describe('keys and agents', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same month.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('lists every key and person that can spend, with spend and calls', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const rows = within(table()).getAllByRole('row').slice(1).map((r) => r.textContent ?? '');
    expect(rows.find((r) => r.startsWith('checkout-web'))).toMatch(/API key.*\$[\d,.]+/);
    expect(rows.find((r) => r.startsWith('support-bot'))).toMatch(/Agent/);
    expect(rows.find((r) => r.startsWith('ana@example.com'))).toMatch(/Person/);
    expect(names()).not.toContain('old-ingest');
    expect(names()).not.toContain('triage-agent');
    expect(screen.getByText(/(^| )2 revoked keys are under Revoked\.$/)).toBeTruthy();

    // Highest spend first; the keys nobody called this month spent $0.00 with no calls, and so did bobr's own
    // eval caller, listed for its quota.
    expect(names().slice(0, 3)).toEqual(['checkout-web', 'support-bot', 'ana@example.com']);
    expect(names().slice(3).sort()).toEqual(['admin', 'ci-deploy', 'dashboard-reader', 'evals']);
    expect(value('admin', 'Spend')).toBe('$0.00');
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

    // bobr's own caller is no person, and has its quota with no calls.
    expect(value('evals', 'Kind')).toBe('bobr itself');
    expect(value('evals', 'Spend')).toBe('$0.00');
    expect(value('evals', 'Quota')).toBe('$0.00 of $50.00 a day');
    // A person past a small quota: red, with what that does to the calls.
    expect(cell('ana@example.com', 'Quota').querySelector('.qt.over')).toBeTruthy();
    const budget = quotaBudgetName('caller', 'ana@example.com');
    const blocked = cell('ana@example.com', 'Quota').querySelector('.qt-over') as HTMLElement;
    expect(blocked.textContent).toBe(`Blocked by ${budget}`);
    expect(within(blocked).getByRole('link', { name: budget }).getAttribute('href')).toBe(`#/budget/${budget}`);
    expect(cell('checkout-web', 'Quota').querySelector('.qt-over')).toBeNull();

    // The lines under the table: how many of the callers listed spent how much and the revoked keys, on one line,
    // then what a quota counts. No how-to line.
    const underAll = document.querySelectorAll('.ky-card tbody tr.dtbl-row').length;
    const line = screen.getByText(/^3 of \d+ callers spent/);
    expect(line.textContent).toMatch(new RegExp(`^3 of ${underAll} callers spent \\$[\\d,.]+ this month\\. 2 revoked keys are under Revoked\\.$`));
    expect(screen.queryByText(/key of any role with New key/)).toBeNull();
    expect(screen.getByText("A quota counts only the calls this project pays for with its own vendor keys, in its own day or month. Spend counts every call this month, a tenant's own key included.")).toBeTruthy();
    expect(screen.queryByText(/top 1,000/)).toBeNull();
    // Never a whole key: "bobr_" and 40 base62 characters.
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{40}/);
  });

  it('says when each key was last used, and sorts by it', async () => {
    // The fixture's keys: admin used 3 minutes ago, support-bot an hour ago, checkout-web 5 hours ago,
    // dashboard-reader 12 days ago, ci-deploy never.
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    const header = within(table()).getByRole('columnheader', { name: /Last used/ });
    expect(header.querySelector('[title]')?.getAttribute('title')).toBe(
      'The last request the key authenticated, to about a minute. People signed in to the app are not keys.',
    );
    // Right after Created.
    const headers = within(table()).getAllByRole('columnheader').map((h) => h.textContent);
    expect(headers.indexOf('Last used')).toBe(headers.indexOf('Created') + 1);

    expect(value('support-bot', 'Last used')).toBe('1 h ago');
    expect(cell('support-bot', 'Last used').querySelector('.dtbl-v [title]')?.getAttribute('title')).toBe('Dec 15, 11:00 UTC');
    expect(value('admin', 'Last used')).toBe('3 min ago');
    expect(value('dashboard-reader', 'Last used')).toBe('Dec 3');
    expect(value('ci-deploy', 'Last used')).toBe(NONE);
    // A person is not a key.
    expect(value('ana@example.com', 'Last used')).toBe(NONE);

    // Newest first puts the keys never used last.
    const head = within(within(table()).getByRole('columnheader', { name: /Last used/ })).getByRole('button');
    await user.click(head);
    await user.click(head);
    expect(names().slice(0, 4)).toEqual(['admin', 'support-bot', 'checkout-web', 'dashboard-reader']);
    expect(names().slice(4).sort()).toEqual(['ana@example.com', 'ci-deploy', 'evals']);
  });

  it('gives the year of a last use in another year', async () => {
    // A key nothing has sent for over a year must not read as a date of this year: "Nov 20" on Dec 15
    // reads as last month. Created beside it already gives the year.
    const used: FixtureRoute = {
      method: 'GET', path: '/admin/v1/keys',
      reply: () => ({ body: [
        { id: 'k1', project: 'demo', name: 'old-cron', role: 'call', prefix: 'bobr_aaaaaaa', created_at: '2025-01-10T09:00:00Z', last_used_at: '2025-11-20T09:00:00Z' },
        { id: 'k2', project: 'demo', name: 'nightly', role: 'call', prefix: 'bobr_bbbbbbb', created_at: '2025-01-10T09:00:00Z', last_used_at: '2026-01-05T09:00:00Z' },
      ] }),
    };
    await renderSettled({ routes: [used, ...routes()], hash: '#/keys' });
    expect(value('old-cron', 'Last used')).toBe('Nov 20, 2025');
    expect(value('nightly', 'Last used')).toBe('Jan 5');
  });

  it('draws every role, tenant and grant as one grey pill, and links the tenant', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    for (const name of ['admin', 'ci-deploy', 'dashboard-reader', 'checkout-web', 'support-bot']) {
      const pills = [...cell(name, 'Role').querySelectorAll('.pill')];
      expect(pills.length).toBeGreaterThan(0);
      for (const p of pills) expect(p.classList.contains('nt')).toBe(true);
    }
    expect(within(cell('checkout-web', 'Role')).getByRole('link', { name: 'tenant-a' }).getAttribute('href')).toBe('#/tenants/tenant-a');
  });

  it("links each name to that caller's calls this month", async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const key = within(row('checkout-web')).getByRole('link', { name: 'checkout-web' });
    expect([key.getAttribute('href'), key.className]).toEqual(['#/calls?q=caller%3Acheckout-web&since=2026-12-01&until=2027-01-01', 'ent mono ky-ell']);
    expect(within(row('ana@example.com')).getByRole('link', { name: 'ana@example.com' }).getAttribute('href'))
      .toBe('#/calls?q=caller%3Aana%40example.com&since=2026-12-01&until=2027-01-01');
  });

  it('keeps Last used on a phone, and puts the quota amount over its bar there', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(within(table()).getByRole('columnheader', { name: /Last used/ }).classList.contains('hide-phone')).toBe(false);
    expect(cell('support-bot', 'Last used').classList.contains('hide-phone')).toBe(false);
    const css = await cssOf('keys.css');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toMatch(/\.ky \.qt \.qt-t\{order:-1\}/);
  });

  it('keeps every header on one line, its sort mark beside its words', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const headers = within(table()).getAllByRole('columnheader').map((h) => h.textContent);
    for (const h of ['Spend', 'Calls, 7 days', 'Last used']) expect(headers).toContain(h);
    expect(headers).not.toContain('Spend this month');
    const css = await cssOf('keys.css');
    expect(css).not.toMatch(/thead th\{[^}]*white-space:normal/);
    expect(css).not.toMatch(/\.dtbl-sort\{[^}]*white-space:normal/);
    // Kind may take two lines ("bobr itself"), so the table keeps to its card at 1280 px.
    expect(cell('evals', 'Kind').querySelector('.ky-nw')).toBeNull();
  });

  it('lets the created date and who made the key wrap on a phone', async () => {
    // Created draws the date and who made the key as two lines, each kept to one line with an ellipsis at
    // 1280 px, where the hover has them in full. A phone has no hover: there both lines wrap instead.
    const css = await cssOf('keys.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    const lines = [...phone.matchAll(/\.ky \.ky-when > \.ky-ell\{([^}]*)\}/g)].map((m) => m[1]).join(';');
    expect(lines).toMatch(/white-space:normal/);
    expect(lines).toMatch(/overflow-wrap:anywhere/);
  });

  it('shows who made a key by the part before the @, and the whole address on a phone, which has no hover', async () => {
    const css = await cssOf('keys.css');
    const phone = css.indexOf('@media (max-width:767px)');
    expect(css.slice(0, phone)).toMatch(/\.ky \.ky-at\{display:none\}/);
    expect(css.slice(phone)).toMatch(/\.ky \.ky-at\{display:inline\}/);
    const quota = await cssOf('quota.css');
    expect(quota.slice(quota.indexOf('@media (max-width:767px)'))).toMatch(/\.qt \.qt-bud\{width:auto;min-width:0;overflow:visible;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it('writes a quota in grey, as Budgets does: the colour is on the bar and the Blocked by line', async () => {
    const quota = await cssOf('quota.css');
    expect(quota).toMatch(/\.qt \.qt-t\{font-size:12px;color:var\(--muted\)\}/);
    expect(quota).not.toMatch(/\.qt\.(warn|over) \.qt-t\{/);
    expect(quota).toMatch(/\.qt\.warn \.qt-fill\{background:var\(--amber-dot\)\}/);
    expect(quota).toMatch(/\.qt\.over \.qt-fill\{background:var\(--red-dot\)\}/);
    expect(quota).toMatch(/\.qt \.qt-over\{[^}]*color:var\(--red\)/);
  });

  it('draws a key name at the text weight, as a link to its calls', async () => {
    expect(await cssOf('keys.css')).toMatch(/\.ky \.ky-name\{display:flex;align-items:center;gap:6px;min-width:0\}/);
  });

  it('keeps Last used for someone who is not an admin, with no value', async () => {
    await renderSettled({ routes: [me('read'), ...routes()], hash: '#/keys' });
    expect(within(table()).getByRole('columnheader', { name: /Last used/ })).toBeTruthy();
    expect(names().map((n) => value(n!, 'Last used'))).toEqual([NONE, NONE, NONE, NONE]);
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
    // bobr's own callers show under All only.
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
    expect(names()).toEqual(['admin', 'ana@example.com', 'checkout-web', 'ci-deploy', 'dashboard-reader', 'evals', 'support-bot']);
  });

  it('filters in place, with no change of address', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await user.click(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'API keys' }));
    expect(window.location.hash).toBe('#/keys');
    expect(names()).toEqual(['checkout-web']);
  });

  it('reads this month and the last 7 days of spend by caller', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(calls.filter((c) => c.path === '/admin/v1/query')).toHaveLength(0);
    const asked = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/spend');
    // Asked once each, however often the table draws.
    expect(asked.map((c) => [c.query.get('by'), c.query.get('limit')])).toEqual([['caller', '1000'], ['caller', '1000']]);
    expect(asked.map((c) => c.query.get('since')).sort()).toEqual(['2026-12-01T00:00:00Z', '2026-12-09T00:00:00Z']);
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
    // The callers spend names, and evals for its quota.
    expect(names().sort()).toEqual(['ana@example.com', 'checkout-web', 'evals', 'support-bot']);
    expect(value('checkout-web', 'Kind')).toBe('–');
    expect(value('checkout-web', 'Spend')).toMatch(/^\$[\d,.]+$/);
    expect(within(screen.getByRole('group', { name: 'Show' })).getAllByRole('button').map((b) => b.textContent)).toEqual(['All']);
    expect(screen.getByText('Only an admin sees which callers are keys.')).toBeTruthy();
    expect(within(table()).queryByRole('button', { name: /Revoke/ })).toBeNull();
    expect(calls.filter((c) => c.path === '/admin/v1/keys' || c.path === '/admin/v1/changes')).toHaveLength(0);
  });

  it('shows the rows without spend when spend cannot be read, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req, m) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'no spend' } } } : answer([['checkout-web', 4.5, 30]]).reply(req, m)),
    };
    const { user } = await renderSettled({ routes: [flaky, ...keyFixtures()], hash: '#/keys' });
    // The 5 live keys, and the callers with a quota and no key: ana@example.com and evals.
    expect(names()).toHaveLength(7);
    expect(value('ana@example.com', 'Spend')).toBe('–');
    expect(value('checkout-web', 'Spend')).toBe('–');
    expect(value('checkout-web', 'Calls, 7 days')).toBe('–');
    expect(screen.getByText(/Could not read spend\./)).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText(/^1 of \d+ callers spent \$4\.50 this month\./)).toBeTruthy();
    expect(screen.queryByText(/Could not read spend\./)).toBeNull();
  });

  it('tells someone who is not an admin when the callers could not be read', async () => {
    const broken: FixtureRoute = { method: 'GET', path: '/admin/v1/spend', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no spend' } } }) };
    await renderSettled({ routes: [me('read'), broken, NO_QUOTAS, ...keyFixtures()], hash: '#/keys' });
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
      method: 'GET', path: '/admin/v1/spend',
      reply: async (req, m) => {
        await held;
        return fail ? { status: 500, body: { error: { code: 'internal', message: 'no spend' } } } : answer([]).reply(req, m);
      },
    };
    const { user } = await renderSettled({ routes: [noKeys, query, NO_QUOTAS, ...keyFixtures()], hash: '#/keys' });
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

  it('does not know the spend of a key folded past the top 1,000, and says so', async () => {
    await renderSettled({ routes: [answer([['checkout-web', 40, 300], ['_other', 2, 10]]), ...keyFixtures()], hash: '#/keys' });
    expect(value('checkout-web', 'Spend')).toBe('$40.00');
    expect(value('ci-deploy', 'Spend')).toBe('–');
    expect(names()).not.toContain('');
    expect(screen.getByText('Spend of callers past the top 1,000 is summed into one row.')).toBeTruthy();
    expect(screen.getByText(/^More than 1 caller spent \$42\.00 this month\./)).toBeTruthy();
  });

  it('counts only the callers it lists: a revoked key that spent this month is under Revoked, not one of them', async () => {
    // triage-agent is revoked but spent $5 this month: it is not one of the callers under All, so the line under
    // the table does not count it among them. The amount stays the month's whole spend, as Spend shows it.
    await renderSettled({ routes: [answer([['checkout-web', 40, 300], ['triage-agent', 5, 20]]), NO_QUOTAS, ...keyFixtures()], hash: '#/keys' });
    const listed = names().length;
    expect(names()).not.toContain('triage-agent');
    expect(screen.getByText(/callers? spent/).textContent).toBe(`1 of ${listed} callers spent $45.00 this month. 2 revoked keys are under Revoked.`);
  });

  it('knows the month but not the calls of a key when only the week folded callers', async () => {
    // The two reads differ by since: the month is whole, the week summed callers past the top 1,000.
    const byWindow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req, m) => (req.query.get('since') === '2026-12-01T00:00:00Z'
        ? answer([['checkout-web', 40, 300], ['ana@example.com', 3, 20]])
        : answer([['checkout-web', 10, 90], ['_other', 1, 5]])).reply(req, m),
    };
    await renderSettled({ routes: [byWindow, ...keyFixtures()], hash: '#/keys' });
    expect(value('checkout-web', 'Calls, 7 days')).toBe('90');
    expect(value('ana@example.com', 'Spend')).toBe('$3.00');
    expect(value('ana@example.com', 'Calls, 7 days')).toBe('–');
    expect(value('ci-deploy', 'Spend')).toBe('$0.00');
    expect(value('ci-deploy', 'Calls, 7 days')).toBe('–');
    expect(screen.getByText(/^2 of \d+ callers spent \$43\.00 this month\./)).toBeTruthy();
    expect(screen.getByText('Spend of callers past the top 1,000 is summed into one row.')).toBeTruthy();
  });

  it('counts the calls with no caller in the month, and lists no row for them', async () => {
    await renderSettled({ routes: [answer([['', 5, 10], ['checkout-web', 40, 300]]), ...keyFixtures()], hash: '#/keys' });
    expect(names()).not.toContain('');
    expect(screen.getByText(/^1 of \d+ callers spent \$45\.00 this month\./)).toBeTruthy();
    expect(screen.queryByText(/top 1,000/)).toBeNull();
  });

  it('shows the spend Spend shows for the same caller this month', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const shown = value('checkout-web', 'Spend');
    const report = (await spendFixtures[0].reply({ method: 'GET', path: '/admin/v1/spend', headers: {},
      query: new URLSearchParams({ by: 'caller', caller: 'checkout-web', since: '2026-12-01T00:00:00Z' }) }, null)) as { body: { total: { cost_usd: number } } };
    expect(shown).toBe(money(report.body.total.cost_usd));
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
    // With no keys every caller is a person, bobr's own aside.
    expect(await screen.findByRole('table', { name: 'Keys and agents' })).toBeTruthy();
    expect(names().sort()).toEqual(['ana@example.com', 'checkout-web', 'evals', 'support-bot']);
    expect(value('checkout-web', 'Kind')).toBe('Person');
    expect(value('evals', 'Kind')).toBe('bobr itself');
  });

  it('names no budget for a quota past its limit that switches model: only a quota that blocks names it', async () => {
    const switching: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => ({ body: { quotas: [{
        budget: 'quota.caller.support-bot', caller: 'support-bot', limit_usd: 5, window: 'month', alert_at: 0.8,
        at_limit: 'switch', switch_to: 'small-1', spent_usd: 9, share: 1.8,
      }] } }),
    };
    await renderSettled({ routes: [switching, ...routes()], hash: '#/keys' });
    const over = cell('support-bot', 'Quota').querySelector('.qt-over') as HTMLElement;
    expect(over.textContent).toBe('Switched to small-1');
    expect(within(over).queryByRole('link')).toBeNull();
  });
});
