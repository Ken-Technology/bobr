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
    expect(await screen.findByText('Limit $5.00 per month')).toBeTruthy();
    expect(await screen.findByText(/^Dollars of calls through bobr with vendor fake-a, month of \w+ \d{4}, UTC$/)).toBeTruthy();
    expect(screen.getByText('Window: month, UTC')).toBeTruthy();
    const resets = new Date(budgetDetails(now).get('fake-a-monthly')!.status.resets_at!);
    expect(screen.getByText(`Resets ${MONTHS[resets.getUTCMonth()]} 1, 00:00 UTC`)).toBeTruthy();
    expect(screen.getByText('82% of $5.00 used')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'fake-a-monthly' })).toBeTruthy();
    expect(screen.getByText('Soft', { selector: '.bdt-badges *' }).className).toBe('chip sm ol');
    expect(screen.getByText('Alert', { selector: '.bdt-badges .bud-st' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Budgets', current: false }).getAttribute('href')).toBe('#/budgets');
    const current = [...document.querySelectorAll('a[aria-current="page"]')];
    expect(current.length).toBeGreaterThan(0);
    expect(current.every((a) => a.getAttribute('href') === '#/spend' && a.textContent === 'Spend')).toBe(true);
    expect(screen.queryByText(/^When spent/)).toBeNull();

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    expect(await screen.findByText('When spent, calls run on small-1')).toBeTruthy();
    expect(screen.getByText('Limit $3.00 per bucket')).toBeTruthy();
    expect(screen.getByText('Hard', { selector: '.bdt-badges *' }).className).toBe('chip sm ol');

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const fc = budgetDetails(now).get('fc')!.status.spec;
    expect(await screen.findByText(`Window: total since ${dayIn(fc.starts_at!, fc.timezone)}`)).toBeTruthy();
    expect(screen.getByText('Limit $500.00 in total')).toBeTruthy();
    expect(screen.queryByText(/^Resets/)).toBeNull();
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
    expect(screen.getAllByText('Over, not blocking', { selector: '.bdt-s .bud-st' }).length).toBeGreaterThan(0);
    expect(document.querySelector('.bud-fill.fail')).toBeNull();
    expect(document.querySelector('.bdt [data-tone="fail"]')).toBeNull();
  });

  it('opens with the new header: the crumb to Budgets, the state and the type beside the title, Edit as the one filled button', async () => {
    renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt() });
    await screen.findByText('Limit $5.00 per month');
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
    // Violet is left for the open bucket's row alone: the selection.
    expect(css.match(/var\(--violet\)/g)).toHaveLength(1);
    expect(css).toMatch(/\.bdt \.g-burn\{[^}]*stroke:var\(--series-1\)/);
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
    // Nothing a person can press makes a bucket or an alert: neither state has an action.
    expect(none.querySelector('a,button') ?? calm.querySelector('a,button')).toBeNull();
  });

  it('draws the burn chart with the forecast', async () => {
    const now = new Date();
    const { calls } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const out = budgetDetails(now).get('fake-a-monthly')!.status.forecast!.runs_out_at!;
    const chart = await screen.findByRole('img', { name: /^Spend \$4\.10 of \$5\.00 so far this month/ });
    expect(chart.getAttribute('aria-label')).toBe(`Spend $4.10 of $5.00 so far this month; at this rate the limit is reached on ${dateShort(out)}.`);
    expect(chart.querySelectorAll('path.g-burn')).toHaveLength(1);
    expect(chart.querySelectorAll('path[stroke-dasharray]')).toHaveLength(1);
    expect(chart.querySelectorAll('path:not([stroke-dasharray]):not(.g-area)')).toHaveLength(1);
    expect(chart.querySelector('.g-limit-t')?.textContent).toBe('limit');
    // The preview asks with the budget's own spec, and its days and crossing time join the line.
    await waitFor(() => expect(chart.querySelector('path.g-burn')!.getAttribute('d')!.split('L').length).toBeGreaterThan(2));
    const preview = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview')!;
    expect(JSON.parse(preview.body!)).toMatchObject({ match: { vendor: ['fake-a'] }, limit: 5 });
  });

  it('lists buckets by used share, searches and pages', async () => {
    const { calls, user } = renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt() });
    await screen.findByRole('table', { name: 'Buckets' });
    expect(bucketLinks()).toEqual(['tenant t-new', 'tenant t-sw', 'tenant t-big']);
    expect(screen.getByText('Showing', { exact: false }).textContent).toBe(CAPTION);
    // Each bucket reads as words, its value in mono: tenant `t-new`.
    const caption = screen.getByText('Showing', { exact: false });
    expect([...caption.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['t-big', 't-new', 't-sw']);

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

  it('shows the time and amount of the nearest point under the pointer', async () => {
    const now = new Date();
    const { user } = renderWithApp({ hash: '#/budget/fake-a-monthly', routes: routesAt(now) });
    const chart = await screen.findByRole('img', { name: /^Spend \$4\.10 of \$5\.00/ });
    const hit = chart.querySelector('rect.bdt-hit') as SVGRectElement;
    // jsdom lays nothing out: give the plot 100 px from x 0, so x 0 is the window's start and x 100 its end.
    hit.getBoundingClientRect = () => ({ left: 0, width: 100, top: 0, height: 236, right: 100, bottom: 236, x: 0, y: 0, toJSON: () => ({}) });
    const tip = () => document.querySelector('.bdt-tip.on');
    const status = budgetDetails(now).get('fake-a-monthly')!.status;

    await user.pointer({ target: hit, coords: { clientX: 0 } });
    expect(tip()!.querySelector('.d')!.textContent).toBe(dateTime(status.window_start));
    expect(tip()!.querySelector('.r')!.textContent).toBe('Spent$0.00');

    // The window's end is nearest the forecast's end: the limit, the day it runs out.
    await user.pointer({ target: hit, coords: { clientX: 100 } });
    expect(tip()!.querySelector('.d')!.textContent).toBe(dateTime(status.forecast!.runs_out_at!));
    expect(tip()!.querySelector('.r')!.textContent).toBe('Forecast$5.00');

    await user.unhover(hit);
    expect(tip()).toBeNull();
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
    expect(within(watch).getByText('Spent')).toBeTruthy();
    await waitFor(() => expect(within(watch).getByText('Kept, no channel named')).toBeTruthy()); // watch names no channel
    expect(within(watch).getByText('observe')).toBeTruthy();

    cleanup();
    renderWithApp({ hash: '#/budget/tenant-cap', routes: routesAt(now) });
    const cap = await screen.findByRole('list', { name: 'Alert timeline' });
    expect(within(cap).getByText('Switched: calls run on small-1')).toBeTruthy();
    expect(within(cap).getByText('Blocked a call')).toBeTruthy();
    expect(within(cap).getAllByText('t-new', { selector: '.mono' }).map((e) => e.parentElement?.textContent)).toContain('tenant t-new');
    expect(within(cap).queryByText('tenant=t-new')).toBeNull();

    cleanup();
    renderWithApp({ hash: '#/budget/fc', routes: routesAt(now) });
    const fc = await screen.findByRole('list', { name: 'Alert timeline' });
    const out = budgetDetails(now).get('fc')!.status.forecast!.runs_out_at!;
    expect(within(fc).getByText(`Forecast: runs out on ${dateShort(out)}`)).toBeTruthy();
    expect(within(fc).queryByText(/^Reached /)).toBeNull(); // 60% used, its lines are at 70% and 90%
    await waitFor(() => expect(within(fc).getAllByText('Kept, no channel named')).toHaveLength(1));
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
    expect(await screen.findByText(NO_DRIFT)).toBeTruthy();
    const explain = card('Explain');
    expect(within(explain).queryByText('Counter')).toBeNull();
    expect(within(explain).queryByText('Ledger sum')).toBeNull();
    const fold = explain.querySelector('details') as HTMLDetailsElement;
    expect(fold.open).toBe(false);
    const summary = fold.querySelector('summary')!;
    expect(summary.textContent).toBe('The query behind the sum');
    await user.click(summary);
    expect(fold.open).toBe(true);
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
    await screen.findByText('Limit $5.00 per month');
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
    await screen.findByText('Limit 7 calls per month');
    expect(screen.queryByRole('heading', { name: 'Untrusted spend' })).toBeNull();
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
    expect(screen.getByText('Limit $5.00 per month')).toBeTruthy();
    // The sentence falls back to the scope and window in words.
    expect(screen.getByText('Counts vendor fake-a, each month')).toBeTruthy();
    const chart = screen.getByRole('img', { name: /^Spend \$4\.10 of \$5\.00/ });
    expect(chart.querySelector('path.g-burn')!.getAttribute('d')!.split('L')).toHaveLength(2);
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

  it('asks for nothing at #/budget with no name', async () => {
    for (const hash of ['#/budget', '#/budget/']) {
      const { calls } = renderWithApp({ hash, routes: routesAt() });
      expect(await screen.findByText('No budget named')).toBeTruthy();
      expect(screen.getByRole('link', { name: 'All budgets' }).getAttribute('href')).toBe('#/budgets');
      expect(calls.filter((c) => c.path.startsWith('/admin/v1/budget')).map((c) => `${c.method} ${c.path}`)).toEqual([]);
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
    expect(await screen.findByText('Limit $5.00 per month')).toBeTruthy();
    expect(await screen.findByText(NO_DRIFT)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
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
    expect(window.location.hash).toBe('#/budget/tenant-cap');
    expect(screen.getByRole('dialog', { name: 'budget tenant-cap' })).toBeTruthy();
  });
});
