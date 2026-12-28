// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { dateShort } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { type BudgetStatus, dateTime, dayIn, ticks } from '../budgets/budgets';
import { budgetFixtures, channelSettings } from '../budgets/fixtures';
import { quotaFixtures } from '../keys/quotaFixtures';
import { amountOf } from './budget';
import { budgetAlerts, budgetDetailFixtures, budgetDetails } from './fixtures';
import * as detail from './index';

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// routesAt answers the detail and, behind it, the list's routes (the drawer reads the stored budget) and
// the settings' notification channels (the form's Send alerts to).
function routesAt(now = new Date()): FixtureRoute[] {
  const list = budgetFixtures(now);
  return [...budgetDetailFixtures(now, list), ...list, channelSettings()];
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const notBuilt = (method: string, path: string | RegExp, what: string): FixtureRoute => ({
  method, path, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: `${what} is not built yet` } } }),
});

const bucketGets = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/budgets/tenant-cap');
const bucketLinks = () => within(screen.getByRole('table', { name: 'Buckets' })).getAllByRole('row').slice(1)
  .map((r) => within(r).getByRole('link').textContent);
// The chart's caption on tenant-cap: the bucket forecast to run out next, and the two that already did.
const CAPTION = 'Showing tenant t-big, the next bucket forecast to run out. tenant t-new and tenant t-sw already ran out.';
// NO_DRIFT is fake-a-monthly's explain with no drift.
const NO_DRIFT = "bobr's running count, $4.10, matches a fresh sum of the calls it counts.";
const card = (title: string) => screen.getByRole('heading', { name: title }).closest('.card') as HTMLElement;
const wholeGets = (calls: ApiRequest[]) => bucketGets(calls).filter((c) => !c.query.has('bucket') && !c.query.has('cursor'));
const previews = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview');

// settle lets the answers already on their way land and draw.
const settle = () => act(() => new Promise((r) => setTimeout(r, 20)));

// back is the browser's Back, waited for until the tab is on the entry before.
const back = () => act(async () => {
  const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
  history.back();
  await landed;
});

// tableRows reads the chart's hidden table, the one a screen reader gets: a row per moment, the time and then a cell
// per series. chartRows is each row as [time, spent, forecast], and levelRows what follows: a cell per alert level.
function tableRows(chart: HTMLElement): string[][] {
  const table = chart.closest('.ch')!.querySelector('.ch-sr table') as HTMLTableElement;
  return [...table.tBodies[0].rows].map((r) => [...r.cells].map((c) => c.textContent ?? ''));
}
const chartRows = (chart: HTMLElement) => tableRows(chart).map((r) => r.slice(0, 3));
const levelRows = (chart: HTMLElement) => tableRows(chart).map((r) => r.slice(3));

// limitTone is the color of the limit's line and its label: the kit's red, or amber for one that stops nothing.
function limitTone(card: HTMLElement): string {
  const thr = card.querySelector('.ch-thr') as SVGGElement;
  const [line, label] = ['line', 'text'].map((t) => thr.querySelector(t)!.getAttribute('style') ?? '');
  if (line.includes('--amber-dot') && label.includes('--amber')) return 'amber';
  return line || label ? `${line} ${label}` : 'red';
}

// heldDetail answers the budget detail as routes do, after gate opens when hold(req) is true, and
// with change(body) applied to its answer.
function heldDetail(routes: FixtureRoute[], hold: (req: ApiRequest) => boolean, gate: Promise<void>, change = (b: BudgetStatus) => b): FixtureRoute {
  const detail = routes.find((r) => r.method === 'GET' && r.path instanceof RegExp && r.path.test('/admin/v1/budgets/x'))!;
  return {
    method: 'GET', path: detail.path,
    reply: async (req, m) => {
      if (hold(req)) await gate;
      const out = await detail.reply(req, m);
      return out.status ? out : { body: change(out.body as BudgetStatus) };
    },
  };
}

// opened is a promise and the function that resolves it.
function opened(): { gate: Promise<void>; open(): void } {
  let open!: () => void;
  const gate = new Promise<void>((r) => {
    open = r;
  });
  return { gate, open };
}

describe('budget detail screen', () => {
  it('registers #/budget under the Budgets entry, with no entry of its own', () => {
    expect(detail.screens.map((s) => [s.path, s.nav])).toEqual([['budget', 'budgets']]);
    expect('nav' in detail).toBe(false);
  });

  it('shows the scope, limit, window and reset time', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    expect(await screen.findByText('$5.00 per month')).toBeTruthy();
    // The sentence is the explain answer's own words, with the vendor it counts a link to that vendor's page.
    const sentence = document.querySelector('.bdt-sentence') as HTMLElement;
    await waitFor(() => expect(sentence.textContent).toMatch(/^Dollars of calls through bobr with vendor fake-a, month of \w+ \d{4}, UTC$/));
    expect(within(sentence).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(screen.getByText('Month, UTC')).toBeTruthy();
    const resets = new Date(budgetDetails(now).get('fake-a-monthly')!.status.resets_at!);
    expect(screen.getByText(`${MONTHS[resets.getUTCMonth()]} 1, 00:00 UTC`)).toBeTruthy();
    expect(screen.getByText('82% of $5.00 used')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'fake-a-monthly' })).toBeTruthy();
    expect(screen.getByText('Soft', { selector: '.bdt-badges *' }).className).toBe('chip sm ol');
    expect(screen.getByText('Alert', { selector: '.bdt-badges .bud-st' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Budgets', current: false }).getAttribute('href')).toBe('#/budgets');
    const current = [...document.querySelectorAll('a[aria-current="page"]')];
    expect(current.length).toBeGreaterThan(0);
    expect(current.every((a) => a.getAttribute('href') === '#/spend' && a.textContent === 'Spend')).toBe(true);
    expect(screen.queryByText('When spent')).toBeNull();

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    // The model the calls move to is a link to it.
    const moved = (await screen.findByText('When spent')).nextElementSibling as HTMLElement;
    expect(moved.textContent).toBe('Calls run on small-1');
    expect(within(moved).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    // So is the operation in the sentence.
    expect(within(document.querySelector('.bdt-sentence') as HTMLElement).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(screen.getByText('$3.00 per bucket')).toBeTruthy();
    expect(screen.getByText('Hard', { selector: '.bdt-badges *' }).className).toBe('chip sm ol');

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const fc = budgetDetails(now).get('fc')!.status.spec;
    expect(await screen.findByText(`Total since ${dayIn(fc.starts_at!, fc.timezone)}`)).toBeTruthy();
    expect(screen.getByText('$500.00 in total')).toBeTruthy();
    expect(screen.queryByText('Resets')).toBeNull();
  });

  it('links the names a budget counts in its sentence, never the same word elsewhere in it', async () => {
    const now = new Date();
    const at = budgetDetails(now).get('fake-a-monthly')!;
    // A group named calls and an operation named like it: each links to its own page, and "Dollars of calls" is words.
    const odd: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets/fake-a-monthly',
      reply: () => ({ body: { ...at.status, spec: { ...at.status.spec, match: { group: ['calls'], operation: ['calls', 'month'], caller: ['ci-bot'] } } } }) };
    const why: FixtureRoute = { method: 'GET', path: '/admin/v1/budgets/fake-a-monthly/explain',
      reply: () => ({ body: { ...at.explain, sentence: 'dollars of calls through bobr in group calls of operation calls or month made by ci-bot, month of December 2026, UTC' } }) };
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [odd, why, ...routesAt(now)] });
    const words = 'Dollars of calls through bobr in group calls of operation calls or month made by ci-bot, month of December 2026, UTC';
    await waitFor(() => expect(document.querySelector('.bdt-sentence')?.textContent).toBe(words));
    const links = [...document.querySelectorAll('.bdt-sentence a')].map((l) => [l.textContent, l.getAttribute('href')!.split('&')[0]]);
    expect(links).toEqual([['calls', '#/operations?group=calls'], ['calls', '#/operations/calls'], ['month', '#/operations/month'], ['ci-bot', '#/calls?q=caller%3Aci-bot']]);
    // The caller is the kit's caller link, as wherever a caller with calls of its own is named: its calls over all
    // time (range=all), not a link built here with a range of its own.
    const caller = [...document.querySelectorAll<HTMLAnchorElement>('.bdt-sentence a')].at(-1)!;
    expect([caller.getAttribute('href'), caller.classList.contains('ent')]).toEqual(['#/calls?q=caller%3Aci-bot&range=all', true]);
  });

  it("the demo's quota of a caller says whose calls it counts, as the server's sentence does, and the name opens that caller's calls", async () => {
    // The quota routes hold the demo's quotas; the budgets' routes list each as the budget it is.
    const quotas = quotaFixtures();
    renderWithApp({ hash: '#/budget/quota.caller.checkout-web', routes: [...quotas, ...routesAt()] });
    await waitFor(() => expect(document.querySelector('.bdt-sentence')?.textContent).toMatch(/^Dollars of calls through bobr made by checkout-web, month of \w+ \d{4}, UTC$/));
    const caller = within(document.querySelector<HTMLElement>('.bdt-sentence')!).getByRole('link', { name: 'checkout-web' });
    expect(caller.getAttribute('href')).toBe('#/calls?q=caller%3Acheckout-web&range=all');
    // The query behind the sum filters on the caller too.
    expect(document.querySelector('pre.bdt-sql')?.textContent).toContain("caller IN ('checkout-web')");
  });

  it('says the state the list says: a spent budget that switches to a cheaper model is over, not blocking', async () => {
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    const st = await screen.findByText('Over, not blocking', { selector: '.bdt-badges .bud-st' });
    expect(st.querySelector('[data-tone]')!.getAttribute('data-tone')).toBe('warn');
    // The word is on the page, so the mark beside it is decoration: hidden from a screen reader, and no image.
    expect(st.querySelector('[data-tone]')!.getAttribute('aria-hidden')).toBe('true');
    expect(st.querySelector('[role="img"]')).toBeNull();
    // Its tooltip is the state's sentence, as on the list.
    expect(st.getAttribute('title')).toMatch(/^Over, not blocking: spent, but its calls still go through/);
    // Each bucket says its own with the mark that leads its row, and no word beside it.
    const buckets = screen.getByRole('table', { name: 'Buckets' });
    expect(within(buckets).getAllByRole('img', { name: 'Over, not blocking' }).map((m) => m.closest('td')!.classList.contains('dtbl-ic'))).toEqual([true, true]);
    expect(within(buckets).queryByText('Over, not blocking')).toBeNull();
    // No mark is the failing one: nothing is blocked. The bars of what is over its limit are, as on the Budgets list.
    expect(document.querySelectorAll('.mtr-fill.fail').length).toBeGreaterThan(0);
    expect(document.querySelector('.bdt [data-tone="fail"]')).toBeNull();
  });

  it('opens with the new header: the crumb to Budgets, the state and the type beside the title, Edit as the one filled button', async () => {
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await screen.findByText('$5.00 per month');
    const header = document.querySelector('header.hdr') as HTMLElement;
    const crumbs = within(header).getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getByRole('link', { name: 'Budgets' }).getAttribute('href')).toBe('#/budgets');
    expect(crumbs.textContent).toBe('demo/Spend/Budgets/fake-a-monthly');
    const bar = header.querySelector('.hdr-bar') as HTMLElement;
    expect(within(bar).getByRole('heading', { name: 'fake-a-monthly' })).toBeTruthy();
    expect([...bar.querySelectorAll('.bdt-badges > *')].map((x) => x.textContent)).toEqual(['Alert', 'Soft']);
    expect(bar.querySelector('.idchip')).toBeNull();
    expect(bar.querySelector('.pill')).toBeNull();
    const edit = within(bar).getByRole('button', { name: 'Edit' });
    expect(edit.classList.contains('pri')).toBe(true);
    expect(document.querySelectorAll('.bdt .btn.pri')).toHaveLength(1);
    // The page's column is the kit's (1064px, 20px at the sides): the sheet sets neither its width nor its padding.
    expect(document.querySelector('.bdt .scroll > .content.bdt-page')).not.toBeNull();
    const css = await cssOf('budget.css');
    expect(/\.bdt \.bdt-page\{([^}]*)\}/.exec(css)![1]).not.toMatch(/max-width|padding/);
    // The chart, the table and the open bucket's row are the kit's: the sheet draws no plot, no grid of its own and
    // no violet.
    expect(css).not.toMatch(/var\(--violet\)|var\(--series|\.g-|bdt-tr|bdt-th|bdt-tip|bdt-legend|summary/);
  });

  it('shows all buckets from a link in the color of the text, the kit\'s sentence link', async () => {
    renderWithApp({ hash: '#/budget/tenant-cap?bucket=tenant%3Dt-big', routes: routesAt() });
    expect((await screen.findByRole('link', { name: 'Show all buckets' })).className).toBe('link');
    expect(await cssOf('budget.css')).not.toMatch(/bdt-asked a/);
  });

  it('says in a small state that a split budget has no bucket yet, and that no alert fired yet', async () => {
    const routes = routesAt();
    const bare = heldDetail(routes, () => false, Promise.resolve(), (b) => ({ ...b, buckets: [], next_cursor: undefined, bucket_counts: {} }));
    const quiet: FixtureRoute = { method: 'GET', path: '/admin/v1/budget-alerts', reply: () => ({ body: { alerts: [], next_before: 0 } }) };
    renderWithApp({ hash: '#/budget/tenant-cap', routes: [bare, quiet, ...routes] });
    const none = (await screen.findByText('No buckets yet')).closest('.empty') as HTMLElement;
    expect(none.className).toBe('empty sm');
    expect(none.querySelector('.empty-i svg')).not.toBeNull();
    expect(within(none).getByText('A bucket shows here once a call this budget counts is made in this window.')).toBeTruthy();
    expect(card('Buckets').contains(none)).toBe(true);
    const calm = (await screen.findByText('No alerts yet')).closest('.empty') as HTMLElement;
    expect(calm.className).toBe('empty sm');
    expect(within(calm).getByText('A line shows here each time this budget passes an alert mark.')).toBeTruthy();
    // Only a call makes a bucket. An alert waits on the budget's marks, which its editor sets: an admin gets that step.
    expect(none.querySelector('a,button')).toBeNull();
    expect(within(calm).getByRole('link', { name: 'Edit the budget' }).getAttribute('href')).toBe('#/budget/tenant-cap?edit');
    cleanup();

    renderWithApp({ hash: '#/budget/tenant-cap', routes: [signedInAs('change'), bare, quiet, ...routes] });
    const read = (await screen.findByText('No alerts yet')).closest('.empty') as HTMLElement;
    await screen.findByText('No buckets yet');
    expect(read.querySelector('a,button')).toBeNull();
  });

  it('draws the burn as the kit\'s line chart in a chart card: the spend, the forecast dashed and the limit, with where it alerts in words', async () => {
    const now = new Date();
    const { calls } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const status = budgetDetails(now).get('fake-a-monthly')!.status;
    const out = status.forecast!.runs_out_at!;
    const chart = await screen.findByRole('img', { name: /^Spend \$4\.10 of \$5\.00 so far this month/ });
    expect(chart.getAttribute('aria-label')).toBe(`Spend $4.10 of $5.00 so far this month; at this rate the limit is reached on ${dateShort(out)}.`);
    // The card is the kit's, titled, with what was spent as its total; the plot and its legend are the kit's too.
    const cc = chart.closest('section.cc') as HTMLElement;
    expect(within(cc).getByRole('heading', { name: 'Spend in this window' })).toBeTruthy();
    expect(cc.querySelector('.cc-v')!.textContent).toBe('$4.10');
    expect(chart.querySelector('path[data-series="spent"]')!.getAttribute('class')).toBe('ch-line ch-s1');
    expect(chart.querySelector('path[data-area="spent"]')).not.toBeNull();
    // The forecast is the dashed, muted line of a comparison.
    expect(chart.querySelector('path[data-series="forecast"]')!.getAttribute('class')).toBe('ch-line ch-compare');
    expect(chart.querySelector('.ch-thr text')!.textContent).toBe('Limit $5.00');
    // No band is drawn from the first alert mark up to the limit: it had no entry in the legend and read as data.
    // The level the budget alerts at is a dashed line of the chart, flat at 80% of the limit and named with its
    // percent in the legend; no line of words over the plot says it again.
    expect(chart.querySelector('.ch-band, .ch-band-t')).toBeNull();
    expect(cc.querySelector('.cc-t p')!.textContent).toMatch(/^Running total since \w+ \d+$/);
    expect(cc.querySelector('.bdt-caption')).toBeNull();
    expect(cc.textContent).not.toMatch(/of the limit/);
    expect(chart.querySelector('path[data-series="alert-0.8"]')!.getAttribute('class')).toBe('ch-line ch-compare');
    expect([...within(cc).getByRole('list', { name: 'Legend' }).querySelectorAll('li')].map((li) => li.textContent)).toEqual(['Spent', 'Forecast', 'Alert at 80%']);
    expect(document.querySelector('.bdt-legend, .bdt-tip, .bdt-chart')).toBeNull();
    // A screen reader gets the values as a table, from the kit: the window's start, now, and the limit when it runs out.
    const rows = chartRows(chart);
    // The level's own column says its amount at every moment: 80% of $5.00.
    expect(new Set(levelRows(chart).map((r) => r.join()))).toEqual(new Set(['$4.00']));
    expect(within(cc).getByRole('table', { name: /^Spend \$4\.10 of \$5\.00 so far this month.*Limit \$5\.00$/ })).toBeTruthy();
    expect(rows[0]).toEqual([dateTime(status.window_start), '$0.00', '']);
    expect(rows.filter((r) => r[1] === '$4.10' && r[2] === '$4.10')).toHaveLength(1);
    expect(rows.find((r) => r[2] === '$5.00')).toEqual([dateTime(out), '', '$5.00']);
    expect(rows.at(-1)).toEqual([dateTime(status.resets_at!), '', '']);
    // The preview asks with the budget's own spec.
    const preview = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview')!;
    expect(JSON.parse(preview.body!)).toMatchObject({ match: { vendor: ['fake-a'] }, limit: 5 });
  });

  it('lists buckets by used share, searches and pages', async () => {
    const { calls, user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await screen.findByRole('table', { name: 'Buckets' });
    expect(bucketLinks()).toEqual(['tenant t-new', 'tenant t-sw', 'tenant t-big']);
    expect(screen.getByText('Showing', { exact: false }).textContent).toBe(CAPTION);
    // Each bucket reads as words, its tenant a link to that tenant's page. In the table the row is the link.
    const caption = screen.getByText('Showing', { exact: false });
    expect([...caption.querySelectorAll('a')].map((e) => [e.textContent, e.getAttribute('href')]))
      .toEqual([['t-big', '#/tenants/t-big'], ['t-new', '#/tenants/t-new'], ['t-sw', '#/tenants/t-sw']]);
    expect(screen.getByRole('table', { name: 'Buckets' }).querySelectorAll('td a, th a a')).toHaveLength(0);

    const search = screen.getByLabelText('Search buckets');
    expect(search.getAttribute('placeholder')).toBe('Search buckets by tenant');
    await user.type(search, 't-new');
    expect(bucketLinks()).toEqual(['tenant t-new']);

    await user.clear(search);
    await user.type(search, 't-zzz{Enter}');
    const said = (text: string) => screen.findByText((_, el) => el?.tagName === 'P' && el.textContent === text);
    expect(await said('No spend in tenant t-zzz this window')).toBeTruthy();
    expect(bucketGets(calls).some((c) => c.query.get('bucket') === 'tenant=t-zzz')).toBe(true);
    // The table's words look up the same kind of bucket.
    await user.clear(search);
    await user.type(search, 'tenant t-yyy{Enter}');
    expect(await said('No spend in tenant t-yyy this window')).toBeTruthy();
    expect(bucketGets(calls).some((c) => c.query.get('bucket') === 'tenant=t-yyy')).toBe(true);
    // "no tenant", as the table writes an empty value, looks up the bucket with no tenant.
    await user.clear(search);
    await user.type(search, 'no tenant{Enter}');
    expect(await said('No spend in no tenant this window')).toBeTruthy();
    expect(bucketGets(calls).some((c) => c.query.get('bucket') === 'tenant=')).toBe(true);

    await user.clear(search);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(bucketLinks()).toHaveLength(5));
    expect(bucketGets(calls).some((c) => c.query.get('cursor') === 'after-3')).toBe(true);
    expect(bucketLinks()).toEqual(['tenant t-new', 'tenant t-sw', 'tenant t-big', 'tenant t-a', 'tenant t-b']);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();

    await user.click(screen.getByRole('link', { name: 'tenant t-a' }));
    expect(location.hash).toBe('#/budget/tenant-cap?bucket=tenant%3Dt-a');
    expect(await screen.findByText('Show all buckets')).toBeTruthy();
    await waitFor(() => expect(bucketGets(calls).some((c) => c.query.get('bucket') === 'tenant=t-a')).toBe(true));
    expect(await screen.findByRole('img', { name: /^Spend \$0\.90 of \$3\.00 in bucket tenant=t-a so far this month/ })).toBeTruthy();
  });

  it('keeps the page, the loaded buckets and the search while a bucket loads', async () => {
    const routes = routesAt();
    const { gate, open } = opened();
    const held = heldDetail(routes, (req) => req.query.get('bucket') === 'tenant=t-a', gate);
    const { calls, user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: [held, ...routes] });
    await screen.findByRole('table', { name: 'Buckets' });
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(bucketLinks()).toHaveLength(5));
    const search = screen.getByLabelText('Search buckets') as HTMLInputElement;
    await user.type(search, 'tenant=');

    await user.click(screen.getByRole('link', { name: 'tenant t-a' }));
    expect(location.hash).toBe('#/budget/tenant-cap?bucket=tenant%3Dt-a');
    // The bucket's answer is held: the page still shows the budget, with every loaded row.
    await settle();
    expect(screen.queryByText('Loading the budget')).toBeNull();
    expect(screen.getByText('Showing', { exact: false }).textContent).toBe(CAPTION);
    expect(bucketLinks()).toHaveLength(5);

    open();
    expect(await screen.findByRole('img', { name: /in bucket tenant=t-a so far/ })).toBeTruthy();
    // The table read the whole budget again; its first page is the same, so the loaded pages stay.
    await waitFor(() => expect(wholeGets(calls)).toHaveLength(2));
    await settle();
    expect(bucketLinks()).toHaveLength(5);
    expect(search.value).toBe('tenant=');

    await user.click(screen.getByRole('link', { name: 'Show all buckets' }));
    await waitFor(() => expect(screen.queryByText('Show all buckets')).toBeNull());
    await settle();
    expect(wholeGets(calls)).toHaveLength(3);
    expect(bucketLinks()).toHaveLength(5);
    // The spec never changed, so the preview was asked once.
    expect(previews(calls)).toHaveLength(1);
  });

  it('reloads after a save and drops a page asked before it', async () => {
    const routes = routesAt();
    const { gate, open } = opened();
    let saved = false;
    // After the save, every bucket's limit is 4.
    const four = (b: BudgetStatus) => (saved ? { ...b, buckets: b.buckets?.map((r) => ({ ...r, limit: 4, used: r.spent / 4 })) } : b);
    const held = heldDetail(routes, (req) => req.query.has('cursor'), gate, four);
    const { calls, user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: [held, ...routes] });
    await screen.findByRole('table', { name: 'Buckets' });
    await user.click(screen.getByRole('button', { name: 'Load more' })); // held until after the save
    await waitFor(() => expect(bucketGets(calls).some((c) => c.query.has('cursor'))).toBe(true));

    await user.click(screen.getByRole('button', { name: 'Edit' }));
    const limit = (await screen.findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement;
    const drawer = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    expect(limit.value).toBe('3');
    await user.clear(limit);
    await user.type(limit, '4');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('button', { name: 'Save budget' });
    saved = true;
    await user.click(within(drawer).getByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget tenant-cap' })).toBeNull());

    // The save reloads the budget and its explain, and the new first page starts the pages again.
    await waitFor(() => expect(wholeGets(calls)).toHaveLength(2));
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/budgets/tenant-cap/explain')).toHaveLength(2);
    const table = screen.getByRole('table', { name: 'Buckets' });
    await waitFor(() => expect(within(table).getAllByText('$4.00')).toHaveLength(3));

    // The page asked before the save lands now: it belongs to the old pages, so it is dropped.
    open();
    await settle();
    expect(bucketLinks()).toEqual(['tenant t-new', 'tenant t-sw', 'tenant t-big']);
    expect((screen.getByRole('button', { name: 'Load more' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('reads the time and the amounts of the moment under the pointer', async () => {
    const now = new Date();
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const chart = await screen.findByRole('img', { name: /^Spend \$4\.10 of \$5\.00/ });
    const hit = chart.querySelector('rect.ch-hit') as SVGRectElement;
    // jsdom lays nothing out: give the plot 100 px from x 0, so x 0 is the window's start and x 100 its end.
    hit.getBoundingClientRect = () => ({ left: 0, width: 100, top: 0, height: 236, right: 100, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    const tip = () => chart.closest('.ch')!.querySelector('.ch-tip.on');
    const status = budgetDetails(now).get('fake-a-monthly')!.status;

    await user.pointer({ target: hit, coords: { clientX: 0 } });
    expect(tip()!.querySelector('.d')!.textContent).toBe(dateTime(status.window_start));
    expect([...tip()!.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['Spent$0.00', 'Alert at 80%$4.00']);

    // The moment the forecast ends: the limit, the day it runs out.
    const rows = chartRows(chart);
    const at = rows.findIndex((r) => r[2] === '$5.00');
    await user.pointer({ target: hit, coords: { clientX: (at / (rows.length - 1)) * 100 } });
    expect(tip()!.querySelector('.d')!.textContent).toBe(dateTime(status.forecast!.runs_out_at!));
    expect([...tip()!.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['Forecast$5.00', 'Alert at 80%$4.00']);

    await user.unhover(hit);
    expect(tip()).toBeNull();
  });

  it('says Used, never Spent, on the page of a budget counted in calls', async () => {
    renderWithApp({ hash: '#/budget/metered-op', routes: routesAt() });
    await screen.findByText('7 calls per month');
    const sum = document.querySelector('.bdt-sum-used') as HTMLElement;
    expect(sum.querySelector('.lb')!.textContent).toBe('Used');
    expect(sum.querySelector('.big')!.textContent).toBe('9 calls');
    const cc = (await screen.findByRole('heading', { name: 'Calls in this window' })).closest('section.cc') as HTMLElement;
    await waitFor(() => expect(within(cc).getByRole('list', { name: 'Legend' }).textContent).toContain('Used'));
    // The page under its header: the crumb line names the Spend section, which is the app's word, not the budget's.
    expect((document.querySelector('.bdt-page')!.textContent ?? '').match(/Spen[dt]/g)).toBeNull();

    // A budget in dollars keeps the word.
    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await screen.findByText('$5.00 per month');
    expect(document.querySelector('.bdt-sum-used .lb')!.textContent).toBe('Spent');
  });

  it('writes the summary as label and value rows beside what was spent, and each tick of its bar says what it marks', async () => {
    renderWithApp({ hash: '#/budget/metered-op', routes: routesAt() });
    await screen.findByText('7 calls per month');
    // The kit's key and value list, its labels in the text face as an alert's panel has them: a label says what its
    // value is, so no value starts with its label's word and none ends in a colon.
    const facts = document.querySelector('.bdt-sum-main dl') as HTMLElement;
    expect(facts.className).toBe('kv plain bdt-facts');
    expect(facts.getAttribute('aria-label')).toBe('Summary');
    await waitFor(() => expect(facts.querySelector('dd')!.textContent).toMatch(/^Calls through bobr/));
    const rows = [...facts.querySelectorAll('dt')].map((dt) => [dt.textContent, dt.nextElementSibling!.textContent]);
    expect(rows).toEqual([
      ['Counts', expect.stringMatching(/^Calls through bobr to a vendor with operation support\.classify, month of \w+ \d{4}, UTC$/)],
      ['Limit', '7 calls per month'],
      ['Window', 'Month, UTC'],
      ['Resets', expect.stringMatching(/^\w+ 1, 00:00 UTC$/)],
    ]);
    expect(document.querySelector('.bdt-sum-main ul, .bdt-sum-main > p')).toBeNull();
    const bar = screen.getByRole('meter', { name: 'metered-op used' }).closest('.bud-bar') as HTMLElement;
    expect([...bar.querySelectorAll('.mtr-tick')].map((t) => t.getAttribute('title'))).toEqual(['Alerts at 50% of the limit', 'Alerts at 80% of the limit']);
    // 9 of 7 calls: the bar stands for all nine, and the limit is marked where it was passed.
    expect([Math.round(parseFloat(bar.querySelector<HTMLElement>('.mtr-cap')!.style.left)), bar.querySelector('.mtr-cap')!.getAttribute('title')]).toEqual([78, 'The limit, 7 calls']);
    // The line under the bar writes the percent, so the bar has none beside it.
    expect(document.querySelector('.bdt-sum-used .bud-pct')).toBeNull();
    expect(document.querySelector('.bdt-sum-used .dl')!.textContent).toBe('129% of 7 calls used');
  });

  it('a summary with four facts has no side taller than the other: the bar and its line stand at the foot of the card, beside the last fact', async () => {
    // tenant-cap switches model when spent, so it has a fourth fact and its left side is the taller one.
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await waitFor(() => expect(document.querySelectorAll('.bdt-facts dt')).toHaveLength(5));
    expect([document.querySelector('.bdt-facts dt:nth-last-child(2)')!.textContent, document.querySelector('.bdt-facts dd:last-child')!.textContent]).toEqual(['When spent', 'Calls run on small-1']);
    // The figure stays at the top, beside the sentence; the bar and the line under it are one block, the side's last.
    const used = document.querySelector<HTMLElement>('.bdt-sum-used')!;
    expect([...used.children].map((c) => c.className)).toEqual(['lb', 'big', 'bdt-sum-foot']);
    const foot = used.querySelector<HTMLElement>('.bdt-sum-foot')!;
    expect(within(foot).getByRole('meter', { name: 'tenant-cap used' })).toBeTruthy();
    expect(foot.lastElementChild!.className).toBe('dl');
    // jsdom lays nothing out, so the sheet says the rest: the side is a column as tall as the card's row, and the
    // block takes the room that is left above it. A side that is the taller one is as it was.
    const css = await cssOf('budget.css');
    expect(css).toMatch(/\.bdt \.bdt-sum-used\{display:flex;flex-direction:column\}/);
    expect(css).toMatch(/\.bdt \.bdt-sum-foot\{margin-top:auto\}/);
    expect(/\.bdt \.bdt-sum\{([^}]*)\}/.exec(css)![1]).not.toMatch(/align-items/);
  });

  it('shows the alert timeline with delivery state', async () => {
    const now = new Date();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const timeline = await screen.findByRole('list', { name: 'Alert timeline' });
    expect(within(timeline).getByText('Reached 80%')).toBeTruthy();
    expect(within(timeline).getByText(/^Delivered /)).toBeTruthy();
    expect(within(timeline).getByText('$4.00 of $5.00')).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/watch', routes: routesAt(now) });
    const watch = await screen.findByRole('list', { name: 'Alert timeline' });
    // watch counts tokens, which are used up, not spent.
    expect(within(watch).getByText('Used up')).toBeTruthy();
    expect(within(watch).queryByText('Spent')).toBeNull();
    await waitFor(() => expect(within(watch).getByText('No one was notified: the budget names no channel.')).toBeTruthy()); // watch names no channel
    // What the budget did then is a chip, worded as its type is everywhere.
    expect(within(watch).getByText('Observe').className).toBe('chip sm');
    expect(watch.querySelector('.pill')).toBeNull();

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    const cap = await screen.findByRole('list', { name: 'Alert timeline' });
    expect(within(cap).getByText('Switched: calls run on small-1')).toBeTruthy();
    expect(within(cap).getByText('Blocked a call')).toBeTruthy();
    const tenant = within(cap).getAllByRole('link', { name: 't-new' })[0];
    expect([tenant.parentElement?.textContent, tenant.getAttribute('href')]).toEqual(['tenant t-new', '#/tenants/t-new']);
    expect(within(cap).queryByText('tenant=t-new')).toBeNull();

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const fc = await screen.findByRole('list', { name: 'Alert timeline' });
    const out = budgetDetails(now).get('fc')!.status.forecast!.runs_out_at!;
    expect(within(fc).getByText(`Forecast: runs out on ${dateShort(out)}`)).toBeTruthy();
    expect(within(fc).queryByText(/^Reached /)).toBeNull(); // 60% used, its lines are at 70% and 90%
    await waitFor(() => expect(within(fc).getAllByText('No one was notified: the budget names no channel.')).toHaveLength(1));
  });

  it("ends an alert that reached no one with the link that opens the budget's editor on its channels, for an admin", async () => {
    const { user } = renderWithApp({ hash: '#/budget/watch', routes: routesAt() });
    const line = await screen.findByText('No one was notified: the budget names no channel.');
    const name = within(line).getByRole('link', { name: 'Name a channel' });
    expect(line.textContent).toBe('No one was notified: the budget names no channel. Name a channel');
    expect(name.getAttribute('href')).toBe('#/budget/watch?edit=notify');
    // The editor opens with the focus in the field that names the channels, not in the form's first field.
    await user.click(name);
    const drawer = await screen.findByRole('dialog', { name: 'budget watch' });
    const field = await within(drawer).findByLabelText(/^Send alerts to/);
    await waitFor(() => expect(document.activeElement).toBe(field));
    expect(field.closest('[data-field]')!.getAttribute('data-field')).toBe('notify');

    // A role that may not edit the budget reads the line, with no link.
    cleanup();
    renderWithApp({ hash: '#/budget/watch', routes: [signedInAs('change'), ...routesAt()] });
    const plain = await screen.findByText('No one was notified: the budget names no channel.');
    expect(plain.textContent).toBe('No one was notified: the budget names no channel.');
    expect(within(plain).queryByRole('link')).toBeNull();

    // An alert that was delivered, or one whose budget names a channel, has no such link.
    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await within(await screen.findByRole('list', { name: 'Alert timeline' })).findByText(/^Delivered /);
    expect(screen.queryByRole('link', { name: 'Name a channel' })).toBeNull();
  });

  it('fires a demo threshold alert only on one of its budget alert lines, once crossed', () => {
    const now = new Date();
    const details = budgetDetails(now);
    for (const a of budgetAlerts(now, details).filter((x) => x.kind === 'threshold')) {
      expect(ticks(details.get(a.budget)!.status.spec), a.budget).toContain(a.fraction);
      expect(a.spent, a.budget).toBeGreaterThanOrEqual(a.fraction * a.limit);
    }
  });

  it('shows explain with no drift as a sentence, the SQL folded away, and copies the SQL', async () => {
    const now = new Date();
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    // A count that matches is plain text, not a colored paragraph: only a count that is apart is a warning.
    expect((await screen.findByText(NO_DRIFT)).className).toBe('bdt-drift');
    expect(await cssOf('budget.css')).not.toMatch(/bdt-drift[^{]*\{[^}]*green/);
    const explain = card('Explain');
    expect(within(explain).queryByText('Counter')).toBeNull();
    expect(within(explain).queryByText('Ledger sum')).toBeNull();
    // The fold is the kit's: a section whose title is a button, closed until asked for.
    expect(explain.querySelector('details')).toBeNull();
    const toggle = within(explain).getByRole('button', { name: 'The query behind the sum' });
    const fold = toggle.closest('section.fsec.fold') as HTMLElement;
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(fold.classList.contains('closed')).toBe(true);
    await user.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(fold.classList.contains('closed')).toBe(false);
    expect(within(fold).getByText('Anyone with read access to the database can run this query.')).toBeTruthy();
    const sql = budgetDetails(now).get('fake-a-monthly')!.explain.sql;
    expect(fold.querySelector('pre.mono')?.textContent).toBe(sql);

    // user-event puts its own clipboard on navigator; watch its writeText.
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined);
    await user.click(within(explain).getByRole('button', { name: 'Copy SQL' }));
    expect(write).toHaveBeenCalledWith(sql);
    // It says so in a toast, not in a line of the card.
    expect((await screen.findByText('Copied the query.')).closest('.toasts')).not.toBeNull();
    expect(within(explain).queryByRole('status')).toBeNull();

    // A clipboard that refuses: the SQL is selected instead.
    write.mockRejectedValue(new Error('denied'));
    await user.click(within(explain).getByRole('button', { name: 'Copy SQL' }));
    expect((await screen.findByText('Selected the query, so copy it with your keyboard.')).closest('.toasts')).not.toBeNull();
    expect(window.getSelection()?.rangeCount).toBe(1);

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const { explain: fc, status: fcStatus } = budgetDetails(now).get('fc')!;
    const fmt = (n: number) => amountOf(fcStatus.spec.metric, n);
    expect(fc.drift).toBe(0.5);
    expect(await screen.findByText(`bobr's running count is ${fmt(fc.counter)}, and a fresh sum of the calls it counts is ${fmt(fc.ledger)}: `
      + '$0.50 apart. The daily check recounts it.')).toBeTruthy();
    expect(screen.queryByText(/matches a fresh sum/)).toBeNull();
  });

  it('shows the bounds for a hard budget only', async () => {
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    expect(await screen.findByText('Can go over by about $0.12 (tries in flight: 4)')).toBeTruthy();
    expect(screen.getByText("Can refuse up to $0.30 early (other processes' unused leases)")).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await screen.findByText('$5.00 per month');
    expect(screen.queryByRole('heading', { name: 'Bounds' })).toBeNull();
    expect(screen.queryByText(/^Can go over/)).toBeNull();
  });

  it('shows the untrusted spend, muted when it is 0', async () => {
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    const line = await screen.findByText('$0.20 in rows other apps posted. They never count toward this budget.');
    expect(line.className).toBe('bdt-line');

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    const zero = await screen.findByText('$0.00 in rows other apps posted. They never count toward this budget.');
    expect(zero.className).toBe('bdt-line muted');

    cleanup();
    renderWithApp({ hash: '#/budget/metered-op', routes: routesAt() });
    await screen.findByText('7 calls per month');
    expect(screen.queryByRole('heading', { name: 'Untrusted spend' })).toBeNull();
  });

  it("titles the chart by what the budget counts, draws the limit in the budget's tone, and expands to a dashboard chart", async () => {
    const now = new Date();
    // metered-op counts calls and is soft: the chart is titled Calls, and its limit's line is amber.
    renderWithApp({ hash: '#/budget/metered-op', routes: routesAt(now) });
    const calls = (await screen.findByRole('heading', { name: 'Calls in this window' })).closest('section.cc') as HTMLElement;
    expect(screen.queryByRole('heading', { name: 'Spend in this window' })).toBeNull();
    expect(limitTone(calls)).toBe('amber');
    const status = budgetDetails(now).get('metered-op')!.status;
    expect(calls.querySelector('.cc-t p')!.textContent).toBe(`Running total since ${MONTHS[new Date(status.window_start).getUTCMonth()]} 1`);
    // Its two alert levels are two dashed lines of the chart, each named with its percent; no line of words says them.
    expect(calls.querySelector('.bdt-caption')).toBeNull();
    expect([...calls.querySelectorAll('path[data-series^="alert-"]')].map((p) => [p.getAttribute('data-series'), p.getAttribute('class')]))
      .toEqual([['alert-0.5', 'ch-line ch-compare'], ['alert-0.8', 'ch-line ch-compare']]);
    expect(within(calls).getByRole('list', { name: 'Legend' }).textContent).toContain('Alert at 50%Alert at 80%');
    // Expand opens the same count large: calls, of the operation it counts, over the window so far.
    const expand = within(calls).getByRole('link', { name: 'Expand Calls in this window' });
    const to = new URLSearchParams(expand.getAttribute('href')!.split('?')[1]);
    expect(expand.getAttribute('href')!.startsWith('#/dashboards')).toBe(true);
    expect([to.get('measure'), to.get('by'), to.get('since')]).toEqual(['calls', 'operation', status.window_start.replace(/\.\d+Z$/, 'Z')]);
    expect(decodeURIComponent(expand.getAttribute('href')!)).toContain('operation:support.classify');
    // The tone is the kit's threshold's own (warn): the sheet restyles no part of the chart.
    expect(await cssOf('budget.css')).not.toMatch(/\.ch-/);

    // tenant-cap is hard and switches model: it does not block, so its line is amber too. A budget in dollars is Spend.
    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    const spend = (await screen.findByRole('heading', { name: 'Spend in this window' })).closest('section.cc') as HTMLElement;
    expect(limitTone(spend)).toBe('amber');
    const exp = new URLSearchParams(within(spend).getByRole('link', { name: 'Expand Spend in this window' }).getAttribute('href')!.split('?')[1]);
    // It splits by tenant: a line a tenant, of the bucket the chart shows.
    expect([exp.get('measure'), exp.get('by')]).toEqual(['cost_usd', 'tenant']);

    // watch counts tokens: no one measure of a dashboard adds them up, so its chart has no expand.
    cleanup();
    renderWithApp({ hash: '#/budget/watch', routes: routesAt(now) });
    const tokens = (await screen.findByRole('heading', { name: 'Tokens in this window' })).closest('section.cc') as HTMLElement;
    expect(within(tokens).queryByRole('link', { name: /^Expand/ })).toBeNull();
  });

  it('draws the limit of a budget that blocks in red, the kit\'s own', async () => {
    const hard: FixtureRoute = {
      method: 'GET', path: '/admin/v1/budgets/fake-a-monthly',
      reply: () => { const st = budgetDetails().get('fake-a-monthly')!.status; return { body: { ...st, spec: { ...st.spec, hard: true } } }; },
    };
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [hard, ...routesAt()] });
    const card = (await screen.findByRole('heading', { name: 'Spend in this window' })).closest('section.cc') as HTMLElement;
    expect(limitTone(card)).toBe('red');
  });

  it('leaves out what is not built yet', async () => {
    renderWithApp({
      hash: '#/budget/fake-a-monthly',
      routes: [
        notBuilt('GET', /^\/admin\/v1\/budgets\/[^/]+\/explain$/, 'GET /admin/v1/budgets/{name}/explain'),
        notBuilt('GET', '/admin/v1/budget-alerts', 'GET /admin/v1/budget-alerts'),
        notBuilt('POST', '/admin/v1/budget-preview', 'POST /admin/v1/budget-preview'),
        ...routesAt(),
      ],
    });
    expect(await screen.findByText('Explain is not available yet')).toBeTruthy();
    expect(await screen.findByText('Alerts are not available yet')).toBeTruthy();
    expect(await screen.findByText(/^The daily burn is not available yet/)).toBeTruthy();
    expect(screen.getByText('$5.00 per month')).toBeTruthy();
    // The sentence falls back to the scope and window in words.
    expect(document.querySelector('.bdt-sentence')!.textContent).toBe('Vendor fake-a, each month');
    // Without the days the line runs straight from the window's start to now: each step adds the same amount.
    const chart = screen.getByRole('img', { name: /^Spend \$4\.10 of \$5\.00/ });
    expect(chart.querySelector('path[data-series="spent"]')).not.toBeNull();
    const spent = chartRows(chart).map((r) => r[1]).filter(Boolean).map((v) => Number(v.slice(1)));
    expect(spent[0]).toBe(0);
    expect(spent.at(-1)).toBe(4.1);
    const steps = spent.slice(2).map((v, i) => v - spent[i + 1]);
    expect(Math.max(...steps) - Math.min(...steps)).toBeLessThan(0.03);
  });

  it('shows a failed section with a retry and keeps the rest', async () => {
    let fail = true;
    const { user } = renderWithApp({
      hash: '#/budget/fake-a-monthly',
      routes: [
        {
          method: 'GET', path: '/admin/v1/budget-alerts',
          reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the alerts did not load' } } } : { body: { alerts: [], next_before: 0 } }),
        },
        ...routesAt(),
      ],
    });
    expect(await screen.findByText('the alerts did not load')).toBeTruthy();
    expect(await screen.findByText(NO_DRIFT)).toBeTruthy();
    fail = false;
    await user.click(within(card('Alerts')).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No alerts yet')).toBeTruthy();
  });

  it('says when the budget does not exist', async () => {
    renderWithApp({ hash: '#/budget/nope', routes: routesAt() });
    expect(await screen.findByText('No budget named nope')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All budgets' }).getAttribute('href')).toBe('#/budgets');
    expect(screen.getByText('It may have been renamed or deleted.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All budgets' }).className).toBe('btn out');
    expect(screen.getByText('No budget named nope').closest('.empty')!.querySelector('.empty-i svg')).not.toBeNull();
    expect(screen.queryByRole('heading', { name: 'Alerts' })).toBeNull();
  });

  it('goes to the list from #/budget with no name, and asks for no budget', async () => {
    for (const hash of ['#/budget', '#/budget/']) {
      const { calls } = renderWithApp({ hash, routes: routesAt() });
      await waitFor(() => expect(window.location.hash).toBe('#/budgets'));
      expect(await screen.findByRole('table', { name: 'Budgets' })).toBeTruthy();
      expect(screen.queryByText(/^No budget named/)).toBeNull();
      // The list reads the budgets; nothing reads one budget, its alerts or its explain.
      expect(calls.filter((c) => /^\/admin\/v1\/(budgets\/|budget-)/.test(c.path)).map((c) => `${c.method} ${c.path}`)).toEqual([]);
      cleanup();
    }
  });

  it('decodes the name once, so a % in the address names a budget', async () => {
    const { calls } = renderWithApp({ hash: '#/budget/100%25', routes: routesAt() });
    expect(await screen.findByText('No budget named 100%')).toBeTruthy();
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/budgets/100%25')).toBe(true);
  });

  it('edits from the detail for an admin only', async () => {
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    expect(await screen.findByRole('dialog', { name: 'budget fake-a-monthly' })).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: [signedInAs('read'), ...routesAt()] });
    expect(await screen.findByText('$5.00 per month')).toBeTruthy();
    expect(await screen.findByText(NO_DRIFT)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('keeps the editor in the address, so a reload keeps the sheet and closing it leaves the address of the page', async () => {
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    expect(window.location.hash).toBe('#/budget/fake-a-monthly?edit');
    const drawer = await screen.findByRole('dialog', { name: 'budget fake-a-monthly' });
    await screen.findByRole('spinbutton', { name: 'Limit' });
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget fake-a-monthly' })).toBeNull());
    expect(window.location.hash).toBe('#/budget/fake-a-monthly');

    // The address alone opens it: a reload, a link someone sent.
    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly?edit', routes: routesAt() });
    expect(await screen.findByRole('dialog', { name: 'budget fake-a-monthly' })).toBeTruthy();
    expect(((await screen.findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement).value).toBe('5');

    // With a bucket shown, the bucket stays in the address while the editor is open and after it closes.
    cleanup();
    const again = renderWithApp({ hash: '#/budget/tenant-cap?bucket=tenant%3Dt-big', routes: routesAt() });
    await again.user.click(await screen.findByRole('button', { name: 'Edit' }));
    expect(window.location.hash).toBe('#/budget/tenant-cap?bucket=tenant%3Dt-big&edit');
    const second = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    await screen.findByRole('spinbutton', { name: 'Limit' });
    await again.user.click(within(second).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(window.location.hash).toBe('#/budget/tenant-cap?bucket=tenant%3Dt-big'));
    expect(screen.getByText('Show all buckets')).toBeTruthy();

    // Someone who may not edit gets the page, not the editor, whatever the address says.
    cleanup();
    renderWithApp({ hash: '#/budget/fake-a-monthly?edit', routes: [signedInAs('read'), ...routesAt()] });
    expect(await screen.findByText('$5.00 per month')).toBeTruthy();
    expect(await screen.findByText(NO_DRIFT)).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // Opening the editor is a step of the history, so Back closes it. Closing it undoes that step: the app goes back to
  // the page Edit was pressed on, so the history is as it was before, and one Back leaves the page.
  it.each(['Cancel', 'Close', 'Escape', 'a save'])('closes the editor Edit opened by going back on %s: one Back then leaves the page', async (leave) => {
    // From the list to the page: the history holds the list, then the page.
    const { user } = renderWithApp({ hash: '#/budgets', routes: routesAt() });
    await user.click(await screen.findByRole('link', { name: 'tenant-cap' }));
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    expect(window.location.hash).toBe('#/budget/tenant-cap?edit');
    const drawer = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    const limit = (await screen.findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement;
    const entries = history.length;
    if (leave === 'a save') {
      await user.clear(limit);
      await user.type(limit, '4');
      await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
      await user.click(await within(drawer).findByRole('button', { name: 'Save budget' }));
    } else if (leave === 'Escape') await user.keyboard('{Escape}');
    else await user.click(within(drawer).getByRole('button', { name: leave }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget tenant-cap' })).toBeNull());
    expect(window.location.hash).toBe('#/budget/tenant-cap');
    // No entry was added, and the page is in the history once: Back does not land on a second copy of it.
    expect(history.length).toBe(entries);
    await back();
    expect(window.location.hash).toBe('#/budgets');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(history.length).toBe(entries);
  });

  it('closes an editor the address alone opened in place of its entry: Back skips the editor', async () => {
    // From the list straight to the editor's address, as a link to it goes: the page was never under it.
    const { user } = renderWithApp({ hash: '#/budgets', routes: routesAt() });
    await screen.findByRole('link', { name: 'tenant-cap' });
    act(() => {
      window.location.hash = '#/budget/tenant-cap?edit';
    });
    await screen.findByRole('spinbutton', { name: 'Limit' });
    const drawer = screen.getByRole('dialog', { name: 'budget tenant-cap' });
    const entries = history.length;
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget tenant-cap' })).toBeNull());
    expect([window.location.hash, history.length]).toEqual(['#/budget/tenant-cap', entries]);
    await back();
    expect(window.location.hash).toBe('#/budgets');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('Back closes the open editor', async () => {
    const { user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    await screen.findByRole('spinbutton', { name: 'Limit' });
    await back();
    expect(window.location.hash).toBe('#/budget/tenant-cap');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it("puts the list in the place of a deleted budget's editor, so Back does not open an editor on a budget that is gone", async () => {
    const { user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await screen.findByRole('spinbutton', { name: 'Limit' });
    const drawer = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    const entries = history.length;
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete budget' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Delete budget tenant-cap?' })).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(window.location.hash).toBe('#/budgets'));
    expect(history.length).toBe(entries);
    await back();
    expect(window.location.hash).toBe('#/budget/tenant-cap');
    // The page of the budget, which says it is gone once the server does; no editor.
    await settle();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('draws the buckets as the kit\'s brief table: a row opens its bucket, the open one is marked, and a bar is the color of its state', async () => {
    renderWithApp({ hash: '#/budget/tenant-cap?bucket=tenant%3Dt-big', routes: routesAt() });
    const table = await screen.findByRole('table', { name: 'Buckets' });
    expect(table.className).toContain('dtbl brief');
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['State', 'Bucket', 'Spent', 'Limit', 'Used']);
    // The percent beside a bucket's bar is the bar's own, as on the Budgets list.
    expect(within(table).getByRole('link', { name: 'tenant t-big' }).closest('tr')!.querySelector('.bud-meter > .bud-pct')!.textContent).toBe('80%');
    expect(document.querySelector('.bdt-pct')).toBeNull();
    const row = within(table).getByRole('link', { name: 'tenant t-big' }).closest('tr') as HTMLElement;
    expect(within(table).getByRole('link', { name: 'tenant t-big' }).getAttribute('href')).toBe('#/budget/tenant-cap?bucket=tenant%3Dt-big');
    expect(row.getAttribute('aria-current')).toBe('true');
    expect(within(table).getAllByRole('row').filter((r) => r.getAttribute('aria-current')).length).toBe(1);
    // t-big spent $2.40 of $3.00: exactly at its 80% mark, a hair under it in floating point. The server says
    // alert, and the bar, grey as every bar, has an amber end as the mark beside it is amber.
    expect(within(row).getByRole('img', { name: 'Alert' }).getAttribute('data-tone')).toBe('warn');
    const meter = within(row).getByRole('meter', { name: 'tenant=t-big used' });
    expect(meter.getAttribute('aria-valuetext')).toBe('80% used');
    const fills = (m: HTMLElement) => [...m.closest('.bud-bar')!.querySelectorAll('.mtr-fill')].map((f) => f.className);
    expect(fills(meter)).toEqual(['mtr-fill warn', 'mtr-fill']);
    // The summary's bar, of the bucket shown, says the same.
    expect(fills(screen.getByRole('meter', { name: 'tenant-cap used' }))).toEqual(['mtr-fill warn', 'mtr-fill']);
    // A bucket over its limit has the failing color past its mark, as a bar over its limit has on the Budgets list,
    // though the budget lets its calls through, which the amber mark beside the bar says.
    const over = within(table).getByRole('link', { name: 'tenant t-new' }).closest('tr') as HTMLElement;
    expect(within(over).getByRole('img', { name: 'Over, not blocking' }).getAttribute('data-tone')).toBe('warn');
    expect(fills(within(over).getByRole('meter', { name: 'tenant=t-new used' }))).toEqual(['mtr-fill fail', 'mtr-fill']);
    // On a phone a row is one line: the mark, the name and what it spent; the limit and the bar are a wide screen's.
    const cells = [...row.querySelectorAll('td, th')].map((c) => c.className);
    expect(cells.filter((c) => c.includes('hide-phone'))).toHaveLength(2);
    expect(cells[2]).toContain('dtbl-aside');
    // The search is the kit's field, in the text font.
    const search = screen.getByLabelText('Search buckets');
    expect(search.closest('.srch')).not.toBeNull();
    expect(search.className).not.toContain('mono');
  });

  it('deletes the budget from its page and goes back to the list', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await screen.findByRole('spinbutton', { name: 'Limit' });
    const drawer = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete budget' }));
    const dialog = await screen.findByRole('dialog', { name: 'Delete budget tenant-cap?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(window.location.hash).toBe('#/budgets'));
    const del = calls.find((c) => c.method === 'DELETE')!;
    expect(del.path).toBe('/admin/v1/objects/budget/tenant-cap');
    expect(del.headers['X-Bobr-Reason']).toBeUndefined();
    expect(del.query.get('expected_version')).toBe('2');
    expect(await screen.findByRole('link', { name: 'fake-a-monthly' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'tenant-cap' })).toBeNull();
  });

  it('stays on the page after a save, and after a delete bobr refuses', async () => {
    const routes = routesAt();
    const stale: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/objects/budget/tenant-cap',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'budget tenant-cap is at version 3, not 2' } } }),
    };
    const { user, calls } = renderWithApp({ hash: '#/budget/tenant-cap', routes: [stale, ...routes] });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const limit = (await screen.findByRole('spinbutton', { name: 'Limit' })) as HTMLInputElement;
    let drawer = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    await user.clear(limit);
    await user.type(limit, '4');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget tenant-cap' })).toBeNull());
    expect(window.location.hash).toBe('#/budget/tenant-cap');

    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await screen.findByRole('spinbutton', { name: 'Limit' });
    drawer = await screen.findByRole('dialog', { name: 'budget tenant-cap' });
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete budget' }));
    const dialog = await screen.findByRole('dialog', { name: 'Delete budget tenant-cap?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect(await within(dialog).findByText(/at version 3, not 2/)).toBeTruthy();
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(1);
    expect(window.location.hash).toBe('#/budget/tenant-cap?edit');
    expect(screen.getByRole('dialog', { name: 'budget tenant-cap' })).toBeTruthy();
  });
});
