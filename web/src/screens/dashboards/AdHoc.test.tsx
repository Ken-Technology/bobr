// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import type { QuerySpec, SavedView } from '../analytics/analytics';
import { analyticsFixtures, viewFixtures } from '../analytics/fixtures';
import { keyFixtures } from '../keys/fixtures';

const calls: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [], next_cursor: '' } }) };
const routes = (): FixtureRoute[] => [calls, ...analyticsFixtures()];
const queries = (sent: ApiRequest[]): QuerySpec[] => sent.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as QuerySpec);
// Overview groups by nothing, so the requests by a dimension are the open chart's.
const own = (sent: ApiRequest[]): QuerySpec[] => queries(sent).filter((q) => q.by?.length);
// viewReads is how often the list of views was read.
const viewReads = (sent: ApiRequest[]) => sent.filter((c) => c.method === 'GET' && c.path === '/admin/v1/views').length;
const writes = (sent: ApiRequest[]) => sent.filter((c) => c.method !== 'GET' && c.path.startsWith('/admin/v1/views/'))
  .map((c) => [c.method, c.path, c.body ? (JSON.parse(c.body) as unknown) : undefined] as const);
// over answers the views from a list the test keeps, in place of the demo's own: what the test changes there is
// what someone else stored since the page read the list. chartView is a chart's view in it.
const over = (views: SavedView[]): FixtureRoute[] => [...viewFixtures(views), ...routes()];
const chartView = (name: string, owner: string, by: string, at = '2026-11-20T09:00:00Z'): SavedView =>
  ({ project: 'demo', name, owner, page: 'analytics', query: { measures: ['cost_usd'], by: [by], window: '7d' }, updated_at: at, updated_by: owner || 'bo@example.com' });
// The open chart: the peek, named by the chart's title, "<Metric> by <dimension>".
const region = (title: string | RegExp = / by /) => screen.getByRole('complementary', { name: title });
const peek = (title?: string | RegExp) => within(region(title));
// The chart's own toolbar, over the plot; the dashboard's bar is the toolbar named "Dashboard".
const tools = () => within(peek().getByRole('toolbar', { name: 'Chart' }));
const bar = () => within(screen.getByRole('toolbar', { name: 'Dashboard' }));
const strip = () => within(screen.getByRole('navigation', { name: 'Dashboards' }));
type User = Awaited<ReturnType<typeof renderSettled>>['user'];
// pick opens one of the two comboboxes and takes the option of that name.
const pick = async (user: User, field: 'Metric' | 'Group by', option: string) => {
  await user.click(tools().getByRole('combobox', { name: field }));
  await user.click(await tools().findByRole('option', { name: option }));
};
// openViews waits for the picker to carry the name (the page draws again a moment after the address changes).
const openViews = async (user: User, button: string | RegExp = 'Views') => {
  await user.click(await waitFor(() => tools().getByRole('button', { name: button })));
  return within(await screen.findByRole('dialog', { name: 'Saved views' }));
};

describe('a chart the address describes', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('opens an Analytics address over Overview, with the 24 hours that page opened on', async () => {
    const { calls: sent } = await renderSettled({ routes: routes(), hash: '#/analytics?measure=errors&by=vendor' });
    expect(location.hash).toBe('#/dashboards?measure=errors&by=vendor&range=24h');
    expect(await screen.findByRole('complementary', { name: 'Errors by vendor' })).toBeTruthy();
    // The dashboard is drawn under it, on its tab.
    expect(strip().getByRole('link', { name: 'Overview' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Monitoring' })).getByRole('link', { name: 'Dashboards' }).getAttribute('aria-current')).toBe('page');
    // Its two requests are its own: the measure alone, ranked by itself, over the dashboard's window.
    expect(own(sent).map((q) => [q.measures, q.by, q.interval, q.order, q.since, q.until, q.saved])).toEqual([
      [['errors'], ['vendor'], 'hour', '-errors', '2026-11-23T11:00:00Z', '2026-11-24T11:00:00Z', undefined],
      [['errors'], ['vendor'], undefined, '-errors', '2026-11-23T11:00:00Z', '2026-11-24T11:00:00Z', undefined],
    ]);
    expect(peek().getByText('By vendor, per hour')).toBeTruthy();
    expect(within(peek().getByRole('table', { name: 'Series' })).getAllByRole('columnheader')[0].textContent).toBe('Vendor');
    // Both chips say the range: the dashboard bar's and the peek's own.
    expect(screen.getAllByRole('button', { name: 'Time range: Last 24 hours' })).toHaveLength(2);
    // What the old page drew with native selects is the kit's: two comboboxes that show the pick in words.
    expect(region().querySelector('select')).toBeNull();
    expect(tools().getByRole<HTMLInputElement>('combobox', { name: 'Metric' }).value).toBe('Errors');
    expect(tools().getByRole<HTMLInputElement>('combobox', { name: 'Group by' }).value).toBe('Vendor');
  });

  it('opens the bare Analytics address on Overview, with no chart open', async () => {
    await renderSettled({ routes: routes(), hash: '#/analytics' });
    expect(location.hash).toBe('#/dashboards');
    expect(screen.queryByRole('complementary', { name: / by / })).toBeNull();
  });

  it('changes the metric and the grouping in the address, and the groupings follow the metric', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards?measure=errors&by=vendor' });
    await pick(user, 'Metric', 'Calls');
    expect(location.hash).toBe('#/dashboards?measure=calls&by=vendor');
    expect(await screen.findByRole('complementary', { name: 'Calls by vendor' })).toBeTruthy();
    await pick(user, 'Group by', 'Model');
    expect(location.hash).toBe('#/dashboards?measure=calls&by=model');
    // A trace metric has the groupings of traces, and takes the first when it lacks the one open.
    await pick(user, 'Metric', 'Trace cost');
    expect(location.hash).toBe('#/dashboards?measure=trace_cost_usd&by=trace_name');
    await user.click(tools().getByRole('combobox', { name: 'Group by' }));
    expect((await tools().findAllByRole('option')).map((o) => o.textContent)).toEqual(['Trace name', 'User', 'Session', 'Tenant', 'Environment', 'Release']);
  });

  it('stays open when either range chip changes the range, and closes to the dashboard', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/errors?measure=cost_usd&by=model' });
    await user.click(bar().getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 24 hours' }));
    expect(location.hash).toBe('#/dashboards/errors?range=24h&measure=cost_usd&by=model');
    expect(await peek().findByText('By model, per hour')).toBeTruthy();
    // The peek's own chip, which a phone has in place of the bar's.
    await user.click(peek().getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 30 days' }));
    expect(location.hash).toBe('#/dashboards/errors?range=30d&measure=cost_usd&by=model');
    await user.click(peek().getByRole('button', { name: 'Close' }));
    expect(location.hash).toBe('#/dashboards/errors?range=30d');
    await waitFor(() => expect(screen.queryByRole('complementary', { name: / by / })).toBeNull());
  });

  it('shows the filter in the chart\'s own toolbar, and takes it off there', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards?where=vendor%3Afake-a&measure=cost_usd&by=model' });
    await user.click(within(tools().getByRole('group', { name: 'Filters' })).getByRole('button', { name: /^Remove filter: .*fake-a/i }));
    expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=model');
    expect(region('Cost by model')).toBeTruthy();
    // The dashboard under it lost the filter too: it is one filter.
    await waitFor(() => expect(bar().queryByRole('group', { name: 'Filters' })).toBeNull());
  });

  it('keeps how it compares and ranks in the address', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards?measure=cost_usd&by=model' });
    await user.click(within(peek().getByRole('group', { name: 'Compare' })).getByRole('button', { name: 'Week earlier' }));
    expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=model&compare=week');
    await user.click(within(peek().getByRole('group', { name: 'Order' })).getByRole('button', { name: 'Change' }));
    expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=model&compare=week&order=change');
    await waitFor(() => expect(own(sent).at(-1)).toMatchObject({ compare: 'week', order: 'delta:cost_usd' }));
  });

  it('names its own dimension over Agents, not the dashboard\'s word for a caller', async () => {
    await renderSettled({ routes: [...routes(), ...keyFixtures()], hash: '#/dashboards/agents?measure=errors&by=vendor' });
    expect(await screen.findByRole('complementary', { name: 'Errors by vendor' })).toBeTruthy();
    expect(peek().getByText('By vendor, per day')).toBeTruthy();
    expect(within(await peek().findByRole('table', { name: 'Series' })).getAllByRole('columnheader')[0].textContent).toBe('Vendor');
  });

  it('lists the saved chart views, and opens one with its filter, its range and its name', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards?range=24h&measure=errors&by=vendor' });
    const menu = await openViews(user);
    expect(within(menu.getByRole('group', { name: 'Presets and shared' })).getAllByRole('button')).toHaveLength(11);
    // The person's two views, each with its delete; their dashboard is no view of a chart.
    expect(within(menu.getByRole('group', { name: 'Yours' })).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent))
      .toEqual(['Slow agents', 'Delete Slow agents', 'Support spend week', 'Delete Support spend week']);
    await user.click(menu.getByRole('button', { name: 'Support spend week' }));
    // Its window is 7 days, the dashboards' default, so the address names no range.
    expect(location.hash).toBe('#/dashboards?where=operation%3Asupport.*&measure=cost_usd&by=model&view=support-spend-week');
    expect(await screen.findByRole('complementary', { name: 'Cost by model' })).toBeTruthy();
    expect(tools().getByRole('button', { name: 'View: Support spend week' })).toBeTruthy();
    // Changed, it says so, keeps the name, and offers to save over the view or as a new one.
    await pick(user, 'Group by', 'Vendor');
    expect(location.hash).toBe('#/dashboards?where=operation%3Asupport.*&measure=cost_usd&by=vendor&view=support-spend-week');
    const changed = await openViews(user, 'View: Support spend week, changed');
    expect(changed.getByRole('button', { name: 'Save changes' })).toBeTruthy();
    expect(changed.getByRole('button', { name: 'Save as new' })).toBeTruthy();
  });

  it('saves a changed view over itself, without asking its name again', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards?where=operation%3Asupport.*&measure=cost_usd&by=vendor&view=support-spend-week' });
    await user.click((await openViews(user, 'View: Support spend week, changed')).getByRole('button', { name: 'Save changes' }));
    expect(await screen.findByText('Saved the view Support spend week.')).toBeTruthy();
    // It is written only over the view this page read: the write names its updated_at.
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/support-spend-week', {
      page: 'analytics', query: { measures: ['cost_usd'], by: ['vendor'], where: 'operation:support.*', window: '7d' }, expected_updated_at: '2026-11-20T09:00:00Z',
    }]]);
    expect(await tools().findByRole('button', { name: 'View: Support spend week' })).toBeTruthy();
  });

  it('opens an address that names only a view as the view holds it', async () => {
    const { calls: sent } = await renderSettled({ routes: routes(), hash: '#/analytics?view=errors-by-vendor' });
    await waitFor(() => expect(location.hash).toBe('#/dashboards?range=24h&measure=errors&by=vendor&view=errors-by-vendor'));
    expect(await screen.findByRole('complementary', { name: 'Errors by vendor' })).toBeTruthy();
    // Nothing was asked as cost by operation while the list was on its way, and no request names the view.
    expect(own(sent).map((q) => [q.measures, q.saved])).toEqual([[['errors'], undefined], [['errors'], undefined]]);
  });

  it('drops the name of a view that is not a chart\'s', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards?measure=calls&by=model&view=support-costs' });
    await waitFor(() => expect(location.hash).toBe('#/dashboards?measure=calls&by=model'));
    expect(tools().getByRole('button', { name: 'Views' })).toBeTruthy();
  });

  it('opens cost by operation and says why, when an address names only a view and the views did not load', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/views', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'The store is away.' } } }) };
    const { user } = await renderSettled({ routes: [down, ...routes()], hash: '#/dashboards?view=errors-by-vendor' });
    await waitFor(() => expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=operation'));
    expect(await screen.findByRole('complementary', { name: 'Cost by operation' })).toBeTruthy();
    expect((await openViews(user)).getByRole('alert').textContent).toBe('The store is away.');
  });

  it('saves the chart as a view, and names it in the address', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation' });
    await user.click((await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = within(await screen.findByRole('form', { name: 'Save view' }));
    // A plain name: the picker stores it as my-costs and shows it back in words.
    await user.type(form.getByRole('textbox', { name: 'Name' }), 'My costs');
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Saved the view My costs.')).toBeTruthy();
    // A new view is stored only if no view has the name: the write says so.
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/my-costs', {
      page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a', window: '24h' }, expected_absent: true,
    }]]);
    // The name stays in the address while the list that holds the new view is on its way.
    expect(location.hash).toBe('#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation&view=my-costs');
    expect(await tools().findByRole('button', { name: 'View: My costs' })).toBeTruthy();
    expect(location.hash).toBe('#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation&view=my-costs');
  });

  it('refuses to save under the name of a dashboard', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards?measure=cost_usd&by=operation' });
    await user.click((await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = within(await screen.findByRole('form', { name: 'Save view' }));
    await user.type(form.getByRole('textbox', { name: 'Name' }), 'Support costs');
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect(form.getByText('Support costs is a dashboard. Pick another name.')).toBeTruthy();
    // It never offers to replace one: the dashboard's charts would be gone.
    expect(form.queryByText(/^Replace /)).toBeNull();
    expect(writes(sent)).toEqual([]);
  });

  it('says a dashboard took the name after the list was read, and never offers to replace it', async () => {
    const views: SavedView[] = [];
    const { calls: sent, user } = await renderSettled({ routes: over(views), hash: '#/dashboards?measure=cost_usd&by=operation' });
    // Someone makes the dashboard Late board after this page read the list.
    const board: SavedView = { project: 'demo', name: 'late-board', owner: 'ana@example.com', page: 'dashboard', query: {}, charts: [{ title: 'Calls', type: 'line', span: 1, query: { measures: ['calls'] } }], updated_at: '2026-11-24T10:00:00Z', updated_by: 'ana@example.com' };
    views.push(board);
    await user.click((await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = within(await screen.findByRole('form', { name: 'Save view' }));
    await user.type(form.getByRole('textbox', { name: 'Name' }), 'Late board');
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect((await form.findByRole('alert')).textContent).toBe('Late board is a dashboard now. Pick another name.');
    // The write only creates, so the dashboard's charts are as they were.
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/late-board', { page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'], window: '7d' }, expected_absent: true }]]);
    expect(views).toEqual([board]);
    // The form stays, with the name, for another one, and asks nothing about the dashboard.
    expect((form.getByRole('textbox', { name: 'Name' }) as HTMLInputElement).value).toBe('Late board');
    expect(form.queryByText(/^Replace /)).toBeNull();
  });

  it('saves a new view only where none is stored: one saved under the name since stays, until the person asks to replace it', async () => {
    const views: SavedView[] = [];
    const { calls: sent, user } = await renderSettled({ routes: over(views), hash: '#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation' });
    // A colleague saves the shared view My costs after this page read the list.
    views.push(chartView('my-costs', '', 'model', '2026-11-24T10:00:00Z'));
    await user.click((await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = within(await screen.findByRole('form', { name: 'Save view' }));
    await user.type(form.getByRole('textbox', { name: 'Name' }), 'My costs');
    await user.click(form.getByRole('checkbox', { name: 'Shared' }));
    // The page's list has no My costs, so the form asks nothing.
    const read = viewReads(sent);
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect((await form.findByRole('alert')).textContent).toBe('A view named My costs was saved since this page read the list: pick another name or replace it.');
    // The write was one that only creates, and theirs is as they saved it.
    const mine = { page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a', window: '24h' } };
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/my-costs?shared=true', { ...mine, expected_absent: true }]]);
    expect(views[0].query.by).toEqual(['model']);
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    expect(location.hash).not.toContain('view=');
    // The list is read again, to word the refusal and for the page, and holds their view. The button is still Save:
    // the form asks only when it is pressed, and only an agreed Replace writes over their view.
    await waitFor(() => expect(viewReads(sent)).toBeGreaterThanOrEqual(read + 2));
    await act(async () => undefined);
    expect(form.queryByText('Replace My costs?')).toBeNull();
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect(await form.findByText('Replace My costs?')).toBeTruthy();
    expect(writes(sent)).toHaveLength(1);
    await user.click(form.getByRole('button', { name: 'Replace' }));
    expect(await screen.findByText('Saved the view My costs.')).toBeTruthy();
    expect(writes(sent).at(-1)).toEqual(['PUT', '/admin/v1/views/my-costs?shared=true', mine]);
    expect(views[0].query.by).toEqual(['operation']);
  });

  it('saves changes only over the view this page read: one stored again since stays, and one deleted since is not made again', async () => {
    const views = [chartView('weekly', 'ana@example.com', 'model')];
    const { calls: sent, user } = await renderSettled({ routes: over(views), hash: '#/dashboards?measure=cost_usd&by=vendor&view=weekly' });
    // The view is stored again in another tab after this page read it.
    views[0] = { ...chartView('weekly', 'ana@example.com', 'operation'), updated_at: '2026-11-24T10:00:00Z' };
    const menu = await openViews(user, 'View: Weekly, changed');
    await user.click(menu.getByRole('button', { name: 'Save changes' }));
    expect((await menu.findByRole('alert')).textContent)
      .toBe('Someone changed the view Weekly since this page read it. Save changes again to replace what it holds now, or save this page as a new view.');
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/weekly', { page: 'analytics', query: { measures: ['cost_usd'], by: ['vendor'], window: '7d' }, expected_updated_at: '2026-11-20T09:00:00Z' }]]);
    expect(views[0].query.by).toEqual(['operation']);
    expect(screen.queryByText(/^Saved the view/)).toBeNull();
    // Deleted in another tab before the next press: it is not made again, and the picker says it is gone.
    views.splice(0, 1);
    await user.click(menu.getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(menu.getByRole('alert').textContent).toBe('The view Weekly was deleted since this page read it. Save this page as a new view to keep it.'));
    expect(views).toEqual([]);
    // The chart stays, with no view open: the address lets go of the name, and the picker's sentence is the only line.
    await waitFor(() => expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=vendor'));
    await waitFor(() => expect(viewReads(sent)).toBeGreaterThanOrEqual(3));
    await act(async () => undefined);
    expect(screen.queryByText('The view Weekly was deleted.')).toBeNull();
  });

  // The open view is remembered by its owner and its name (ui/ViewPicker's useOpenView, as on Calls and Traces).
  // A list read again that holds only the other owner's view under the name lets go of the name: no Save changes
  // lands on a view the person did not open.
  const rereadByDelete = async (user: User, button: string) => {
    const menu = await openViews(user, button);
    await user.click(menu.getByRole('button', { name: 'Delete Team' }));
    await user.click(await menu.findByRole('button', { name: 'Delete' }));
    return menu;
  };
  const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);

  it("never saves changes over the project's view after the person's own view of that name is gone: the chart lets go of the name with one line", async () => {
    const views = [chartView('weekly', 'ana@example.com', 'model'), chartView('weekly', '', 'operation', '2026-11-19T08:00:00Z'), chartView('team', '', 'vendor')];
    const { calls: sent, user } = await renderSettled({ routes: over(views), hash: '#/dashboards?where=vendor%3Afake-a&measure=cost_usd&by=vendor&view=weekly' });
    // The person's own Weekly is deleted in another tab. This page reads the list again when a view is deleted here.
    views.splice(0, 1);
    const menu = await rereadByDelete(user, 'View: Weekly, changed');
    expect(await toasts().findByText('Your own view Weekly was deleted.')).toBeTruthy();
    expect(toasts().getAllByText(/view Weekly was/)).toHaveLength(1);
    // The address lets go of the name in place: the chart, its grouping and the filter stay.
    expect(location.hash).toBe('#/dashboards?where=vendor%3Afake-a&measure=cost_usd&by=vendor');
    expect(await screen.findByRole('complementary', { name: 'Cost by vendor' })).toBeTruthy();
    // No view is open: the project's Weekly is a row like any other, and nothing offers to save over it.
    expect(tools().getByRole('button', { name: 'Views' })).toBeTruthy();
    expect(menu.queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(menu.getByRole('button', { name: 'Weekly' }).getAttribute('aria-current')).toBeNull();
    // What is left is a save as a new view, which stores only where no view is.
    await user.click(menu.getByRole('button', { name: 'Save current as a view' }));
    const form = within(await screen.findByRole('form', { name: 'Save view' }));
    await user.type(form.getByRole('textbox', { name: 'Name' }), 'Weekly');
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect(await toasts().findByText('Saved the view Weekly.')).toBeTruthy();
    const puts = writes(sent).filter((w) => w[0] === 'PUT');
    expect(puts).toEqual([['PUT', '/admin/v1/views/weekly', { page: 'analytics', query: { measures: ['cost_usd'], by: ['vendor'], where: 'vendor:fake-a', window: '7d' }, expected_absent: true }]]);
    // The project's view was never written, and holds what it held.
    expect(views.find((v) => v.name === 'weekly' && v.owner === '')!.query.by).toEqual(['operation']);
  });

  it("lets go of the project's view too when the person's own of that name was made since: Save changes never lands on the one they did not open", async () => {
    const views = [chartView('weekly', '', 'operation', '2026-11-19T08:00:00Z'), chartView('team', '', 'vendor')];
    const { calls: sent, user } = await renderSettled({ routes: over(views), hash: '#/dashboards?measure=cost_usd&by=vendor&view=weekly' });
    // The person saves a view of their own named Weekly in another tab.
    views.push(chartView('weekly', 'ana@example.com', 'model', '2026-11-24T10:00:00Z'));
    const menu = await rereadByDelete(user, 'View: Weekly, changed');
    expect(await toasts().findByText("Your own view Weekly now opens in place of the project's.")).toBeTruthy();
    expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=vendor');
    expect(menu.queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(writes(sent).filter((w) => w[0] === 'PUT')).toEqual([]);
    expect(views.find((v) => v.owner === 'ana@example.com')!.query.by).toEqual(['model']);
  });

  it('lets go of a view this chart had when the list read again holds none of its name, with one line', async () => {
    const views = [chartView('weekly', 'ana@example.com', 'model'), chartView('team', '', 'vendor')];
    const { user } = await renderSettled({ routes: over(views), hash: '#/dashboards?measure=cost_usd&by=model&view=weekly' });
    views.splice(0, 1);
    await rereadByDelete(user, 'View: Weekly');
    expect(await toasts().findByText('The view Weekly was deleted.')).toBeTruthy();
    expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=model');
    expect(await screen.findByRole('complementary', { name: 'Cost by model' })).toBeTruthy();
  });

  it("deletes only the view this page read, and takes the person's own view that is gone as deleted, never the project's of its name", async () => {
    const views = [chartView('weekly', 'ana@example.com', 'model'), chartView('weekly', '', 'operation', '2026-11-19T08:00:00Z'), chartView('team', '', 'vendor')];
    const { calls: sent, user } = await renderSettled({ routes: over(views), hash: '#/dashboards?measure=cost_usd&by=model&view=weekly' });
    // A colleague stores the shared view Team again after this page read it.
    views[2] = { ...chartView('team', '', 'model'), updated_at: '2026-11-24T10:00:00Z' };
    const menu = await openViews(user, 'View: Weekly');
    await user.click(menu.getByRole('button', { name: 'Delete Team' }));
    await user.click(await menu.findByRole('button', { name: 'Delete' }));
    expect((await menu.findByRole('alert')).textContent).toBe('Someone changed the view Team since this page read it. Look at what it holds now, then delete it again.');
    const deletes = () => sent.filter((c) => c.method === 'DELETE').map((c) => [c.path, c.query.toString()]);
    expect(deletes()).toEqual([['/admin/v1/views/team', 'shared=true&expected_updated_at=2026-11-20T09%3A00%3A00Z']]);
    expect(views).toHaveLength(3);
    expect(screen.queryByText(/^Deleted the view/)).toBeNull();
    // The person's own Weekly is deleted in another tab, and the project has a Weekly too. Its delete here finds
    // nothing of theirs: that is a delete done, and nothing asks for the project's view.
    views.splice(0, 1);
    await user.click(within(menu.getByRole('group', { name: 'Yours' })).getByRole('button', { name: 'Delete Weekly' }));
    await user.click(await menu.findByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('The view Weekly was already deleted.')).toBeTruthy();
    expect(deletes().at(-1)).toEqual(['/admin/v1/views/weekly', 'expected_updated_at=2026-11-20T09%3A00%3A00Z']);
    expect(views.map((v) => [v.name, v.owner])).toEqual([['weekly', ''], ['team', '']]);
    // It was the open view: the address lets go of it.
    await waitFor(() => expect(location.hash).toBe('#/dashboards?measure=cost_usd&by=model'));
  });

  it('deletes a view of the person, and takes its name off the address', async () => {
    const { calls: sent, user } = await renderSettled({ routes: routes(), hash: '#/dashboards?where=operation%3Asupport.*&measure=cost_usd&by=model&view=support-spend-week' });
    const menu = await openViews(user, 'View: Support spend week');
    await user.click(menu.getByRole('button', { name: 'Delete Support spend week' }));
    await user.click(await menu.findByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('Deleted the view Support spend week.')).toBeTruthy();
    expect(writes(sent)).toEqual([['DELETE', '/admin/v1/views/support-spend-week', undefined]]);
    expect(location.hash).toBe('#/dashboards?where=operation%3Asupport.*&measure=cost_usd&by=model');
  });

  it('lets go of a view saved here and deleted elsewhere when the list is read again, with one line, and keeps the chart and its filter', async () => {
    const views = [chartView('team', '', 'vendor')];
    const kit = viewFixtures(views);
    const list = kit.find((r) => r.method === 'GET')!;
    // gone is a view someone deletes just before the list is next read.
    let gone: string | undefined;
    const raced: FixtureRoute = { ...list, reply: (req, m) => {
      views.splice(0, views.length, ...views.filter((v) => v.name !== gone));
      return list.reply(req, m);
    } };
    const { calls: sent, user } = await renderSettled({ routes: [raced, ...kit, ...routes()], hash: '#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation' });
    const toasts = () => within(document.querySelector<HTMLElement>('.toasts')!);
    const saveAs = async (button: string, name: string) => {
      await user.click((await openViews(user, button)).getByRole('button', { name: 'Save current as a view' }));
      const form = within(await screen.findByRole('form', { name: 'Save view' }));
      await user.type(form.getByRole('textbox', { name: 'Name' }), name);
      await user.click(form.getByRole('button', { name: 'Save' }));
    };
    // The person saves the chart as a view of their own, which opens it, and the list read after the save holds it.
    const read = viewReads(sent);
    await saveAs('Views', 'My costs');
    expect(await tools().findByRole('button', { name: 'View: My costs' })).toBeTruthy();
    await waitFor(() => expect(viewReads(sent)).toBeGreaterThan(read));
    await act(async () => undefined);
    expect(location.hash).toBe('#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation&view=my-costs');
    // It is deleted in another tab. The page reads the list again when the person deletes another view here.
    views.splice(views.findIndex((v) => v.name === 'my-costs'), 1);
    const menu = await openViews(user, 'View: My costs');
    await user.click(menu.getByRole('button', { name: 'Delete Team' }));
    await user.click(await menu.findByRole('button', { name: 'Delete' }));
    // The address lets go of the name in place; the chart, its filter and its range stay, and one line says why.
    await waitFor(() => expect(location.hash).toBe('#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation'));
    expect(await toasts().findByText('The view My costs was deleted.')).toBeTruthy();
    expect(toasts().getAllByText(/The view My costs was/)).toHaveLength(1);
    expect(screen.getByRole('complementary', { name: 'Cost by operation' })).toBeTruthy();
    expect(await tools().findByRole('button', { name: 'Views' })).toBeTruthy();
    await user.keyboard('{Escape}');
    // A view deleted before the list was read after its save: that read does not hold it, and it is let go the same way.
    gone = 'my-costs-2';
    await saveAs('Views', 'My costs 2');
    expect(await toasts().findByText('Saved the view My costs 2.')).toBeTruthy();
    expect(await toasts().findByText('The view My costs 2 was deleted.')).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/dashboards?range=24h&where=vendor%3Afake-a&measure=cost_usd&by=operation'));
    expect(views).toEqual([]);
  });

  it('says nothing of a view the page never had: a mistyped name is dropped without a word', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards?measure=calls&by=model&view=never-saved' });
    await waitFor(() => expect(location.hash).toBe('#/dashboards?measure=calls&by=model'));
    expect(screen.queryByText(/was deleted/)).toBeNull();
  });

  it('shows a window the range menu has no row for', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/analytics?measure=calls&range=90m' });
    expect(location.hash).toBe('#/dashboards?measure=calls&range=90m');
    expect(await screen.findByRole('complementary', { name: 'Calls by operation' })).toBeTruthy();
    // In the dashboard's bar and in the peek's.
    expect(screen.getAllByRole('button', { name: 'Time range: Last 90 minutes' })).toHaveLength(2);
    await user.click(peek().getByRole('button', { name: 'Time range: Last 90 minutes' }));
    expect(screen.getByRole('menuitemradio', { name: 'Last 90 minutes' }).getAttribute('aria-checked')).toBe('true');
  });
});
