// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import type { QuerySpec } from '../analytics/analytics';
import { analyticsFixtures } from '../analytics/fixtures';
import { keyFixtures } from '../keys/fixtures';

const calls: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [], next_cursor: '' } }) };
const routes = (): FixtureRoute[] => [calls, ...analyticsFixtures()];
const queries = (sent: ApiRequest[]): QuerySpec[] => sent.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as QuerySpec);
// Overview groups by nothing, so the requests by a dimension are the open chart's.
const own = (sent: ApiRequest[]): QuerySpec[] => queries(sent).filter((q) => q.by?.length);
const writes = (sent: ApiRequest[]) => sent.filter((c) => c.method !== 'GET' && c.path.startsWith('/admin/v1/views/'))
  .map((c) => [c.method, c.path, c.body ? (JSON.parse(c.body) as unknown) : undefined] as const);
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
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/support-spend-week', { page: 'analytics', query: { measures: ['cost_usd'], by: ['vendor'], where: 'operation:support.*', window: '7d' } }]]);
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
    expect(writes(sent)).toEqual([['PUT', '/admin/v1/views/my-costs', { page: 'analytics', query: { measures: ['cost_usd'], by: ['operation'], where: 'vendor:fake-a', window: '24h' } }]]);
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

  it('shows the server\'s sentence when a dashboard took the name after the list was read', async () => {
    const refused = 'view late-board is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first';
    const put: FixtureRoute = { method: 'PUT', path: /^\/admin\/v1\/views\/late-board$/, reply: () => ({ status: 409, body: { error: { code: 'conflict', message: refused } } }) };
    const { calls: sent, user } = await renderSettled({ routes: [put, ...routes()], hash: '#/dashboards?measure=cost_usd&by=operation' });
    await user.click((await openViews(user)).getByRole('button', { name: 'Save current as a view' }));
    const form = within(await screen.findByRole('form', { name: 'Save view' }));
    await user.type(form.getByRole('textbox', { name: 'Name' }), 'Late board');
    await user.click(form.getByRole('button', { name: 'Save' }));
    expect((await form.findByRole('alert')).textContent).toBe(refused);
    expect(writes(sent).map((w) => w.slice(0, 2))).toEqual([['PUT', '/admin/v1/views/late-board']]);
    // The form stays, with the name, for another one.
    expect((form.getByRole('textbox', { name: 'Name' }) as HTMLInputElement).value).toBe('Late board');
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
