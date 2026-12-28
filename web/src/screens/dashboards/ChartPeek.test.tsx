// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiRequest } from '../../api/client';
import type { CallRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import type { QuerySpec } from '../analytics/analytics';
import { analyticsFixtures, answer } from '../analytics/fixtures';

const call = (n: number, operation: string): CallRow => ({
  id: `row-${n}`, call_id: `call-${n}`, operation, model: 'small-1', vendor: 'fake-a', status: 'ok', attempt: 1, tier: 0,
  started_at: `2026-11-24T0${n}:00:00Z`, latency_ms: 400 + n, cost_usd: 0.01 * n,
});
// calls answers the call list with two calls, or none when the filter names the operation "nothing".
const calls: FixtureRoute = {
  method: 'GET', path: '/admin/v1/calls',
  reply: (req) => ({ body: { calls: (req.query.get('q') ?? '').includes('nothing') ? [] : [call(1, 'support.reply'), call(2, 'search.embed')], next_cursor: '' } }),
};
const routes = (): FixtureRoute[] => [calls, ...analyticsFixtures()];
// eight answers a query with eight keys and the rest, as the server does for a project with more keys than it names.
const eight: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    const spec = JSON.parse(req.body ?? '{}') as QuerySpec;
    return answer({ ...spec, limit: Math.min(spec.limit ?? 10, 8) }, Date.now());
  },
};
const queries = (sent: ApiRequest[]): QuerySpec[] => sent.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as QuerySpec);
const listed = (sent: ApiRequest[]) => sent.filter((c) => c.path === '/admin/v1/calls').map((c) => Object.fromEntries(c.query));
// The open chart: the one named region of the page. Its three tables are found by name, never as "the table".
const panel = () => screen.getByRole('complementary', { name: /./ });
const peek = () => within(panel());
const series = () => within(peek().getByRole('table', { name: 'Series' }));
const lines = () => series().getAllByRole('row').slice(1);
const heads = (table: { getAllByRole(role: string): HTMLElement[] }) => table.getAllByRole('columnheader').map((h) => h.textContent);
const WINDOW = { since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z' };
const e = encodeURIComponent;

describe('a chart opened large', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('opens from a card, over its dashboard', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?range=30d' });
    expect(screen.queryByRole('complementary', { name: /./ })).toBeNull();
    const expand = screen.getByRole('link', { name: 'Expand Cost per call' });
    expect(expand.getAttribute('href')).toBe('#/dashboards/cost-and-tokens?range=30d&chart=cost_per_call_usd');
    await user.click(expand);
    expect(await screen.findByRole('complementary', { name: 'Cost per call' })).toBeTruthy();
    // The dashboard stays drawn under it.
    expect(screen.getAllByRole('heading', { level: 3, name: 'Wasted cost' })).toHaveLength(1);
  });

  it('draws the plot, the series against the window before, and the calls behind it', async () => {
    const { calls: sent } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    // Three queries for the grid, two for the open chart: its plot and its table, the two that compare.
    expect(queries(sent)).toHaveLength(5);
    expect(queries(sent).filter((q) => q.compare).map((q) => [q.measures, q.by, q.interval, q.compare, q.order])).toEqual([
      [['cost_usd'], ['operation'], 'day', 'previous', '-cost_usd'], [['cost_usd'], ['operation'], undefined, 'previous', '-cost_usd'],
    ]);
    const all = `#/calls?since=${e(WINDOW.since)}&until=${e(WINDOW.until)}`;
    expect(peek().getByText('By operation, per day')).toBeTruthy();
    expect(peek().getByRole('img', { name: 'Cost' })).toBeTruthy();
    // The card's total is the kit's header value, a link to the calls behind the chart.
    const total = panel().querySelector<HTMLAnchorElement>('a.cc-v')!;
    expect(total.textContent).toMatch(/^\$[\d,.]+$/);
    expect(total.getAttribute('href')).toBe(all);
    // The table under the plot names the series, each beside its swatch, so the plot's own legend names none: it
    // says only what the lighter bar of the day that still runs is.
    expect(within(peek().getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Today so far']);
    expect(heads(series())).toEqual(['Operation', 'Total', 'Share', 'Before', 'Against the 7 days before']);
    // Every operation has its line, in the table and in the plot, where the card names four and counts the rest.
    expect(lines()).toHaveLength(14);
    // An operation that spent a little has a share above nothing: "<0.1%", as on Spend, never "0%".
    const shares = lines().map((r) => r.textContent!.match(/Share(<?[\d.]+%)/)![1]);
    expect(shares.slice(0, 6)).toEqual(['94%', '4.8%', '0.3%', '0.3%', '0.2%', '<0.1%']);
    expect(shares).not.toContain('0%');
    // The chart is the card's, larger: the operations are the parts of each day's bar.
    expect(panel().querySelector('.ch-b')).toBeTruthy();
    expect(panel().querySelectorAll('[data-series]')).toHaveLength(13);
    expect(within(lines()[0]).getByRole('link', { name: 'agents.plan' }).getAttribute('href'))
      .toBe(`#/calls?q=${e('operation:agents.plan')}&since=${e(WINDOW.since)}&until=${e(WINDOW.until)}`);
    // The swatch is the kit's, in the color of the series' line: by its place, and a ring where a color comes again.
    expect(lines()[0].querySelector('i.ch-sw')!.className).toContain('ch-s1');
    // Thirteen operations on eight colors: the last is the fifth color again.
    expect(lines().at(-2)!.querySelector('i.ch-sw')!.className).toContain('ch-s5 ch-rep');
    expect(lines().at(-1)!.textContent).toContain('All calls');
    expect(lines().at(-1)!.textContent).toContain('100%');
    expect(lines().at(-1)!.querySelector('i.ch-sw')).toBeNull();
    expect(peek().queryByText('Others')).toBeNull();
    expect(peek().queryByText(/and the rest$/)).toBeNull();
    // The calls are the first of what "See all calls" opens.
    expect(listed(sent)).toEqual([{ q: '', ...WINDOW, limit: '20' }]);
    expect(peek().getByRole('heading', { level: 2, name: 'Calls behind this chart' })).toBeTruthy();
    expect(peek().getByRole('link', { name: 'See all calls' }).getAttribute('href')).toBe(all);
    const found = within(peek().getByRole('table', { name: 'Calls behind this chart' }));
    // The headers and the cells are the call list's own columns, and as there the calls sit under their day: a
    // start is its time alone.
    expect(heads(found)).toEqual(['Status', 'Operation', 'Started (UTC)', 'Duration', 'Cost', 'Model', 'Vendor']);
    expect(found.getAllByRole('row').slice(1).map((r) => (within(r).queryByRole('rowheader') ?? r).textContent)).toEqual(['Today, Nov 24', 'support.reply', 'search.embed']);
    expect(found.getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/calls/call-1');
    expect(found.getByTitle('Nov 24, 01:00:00 UTC').textContent).toBe('01:00:00');
    // The plot's own table of values is there for a screen reader, named by the chart.
    expect(peek().getByRole('table', { name: 'Cost' })).toBeTruthy();
  });

  it('says what the list behind an error rate holds: the calls with a failed attempt, not the calls that failed', async () => {
    const { calls: sent } = await renderSettled({ routes: routes(), hash: '#/dashboards/errors?chart=error_rate' });
    expect(listed(sent)).toEqual([{ q: '-status:ok', ...WINDOW, limit: '20' }]);
    const all = `#/calls?q=${e('-status:ok')}&since=${e(WINDOW.since)}&until=${e(WINDOW.until)}`;
    expect(peek().getByRole('link', { name: 'See all calls with a failed attempt' }).getAttribute('href')).toBe(all);
    expect(panel().querySelector('a.cc-v .dash-opens')!.getAttribute('title')).toBe('Opens the calls with a failed attempt');
    // A row's link leads to the same list, narrowed to its key.
    expect(within(lines()[0]).getByRole('link').getAttribute('title')).toBe('Opens the calls with a failed attempt');
  });

  it('opens a call from its row', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    const found = within(peek().getByRole('table', { name: 'Calls behind this chart' }));
    await user.click(found.getByRole('link', { name: 'search.embed' }).closest('tr')!.querySelector('td:last-child')!);
    expect(location.hash).toBe('#/calls/call-2');
  });

  it('draws the calls with the call list\'s cells, and no calls page around them', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    const table = peek().getByRole('table', { name: 'Calls behind this chart' });
    // The cells are styled under the table itself (screens/calls/calls.css), so the peek wraps it in its own box only.
    expect(table.querySelector('.calls-name')).toBeTruthy();
    // Its costs are one column, with one precision, as in the call list.
    expect([...table.querySelectorAll('.chip.nums')].map((c) => c.textContent).filter((t) => t!.startsWith('$'))).toEqual(['$0.0100', '$0.0200']);
    expect(table.closest('.dash-pk-calls')).toBeTruthy();
    expect(document.querySelector('.calls-page')).toBeNull();
  });

  it('narrows the plot and the calls to a line of the table, and to what the named keys leave for Others', async () => {
    const { calls: sent, user } = await renderSettled({ routes: [eight, ...routes()], hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    const value = (row: HTMLElement) => within(row).getAllByText(/^\$/, { selector: '.dtbl-v' })[0];
    // More keys than one answer names: the rest is a line of its own, gray in the plot, and the head says so.
    expect(peek().getByText('The top 8 and the rest')).toBeTruthy();
    expect(lines().at(-2)!.querySelector('i.ch-sw')!.className).toContain('ch-other');
    await user.click(value(lines()[1]));
    expect(lines()[1].getAttribute('aria-current')).toBe('true');
    const key = within(lines()[1]).getAllByRole('link')[0].textContent!;
    expect(panel().querySelector('[data-series].ch-selected')!.getAttribute('data-series')).toBe(key);
    expect(await peek().findByRole('heading', { level: 2, name: `Calls behind ${key}` })).toBeTruthy();
    expect(listed(sent).at(-1)).toEqual({ q: `operation:${key}`, ...WINDOW, limit: '20' });
    // The same line again is every line.
    await user.click(value(lines()[1]));
    expect(await peek().findByRole('heading', { level: 2, name: 'Calls behind this chart' })).toBeTruthy();
    expect(panel().querySelector('[data-series].ch-selected')).toBeNull();
    await user.click(value(lines().at(-2)!));
    expect(await peek().findByRole('heading', { level: 2, name: 'Calls behind Others' })).toBeTruthy();
    expect(listed(sent).at(-1)!.q).toMatch(/^-operation:[a-z.,-]+$/);
    expect(listed(sent).at(-1)!.q.split(',')).toHaveLength(8);
    // The last line is the whole window: it chooses nothing.
    await user.click(value(lines().at(-1)!));
    expect(await peek().findByRole('heading', { level: 2, name: 'Calls behind this chart' })).toBeTruthy();
  });

  it('lists the slow calls behind a latency chart', async () => {
    const { calls: sent } = await renderSettled({ routes: routes(), hash: '#/dashboards/latency?chart=latency_p95_ms' });
    expect(listed(sent).at(-1)!.q).toMatch(/^latency:>=\d+$/);
    // A percentile has no share of a whole: the column is not drawn.
    expect(heads(series())).toEqual(['Model', 'Total', 'Before', 'Against the 7 days before']);
  });

  it('draws a chart that is not split against the window before, and its table as the whole window', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards?chart=cost_usd' });
    const legend = within(peek().getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent!.split(',')[0]);
    expect(legend).toEqual(['Last 7 days', 'Previous 7 days', 'Today so far']);
    expect(panel().querySelector('path[data-series="_before"]')).toBeTruthy();
    expect(lines()).toHaveLength(1);
    expect(lines()[0].textContent).toContain('All calls');
  });

  it('compares with a week earlier and ranks by change, in the address, and the switch keeps the focus', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    await user.click(within(peek().getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Week earlier' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?chart=cost_usd&compare=week');
    expect(await peek().findByRole('columnheader', { name: 'Against a week earlier' })).toBeTruthy();
    expect(document.activeElement?.textContent).toBe('Week earlier');
    expect(queries(sent).filter((q) => q.compare).slice(-2).map((q) => q.compare)).toEqual(['week', 'week']);
    await user.click(within(peek().getByRole('group', { name: 'Order' })).getByRole('button', { name: 'Change' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?chart=cost_usd&compare=week&order=change');
    expect(queries(sent).filter((q) => q.compare).slice(-2).map((q) => q.order)).toEqual(['delta:cost_usd', 'delta:cost_usd']);
  });

  it('names the earlier window "A week earlier" in the legend of a chart that is not split', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards?chart=cost_usd&compare=week' });
    const legend = within(peek().getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent!.split(',')[0]);
    expect(legend).toEqual(['Last 7 days', 'A week earlier', 'Today so far']);
  });

  it('steps to the next chart, copies its link, and closes back to the dashboard', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?group=vendor&chart=cost_usd&compare=week' });
    expect(peek().getByText('1 of 6')).toBeTruthy();
    expect(peek().getByRole('button', { name: 'Previous' })).toHaveProperty('disabled', true);
    await user.click(peek().getByRole('button', { name: 'Next' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?group=vendor&chart=cost_by_model');
    expect(await screen.findByRole('complementary', { name: 'Cost by model' })).toBeTruthy();
    await user.click(peek().getByRole('button', { name: 'Copy link' }));
    expect(await within(document.querySelector<HTMLElement>('.toasts')!).findByText('Copied the link.')).toBeTruthy();
    expect(await navigator.clipboard.readText()).toBe(location.href);
    await user.click(peek().getByRole('button', { name: 'Close' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?group=vendor');
    expect(screen.queryByRole('complementary', { name: /./ })).toBeNull();
  });

  it('steps with the J and K keys without a new history entry, and Escape closes it', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd&order=change' });
    const entries = history.length;
    await user.keyboard('j');
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?chart=cost_by_model');
    expect(await screen.findByRole('complementary', { name: 'Cost by model' })).toBeTruthy();
    expect(peek().getByText('2 of 6')).toBeTruthy();
    await user.keyboard('k');
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?chart=cost_usd');
    // Back leaves the chart: it never replays each one a person stepped through.
    expect(history.length).toBe(entries);
    await user.keyboard('{Escape}');
    expect(location.hash).toBe('#/dashboards/cost-and-tokens');
    expect(screen.queryByRole('complementary', { name: /./ })).toBeNull();
  });

  it('names the chosen line in the empty list behind it', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: (req) => ({ body: { calls: (req.query.get('q') ?? '') ? [] : [call(1, 'support.reply')], next_cursor: '' } }) };
    const { user } = await renderSettled({ routes: [none, ...analyticsFixtures()], hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    await user.click(within(lines()[0]).getAllByText(/^\$/, { selector: '.dtbl-v' })[0]);
    expect(await peek().findByText('No calls behind agents.plan')).toBeTruthy();
  });

  it('has the range in its own bar, and stays open when the range changes', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    // The dashboard's bar and the open chart's bar each have the chip: on a phone the chart covers the dashboard's.
    expect(screen.getAllByRole('button', { name: 'Time range: Last 7 days' })).toHaveLength(2);
    await user.click(peek().getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(peek().getByRole('menuitemradio', { name: 'Last 24 hours' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?range=24h&chart=cost_usd');
    expect(await peek().findByText('By operation, per hour')).toBeTruthy();
    expect(await peek().findByRole('columnheader', { name: 'Against the 24 hours before' })).toBeTruthy();
    expect(listed(sent).at(-1)).toEqual({ q: '', since: '2026-11-23T11:00:00Z', until: '2026-11-24T11:00:00Z', limit: '20' });
  });

  it('says when no call is behind the chart, with the way to the list', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards/vendors?chart=calls&where=-caller%3Anothing' });
    expect(peek().getByText('No calls behind this chart')).toBeTruthy();
    expect(peek().getByText('No call of the range matches what the chart counts.')).toBeTruthy();
    expect(peek().getByRole('link', { name: 'Open the call list' }).getAttribute('href')).toContain(e('-caller:nothing'));
  });

  it('says when the range has nothing, and lists no calls', async () => {
    const { calls: sent } = await renderSettled({ routes: routes(), hash: '#/dashboards/errors?chart=errors', search: '?fixture=empty' });
    expect(peek().getByText('No calls in this range')).toBeTruthy();
    expect(peek().queryByRole('table')).toBeNull();
    // The one read of the ledger is the page's own, under the chart: whether the project has sent any call yet.
    expect(listed(sent)).toEqual([{ limit: '1' }]);
  });

  it('keeps every row of the calls inside the card: the vendor\'s chips go under its name when the line is full', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    // The vendor is the table's last column, and its cell the call list's own: the name, then its chips.
    const behind = within(peek().getByRole('table', { name: 'Calls behind this chart' }));
    expect(heads(behind).at(-1)).toBe('Vendor');
    const row = behind.getAllByRole('row').find((r) => r.classList.contains('dtbl-row'))!;
    expect(row.lastElementChild!.querySelector('.calls-cell')).toBeTruthy();
    expect(row.closest('.dash-pk-calls')).toBeTruthy();
    // jsdom lays nothing out, so the rest reads the stylesheet, without its comments: every cell stays on one line
    // but the last, whose chips wrap.
    const wide = (await sheet()).split('@media (min-width:768px){')[1];
    expect(wide).toContain('.dash-pk-calls :is(th,td){white-space:nowrap}');
    expect(wide).toContain('.dash-pk-calls td:last-child{white-space:normal}');
    expect(wide).toMatch(/\.dash-pk-calls td:last-child \.calls-cell\{flex-wrap:wrap[;}]/);
  });

  it('gives a phone\'s series card a label column as wide as its longest label, which never runs under its value', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens?chart=cost_usd' });
    // The comparison's header is a phrase, and a phone row shows it before the value.
    expect(heads(series()).at(-1)).toBe('Against the 7 days before');
    expect(lines()[0].querySelector('.dtbl-named .dtbl-lbl')).toBeTruthy();
    // jsdom lays nothing out: the stylesheet gives the label more than a table's 124px, and lets a longer one wrap.
    const phone = (await sheet()).split('@media (max-width:767px){')[2];
    expect(phone).toContain('.dash-pk-body .dash-pk-sec .dtbl .dtbl-row > .dtbl-named:not(.dtbl-nil){grid-template-columns:minmax(0,172px) minmax(0,1fr)}');
    expect(phone).toContain('.dash-pk-body .dash-pk-sec .dtbl .dtbl-named > .dtbl-lbl{white-space:normal}');
  });

  it('opens nothing for a chart the dashboard does not have', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards/errors?chart=nope' });
    expect(screen.queryByRole('complementary', { name: /./ })).toBeNull();
    expect(screen.getAllByRole('heading', { level: 3 })).toHaveLength(6);
  });
});

async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/dashboards.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
