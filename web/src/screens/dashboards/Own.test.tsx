// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import type { QuerySpec, SavedView } from '../analytics/analytics';
import { analyticsFixtures, answer, viewFixtures } from '../analytics/fixtures';
import { AGENT_START, TRACES } from '../traces/fixtures_list';
import type { DashboardChart } from './presets';

type User = Awaited<ReturnType<typeof renderSettled>>['user'];
type Scope = ReturnType<typeof within>;

const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rui@example.com', kind: 'user', role: 'read' } }),
};
const queries = (sent: ApiRequest[]): QuerySpec[] => sent.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as QuerySpec);
// writes are the PUT and DELETE of a view: its method, path, query and charts.
const writes = (sent: ApiRequest[]) => sent.filter((c) => c.method !== 'GET' && c.path.startsWith('/admin/v1/views/'))
  .map((c) => [c.method, c.path, c.query.toString(), c.body ? (JSON.parse(c.body) as { charts: DashboardChart[] }).charts : undefined] as const);
// lists is how often the list of views was read.
const lists = (sent: ApiRequest[]) => sent.filter((c) => c.method === 'GET' && c.path === '/admin/v1/views').length;
const strip = () => within(screen.getByRole('navigation', { name: 'Dashboards' }));
const cards = () => screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent);
const box = (title: string) => screen.getByRole('heading', { level: 3, name: title }).closest('section')!;
// The page's filled buttons, by what they say: one at most.
const filled = () => [...document.querySelectorAll('.btn.pri')].map((b) => b.textContent);
const menu = async (user: User, button: string, item: string) => {
  await user.click(screen.getByRole('button', { name: button }));
  await user.click(await screen.findByRole('menuitem', { name: item }));
};
// pick opens one of the sheet's pickers (the kit's Combobox) and takes one of its options.
const pick = async (user: User, sheet: Scope, field: string, option: string) => {
  await user.click(sheet.getByRole('combobox', { name: field }));
  await user.click(await sheet.findByRole('option', { name: option }));
};
// A picker shows the label of what is picked.
const shown = (sheet: Scope, field: string) => (sheet.getByRole('combobox', { name: field }) as HTMLInputElement).value;
const type = (sheet: Scope, name: string) => within(sheet.getByRole('radiogroup', { name: 'Chart type' })).getByRole('radio', { name });
const SAVED = ['Cost by model', 'Error rate', 'Calls by vendor', 'TTFT p95 by operation'];
// A list of views of the test's own, in place of the demo's: the project's dashboards, with these charts.
const calls1: DashboardChart = { title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } };
const shared = (name: string, charts: DashboardChart[]): SavedView =>
  ({ project: 'demo', name, owner: '', page: 'dashboard', query: {}, ...(charts.length ? { charts } : {}), updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com' });
const withViews = (...views: SavedView[]): FixtureRoute[] => [...viewFixtures(views), ...analyticsFixtures()];
// The demo's traces are the Traces list's, which start in the hours before the tests run and not near the clock
// these tests set. traced answers the traces grain whatever the clock says: it refuses a dimension and a filter
// key the grain does not have, in the server's words, and answers a line of traces per name.
const refusal = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
const traced: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query',
  reply: (req) => {
    const spec = JSON.parse(req.body ?? '{}') as QuerySpec;
    if (spec.grain !== 'traces') return answer(spec, Date.now());
    const by = spec.by?.find((b) => !['trace_name', 'user', 'session', 'tenant', 'environment', 'release'].includes(b));
    if (by) return refusal(`dimension ${by} is not in the traces grain; its dimensions are: environment, release, session, tenant, trace_name, user`);
    if (/\bvendor:/.test(spec.where ?? '')) return refusal('unknown key vendor; the keys are cost, duration, name, operation, status, user');
    const keyed = spec.by?.length ? [{ name: spec.by[0], kind: 'key' as const }] : [];
    return { body: {
      columns: [...keyed, { name: 'day', kind: 'time' }, { name: 'traces', kind: 'measure', unit: 'count', additive: true }],
      rows: [{ keys: [...(keyed.length ? ['support.triage'] : []), spec.since!], values: [12] }],
      totals: { keys: [], values: [12] }, filters: [], source: 'raw', approximate: false,
    } };
  },
};
const traces1: DashboardChart = { title: 'Traces', type: 'line', span: 1, query: { measures: ['traces'], by: ['trace_name'] } };
// The same over one list the test keeps: what it changes there is what someone else stored since the page read it.
const overViews = (views: SavedView[]): FixtureRoute[] => [...viewFixtures(views), ...analyticsFixtures()];

describe("the project's own dashboards", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('follow the presets in the strip, with New dashboard last', async () => {
    await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards?range=24h' });
    const links = strip().getAllByRole('link');
    expect(links).toHaveLength(8);
    expect([links[7].textContent, links[7].getAttribute('href')]).toEqual(['Support costs', '#/dashboards/support-costs?range=24h']);
    // New dashboard is the strip's last item.
    expect(screen.getByRole('navigation', { name: 'Dashboards' }).lastElementChild).toBe(strip().getByRole('button', { name: 'New dashboard' }));
    // It is the kit's quiet button, small, with its plus: no button of the strip's own.
    expect(strip().getByRole('button', { name: 'New dashboard' }).className).toBe('btn gh sm dash-new');
    expect(strip().getByRole('button', { name: 'New dashboard' }).querySelector('svg')).toBeTruthy();
    // A preset is bobr's own: no Add chart, and so no filled button.
    expect(filled()).toEqual([]);
  });

  it('draw their charts as saved: each its own type, grouping and filter', async () => {
    const { calls } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs' });
    expect(strip().getByRole('link', { name: 'Support costs' }).getAttribute('aria-current')).toBe('page');
    expect(cards()).toEqual(SAVED);
    expect(screen.getByRole('button', { name: 'Group by: As saved' })).toBeTruthy();
    expect(queries(calls).map((q) => [q.grain, q.measures, q.by, q.where, q.interval])).toEqual([
      // The demo's cost by model is a bar list, a ranking over the range: no query of it asks for buckets.
      [undefined, ['calls', 'cost_usd'], ['model'], 'operation:support.*', undefined],
      ['calls', ['calls', 'error_rate'], undefined, 'operation:support.*', undefined],
      [undefined, ['calls'], ['vendor'], 'operation:support.*', undefined],
      [undefined, ['calls', 'ttft_p95_ms'], ['operation'], 'operation:support.*', undefined],
    ]);
    // The support operations' models route to two vendors.
    expect(within(screen.getByRole('list', { name: 'Calls by vendor' })).getAllByRole('listitem')).toHaveLength(2);
    // support.classify and support.draft stream nothing: each row says it has no time to first token, and draws a
    // dash, not 0 ms.
    const ttft = within(screen.getByRole('list', { name: 'TTFT p95 by operation' }));
    const labels = ttft.getAllByRole('link').map((a) => a.getAttribute('aria-label'));
    expect(labels.filter((l) => /^support\.reply, \d+\u00a0ms$/.test(l ?? ''))).toHaveLength(1);
    expect(labels.filter((l) => !l?.startsWith('support.reply')).sort()).toEqual(['support.classify, no value', 'support.draft, no value']);
    expect(ttft.getByRole('link', { name: 'support.classify, no value' }).textContent).toContain('\u2013');
    expect(ttft.getByRole('link', { name: 'support.classify, no value' }).textContent).not.toMatch(/\d/);
    // The one filled button is Add chart, last in the header's actions, after the dashboard's own menu.
    expect(filled()).toEqual(['Add chart']);
    const acts = screen.getByRole('button', { name: 'Add chart' }).parentElement!;
    expect(acts.lastElementChild).toBe(screen.getByRole('button', { name: 'Add chart' }));
    expect(within(acts).getByRole('button', { name: 'More for Support costs' })).toBeTruthy();
    // A card's menu sits in the card's own slot, after its total.
    expect(within(box('Cost by model')).getByRole('button', { name: 'More for Cost by model' }).closest('.cc-a')).toBeTruthy();
    expect(box('Cost by model').querySelector('a.cc-v')).toBeTruthy();
  });

  // Add chart is a step of the history, so Back closes the sheet. Leaving it undoes that step: the app goes back to
  // the dashboard Add chart was pressed on, so one Back then leaves the dashboard and never opens the form again.
  it.each(['Cancel', 'Close', 'Escape'])('closes the Add chart sheet by going back on %s: one Back then leaves the dashboard', async (leave) => {
    // back presses the browser's Back once and waits for the entry it lands on.
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    const { user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards' });
    // From the overview to the stored dashboard: the history holds both.
    await act(async () => {
      location.hash = '#/dashboards/support-costs';
    });
    await user.click(await screen.findByRole('button', { name: 'Add chart' }));
    const sheet = await screen.findByRole('dialog', { name: 'Add a chart to Support costs' });
    expect(location.hash).toBe('#/dashboards/support-costs?add');
    const entries = history.length;
    if (leave === 'Escape') await user.keyboard('{Escape}');
    else await user.click(within(sheet).getByRole('button', { name: leave }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a chart to Support costs' })).toBeNull());
    expect([location.hash, history.length - entries]).toEqual(['#/dashboards/support-costs', 0]);
    await back();
    expect([location.hash, history.length - entries]).toEqual(['#/dashboards', 0]);
  });

  it('closes an Add chart sheet the address alone opened in place of its entry: Back skips the sheet', async () => {
    // back presses the browser's Back once and waits for the entry it lands on.
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    const { user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards' });
    await act(async () => {
      location.hash = '#/dashboards/support-costs?add';
    });
    const sheet = await screen.findByRole('dialog', { name: 'Add a chart to Support costs' });
    const entries = history.length;
    await user.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a chart to Support costs' })).toBeNull());
    expect([location.hash, history.length - entries]).toEqual(['#/dashboards/support-costs', 0]);
    await back();
    expect(location.hash).toBe('#/dashboards');
  });

  it('add a chart from a metric, a grouping and a type, with the chart drawn before it is saved', async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs' });
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    const sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Support costs' }));
    // The sheet is in the address.
    expect(location.hash).toBe('#/dashboards/support-costs?add');
    const entries = history.length;
    const preview = within(sheet.getByRole('complementary', { name: 'Preview' }));
    // Nothing is picked yet: the filled button waits for a metric, and the preview says so.
    expect(sheet.getByRole('button', { name: 'Add chart' })).toHaveProperty('disabled', true);
    expect(preview.getByText('The chart shows here once it has one.')).toBeTruthy();
    await pick(user, sheet, 'Metric', 'Error rate');
    expect(shown(sheet, 'Group by')).toBe('Nothing');
    expect(await preview.findByRole('heading', { level: 3, name: 'Error rate' })).toBeTruthy();
    // A bar list and a table need a grouping: their cards say so until one is picked.
    expect(type(sheet, 'Bar list')).toHaveProperty('disabled', true);
    expect(sheet.getAllByText('Pick a grouping first.')).toHaveLength(2);
    await pick(user, sheet, 'Group by', 'Operation');
    expect(type(sheet, 'Bar list')).toHaveProperty('disabled', false);
    expect(await preview.findByRole('heading', { level: 3, name: 'Error rate by operation' })).toBeTruthy();
    expect(preview.getByText('By operation, per day')).toBeTruthy();
    expect(queries(calls).at(-1)).toMatchObject({ grain: 'calls', measures: ['calls', 'error_rate'], by: ['operation'], interval: 'day' });
    // The preview draws the chart with no link: a press would leave the sheet and lose the form. Its values still read.
    expect(preview.getByRole('list', { name: 'Legend' })).toBeTruthy();
    expect(preview.queryAllByRole('link')).toEqual([]);
    expect(preview.getByRole('heading', { level: 3, name: 'Error rate by operation' }).closest('[inert]')).toBeNull();
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a chart to Support costs' })).toBeNull());
    // Saved, the dashboard's address takes the sheet's place in the history: Back does not open the form again.
    expect(location.hash).toBe('#/dashboards/support-costs');
    expect(history.length).toBe(entries);
    const added = { title: 'Error rate by operation', type: 'line', span: 1, query: { measures: ['error_rate'], by: ['operation'] } };
    expect(writes(calls)).toHaveLength(1);
    expect(writes(calls)[0].slice(0, 3)).toEqual(['PUT', '/admin/v1/views/support-costs', '']);
    expect(writes(calls)[0][3]!.map((c) => c.title)).toEqual([...SAVED, 'Error rate by operation']);
    expect(writes(calls)[0][3]![4]).toEqual(added);
    expect(await screen.findByText('Added the chart Error rate by operation.')).toBeTruthy();
    await waitFor(() => expect(cards()).toEqual([...SAVED, 'Error rate by operation']));
  });

  it('copy a saved view into the form, and store a number without a grouping', async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs' });
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    const sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Support costs' }));
    await pick(user, sheet, 'From a saved view', 'Support spend week');
    expect(shown(sheet, 'Metric')).toBe('Cost');
    expect(shown(sheet, 'Group by')).toBe('Model');
    expect((sheet.getByRole('textbox', { name: 'Title' }) as HTMLInputElement).value).toBe('Support spend week');
    // The view's filter is the chart's own, as chips: there is no text box for it.
    expect(within(sheet.getByRole('group', { name: 'Filters: Filter this chart' })).getByRole('button', { name: /^Remove filter: .*support/i })).toBeTruthy();
    await user.click(type(sheet, 'Number'));
    expect(sheet.getByRole('combobox', { name: 'Group by' })).toHaveProperty('disabled', true);
    await user.click(within(sheet.getByRole('group', { name: 'Width' })).getByRole('button', { name: 'Full width' }));
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0][3]!.at(-1)).toEqual({ title: 'Support spend week', type: 'number', span: 2, query: { measures: ['cost_usd'], where: 'operation:support.*' } });
  });

  it('keep the sheet open on a save the server refuses, with its message', async () => {
    const refuse: FixtureRoute = {
      method: 'PUT', path: /^\/admin\/v1\/views\/support-costs$/,
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'charts[4].query: unknown measure' } } }),
    };
    const { user } = await renderSettled({ routes: [refuse, ...analyticsFixtures()], hash: '#/dashboards/support-costs' });
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    const sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Support costs' }));
    await pick(user, sheet, 'Metric', 'Calls');
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    expect((await sheet.findByRole('alert')).textContent).toBe('charts[4].query: unknown measure');
    expect(cards().slice(0, 4)).toEqual(SAVED);
  });

  it('edit, move and remove a chart from its card, and put a removed one back', async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs' });
    await menu(user, 'More for Error rate', 'Edit chart');
    const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
    // The address names the chart by its key, as chart= does: the second of four.
    expect(location.hash).toBe('#/dashboards/support-costs?edit=c2');
    expect(shown(sheet, 'Metric')).toBe('Error rate');
    expect(sheet.queryByRole('combobox', { name: 'From a saved view' })).toBeNull();
    // Nothing changed yet: Save chart waits.
    expect(sheet.getByRole('button', { name: 'Save chart' })).toHaveProperty('disabled', true);
    await user.clear(sheet.getByRole('textbox', { name: 'Title' }));
    await user.type(sheet.getByRole('textbox', { name: 'Title' }), 'Failing calls');
    await user.click(sheet.getByRole('button', { name: 'Save chart' }));
    await waitFor(() => expect(cards()).toEqual(['Cost by model', 'Failing calls', 'Calls by vendor', 'TTFT p95 by operation']));
    expect(await screen.findByText('Saved the chart Failing calls.')).toBeTruthy();
    expect(location.hash).toBe('#/dashboards/support-costs');

    // By keyboard: Enter opens the menu on its first row, the arrow goes down to Move earlier, Enter moves the chart.
    screen.getByRole('button', { name: 'More for Failing calls' }).focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Edit chart' })));
    await user.keyboard('{ArrowDown}{Enter}');
    await waitFor(() => expect(cards()).toEqual(['Failing calls', 'Cost by model', 'Calls by vendor', 'TTFT p95 by operation']));
    expect(await screen.findByText('Moved the chart Failing calls earlier.')).toBeTruthy();
    // The focus follows the chart to its new place, so a second move by keyboard needs no search for it.
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'More for Failing calls' })));
    await user.click(screen.getByRole('button', { name: 'More for Failing calls' }));
    // First in the grid: Move earlier stays in its place, off, and says why.
    const earlier = await screen.findByRole('menuitem', { name: 'Move earlier' });
    expect([earlier.getAttribute('aria-disabled'), earlier.getAttribute('title')]).toEqual(['true', 'It is the first chart.']);
    expect(screen.getByRole('menuitem', { name: 'Move later' }).getAttribute('aria-disabled')).toBeNull();
    await user.click(screen.getByRole('menuitem', { name: 'Remove chart' }));
    await waitFor(() => expect(cards()).toEqual(['Cost by model', 'Calls by vendor', 'TTFT p95 by operation']));
    expect(await screen.findByText('Removed the chart Failing calls.')).toBeTruthy();
    await user.click(await screen.findByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(cards()).toEqual(['Failing calls', 'Cost by model', 'Calls by vendor', 'TTFT p95 by operation']));
    expect(await screen.findByText('Put back the chart Failing calls.')).toBeTruthy();
    expect(writes(calls).map((w) => w[3]!.length)).toEqual([4, 4, 3, 4]);
  });

  it('save an edited chart with all its query: what the sheet has no control for is kept', async () => {
    // Made through the API: two measures, a grain, two groupings, a window. The sheet holds the first measure,
    // the first grouping and the filter.
    const rates: DashboardChart = {
      title: 'Rates', type: 'line', span: 1,
      query: { grain: 'calls', measures: ['error_rate', 'fallback_rate'], by: ['operation', 'model'], where: 'vendor:fake-a', window: '7d' },
    };
    const { calls, user } = await renderSettled({ routes: withViews(shared('team', [calls1, rates])), hash: '#/dashboards/team' });
    await menu(user, 'More for Rates', 'Edit chart');
    const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
    expect(shown(sheet, 'Metric')).toBe('Error rate');
    // The sheet says what else the chart draws, and what picking another metric does to it.
    expect(sheet.getByText('This chart also draws Fallback rate. Another metric makes it a chart of that metric alone.')).toBeTruthy();
    // The preview is the chart as it is stored: both measures.
    const preview = within(sheet.getByRole('complementary', { name: 'Preview' }));
    expect(queries(calls).at(-1)!.measures).toEqual(['calls', 'error_rate', 'fallback_rate']);
    expect(within(await preview.findByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent!.split(',')[0])).toEqual(['Error rate', 'Fallback rate', 'Today so far']);
    // Another metric is another chart, and the sheet says what goes; back on the stored one, nothing does.
    await pick(user, sheet, 'Metric', 'Cost');
    expect(sheet.getByText('Saving makes this a chart of Cost alone: it no longer draws Fallback rate.')).toBeTruthy();
    await pick(user, sheet, 'Metric', 'Error rate');
    expect(sheet.getByText(/^This chart also draws Fallback rate\./)).toBeTruthy();
    await user.clear(sheet.getByRole('textbox', { name: 'Title' }));
    await user.type(sheet.getByRole('textbox', { name: 'Title' }), 'Failing and falling back');
    await user.click(sheet.getByRole('button', { name: 'Save chart' }));
    expect(await screen.findByText('Saved the chart Failing and falling back.')).toBeTruthy();
    expect(writes(calls).at(-1)![3]).toEqual([calls1, { ...rates, title: 'Failing and falling back' }]);
  });

  it('keep the Add chart sheet over a reload, and close it to the dashboard\'s own address', async () => {
    const { user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs?range=24h&add' });
    const sheet = within(screen.getByRole('dialog', { name: 'Add a chart to Support costs' }));
    expect(sheet.getByRole('button', { name: 'Add chart' })).toHaveProperty('disabled', true);
    // The dashboard is drawn under it, over the address's range.
    expect(cards().slice(0, 4)).toEqual(SAVED);
    await user.click(sheet.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add a chart to Support costs' })).toBeNull());
    expect(location.hash).toBe('#/dashboards/support-costs?range=24h');
  });

  it('keep the Edit chart sheet over a reload, on the chart the address names', async () => {
    const { user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs?edit=c3' });
    const sheet = within(screen.getByRole('dialog', { name: 'Edit chart' }));
    expect(shown(sheet, 'Metric')).toBe('Calls');
    expect((sheet.getByRole('textbox', { name: 'Title' }) as HTMLInputElement).value).toBe('Calls by vendor');
    // Escape closes it, as the cross does.
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Edit chart' })).toBeNull());
    expect(location.hash).toBe('#/dashboards/support-costs');
  });

  it('open no sheet the address cannot mean, and put the address right', async () => {
    // No fifth chart.
    await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs?range=24h&edit=c5' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(location.hash).toBe('#/dashboards/support-costs?range=24h');
    expect(cards()).toEqual(SAVED);
  });

  it('open no sheet for who may not change the dashboard, or on one that is full', async () => {
    const first = await renderSettled({ routes: [reader, ...withViews(shared('team', [calls1]))], hash: '#/dashboards/team?add' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(location.hash).toBe('#/dashboards/team');
    expect(writes(first.calls)).toEqual([]);
    cleanup();

    const many = Array.from({ length: 24 }, (_, i): DashboardChart => ({ ...calls1, title: `Calls ${i + 1}` }));
    await renderSettled({ routes: withViews(shared('team', many)), hash: '#/dashboards/team?add' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(location.hash).toBe('#/dashboards/team');
    // A full dashboard still changes the charts it has.
    cleanup();
    await renderSettled({ routes: withViews(shared('team', many)), hash: '#/dashboards/team?edit=c24' });
    expect(within(screen.getByRole('dialog', { name: 'Edit chart' })).getByRole<HTMLInputElement>('textbox', { name: 'Title' }).value).toBe('Calls 24');
  });

  it('leave the sheet behind on the way to another dashboard', async () => {
    await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs?range=24h&add' });
    expect(strip().getByRole('link', { name: 'Errors', hidden: true }).getAttribute('href')).toBe('#/dashboards/errors?range=24h');
  });

  it('put a removed chart back among the charts the dashboard holds by then', async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs' });
    await menu(user, 'More for Cost by model', 'Remove chart');
    await waitFor(() => expect(cards()).toEqual(['Error rate', 'Calls by vendor', 'TTFT p95 by operation']));
    await menu(user, 'More for Error rate', 'Remove chart');
    await waitFor(() => expect(cards()).toEqual(['Calls by vendor', 'TTFT p95 by operation']));
    // The older Undo brings back its own chart only: the second removal stands.
    const toasts = within(document.querySelector<HTMLElement>('.toasts')!);
    await user.click(within(toasts.getByText('Removed the chart Cost by model.').closest<HTMLElement>('.toast')!).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(cards()).toEqual(['Cost by model', 'Calls by vendor', 'TTFT p95 by operation']));
    expect(writes(calls).at(-1)![3]!.map((c) => c.title)).toEqual(['Cost by model', 'Calls by vendor', 'TTFT p95 by operation']);
  });

  it('draw a chart of traces and one of steps added in the demo, which answers the measures the form offers', async () => {
    // The demo's traces end at the agent run the Traces pages show: the clock is the hour after it.
    vi.setSystemTime(new Date(AGENT_START + 3_600_000));
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs' });
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    let sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Support costs' }));
    await pick(user, sheet, 'Metric', 'Traces');
    await pick(user, sheet, 'Group by', 'Trace name');
    const preview = within(sheet.getByRole('complementary', { name: 'Preview' }));
    // The preview draws the demo's traces, by the names the Traces list lists.
    expect(await preview.findByRole('heading', { level: 3, name: 'Traces by trace name' })).toBeTruthy();
    await waitFor(() => expect(within(preview.getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent))
      .toEqual(expect.arrayContaining([expect.stringContaining('invoke_agent support-bot'), expect.stringContaining('invoke_agent shop-search')])));
    expect(queries(calls).at(-1)).toMatchObject({ grain: 'traces', measures: ['traces'], by: ['trace_name'], interval: 'day' });
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    await waitFor(() => expect(cards()).toEqual([...SAVED, 'Traces by trace name']));
    // Saved, the card draws the thirty traces of the list: no error card in their place.
    expect(await within(box('Traces by trace name')).findByRole('list', { name: 'Legend' })).toBeTruthy();
    expect(box('Traces by trace name').querySelector('.cc-v')!.textContent).toBe('30');
    expect(within(box('Traces by trace name')).queryByText(/unknown measure/)).toBeNull();

    // A measure of steps, as a bar list by tool: the refund the failed traces tried is the one tool that fails.
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Support costs' }));
    await pick(user, sheet, 'Metric', 'Failed tool calls');
    await pick(user, sheet, 'Group by', 'Tool');
    await user.click(type(sheet, 'Bar list'));
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    await waitFor(() => expect(cards()).toEqual([...SAVED, 'Traces by trace name', 'Failed tool calls by tool']));
    const failing = TRACES.filter((t) => t.status === 'error').length;
    expect(failing).toBeGreaterThan(0);
    const tools = await within(box('Failed tool calls by tool')).findByRole('list', { name: 'Failed tool calls by tool' });
    expect(within(tools).getAllByRole('listitem')[0].textContent).toBe(`refund${failing}`);
    expect(screen.queryByText(/unknown measure/)).toBeNull();
  });

  it("keep a chart of traces as saved under a Group by its grain does not have", async () => {
    const { calls } = await renderSettled({ routes: [traced, ...withViews(shared('team', [calls1, traces1]))], hash: '#/dashboards/team?group=operation' });
    // The calls chart takes the dashboard's grouping; the traces grain has no operation, so that chart keeps its own.
    expect(queries(calls).map((q) => [q.grain, q.by])).toEqual([[undefined, ['operation']], ['traces', ['trace_name']]]);
    expect(cards()).toEqual(['Calls', 'Traces']);
    expect(within(box('Calls')).getByText('By operation, per day')).toBeTruthy();
    expect(within(box('Traces')).getByText('By trace name, per day')).toBeTruthy();
    expect(within(box('Traces')).getByRole('list', { name: 'Legend' })).toBeTruthy();
    expect(screen.queryByText('This filter cannot run')).toBeNull();
  });

  it("say a refusal on the card that asked, and for the page only when the address's filter fails every chart", async () => {
    // A filter on a key the traces grain lacks: the calls chart draws, the traces chart says why it cannot.
    const routes = () => [traced, ...withViews(shared('team', [calls1, traces1]), shared('journeys', [traces1]),
      shared('typed', [calls1, { ...calls1, title: 'Typed', query: { measures: ['calls'], where: 'nope:x' } }]))];
    await renderSettled({ routes: routes(), hash: '#/dashboards/team?where=vendor%3Afake-a' });
    expect(cards()).toEqual(['Calls', 'Traces']);
    expect(box('Calls').querySelector('a.cc-v')).toBeTruthy();
    expect(within(box('Traces')).getByText(/^unknown key vendor; the keys are /)).toBeTruthy();
    expect(screen.queryByText('This filter cannot run')).toBeNull();
    // The card that failed keeps its menu.
    expect(within(box('Traces')).getByRole('button', { name: 'More for Traces' })).toBeTruthy();
    cleanup();

    // Every chart of the dashboard refuses the address's filter: it is said once, and Clear filter is the way out.
    const second = await renderSettled({ routes: routes(), hash: '#/dashboards/journeys?where=vendor%3Afake-a' });
    expect(screen.getByText('This filter cannot run')).toBeTruthy();
    expect(screen.getByText(/^unknown key vendor; the keys are /)).toBeTruthy();
    expect(screen.queryAllByRole('heading', { level: 3 })).toEqual([]);
    await second.user.click(screen.getByRole('button', { name: 'Clear filter' }));
    expect(location.hash).toBe('#/dashboards/journeys');
    expect(await screen.findByRole('heading', { level: 3, name: 'Traces' })).toBeTruthy();
    cleanup();

    // A refusal with no filter in the address is the chart's own (a filter typed through the API): no page-wide
    // message with a Clear filter that clears nothing.
    await renderSettled({ routes: routes(), hash: '#/dashboards/typed' });
    expect(cards()).toEqual(['Calls', 'Typed']);
    expect(within(box('Typed')).getByText(/^unknown key nope; the keys are /)).toBeTruthy();
    expect(within(box('Typed')).getByRole('button', { name: 'More for Typed' })).toBeTruthy();
    expect(screen.queryByText('This filter cannot run')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear filter' })).toBeNull();
  });

  it('keep the card and its menu of a chart with no rows, so it can be changed or removed', async () => {
    const quiet: DashboardChart = { title: 'Quiet', type: 'line', span: 1, query: { measures: ['calls'], where: 'operation:no.such.operation' } };
    const { calls, user } = await renderSettled({ routes: withViews(shared('team', [quiet])), hash: '#/dashboards/team' });
    // Not the page-level empty state: the card says it has nothing, and keeps its menu.
    expect(cards()).toEqual(['Quiet']);
    expect(within(box('Quiet')).getByText('No calls match this filter')).toBeTruthy();
    expect(filled()).toEqual(['Add chart']);
    await menu(user, 'More for Quiet', 'Edit chart');
    const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
    await user.click(sheet.getByRole('button', { name: 'Close' }));
    await menu(user, 'More for Quiet', 'Remove chart');
    expect(await screen.findByText('No charts yet')).toBeTruthy();
    expect(writes(calls).at(-1)![3]).toEqual([]);
  });

  it('keep Refresh when no chart has anything to draw, under the cards, and ask every chart again', async () => {
    const quiet = (title: string): DashboardChart => ({ title, type: 'line', span: 1, query: { measures: ['calls'], where: 'operation:no.such.operation' } });
    const { calls, user } = await renderSettled({ routes: withViews(shared('team', [quiet('Quiet'), quiet('Still')])), hash: '#/dashboards/team' });
    expect(cards()).toEqual(['Quiet', 'Still']);
    // One line under the grid says when calls show up, with the way to ask again: a quiet button, not a filled one.
    const again = screen.getByText('Calls made through bobr show up here within a minute.').closest('.dash-again') as HTMLElement;
    expect(again.previousElementSibling?.classList.contains('dash-grid')).toBe(true);
    const refresh = within(again).getByRole('button', { name: 'Refresh' });
    expect(filled()).toEqual(['Add chart']);
    // Every request of the dashboard is sent once more (the two charts share one).
    const asked = queries(calls).length;
    expect(asked).toBeGreaterThan(0);
    await user.click(refresh);
    await waitFor(() => expect(queries(calls).length).toBe(asked * 2));
    expect(queries(calls).slice(asked).map((q) => [q.measures, q.where])).toEqual(queries(calls).slice(0, asked).map((q) => [q.measures, q.where]));
    expect(cards()).toEqual(['Quiet', 'Still']);
  });

  it('offer no Refresh while a chart draws something, with no chart yet, or under a filter of the address', async () => {
    const quiet: DashboardChart = { title: 'Quiet', type: 'line', span: 1, query: { measures: ['calls'], where: 'operation:no.such.operation' } };
    await renderSettled({ routes: withViews(shared('team', [quiet, calls1]), shared('bare', [])), hash: '#/dashboards/team' });
    expect(cards()).toEqual(['Quiet', 'Calls']);
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
    // No chart: nothing to ask again, and the empty state's Add chart is the one way on.
    cleanup();
    await renderSettled({ routes: withViews(shared('bare', [])), hash: '#/dashboards/bare' });
    expect(screen.getByText('No charts yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
    // A filter of the address that matches nothing is cleared in the bar, where it stands: each card says it.
    cleanup();
    await renderSettled({ routes: withViews(shared('team', [calls1])), hash: '#/dashboards/team?where=operation%3Anothing.here' });
    expect(within(box('Calls')).getByText('No calls match this filter')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
  });

  it('keep the cards under a filter of the address that matches nothing', async () => {
    await renderSettled({ routes: withViews(shared('team', [calls1])), hash: '#/dashboards/team?where=operation%3Anothing.here' });
    expect(cards()).toEqual(['Calls']);
    expect(within(box('Calls')).getByRole('button', { name: 'More for Calls' })).toBeTruthy();
    // The card says it, in the page's words; the page has no empty state of its own, and no second Clear filter.
    expect(within(box('Calls')).getByText('No calls match this filter')).toBeTruthy();
    expect(screen.queryByText('Clear the filter to see every call in the range.')).toBeNull();
  });


  it('writes the names of a bar list in the text face, a model\'s as an operation\'s, and only a raw id in the code font', async () => {
    // One answer for every split: two keys of the dimension asked for, and the rest folded by the page.
    const KEYS: Record<string, string[]> = {
      model: ['large-1', 'small-1'], operation: ['support.reply', 'support.classify'], vendor: ['fake-a', 'fake-b'], group: ['support', 'search'],
      caller: ['support-bot', 'ci-bot'], session_id: ['sess-7f3a91c2', 'sess-0b44e8d1'], run: ['run-0193a1b2', 'run-0193a1b3'], vendor_model: ['fake-a/large-1', 'fake-b/large-1-b'],
    };
    const spend: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req) => {
        const dim = (JSON.parse(req.body ?? '{}') as QuerySpec).by?.[0] ?? 'model';
        return { body: {
          columns: [{ name: dim, kind: 'key' }, { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true }],
          rows: KEYS[dim].map((key, n) => ({ keys: [key], values: [4 - n] })), totals: { keys: [], values: [7] }, filters: [], source: 'raw', approximate: false,
        } };
      },
    };
    const dims = Object.keys(KEYS);
    await renderSettled({
      routes: [spend, ...withViews(shared('team', dims.map((dim) => ({ title: `By ${dim}`, type: 'bar' as const, span: 1 as const, query: { measures: ['cost_usd'], by: [dim] } }))))],
      hash: '#/dashboards/team',
    });
    const faces = (dim: string) => [...within(box(`By ${dim}`)).getByRole('list', { name: `By ${dim}` }).querySelectorAll('.hb-l')].map((l) => [l.textContent, l.className]);
    // A model, an operation, a vendor, a group and an agent are names: the text face, as on an agent's page.
    expect(faces('model')).toEqual([['large-1', 'hb-l'], ['small-1', 'hb-l']]);
    for (const dim of ['operation', 'vendor', 'group', 'caller']) expect(faces(dim), dim).toEqual(KEYS[dim].map((key) => [key, 'hb-l']));
    // A session's id, a run's and a vendor's own id for a model are ids: the code font.
    for (const dim of ['session_id', 'run', 'vendor_model']) expect(faces(dim), dim).toEqual(KEYS[dim].map((key) => [key, 'hb-l mono']));
  });

  it('draw a key with no value as the dash, after the keys that have one, in the bar list, the table and the open chart', async () => {
    // A model that streams nothing has no time to first token: the server answers null for it, ranked first.
    const ttft: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req) => {
        const spec = JSON.parse(req.body ?? '{}') as QuerySpec;
        const split = spec.by?.length === 1;
        const row = (key: string, value: number | null, previous: number | null) =>
          ({ keys: split ? [key] : [], values: [value], ...(spec.compare ? { previous: [previous], delta: [value === null || previous === null ? null : value - previous] } : {}) });
        return { body: {
          columns: [...(split ? [{ name: 'model', kind: 'key' }] : []), { name: 'ttft_p95_ms', kind: 'measure', unit: 'ms', additive: false }],
          rows: split ? [row('embed-1', null, null), row('large-1', 420, 400)] : [row('', null, null)],
          totals: { keys: [], values: [split ? 420 : null], ...(spec.compare ? { previous: [400] } : {}) }, filters: [], source: 'raw', approximate: false,
        } };
      },
    };
    const by: DashboardChart['query'] = { measures: ['ttft_p95_ms'], by: ['model'] };
    const { user } = await renderSettled({
      routes: [ttft, ...withViews(shared('team', [
        { title: 'Bars', type: 'bar', span: 1, query: by }, { title: 'Rows', type: 'table', span: 1, query: by },
        { title: 'One', type: 'number', span: 1, query: { measures: ['ttft_p95_ms'] } },
      ]))],
      hash: '#/dashboards/team',
    });
    // The bar list: the model with a value first, the one with none last, a dash and no bar, never "0 ms".
    const bars = within(within(box('Bars')).getByRole('list', { name: 'Bars' })).getAllByRole('listitem');
    expect(bars.map((li) => [li.querySelector('.hb-l')!.textContent, li.querySelector('.hb-v')!.textContent, li.querySelector('.hb-t') !== null]))
      .toEqual([['large-1', '420\u00a0ms', true], ['embed-1', '–', false]]);
    // The table: the same order, the empty cell's dash.
    // A table's line as read: its name (the row's header) and its first value.
    const read = (table: HTMLElement) => within(table).getAllByRole('row').slice(1).map((tr) => [tr.querySelector('th')!.textContent, tr.querySelector('.dtbl-v')!.textContent]);
    expect(read(within(box('Rows')).getByRole('table', { name: 'Rows' }))).toEqual([['large-1', '420\u00a0ms'], ['embed-1', '–']]);
    expect(box('Rows').querySelector('.dtbl-v .none')!.textContent).toBe('–');
    // A number with no value is the dash, and its card is headed by no total.
    expect(box('One').querySelector('.dash-num')!.textContent).toBe('–');
    expect(box('One').querySelector('.cc-v')).toBeNull();
    expect(document.body.textContent).not.toMatch(/(^|\D)0 ms/);
    // Opened large, the series table says the same.
    await user.click(within(box('Bars')).getByRole('link', { name: 'Expand Bars' }));
    const peek = within(await screen.findByRole('complementary', { name: 'Bars' }));
    expect(read(await peek.findByRole('table', { name: 'Series' }))).toEqual([['large-1', '420\u00a0ms'], ['embed-1', '–'], ['All calls', '420\u00a0ms']]);
  });

  it('fold a chart over time to its top 4 and a count of the others, whatever the other charts of the dashboard are titled', async () => {
    // A line chart and a bar list of one metric and grouping get the same title when they are added, and a title is
    // any text a person types: the name of something every object has is one too.
    const by: DashboardChart['query'] = { measures: ['latency_p95_ms'], by: ['model'] };
    const line = (title: string): DashboardChart => ({ title, type: 'line', span: 1, query: by });
    const legends = () => screen.getAllByRole('list', { name: 'Legend' }).map((ul) => within(ul).getAllByRole('listitem').map((li) => li.textContent!.split(',')[0]));
    await renderSettled({ routes: withViews(shared('team', [line('P95 latency by model')])), hash: '#/dashboards/team' });
    const [alone] = legends();
    // After the names and the count, the key of the dashed step: the day that still runs.
    expect(alone).toHaveLength(6);
    expect(alone[4]).toMatch(/^\d+ others$/);
    expect(alone[5]).toBe('Today so far');
    cleanup();
    await renderSettled({
      routes: withViews(shared('team', [
        line('P95 latency by model'), { ...line('P95 latency by model'), type: 'bar' },
        // The same title over another filter: each chart keeps its own rest.
        { ...line('P95 latency by model'), query: { ...by, where: 'operation:support.*' } }, line('constructor'),
      ])),
      hash: '#/dashboards/team',
    });
    expect(cards()).toEqual(['P95 latency by model', 'P95 latency by model', 'P95 latency by model', 'constructor']);
    const [first, filtered, last] = legends();
    expect(first).toEqual(alone);
    expect(last).toEqual(alone);
    // The support operations call two models: that chart has no rest to count, and takes none from the charts beside it.
    expect(filtered).toEqual(['small-1', 'large-1', 'Today so far']);
  });

  it("keep the other person's chart when two people change the project's dashboard at once", async () => {
    const x: DashboardChart = { title: 'Errors', type: 'number', span: 1, query: { measures: ['errors'] } };
    const views = [shared('team', [calls1])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/team' });
    expect(cards()).toEqual(['Calls']);
    // Someone else adds a chart while this page still shows one.
    const theirs = (charts: DashboardChart[], at: string) => {
      const i = views.findIndex((v) => v.name === 'team');
      views[i] = { ...views[i], charts, updated_at: at, updated_by: 'bo@example.com' };
    };
    theirs([calls1, x], '2026-11-24T10:00:00Z');
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    const sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Team' }));
    await pick(user, sheet, 'Metric', 'Cost');
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    // The save with what the page read is refused, the list read again, and the chart added to what it holds now.
    await waitFor(() => expect(cards()).toEqual(['Calls', 'Errors', 'Cost']));
    expect(writes(calls).map((w) => w[3]!.map((c) => c.title))).toEqual([['Calls', 'Cost'], ['Calls', 'Errors', 'Cost']]);
    // The person is told what they did, and nothing of the second try.
    expect(await screen.findByText('Added the chart Cost.')).toBeTruthy();
    expect(document.querySelector('.toast.err')).toBeNull();

    // A move follows its chart to where it is now, and the focus with it.
    theirs([x, calls1, views[0].charts![2]], '2026-11-24T10:05:00Z');
    await menu(user, 'More for Cost', 'Move earlier');
    await waitFor(() => expect(cards()).toEqual(['Errors', 'Cost', 'Calls']));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'More for Cost' })));

    // Undo puts its chart back among the charts the dashboard holds by then, the other person's too.
    await menu(user, 'More for Calls', 'Remove chart');
    await waitFor(() => expect(cards()).toEqual(['Errors', 'Cost']));
    theirs([views[0].charts![0]], '2026-11-24T10:10:00Z');
    const toasts = within(document.querySelector<HTMLElement>('.toasts')!);
    await user.click(within(toasts.getByText('Removed the chart Calls.').closest<HTMLElement>('.toast')!).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(cards()).toEqual(['Errors', 'Calls']));
    expect(await screen.findByText('Put back the chart Calls.')).toBeTruthy();
  });

  it('say so, and show the dashboard as it is now, when a change cannot be made on what someone else stored', async () => {
    const views = [shared('team', [calls1, { ...calls1, title: 'Calls again', span: 2 }])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/team' });
    // Someone else removed the chart this page is about to remove.
    views[0] = { ...views[0], charts: [views[0].charts![1]], updated_at: '2026-11-24T10:00:00Z' };
    await menu(user, 'More for Calls', 'Remove chart');
    const toast = await screen.findByText('The chart Calls is no longer on the dashboard: it was changed or removed since this page read it.');
    expect(toast.closest('.toast')!.className).toContain('err');
    // Nothing was stored over theirs, and the page draws what the dashboard holds.
    expect(writes(calls)).toHaveLength(1);
    expect(views[0].charts!.map((c) => c.title)).toEqual(['Calls again']);
    await waitFor(() => expect(cards()).toEqual(['Calls again']));

    // An edit of a chart that is gone says so in its sheet, which stays open with what was typed.
    await menu(user, 'More for Calls again', 'Edit chart');
    const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
    views[0] = { ...views[0], charts: [calls1], updated_at: '2026-11-24T10:05:00Z' };
    await user.clear(sheet.getByRole('textbox', { name: 'Title' }));
    await user.type(sheet.getByRole('textbox', { name: 'Title' }), 'Renamed');
    await user.click(sheet.getByRole('button', { name: 'Save chart' }));
    expect((await sheet.findByRole('alert')).textContent).toBe('The chart Calls again is no longer on the dashboard: it was changed or removed since this page read it.');
    expect((sheet.getByRole('textbox', { name: 'Title' }) as HTMLInputElement).value).toBe('Renamed');
    // Behind the sheet the page already draws what the dashboard holds.
    await user.click(sheet.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(cards()).toEqual(['Calls']));
    expect(views[0].charts).toEqual([calls1]);
  });

  it('build each change from the charts last saved, before the list is read again', async () => {
    const chart = (title: string, measure: string): DashboardChart => ({ title, type: 'line', span: 1, query: { measures: [measure] } });
    const [cost, errors] = [chart('Cost', 'cost_usd'), chart('Errors', 'errors')];
    const fixtures = withViews(shared('team', [calls1, cost, errors]));
    // The list of views answers at once until held; then every read of it waits to be let go.
    const list = fixtures.find((r) => r.method === 'GET' && r.path === '/admin/v1/views')!;
    const waiting: (() => void)[] = [];
    let held = false;
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/views',
      reply: async (req, match) => {
        if (held) await new Promise<void>((go) => waiting.push(go));
        return list.reply(req, match);
      },
    };
    const { calls, user } = await renderSettled({ routes: [slow, ...fixtures], hash: '#/dashboards/team' });
    const stored = () => writes(calls).map((w) => w[3]!.map((c) => c.title));
    held = true;
    await menu(user, 'More for Calls', 'Remove chart');
    expect(await screen.findByText('Removed the chart Calls.')).toBeTruthy();
    // The list is still being read again. Removing Cost now takes it from what was saved, so Calls stays gone.
    await menu(user, 'More for Cost', 'Remove chart');
    expect(await screen.findByText('Removed the chart Cost.')).toBeTruthy();
    expect(stored()).toEqual([['Cost', 'Errors'], ['Errors']]);
    // The first Undo puts Calls back among what is held by then.
    const toasts = within(document.querySelector<HTMLElement>('.toasts')!);
    await user.click(within(toasts.getByText('Removed the chart Calls.').closest<HTMLElement>('.toast')!).getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Put back the chart Calls.')).toBeTruthy();
    expect(stored().at(-1)).toEqual(['Calls', 'Errors']);
    // A move and an edit are built from the saved charts too.
    await menu(user, 'More for Errors', 'Move earlier');
    expect(await screen.findByText('Moved the chart Errors earlier.')).toBeTruthy();
    expect(stored().at(-1)).toEqual(['Errors', 'Calls']);
    await menu(user, 'More for Calls', 'Edit chart');
    const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
    await user.clear(sheet.getByRole('textbox', { name: 'Title' }));
    await user.type(sheet.getByRole('textbox', { name: 'Title' }), 'Every call');
    await user.click(sheet.getByRole('button', { name: 'Save chart' }));
    expect(await screen.findByText('Saved the chart Every call.')).toBeTruthy();
    expect(stored().at(-1)).toEqual(['Errors', 'Every call']);
    // Let the reads go: the page settles on what was stored last.
    held = false;
    await act(async () => waiting.splice(0).forEach((go) => go()));
    await waitFor(() => expect(cards()).toEqual(['Errors', 'Every call']));
  });

  it("change a chart the person just changed, before the list is read again: the page draws what was saved", async () => {
    const chart = (title: string, measure: string): DashboardChart => ({ title, type: 'line', span: 1, query: { measures: [measure] } });
    const fixtures = withViews(shared('team', [calls1, chart('Cost', 'cost_usd')]));
    // Every read of the list after the page's first waits to be let go: the page has only what its own saves answered.
    const list = fixtures.find((r) => r.method === 'GET' && r.path === '/admin/v1/views')!;
    const waiting: (() => void)[] = [];
    let held = false;
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/views',
      reply: async (req, match) => {
        if (held) await new Promise<void>((go) => waiting.push(go));
        return list.reply(req, match);
      },
    };
    const { calls, user } = await renderSettled({ routes: [slow, ...fixtures], hash: '#/dashboards/team' });
    const stored = () => writes(calls).map((w) => w[3]!.map((c) => c.title));
    const rename = async (from: string, to: string) => {
      await menu(user, `More for ${from}`, 'Edit chart');
      const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
      // The sheet opens on the chart as it is now.
      expect((sheet.getByRole('textbox', { name: 'Title' }) as HTMLInputElement).value).toBe(from);
      await user.clear(sheet.getByRole('textbox', { name: 'Title' }));
      await user.type(sheet.getByRole('textbox', { name: 'Title' }), to);
      await user.click(sheet.getByRole('button', { name: 'Save chart' }));
      expect(await screen.findByText(`Saved the chart ${to}.`)).toBeTruthy();
    };
    held = true;
    await rename('Calls', 'Every call');
    // The card is the chart as saved, with the list still being read again.
    await waitFor(() => expect(cards()).toEqual(['Every call', 'Cost']));
    expect(waiting.length).toBeGreaterThan(0);
    // A second edit of the same card is made on the chart as it now is.
    await rename('Every call', 'All calls');
    await waitFor(() => expect(cards()).toEqual(['All calls', 'Cost']));
    expect(stored()).toEqual([['Every call', 'Cost'], ['All calls', 'Cost']]);
    // And so is its removal, and the Undo of that.
    await menu(user, 'More for All calls', 'Remove chart');
    expect(await screen.findByText('Removed the chart All calls.')).toBeTruthy();
    await waitFor(() => expect(cards()).toEqual(['Cost']));
    expect(stored().at(-1)).toEqual(['Cost']);
    const toasts = within(document.querySelector<HTMLElement>('.toasts')!);
    await user.click(within(toasts.getByText('Removed the chart All calls.').closest<HTMLElement>('.toast')!).getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Put back the chart All calls.')).toBeTruthy();
    await waitFor(() => expect(cards()).toEqual(['All calls', 'Cost']));
    // The person's own change is never told as someone else's.
    expect(document.querySelector('.toast.err')).toBeNull();
    expect(screen.queryByText(/is no longer on the dashboard/)).toBeNull();
    // Each save named what the one before answered: none was refused and made again.
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/views').length).toBe(1 + waiting.length);
    expect(stored()).toHaveLength(4);
    // Let the reads go: the page stays on what was stored last.
    held = false;
    await act(async () => waiting.splice(0).forEach((go) => go()));
    await waitFor(() => expect(cards()).toEqual(['All calls', 'Cost']));
  });

  // Each save's answer draws the charts again. The focus goes with a moved chart when its own save is drawn, not
  // with the first answer that comes: that one may be an earlier move's, with the chart still at its old place.
  it('keep the focus on the chart moved last when a second move is pressed before the first is stored', async () => {
    const chart = (title: string, measure: string): DashboardChart => ({ title, type: 'line', span: 1, query: { measures: [measure] } });
    const fixtures = withViews(shared('team', [calls1, chart('Cost', 'cost_usd'), chart('Errors', 'errors'), chart('Tokens', 'input_tokens')]));
    // Every save waits to be let go, in the order it was sent.
    const put = fixtures.find((r) => r.method === 'PUT')!;
    const waiting: (() => void)[] = [];
    const slow: FixtureRoute = {
      ...put,
      reply: async (req, match) => {
        await new Promise<void>((go) => waiting.push(go));
        return put.reply(req, match);
      },
    };
    const letGo = async () => {
      await waitFor(() => expect(waiting.length).toBeGreaterThan(0));
      await act(async () => waiting.shift()!());
    };
    const { calls, user } = await renderSettled({ routes: [slow, ...fixtures], hash: '#/dashboards/team' });
    await menu(user, 'More for Calls', 'Move later');
    await menu(user, 'More for Errors', 'Move later');
    // The first move is stored and drawn: Errors has not moved yet.
    await letGo();
    await waitFor(() => expect(cards()).toEqual(['Cost', 'Calls', 'Errors', 'Tokens']));
    // The second named what the page read before the first: refused, read again, made on what is stored now.
    await letGo();
    await letGo();
    await waitFor(() => expect(cards()).toEqual(['Cost', 'Calls', 'Tokens', 'Errors']));
    expect(writes(calls).map((w) => w[3]!.map((c) => c.title))).toEqual([
      ['Cost', 'Calls', 'Errors', 'Tokens'], ['Calls', 'Cost', 'Tokens', 'Errors'], ['Cost', 'Calls', 'Tokens', 'Errors'],
    ]);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'More for Errors' })));
  });

  // A move that is refused leaves the focus of the one pressed after it alone.
  it('follow the second move with the focus when the first one is refused', async () => {
    const chart = (title: string, measure: string): DashboardChart => ({ title, type: 'line', span: 1, query: { measures: [measure] } });
    const fixtures = withViews(shared('team', [calls1, chart('Cost', 'cost_usd'), chart('Errors', 'errors'), chart('Tokens', 'input_tokens')]));
    const put = fixtures.find((r) => r.method === 'PUT')!;
    const waiting: (() => void)[] = [];
    let sent = 0;
    const slow: FixtureRoute = {
      ...put,
      reply: async (req, match) => {
        const first = sent++ === 0;
        await new Promise<void>((go) => waiting.push(go));
        return first ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : put.reply(req, match);
      },
    };
    const { user } = await renderSettled({ routes: [slow, ...fixtures], hash: '#/dashboards/team' });
    await menu(user, 'More for Calls', 'Move later');
    await menu(user, 'More for Errors', 'Move later');
    await waitFor(() => expect(waiting).toHaveLength(2));
    await act(async () => waiting.shift()!());
    expect((await screen.findByText('the store did not answer')).closest('.toast')!.className).toContain('err');
    await act(async () => waiting.shift()!());
    await waitFor(() => expect(cards()).toEqual(['Calls', 'Cost', 'Tokens', 'Errors']));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'More for Errors' })));
  });

  it('make a new dashboard under a name of its own, and start it empty', async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards' });
    await user.click(strip().getByRole('button', { name: 'New dashboard' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'New dashboard' }));
    const create = dialog.getByRole('button', { name: 'Create dashboard' });
    // The filled button waits for a name.
    expect(create).toHaveProperty('disabled', true);
    const name = dialog.getByRole('textbox', { name: 'Name' });
    await user.type(name, 'Latency');
    await user.click(create);
    expect(dialog.getByText("Latency is one of bobr's own dashboards. Pick another name.")).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'Cost by operation');
    await user.click(create);
    expect(dialog.getByText('Cost by operation is a saved chart view. Pick another name.')).toBeTruthy();
    expect(writes(calls)).toEqual([]);
    await user.clear(name);
    // Plain words in, the stored name derived: a comma cannot be kept, so the field says how the name will read.
    await user.type(name, 'Support, team');
    expect(dialog.getByText('It will read "Support team".')).toBeTruthy();
    // It is the person's own until they say otherwise: the switch starts off for who may change the project too, as
    // "Shared" does when a view is saved.
    const everyone = dialog.getByRole('switch', { name: 'Everyone in the project sees it' });
    expect(everyone.getAttribute('aria-checked')).toBe('false');
    expect(document.getElementById(everyone.getAttribute('aria-describedby')!)!.textContent).toBe('On, everyone in the project sees it.');
    await user.click(create);
    await waitFor(() => expect(location.hash).toBe('#/dashboards/support-team'));
    expect(writes(calls)).toEqual([['PUT', '/admin/v1/views/support-team', '', []]]);
    // The write only creates: the server refuses it when a dashboard of the name was stored meanwhile.
    expect(JSON.parse(calls.find((c) => c.method === 'PUT')!.body!)).toEqual({ page: 'dashboard', query: {}, charts: [], expected_absent: true });
    expect(await screen.findByText('Created the dashboard Support team.')).toBeTruthy();
    expect(await screen.findByText('No charts yet')).toBeTruthy();
    expect(screen.getByText('Add the first chart: pick a metric, a grouping and a chart type.')).toBeTruthy();
    expect(strip().getByRole('link', { name: 'Support team' }).getAttribute('aria-current')).toBe('page');
    // One filled button on the page: on an empty dashboard it is the empty state's, and the header has none.
    expect(filled()).toEqual(['Add chart']);
    expect(screen.getByRole('button', { name: 'Add chart' }).closest('.empty')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'More for Support team' })).toBeTruthy();
  });

  it("make the project's dashboard only when the switch is turned on, and start it off again the next time", async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards' });
    const everyone = () => screen.getByRole('switch', { name: 'Everyone in the project sees it' });
    await user.click(strip().getByRole('button', { name: 'New dashboard' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'New dashboard' }));
    await user.type(dialog.getByRole('textbox', { name: 'Name' }), 'Support team');
    await user.click(everyone());
    expect(everyone().getAttribute('aria-checked')).toBe('true');
    await user.click(dialog.getByRole('button', { name: 'Create dashboard' }));
    await waitFor(() => expect(location.hash).toBe('#/dashboards/support-team'));
    expect(writes(calls)).toEqual([['PUT', '/admin/v1/views/support-team?shared=true', '', []]]);
    // The next one is the person's own again: the choice made for one dashboard is not kept for another.
    await user.click(strip().getByRole('button', { name: 'New dashboard' }));
    await screen.findByRole('dialog', { name: 'New dashboard' });
    expect(everyone().getAttribute('aria-checked')).toBe('false');
    await user.click(everyone());
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(strip().getByRole('button', { name: 'New dashboard' }));
    await screen.findByRole('dialog', { name: 'New dashboard' });
    expect(everyone().getAttribute('aria-checked')).toBe('false');
  });

  it('delete a dashboard after asking, go back to Overview, and put it back from the toast', async () => {
    const { calls, user } = await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs?range=24h' });
    await menu(user, 'More for Support costs', 'Delete dashboard');
    const ask = within(await screen.findByRole('dialog', { name: 'Delete Support costs?' }));
    expect(ask.getByText('Its 4 charts go with it. The calls they count stay.')).toBeTruthy();
    await user.click(ask.getByRole('button', { name: 'Delete dashboard' }));
    // Overview keeps the range.
    await waitFor(() => expect(location.hash).toBe('#/dashboards?range=24h'));
    // The delete names the updated_at the page read, so it removes only the dashboard the person saw.
    expect(writes(calls)).toEqual([['DELETE', '/admin/v1/views/support-costs', 'expected_updated_at=2026-11-20T09%3A00%3A00Z', undefined]]);
    expect(await screen.findByText('Deleted the dashboard Support costs.')).toBeTruthy();
    await waitFor(() => expect(strip().queryByRole('link', { name: 'Support costs' })).toBeNull());
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await strip().findByRole('link', { name: 'Support costs' })).toBeTruthy();
    expect(writes(calls).at(-1)!.slice(0, 2)).toEqual(['PUT', '/admin/v1/views/support-costs']);
    expect(writes(calls).at(-1)![3]!.map((c) => c.title)).toEqual(SAVED);
    // Put back as a new dashboard: it replaces none that took the name meanwhile.
    expect(JSON.parse(calls.findLast((c) => c.method === 'PUT')!.body!)).toMatchObject({ expected_absent: true });
    expect(await screen.findByText('Put back the dashboard Support costs.')).toBeTruthy();
  });

  it("say a dashboard of the name exists now, and show it, when someone made one since the list was read", async () => {
    const views: SavedView[] = [shared('ops', [calls1])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/ops' });
    // Someone else stores the project's dashboard Team, with two charts, after this page read the list.
    views.push({ ...shared('team', [calls1, { ...calls1, title: 'Errors' }]), updated_at: '2026-11-24T10:00:00Z', updated_by: 'bo@example.com' });
    await user.click(strip().getByRole('button', { name: 'New dashboard' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'New dashboard' }));
    await user.type(dialog.getByRole('textbox', { name: 'Name' }), 'Team');
    // The project's, by the switch: off, the dashboard would be the person's own, and Team would be free.
    await user.click(dialog.getByRole('switch', { name: 'Everyone in the project sees it' }));
    expect(dialog.getByRole('switch', { name: 'Everyone in the project sees it' }).getAttribute('aria-checked')).toBe('true');
    await user.click(dialog.getByRole('button', { name: 'Create dashboard' }));
    // The page's own list has no Team, so the name passes its check; the server refuses the write.
    expect(await dialog.findByText('A dashboard named Team exists now.')).toBeTruthy();
    // The field says it, as it says a name the page's own check refuses.
    expect(dialog.getByRole('textbox', { name: 'Name' }).getAttribute('aria-invalid')).toBe('true');
    expect(writes(calls)).toEqual([['PUT', '/admin/v1/views/team?shared=true', '', []]]);
    // Their charts are as they stored them, and the list is read again: the strip shows the dashboard.
    expect(views.find((v) => v.name === 'team')!.charts!.map((c) => c.title)).toEqual(['Calls', 'Errors']);
    expect(await strip().findByRole('link', { name: 'Team' })).toBeTruthy();
    // The dialog stays open with what was typed, and the page stays where it was.
    expect((dialog.getByRole('textbox', { name: 'Name' }) as HTMLInputElement).value).toBe('Team');
    expect(location.hash).toBe('#/dashboards/ops');
    expect(document.querySelector('.toast')).toBeNull();
  });

  it("keep a colleague's chart on a delete: the dialog says the dashboard changed, and Undo puts back what was stored", async () => {
    const errors: DashboardChart = { title: 'Errors', type: 'number', span: 1, query: { measures: ['errors'] } };
    const views = [shared('team', [calls1])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/team' });
    // A colleague adds a chart while this page still shows one.
    views[0] = { ...views[0], charts: [calls1, errors], updated_at: '2026-11-24T10:00:00Z', updated_by: 'bo@example.com' };
    await menu(user, 'More for Team', 'Delete dashboard');
    const ask = within(await screen.findByRole('dialog', { name: 'Delete Team?' }));
    expect(ask.getByText('Its chart goes with it, for everyone in the project. The calls they count stay.')).toBeTruthy();
    await user.click(ask.getByRole('button', { name: 'Delete dashboard' }));
    // Refused: nothing is deleted, the dialog says why, and behind it the page draws what the dashboard holds now.
    expect((await ask.findByRole('alert')).textContent).toBe('Someone changed the dashboard Team since this page read it. Look at what it holds now, then delete it again.');
    expect(views[0].charts).toHaveLength(2);
    await waitFor(() => expect(cards()).toEqual(['Calls', 'Errors']));
    expect(await ask.findByText('Its 2 charts go with it, for everyone in the project. The calls they count stay.')).toBeTruthy();
    expect(location.hash).toBe('#/dashboards/team');
    // Asked again, the delete names what the page read since, and goes through.
    await user.click(ask.getByRole('button', { name: 'Delete dashboard' }));
    await waitFor(() => expect(location.hash).toBe('#/dashboards'));
    expect(writes(calls).map((w) => w.slice(0, 3))).toEqual([
      ['DELETE', '/admin/v1/views/team', 'shared=true&expected_updated_at=2026-11-20T09%3A00%3A00Z'],
      ['DELETE', '/admin/v1/views/team', 'shared=true&expected_updated_at=2026-11-24T10%3A00%3A00Z'],
    ]);
    expect(views).toEqual([]);
    // Undo puts back both charts, the colleague's with it.
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Put back the dashboard Team.')).toBeTruthy();
    expect(views[0].charts!.map((c) => c.title)).toEqual(['Calls', 'Errors']);
  });

  // The person's own Team stands in for the project's Team, and is deleted elsewhere (another tab, a colleague on
  // the same key) while this page still shows it. A server answers its delete 409 with a sentence that names
  // shared=true, or 404. Either way nothing may lead on to the project's dashboard: before, the dialog stayed open,
  // took the project's dashboard as its subject when the list was read again, and a second press deleted that.
  const refusals: [string, FixtureRoute[]][] = [
    ['as the demo answers', []],
    ['409', [{ method: 'DELETE', path: '/admin/v1/views/team', reply: () => ({ status: 409, body: { error: { code: 'conflict', message: "view team is the project's shared view, not your own: send the delete with shared=true" } } }) }]],
    ['404', [{ method: 'DELETE', path: '/admin/v1/views/team', reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'view team not found' } } }) }]],
  ];
  it.each(refusals)("never delete the project's dashboard in place of the person's own that is already gone: %s", async (_, routes) => {
    const errors: DashboardChart = { title: 'Errors', type: 'number', span: 1, query: { measures: ['errors'] } };
    const views = [shared('team', [calls1, errors]), { ...shared('team', [calls1]), owner: 'ana@example.com', updated_at: '2026-11-21T09:00:00Z' }];
    const { calls, user } = await renderSettled({ routes: [...routes, ...overViews(views)], hash: '#/dashboards/team?range=24h' });
    // The page holds the person's own Team: one chart, and a delete that is theirs alone.
    expect(cards()).toEqual(['Calls']);
    views.splice(1, 1);
    const read = lists(calls);
    await menu(user, 'More for Team', 'Delete dashboard');
    const ask = within(await screen.findByRole('dialog', { name: 'Delete Team?' }));
    expect(ask.getByText('Its chart goes with it. The calls they count stay.')).toBeTruthy();
    await user.click(ask.getByRole('button', { name: 'Delete dashboard' }));
    // The list is read again. Whatever is left to press after it, a second press must not reach the project's Team.
    await waitFor(() => expect(lists(calls)).toBeGreaterThan(read));
    await act(async () => undefined);
    for (const again of screen.queryAllByRole('button', { name: 'Delete dashboard' })) await user.click(again);
    await act(async () => undefined);
    expect(writes(calls).map((w) => w.slice(0, 3))).toEqual([['DELETE', '/admin/v1/views/team', 'expected_updated_at=2026-11-21T09%3A00%3A00Z']]);
    expect(views.map((v) => [v.owner, v.charts!.length])).toEqual([['', 2]]);
    // The delete is done: the dialog is closed, the page is Overview, and the toast says whose is gone and whose stays.
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(location.hash).toBe('#/dashboards?range=24h');
    const said = await screen.findByText("Your dashboard Team was already deleted. The project's dashboard of that name is still there.");
    expect(said.closest('.toast')!.className).not.toContain('err');
    // Nothing was deleted here, so there is nothing to put back.
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(strip().getByRole('link', { name: 'Team' })).toBeTruthy();
  });

  it("close an open delete question when the page's dashboard is no longer the person's own but the project's", async () => {
    const errors: DashboardChart = { title: 'Errors', type: 'number', span: 1, query: { measures: ['errors'] } };
    const projects = shared('team', [calls1, errors]);
    const own = { ...shared('team', [calls1]), owner: 'ana@example.com', updated_at: '2026-11-21T09:00:00Z' };
    // The person's own Team is stored again, so its delete is refused, and deleted just after: the read that words the
    // refusal still finds it, and the page's own read after it does not.
    let asked = -1;
    const races: FixtureRoute[] = [
      { method: 'DELETE', path: '/admin/v1/views/team', reply: () => {
        asked = 0;
        return { status: 409, body: { error: { code: 'conflict', message: 'view team was changed by another write since it was read' } } };
      } },
      { method: 'GET', path: '/admin/v1/views', reply: () => ({ body: { views: asked < 0 || asked++ === 0 ? [projects, own] : [projects] } }) },
    ];
    const { calls, user } = await renderSettled({ routes: [...races, ...analyticsFixtures()], hash: '#/dashboards/team' });
    expect(cards()).toEqual(['Calls']);
    await menu(user, 'More for Team', 'Delete dashboard');
    await user.click(within(await screen.findByRole('dialog', { name: 'Delete Team?' })).getByRole('button', { name: 'Delete dashboard' }));
    // The page now holds the project's Team. The question was about the person's own: it does not ask on about this one.
    await waitFor(() => expect(cards()).toEqual(['Calls', 'Errors']));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete dashboard' })).toBeNull();
    expect(writes(calls).map((w) => w[2])).toEqual(['expected_updated_at=2026-11-21T09%3A00%3A00Z']);
    // Asked for on purpose, the project's dashboard has its own question, which says whom it goes for.
    await menu(user, 'More for Team', 'Delete dashboard');
    expect(within(await screen.findByRole('dialog', { name: 'Delete Team?' })).getByText('Its 2 charts go with it, for everyone in the project. The calls they count stay.')).toBeTruthy();
  });

  // The person's own Team stands in for the project's Team, with an Add chart or Edit chart sheet open over it, and
  // is deleted elsewhere. The sheet's save is refused and the list is read again: it holds the project's Team under
  // the name. Before, the sheet opened again over that one, and its next save changed it for everyone, unsaid.
  it.each(['Add chart', 'Edit chart'])("never move an open %s sheet from the person's own dashboard to the project's of its name", async (which) => {
    const errors: DashboardChart = { title: 'Errors', type: 'number', span: 1, query: { measures: ['errors'] } };
    const views = [shared('team', [calls1, errors]), { ...shared('team', [calls1]), owner: 'ana@example.com', updated_at: '2026-11-21T09:00:00Z' }];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/team?range=24h' });
    expect(cards()).toEqual(['Calls']);
    const adds = which === 'Add chart';
    const title = adds ? 'Add a chart to Team' : 'Edit chart';
    // save changes the open sheet's form, so its filled button can be pressed, and presses it.
    const save = async () => {
      const sheet = within(screen.getByRole('dialog', { name: title }));
      if (adds) await pick(user, sheet, 'Metric', 'Error rate');
      else await user.type(sheet.getByRole('textbox', { name: 'Title' }), ' today');
      await user.click(sheet.getByRole('button', { name: adds ? 'Add chart' : 'Save chart' }));
    };
    if (adds) await user.click(screen.getByRole('button', { name: 'Add chart' }));
    else await menu(user, 'More for Calls', 'Edit chart');
    await screen.findByRole('dialog', { name: title });
    // Their own Team is deleted in another tab. The save here finds it gone, and the list is read again.
    views.splice(1, 1);
    const read = lists(calls);
    await save();
    await waitFor(() => expect(lists(calls)).toBeGreaterThanOrEqual(read + 2));
    await act(async () => undefined);
    // Whatever sheet is open after it, a save from it must not reach the project's Team.
    if (screen.queryByRole('dialog', { name: title })) await save();
    await act(async () => undefined);
    expect(writes(calls).map((w) => w.slice(0, 3))).toEqual([['PUT', '/admin/v1/views/team', '']]);
    expect(views.map((v) => [v.owner, v.charts!.map((c) => c.title)])).toEqual([['', ['Calls', 'Errors']]]);
    // The sheet is closed, on the dashboard's own address, and the toast says whose is gone and whose stays.
    expect(screen.queryByRole('dialog')).toBeNull();
    await waitFor(() => expect(location.hash).toBe('#/dashboards/team?range=24h'));
    const said = await screen.findByText("Your dashboard Team was already deleted. The project's dashboard of that name is still there.");
    expect(said.closest('.toast')!.className).not.toContain('err');
    expect(screen.getAllByText(/^Your dashboard Team was already deleted/)).toHaveLength(1);
    // The page shows the project's Team. A sheet asked for on purpose over it opens, stays, and saves for everyone.
    expect(cards()).toEqual(['Calls', 'Errors']);
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    const chosen = within(await screen.findByRole('dialog', { name: 'Add a chart to Team' }));
    await pick(user, chosen, 'Metric', 'Error rate');
    await user.click(chosen.getByRole('button', { name: 'Add chart' }));
    await waitFor(() => expect(writes(calls).at(-1)!.slice(0, 2)).toEqual(['PUT', '/admin/v1/views/team?shared=true']));
    expect(await screen.findByText('Added the chart Error rate.')).toBeTruthy();
  });

  it("close an open Add chart sheet when its dashboard is gone and none has its name, and say so", async () => {
    const views = [{ ...shared('solo', [calls1]), owner: 'ana@example.com' }, shared('ops', [])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/solo' });
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    const sheet = within(await screen.findByRole('dialog', { name: 'Add a chart to Solo' }));
    await pick(user, sheet, 'Metric', 'Error rate');
    views.splice(0, 1);
    await user.click(sheet.getByRole('button', { name: 'Add chart' }));
    expect(await screen.findByText('Your dashboard Solo was already deleted.')).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/dashboards/solo'));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByText('No dashboard named solo')).toBeTruthy();
    expect(writes(calls).map((w) => w.slice(0, 3))).toEqual([['PUT', '/admin/v1/views/solo', '']]);
  });

  it("close an open sheet over the project's dashboard when the person's own of its name stands in its place", async () => {
    const views = [shared('team', [calls1])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/team' });
    await menu(user, 'More for Calls', 'Edit chart');
    const sheet = within(await screen.findByRole('dialog', { name: 'Edit chart' }));
    // A colleague changes the chart, and the person makes a Team of their own in another tab.
    views[0] = { ...views[0], charts: [{ ...calls1, title: 'All calls' }], updated_at: '2026-11-24T10:00:00Z', updated_by: 'bo@example.com' };
    views.push({ ...shared('team', [calls1]), owner: 'ana@example.com', updated_at: '2026-11-24T10:01:00Z' });
    await user.type(sheet.getByRole('textbox', { name: 'Title' }), ' today');
    await user.click(sheet.getByRole('button', { name: 'Save chart' }));
    // The save is refused, as the chart is no longer the one the sheet shows. The list read again holds the person's
    // own Team under the name: the sheet was the project's, so it does not open over this one.
    expect(await screen.findByText("Your own dashboard Team opens in place of the project's now.")).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/dashboards/team'));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(cards()).toEqual(['Calls']);
    expect(writes(calls).map((w) => w.slice(0, 2))).toEqual([['PUT', '/admin/v1/views/team?shared=true']]);
    expect(views.map((v) => [v.owner, v.charts!.map((c) => c.title)])).toEqual([['', ['All calls']], ['ana@example.com', ['Calls']]]);
  });

  it('take a delete the server answers 404 as done: the dialog closes, Overview opens, the list is read again, and nothing offers Undo', async () => {
    const views = [shared('team', [calls1]), shared('ops', [])];
    const { calls, user } = await renderSettled({ routes: overViews(views), hash: '#/dashboards/team?range=24h' });
    // A colleague deletes the project's Team first.
    views.splice(0, 1);
    const read = lists(calls);
    await menu(user, 'More for Team', 'Delete dashboard');
    await user.click(within(await screen.findByRole('dialog', { name: 'Delete Team?' })).getByRole('button', { name: 'Delete dashboard' }));
    const said = await screen.findByText('The dashboard Team was already deleted.');
    // It is what the person asked for, so no failure, and no sentence of the server's in a dialog.
    expect(said.closest('.toast')!.className).not.toContain('err');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByText('view team not found')).toBeNull();
    // Overview keeps the range, and the strip is the list as it is now.
    expect(location.hash).toBe('#/dashboards?range=24h');
    await waitFor(() => expect(strip().queryByRole('link', { name: 'Team' })).toBeNull());
    expect(lists(calls)).toBeGreaterThan(read);
    expect(strip().getByRole('link', { name: 'Ops' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(writes(calls).map((w) => w.slice(0, 3))).toEqual([['DELETE', '/admin/v1/views/team', 'shared=true&expected_updated_at=2026-11-20T09%3A00%3A00Z']]);
  });

  it('put back what the delete answered, and leave a dashboard that took the name since as it is', async () => {
    const errors: DashboardChart = { title: 'Errors', type: 'number', span: 1, query: { measures: ['errors'] } };
    const views = [shared('team', [calls1])];
    // The server answers the dashboard as it was stored when it went: here with a chart this page never drew.
    const answered: FixtureRoute = {
      method: 'DELETE', path: '/admin/v1/views/team',
      reply: () => {
        const [view] = views.splice(0, 1);
        return { body: { name: 'team', deleted: true, view: { ...view, charts: [calls1, errors] } } };
      },
    };
    const { calls, user } = await renderSettled({ routes: [answered, ...overViews(views)], hash: '#/dashboards/team' });
    expect(cards()).toEqual(['Calls']);
    await menu(user, 'More for Team', 'Delete dashboard');
    await user.click(within(await screen.findByRole('dialog', { name: 'Delete Team?' })).getByRole('button', { name: 'Delete dashboard' }));
    expect(await screen.findByText('Deleted the dashboard Team.')).toBeTruthy();
    // Someone else makes a dashboard under the name before Undo is pressed.
    views.push({ ...shared('team', [{ ...calls1, title: 'Theirs' }]), updated_at: '2026-11-24T10:05:00Z', updated_by: 'bo@example.com' });
    await user.click(screen.getByRole('button', { name: 'Undo' }));
    const toast = await screen.findByText('A dashboard named Team exists now. The deleted one was not put back.');
    expect(toast.closest('.toast')!.className).toContain('err');
    // The put-back held what the delete answered, and replaced nothing: theirs is as they stored it, and in the strip.
    expect(writes(calls).at(-1)).toEqual(['PUT', '/admin/v1/views/team?shared=true', '', [calls1, errors]]);
    expect(views[0].charts!.map((c) => c.title)).toEqual(['Theirs']);
    expect(await strip().findByRole('link', { name: 'Team' })).toBeTruthy();
  });

  it("show the project's dashboard to a reader with nothing to change it, and let them make their own", async () => {
    const { calls, user } = await renderSettled({ routes: [reader, ...analyticsFixtures()], hash: '#/dashboards' });
    // Ana's own dashboard is hers alone: a reader does not see it.
    expect(strip().getAllByRole('link')).toHaveLength(7);
    await user.click(strip().getByRole('button', { name: 'New dashboard' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'New dashboard' }));
    expect(dialog.queryByRole('switch')).toBeNull();
    await user.type(dialog.getByRole('textbox', { name: 'Name' }), 'mine');
    await user.click(dialog.getByRole('button', { name: 'Create dashboard' }));
    await waitFor(() => expect(writes(calls)).toEqual([['PUT', '/admin/v1/views/mine', '', []]]));
  });

  it("leave the project's dashboard as it is for a reader: no Add chart, no card menu, no delete", async () => {
    await renderSettled({ routes: [reader, ...withViews(shared('team', [calls1]), shared('ops', []))], hash: '#/dashboards/team' });
    expect(cards()).toEqual(['Calls']);
    expect(screen.queryByRole('button', { name: 'Add chart' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^More for/ })).toBeNull();
    // The expand control stays: it changes nothing.
    expect(within(box('Calls')).getByRole('link', { name: 'Expand Calls' })).toBeTruthy();
    await act(async () => {
      location.hash = '#/dashboards/ops';
    });
    expect(await screen.findByText('No charts yet')).toBeTruthy();
    expect(screen.getByText('Whoever owns this dashboard has not added a chart yet.')).toBeTruthy();
    expect(filled()).toEqual([]);
  });

  it("say in the Add chart sheet over the project's dashboard that everyone sees the chart, and not over the person's own", async () => {
    const WHO = 'Everyone in the project sees this chart.';
    const { user } = await renderSettled({ routes: withViews(shared('team', [calls1])), hash: '#/dashboards/team' });
    await user.click(screen.getByRole('button', { name: 'Add chart' }));
    expect(within(await screen.findByRole('dialog', { name: 'Add a chart to Team' })).getByText(WHO)).toBeTruthy();
    cleanup();
    await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/support-costs?add' });
    expect(screen.getByRole('dialog', { name: 'Add a chart to Support costs' })).toBeTruthy();
    expect(screen.queryByText(WHO)).toBeNull();
  });

  it('ask before deleting a dashboard everyone sees, and hold Add chart at 24 charts', async () => {
    const many = Array.from({ length: 24 }, (_, i): DashboardChart => ({ ...calls1, title: `Calls ${i + 1}` }));
    const { user } = await renderSettled({ routes: withViews(shared('team', many)), hash: '#/dashboards/team' });
    const add = screen.getByRole('button', { name: 'Add chart' });
    expect([add.hasAttribute('disabled'), add.getAttribute('title')]).toEqual([true, 'A dashboard holds at most 24 charts.']);
    await menu(user, 'More for Team', 'Delete dashboard');
    const ask = within(await screen.findByRole('dialog', { name: 'Delete Team?' }));
    expect(ask.getByText('Its 24 charts go with it, for everyone in the project. The calls they count stay.')).toBeTruthy();
  });

  it('wait quietly while the list of views loads, and say so with a retry when it cannot be read', async () => {
    let answer: (r: { status?: number; body: unknown }) => void = () => undefined;
    let asked = 0;
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/views',
      reply: () => (++asked === 1 ? new Promise((r) => { answer = r; }) : { body: { views: [shared('team', [calls1])] } }),
    };
    const { user } = await renderSettled({ routes: [slow, ...analyticsFixtures()], hash: '#/dashboards/team' });
    // Not read yet: a placeholder, never "No dashboard named".
    expect(screen.getByRole('status', { name: 'Loading the dashboard' })).toBeTruthy();
    expect(screen.queryByText('No dashboard named team')).toBeNull();
    expect(strip().getAllByRole('link')).toHaveLength(7);
    await act(async () => answer({ status: 500, body: { error: { code: 'internal', message: 'The views could not be read.' } } }));
    expect(await screen.findByText('The views could not be read.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(cards()).toEqual(['Calls']));
  });

  it('say so when no dashboard has the name, once the list is read', async () => {
    await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards/nope' });
    expect(screen.getByText('No dashboard named nope')).toBeTruthy();
    expect(strip().getAllByRole('link')).toHaveLength(8);
  });

  it('offer New dashboard on the empty demo, after the seven presets', async () => {
    await renderSettled({ routes: analyticsFixtures(), hash: '#/dashboards', search: '?fixture=empty' });
    expect(strip().getAllByRole('link')).toHaveLength(7);
    expect(strip().getByRole('button', { name: 'New dashboard' })).toBeTruthy();
  });
});
