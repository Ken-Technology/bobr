// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expectFormFirst } from '../../test/formFirst';
import { dateShort, dateTime, timeOfDay } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type { AlertEvent, AlertSpec, AlertState, AlertStatus } from './alerts';

const NOW = new Date('2026-11-25T12:00:00Z');
const before = (min: number) => new Date(NOW.getTime() - min * 60_000).toISOString();

function st(alert: string, series: string, state: AlertState['state'], value: number, since: string): AlertState {
  return { project: 'demo', alert, series, state, since, value, calls: 120 };
}

const SUPPORT_SPEC: AlertSpec = {
  measure: 'error_rate', where: 'operation:support.reply', by: 'vendor', window: '5m', condition: { op: '>', value: 0.5 }, min_calls: 20,
  for: '2m', repeat: '4h', notify: ['ops-hook', 'pager'], severity: 'critical', muted_until: null, mute_reason: '', disabled: false,
};
const SUPPORT: AlertStatus = {
  name: 'support-errors', version: 7, spec: SUPPORT_SPEC,
  states: [st('support-errors', 'fake-b', 'ok', 0.02, before(300)), st('support-errors', 'fake-a', 'firing', 0.62, before(12))],
};
const LATENCY: AlertStatus = {
  name: 'shop-latency', version: 2, spec: { measure: 'latency_p95_ms', window: '10m', condition: { op: '>', value: 3000 } },
  states: [st('shop-latency', '', 'pending', 3400, before(3))],
};
const MUTED: AlertStatus = {
  name: 'cost-spike', version: 3,
  spec: { measure: 'cost_usd', window: '1h', compare: 'previous', condition: { op: '>', value: 50 }, muted_until: '2026-11-25T15:00:00Z', mute_reason: 'planned backfill' },
  states: [st('cost-spike', '', 'firing', 80, before(30))],
};
const OFF: AlertStatus = {
  name: 'old-check', version: 4, spec: { measure: 'calls', window: '1h', condition: { op: '<', value: 1 }, disabled: true },
  states: [st('old-check', '', 'ok', 40, before(600))],
};
const OVER: AlertStatus = { name: 'zz-extra', version: 1, spec: { measure: 'errors', window: '5m', condition: { op: '>', value: 3 } }, states: [], over_limit: true };
const BAD: AlertStatus = {
  name: 'bad-filter', version: 1, spec: { measure: 'errors', where: 'operation:', window: '5m', condition: { op: '>', value: 3 } }, states: [],
  where_error: 'operation needs a value',
};
const FRESH: AlertStatus = { name: 'new-check', version: 1, spec: { measure: 'calls', window: '1h', condition: { op: '<', value: 1 } }, states: [] };

const ALL = [OVER, SUPPORT, LATENCY, MUTED, OFF, BAD, FRESH];

function event(id: number): AlertEvent {
  return {
    id, project: 'demo', alert: 'support-errors', series: 'fake-a', from: id % 2 ? 'ok' : 'pending', to: id % 2 ? 'pending' : 'firing',
    value: 0.62, threshold: 0.5, at: before(200 - id), channels: id === 120 ? { 'ops-hook': 'ok', pager: 'HTTP 503', 'team-slack': '' } : { 'ops-hook': 'ok' },
  };
}

const QUERY = {
  columns: [{ name: 'vendor', kind: 'key' }, { name: 'hour', kind: 'time' }, { name: 'error_rate', kind: 'measure', unit: 'ratio' }],
  rows: [
    { keys: ['fake-a', '2026-11-25T10:00:00Z'], values: [0.3] },
    { keys: ['fake-a', '2026-11-25T11:00:00Z'], values: [0.62] },
    { keys: ['fake-b', '2026-11-25T11:00:00Z'], values: [0.02] },
  ],
  totals: { keys: [], values: [0.2] }, filters: [], source: 'rollup', approximate: false,
};

// routes answers the list, the events (20 then 3, paged by before), the chart and the object
// routes over one in-memory alert list, recording every PUT body.
function routes(opts: { list?: AlertStatus[]; put?: (req: ApiRequest) => { status?: number; body?: unknown } } = {}): FixtureRoute[] {
  const list = opts.list ?? ALL;
  return [
    { method: 'GET', path: '/admin/v1/alerts', reply: () => ({ body: { alerts: list } }) },
    {
      method: 'GET',
      path: /^\/admin\/v1\/alerts\/([^/]+)\/events$/,
      reply: (req) => {
        const b = Number(req.query.get('before') ?? 121);
        const ids = b > 101 ? Array.from({ length: 20 }, (_, i) => 120 - i) : [100, 99, 98];
        return { body: { events: ids.map(event) } };
      },
    },
    { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: QUERY }) },
    {
      method: 'GET',
      path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
      reply: (_req, m) => {
        const a = list.find((x) => x.name === decodeURIComponent(m![1]))!;
        return { body: { project: 'demo', kind: 'alert', name: a.name, version: a.version, spec: a.spec, updated_at: before(60), updated_by: 'ana@example.com' } };
      },
    },
    { method: 'PUT', path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/, reply: (req) => (opts.put ? opts.put(req) : { body: {} }) },
  ];
}

const READER: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rae@example.com', kind: 'user', role: 'read' } }),
};

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const lists = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/alerts');
const table = async () => within(await screen.findByRole('table', { name: 'Alerts' }));
const rowOf = (t: ReturnType<typeof within>, name: string) => t.getByRole('link', { name }).closest('tr')!;
// listed is the alerts' names in the order drawn: the link of each row's header cell, which a muted alert's word
// follows. A row also holds the links of its scope and its channels.
const listed = (t: ReturnType<typeof within>) => t.getAllByRole('rowheader').map((h: HTMLElement) => h.querySelector('a')!.textContent);
// SETTINGS answers the project's channels with their types, which the channel chips take their icons from.
const SETTINGS: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/settings',
  reply: () => ({ body: [{ project: 'demo', kind: 'settings', name: 'project', version: 1, spec: { observability: { channels: { 'ops-hook': { type: 'webhook' }, pager: { type: 'slack' } } } } }] }),
};
// foot is the list's footer: the count of the rows, then the states the page adds after it.
const foot = () => [...document.querySelectorAll('.lbody-foot > span')].map((x) => x.textContent);
const chips = () => [...document.querySelectorAll('.fchip')].map((c) => c.textContent);
const search = () => screen.getByRole('textbox', { name: 'Search alerts' }) as HTMLInputElement;
// toasts is what each toast on the page says. The list's footer is a status too, so the toasts are found in their own box.
const toasts = () => [...document.querySelectorAll('.toasts .toast-m')].map((x) => x.textContent);
// muteFor opens the panel's Mute menu and picks a span: "1 hour", "4 hours", "24 hours".
async function muteFor(user: ReturnType<typeof renderWithApp>['user'], p: ReturnType<typeof within>, span: string) {
  await user.click(p.getByRole('button', { name: 'Mute' }));
  await user.click(p.getByRole('menuitem', { name: span }));
}

describe('alerts table', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('lists alerts with status, rule, scope, value, channels and last change', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();

    // Firing first (muted after), then pending and a bad filter, then the rest; by name within.
    expect(listed(t)).toEqual(['support-errors', 'cost-spike', 'bad-filter', 'shop-latency', 'new-check', 'old-check', 'zz-extra']);
    // The first header is the checkbox's ("Select").
    expect(t.getAllByRole('columnheader').slice(1).map((h: HTMLElement) => h.textContent)).toEqual(['Status', 'Name', 'Rule', 'Scope', 'Value', 'Channels', 'Last change']);

    const row = rowOf(t, 'support-errors');
    expect(within(row).getByRole('img', { name: 'Firing' }).getAttribute('data-tone')).toBe('fail');
    const name = within(row).getByRole('link', { name: 'support-errors' });
    expect(name.getAttribute('href')).toBe('#/alerts/support-errors');
    expect(name.className).not.toContain('mono');
    // The rule is one line: the table cuts it, and its tooltip holds all of it.
    const rule = within(row).getByText('Error rate is over 50% in the last 5 minutes');
    expect(rule.className).toContain('dtbl-cut');
    expect(rule.getAttribute('title')).toBe('Error rate is over 50% in the last 5 minutes');
    // A filter that is one operation reads "operation support.reply": the kind lower case, in the secondary tone,
    // and the name a link to its page, in the text face. No chip and no box around it.
    const op = within(row).getByRole('link', { name: 'support.reply' });
    expect(op.getAttribute('href')).toBe('#/operations/support.reply');
    expect(op.className).toBe('ent');
    const scope = op.closest('.al-scope')!;
    expect(scope.textContent).toBe('operation support.reply');
    expect(scope.querySelector('.al-scope-k')!.textContent).toBe('operation');
    expect(scope.closest('.chip')).toBeNull();
    // The value is the kit's measure chip, red while the alert fires, and the last thing in its cell: the chips of
    // the column end on one edge. How many series there are is the quiet note before it.
    const value = row.querySelector('.al-value')!;
    expect(value.textContent).toBe('2 series62%');
    expect(within(row).getByText('62%').className).toBe('chip fail');
    expect(value.lastElementChild).toBe(within(row).getByText('62%'));
    expect(value.firstElementChild!.className).toBe('al-sub');
    expect(value.closest('td')!.className).toContain('r');
    expect(row.querySelector('.al-when')!.textContent).toBe('12\u00a0min\u00a0ago');
    // The channels stay on the row's one line: the kit's chips that do not wrap.
    expect(within(row).getByText('ops-hook').closest('.chips')!.className).toBe('chips one al-chans');
    // After them, the chip a narrow window shows in place of the channels past the first: it counts and names them.
    const more = row.querySelector('.al-chans > .al-rest')!;
    expect([more.textContent, more.getAttribute('title'), more.getAttribute('aria-label'), more.getAttribute('href')])
      .toEqual(['+1', 'Also pager. Open Notifications', 'and 1 more: pager', '#/channels']);
    expect(more).toBe(row.querySelector('.al-chans')!.lastElementChild);
    // Each channel is the tag of a record, as every screen draws one: outlined, a link to the channel in Settings >
    // Notifications. The "+1" chip has the same outline.
    for (const channel of ['ops-hook', 'pager']) {
      const chip = within(row).getByText(channel).closest('a')!;
      expect(chip.getAttribute('href')).toBe(`#/channels?edit=${channel}`);
      expect(chip.className).toBe('chip ol');
    }
    expect(more.className).toBe('chip ol al-rest');
    expect(row.textContent).toContain('12\u00a0min\u00a0ago');

    const latency = rowOf(t, 'shop-latency');
    expect(within(latency).getByRole('img', { name: 'Pending' }).getAttribute('data-tone')).toBe('warn');
    expect(latency.textContent).toContain('Latency p95 is over 3.0\u00a0s in the last 10 minutes');
    expect(latency.textContent).toContain('Whole project');
    // A time is the chip with the clock, amber while the alert is pending; one series has no note before it.
    const time = within(latency).getByText('3.4 s');
    expect(time.className).toBe('chip warn');
    expect(time.querySelectorAll('svg')).toHaveLength(1);
    expect(latency.querySelector('.al-value')!.textContent).toBe('3.4\u00a0s');
    expect(latency.textContent).not.toContain('series');
    // Inbox only is no record: plain words in the secondary tone, with no outline, no icon and no link.
    expect(within(latency).getByText('Inbox only').className).toBe('al-inbox');
    expect(within(latency).getByText('Inbox only').closest('a, .chip')).toBeNull();
    // Any other filter shows as written, the one part in the code font, after the word filter.
    const written = within(rowOf(t, 'bad-filter')).getByText('operation:');
    expect(written.className).toBe('mono al-scope-f');
    expect(written.closest('.al-scope')!.textContent).toBe('filter operation:');
    expect(written.closest('.chip')).toBeNull();
    // The footer counts the firing marks the rows carry: two, one of them on a muted alert.
    expect(t.getAllByRole('img', { name: /^Firing/ })).toHaveLength(2);
    expect(foot()).toEqual(['7 alerts', '2 firing, 1 of them muted, 1 pending, 1 off']);
    // The tab counts the alerts, as every tab over a list does, not the ones firing; the status header is for a
    // screen reader only.
    expect(within(screen.getByRole('navigation', { name: 'Monitoring' })).getByRole('link', { name: 'Alerts 7' }).getAttribute('aria-current')).toBe('page');
    expect(t.getByRole('columnheader', { name: 'Status' }).querySelector('.sr')).toBeTruthy();

    // The cells of a row: its checkbox, its status, its name (a th), its rule.
    await user.click(row.querySelector('td:nth-child(4)')!);
    expect(window.location.hash).toBe('#/alerts/support-errors');
  });

  it('on a phone draws the value as its chip alone: a screen reader gets the header, and nothing stands before the chip', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();
    const cell = rowOf(t, 'support-errors').querySelector('.al-value')!.closest('td')!;
    // dtbl-named is the kit's phone line with its header written before the value.
    expect(cell.className).not.toContain('dtbl-named');
    expect(cell.querySelector('.dtbl-lbl')!.textContent).toBe('Value');
    // Every scope has the one class the phone's row places it by, the whole project's too.
    expect(rowOf(t, 'shop-latency').querySelector('.al-scope')!.textContent).toBe('Whole project');
  });

  it('leaves out Channels under 1240px, Last change under 1100px and Scope under 940px, and none of them on a phone', async () => {
    // The window is width px wide for the queries a list reads: (max-width: Npx) matches up to N.
    const at = async (width: number) => {
      vi.stubGlobal('matchMedia', (query: string) => ({
        matches: width <= Number(/^\(max-width: (\d+)px\)$/.exec(query)?.[1] ?? 0), addEventListener: () => {}, removeEventListener: () => {},
      }));
      renderWithApp({ routes: routes(), hash: '#/alerts' });
      const heads = (await table()).getAllByRole('columnheader').map((h: HTMLElement) => h.textContent).filter((h) => h !== 'Select' && h !== 'Status');
      cleanup();
      return heads;
    };
    try {
      expect(await at(1240)).toEqual(['Name', 'Rule', 'Scope', 'Value', 'Channels', 'Last change']);
      expect(await at(1239)).toEqual(['Name', 'Rule', 'Scope', 'Value', 'Last change']);
      expect(await at(1099)).toEqual(['Name', 'Rule', 'Scope', 'Value']);
      expect(await at(939)).toEqual(['Name', 'Rule', 'Value']);
      expect(await at(767)).toEqual(['Name', 'Rule', 'Scope', 'Value', 'Channels', 'Last change']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('draws a pattern as it draws one record: the kind in the plural, then the pattern, with no chip', async () => {
    const LEGACY: AlertStatus = { ...OFF, name: 'legacy-check', spec: { ...OFF.spec, where: 'operation:legacy.*', disabled: false } };
    const MODEL: AlertStatus = { ...LATENCY, name: 'model-latency', spec: { ...LATENCY.spec, where: 'model:large-1' } };
    renderWithApp({ routes: routes({ list: [SUPPORT, LEGACY, MODEL] }), hash: '#/alerts' });
    const t = await table();
    const scopeOf = (name: string) => rowOf(t, name).querySelector('.al-scope')!;
    expect(scopeOf('legacy-check').textContent).toBe('operations legacy.*');
    expect(scopeOf('legacy-check').querySelector('.mono, .chip, a')).toBeNull();
    expect(scopeOf('support-errors').textContent).toBe('operation support.reply');
    // A model's name is a name: the kit's link sets it in the text face, as everywhere.
    expect(scopeOf('model-latency').textContent).toBe('model large-1');
    expect(within(rowOf(t, 'model-latency')).getByRole('link', { name: 'large-1' }).className).toBe('ent');
    // Both shapes share the classes, so one never sits in a box the other lacks.
    expect(scopeOf('legacy-check').className).toBe(scopeOf('support-errors').className);
  });

  it('draws each channel as the tag of a record, its type in the tooltip, and Inbox only as plain words', async () => {
    renderWithApp({ routes: [SETTINGS, ...routes()], hash: '#/alerts' });
    const t = await table();
    const row = rowOf(t, 'support-errors');
    await waitFor(() => expect(within(row).getByText('ops-hook').closest('a')!.getAttribute('title')).toContain('Webhook'));
    for (const [channel, type] of [['ops-hook', 'Webhook'], ['pager', 'Slack channel']]) {
      const chip = within(row).getByText(channel).closest('a')!;
      expect(chip.querySelectorAll('svg')).toHaveLength(1);
      expect(chip.getAttribute('title')).toBe(`${type}. Open the channel`);
    }
    // The tag is the one shape a linked record has, and its icon says the channel's type (EntityLink's icon): a
    // webhook's globe is not a Slack channel's hash.
    const drawn = (channel: string) => within(row).getByText(channel).closest('a')!.querySelector('svg')!.innerHTML;
    expect(drawn('ops-hook')).not.toBe(drawn('pager'));
    for (const channel of ['ops-hook', 'pager']) expect(within(row).getByText(channel).closest('a')!.className).toBe('chip ol');
    // Only a link to a record is outlined: "Inbox only" is neither a tag nor a chip.
    expect(rowOf(t, 'shop-latency').querySelector('.chips')!.innerHTML).toBe('<span class="al-inbox">Inbox only</span>');
    // One channel, or none, has nothing to fold.
    expect(rowOf(t, 'shop-latency').querySelector('.al-rest')).toBeNull();
  });

  it('narrows the list by the status switch, in the address, beside the search and the filters', async () => {
    const FINE: AlertStatus = { ...LATENCY, name: 'fine', states: [st('fine', '', 'ok', 900, before(40))] };
    const { user } = renderWithApp({ routes: routes({ list: [...ALL, FINE] }), hash: '#/alerts' });
    const t = await table();
    const bar = within(screen.getByRole('toolbar', { name: 'Alerts' }));
    const sw = within(bar.getByRole('group', { name: 'Filter by status' }));
    // Each option counts the rows of its mark: a muted alert that fires is under Firing, as its red mark says.
    expect(sw.getAllByRole('button').map((b) => b.textContent)).toEqual(['All 8', 'Firing 2', 'Pending 1', 'OK 1', 'Off 1']);
    expect(sw.getByRole('button', { name: /^All/ }).getAttribute('aria-pressed')).toBe('true');
    // The amber mark's word is said, with what it means in the option's tooltip.
    expect(sw.getByRole('button', { name: /^Pending/ }).getAttribute('title')).toBe('Pending: the rule holds, and has not held for as long as it must to fire.');

    await user.click(sw.getByRole('button', { name: /^Firing/ }));
    expect(window.location.hash).toBe('#/alerts?status=firing');
    expect(listed(t)).toEqual(['support-errors', 'cost-spike']);
    // Under the switch the footer is the count alone, of the rows shown.
    expect(foot()).toEqual(['2 of 8 alerts']);

    // A filter narrows the switch's rows and its counts, and the switch stays through it.
    await user.type(search(), 'cost');
    await waitFor(() => expect(listed(t)).toEqual(['cost-spike']));
    expect(window.location.hash).toBe('#/alerts?status=firing&q=cost');
    expect(sw.getAllByRole('button').map((b) => b.textContent)).toEqual(['All 1', 'Firing 1', 'Pending 0', 'OK 0', 'Off 0']);
    // A row opens with both kept, and the switch leaves the page beside an open alert: only the search stays.
    expect(t.getByRole('link', { name: 'cost-spike' }).getAttribute('href')).toBe('#/alerts/cost-spike?status=firing&q=cost');

    await user.click(sw.getByRole('button', { name: /^Off/ }));
    expect(window.location.hash).toBe('#/alerts?status=off&q=cost');
    // No row is off and holds "cost": the filtered empty state, whose Clear filters takes the switch away too.
    await user.click(await screen.findByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe('#/alerts');
    await waitFor(() => expect(listed(within(screen.getByRole('table', { name: 'Alerts' })))).toHaveLength(8));
    expect(search().value).toBe('');
  });

  it('reads the switch from the address, beside a filter by state', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts?status=pending&state=pending' });
    const t = await table();
    expect(listed(t)).toEqual(['shop-latency']);
    expect(chips()).toEqual(['State is Pending']);
  });

  it('a status in the address the switch does not have is every alert', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts?status=loud' });
    expect(listed(await table())).toHaveLength(7);
    expect(foot()[0]).toBe('7 alerts');
  });

  it('shows muted, off, not evaluated, bad filter and OK, each as the one status mark', async () => {
    const FINE: AlertStatus = { ...LATENCY, name: 'fine', states: [st('fine', '', 'ok', 900, before(40))] };
    renderWithApp({ routes: routes({ list: [...ALL, FINE] }), hash: '#/alerts' });
    const t = await table();
    const mark = (name: string, label: string) => within(rowOf(t, name)).getByRole('img', { name: label });

    const muted = rowOf(t, 'cost-spike');
    expect(mark('cost-spike', 'Firing, muted').getAttribute('data-tone')).toBe('fail');
    // Muted is a plain word after the name, outside the row's link: not a pill, and not among the channels.
    const word = within(muted).getByText('Muted');
    expect(word.className).toBe('al-muted');
    expect(word.closest('.dtbl-after')).not.toBeNull();
    expect(word.closest('a')).toBeNull();
    expect(word.getAttribute('title')).toBe(`Muted until ${dateTime('2026-11-25T15:00:00Z')}`);
    expect(muted.querySelector('.chips')!.textContent).toBe('Inbox only');
    expect(muted.querySelector('.chip.warn')).toBeNull();
    expect(muted.textContent).toContain('Cost change is over 50% against the hour before');
    expect(muted.textContent).toContain('80%');

    expect(mark('old-check', 'Off').getAttribute('data-tone')).toBe('off');
    // An alert that is off is the one dimmed row.
    expect([...screen.getByRole('table', { name: 'Alerts' }).querySelectorAll('.dtbl-dim')]).toEqual([rowOf(t, 'old-check')]);
    expect(mark('zz-extra', 'Not evaluated').getAttribute('data-tone')).toBe('none');
    // A filter that does not parse judges nothing until a person fixes it: the kit draws it as failing.
    expect(mark('bad-filter', 'Bad filter').getAttribute('data-tone')).toBe('fail');
    expect(mark('new-check', 'No data').getAttribute('data-tone')).toBe('none');
    // An alert whose series are fine reads OK, not the word of a call that succeeded.
    expect(mark('fine', 'OK').getAttribute('data-tone')).toBe('ok');
    expect(within(rowOf(t, 'support-errors')).queryByText('Muted')).toBeNull();
    // A value is red only on a row that fires, muted or not; one that is off keeps a plain chip.
    expect([...screen.getByRole('table', { name: 'Alerts' }).querySelectorAll('.chip.fail')].map((c) => c.textContent)).toEqual(['62%', '80%']);
    expect(rowOf(t, 'old-check').querySelector('.al-value .chip')!.className).toBe('chip');
    expect(rowOf(t, 'fine').querySelector('.al-value .chip')!.className).toBe('chip');
    // An alert with no series has no value: the table's dash.
    expect(rowOf(t, 'new-check').querySelectorAll('.none').length).toBeGreaterThan(0);
    // No dot-and-word and no pill for a state: the kit's old Status draws .st and its Pill .pill.
    expect(screen.getByRole('table', { name: 'Alerts' }).querySelector('.st, .pill')).toBeNull();
  });

  it('no alerts shows the empty state', async () => {
    renderWithApp({ routes: routes({ list: [] }), hash: '#/alerts' });
    const empty = (await screen.findByText('Create your first alert')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(empty.querySelector('.empty-b')!.textContent).toBe('Hear about an error spike, a slow vendor or a budget near its limit before your users do.');
    expect(empty.textContent).not.toMatch(/[{}]/);
    // The one filled button is the empty state's: the header has none while the project has no alert.
    const add = screen.getAllByRole('button', { name: 'New alert' });
    expect(add).toHaveLength(1);
    expect(empty.contains(add[0])).toBe(true);
    expect(add[0].className).toContain('pri');
    const docs = within(empty).getByRole('link', { name: 'How alerts work' });
    expect(docs.getAttribute('href')).toContain('docs/observability.md#alerts');
    // The chapter is outside the app: it opens in a new tab.
    expect(docs.getAttribute('target')).toBe('_blank');
    expect(screen.queryByRole('toolbar', { name: 'Alerts' })).toBeNull();
    expect(screen.getByRole('heading', { level: 1, name: 'Monitoring' })).toBeTruthy();
    const side = within(screen.getByRole('navigation', { name: 'Sections' }));
    expect(side.getByRole('link', { name: 'Monitoring' }).getAttribute('aria-current')).toBe('page');
    const tabs = within(screen.getByRole('navigation', { name: 'Monitoring' }));
    expect(tabs.getByRole('link', { name: 'Alerts' }).getAttribute('aria-current')).toBe('page');
    expect(tabs.getByRole('link', { name: 'Dashboards' }).getAttribute('href')).toBe('#/dashboards');
    // The channels are Settings > Notifications now: no row of parts under the header.
    expect(screen.queryByRole('navigation', { name: 'Notifications' })).toBeNull();
  });

  it('a reader gets the empty state with no button, and is told who adds one', async () => {
    renderWithApp({ routes: [READER, ...routes({ list: [] })], hash: '#/alerts' });
    const empty = (await screen.findByText('Create your first alert')).closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toContain('A person with the change role adds one with New alert.');
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull();
  });

  it('a project with no alert shows the empty state under a filter left in the address too', async () => {
    renderWithApp({ routes: routes({ list: [] }), hash: '#/alerts?state=firing' });
    expect(await screen.findByText('Create your first alert')).toBeTruthy();
    expect(screen.queryByText('No alerts match')).toBeNull();
  });

  it('an alert whose states is null shows no data', async () => {
    // The contract says an array, but a Go nil slice is sent as null.
    const NIL = { ...FRESH, states: null } as unknown as AlertStatus;
    const { user } = renderWithApp({ routes: routes({ list: [NIL, LATENCY] }), hash: '#/alerts' });
    const t = await table();
    const row = rowOf(t, 'new-check');
    expect(within(row).getByRole('img', { name: 'No data' })).toBeTruthy();
    expect(row.textContent).not.toContain('series');
    await user.click(t.getByRole('link', { name: 'new-check' }));
    const p = within(await screen.findByRole('complementary', { name: 'new-check' }));
    expect(await p.findByText('No data')).toBeTruthy();
  });

  it('filters by state with Add filter, in the address, and the selection starts over with a new filter', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();
    await user.click(t.getByRole('checkbox', { name: 'Select support-errors' }));
    expect(within(screen.getByRole('group', { name: 'Selected alerts' })).getByText('1 selected')).toBeTruthy();

    // What the Muted switch showed.
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const panel = within(screen.getByRole('dialog', { name: 'Add filter' }));
    await user.selectOptions(panel.getByRole('combobox', { name: 'Field' }), 'state');
    await user.selectOptions(panel.getByRole('combobox', { name: 'Value' }), 'muted');
    await user.click(panel.getByRole('button', { name: 'Add' }));
    // The address changes at once; the rows follow it a moment later, so wait for the rows.
    await waitFor(() => expect(listed(t)).toEqual(['cost-spike']));
    expect(window.location.hash).toBe('#/alerts?state=muted');
    expect(chips()).toEqual(['State is Muted']);
    expect(foot()).toEqual(['1 of 7 alerts']);
    expect(screen.queryByRole('group', { name: 'Selected alerts' })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Remove filter: State is Muted' }));
    await waitFor(() => expect(listed(t)).toHaveLength(7));
    expect(window.location.hash).toBe('#/alerts');
  });

  it.each([
    ['#/alerts?state=firing', ['support-errors'], 'State is Firing'],
    ['#/alerts?state=muted', ['cost-spike'], 'State is Muted'],
    ['#/alerts?state=off', ['old-check'], 'State is Off'],
  ])('%s still opens the list filtered', async (hash, names, chip) => {
    renderWithApp({ routes: routes(), hash });
    expect(listed(await table())).toEqual(names);
    expect(chips()).toEqual([chip]);
  });

  it('reads the state and the text of an address together, and a row opens with both kept', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?state=firing&q=SUPP' });
    const t = await table();
    expect(listed(t)).toEqual(['support-errors']);
    expect(search().value).toBe('SUPP');
    expect(t.getByRole('link', { name: 'support-errors' }).getAttribute('href')).toBe('#/alerts/support-errors?state=firing&q=SUPP');
    await user.click(t.getByRole('link', { name: 'support-errors' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/support-errors?state=firing&q=SUPP'));
    expect(await screen.findByRole('complementary', { name: 'support-errors' })).toBeTruthy();
    // The filter stays on beside the open alert.
    expect(listed(t)).toEqual(['support-errors']);
  });

  it('searches the name, the rule and the channels as they are typed', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();
    await user.type(search(), 'pager');
    await waitFor(() => expect(listed(t)).toEqual(['support-errors']));
    expect(window.location.hash).toBe('#/alerts?q=pager');
    await user.clear(search());
    await user.type(search(), 'latency{Enter}');
    await waitFor(() => expect(listed(t)).toEqual(['shop-latency']));
    expect(window.location.hash).toBe('#/alerts?q=latency');
    expect(search().value).toBe('latency');
    // The help lists the two forms these fields take, and no prefix.
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    const help = screen.getByRole('dialog', { name: 'Search help' }).textContent!;
    expect(help).toContain('-key:value');
    expect(help).not.toContain('key:val*');
  });

  it('a state in the address the list does not know matches no alert, and typed in the search it is refused with the reason', async () => {
    // An old link, or one written by hand: the list is the filtered one with no row, never every alert.
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?state=loud' });
    expect(await screen.findByText('No alerts match')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Alerts' })).toBeNull();
    expect(search().value).toBe('');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(listed(await table())).toHaveLength(7);
    await user.type(search(), 'state:loud{Enter}');
    expect(await screen.findByText(/^State takes Firing/)).toBeTruthy();
    expect(listed(await table())).toHaveLength(7);
    expect(search().value).toBe('state:loud');
  });

  it('a filter with no rows says so, and Clear filters shows every alert again', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?state=muted&q=latency' });
    expect(await screen.findByText('No alerts match')).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Alerts' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts'));
    expect(listed(await table())).toHaveLength(7);
  });

  it('the columns menu hides a column, and never the status or the name; the row height has its button', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const t = await table();
    expect(screen.getByRole('button', { name: /^Row height/ })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const menu = within(await screen.findByRole('dialog', { name: 'Columns' }));
    expect((menu.getByRole('checkbox', { name: 'Status' }) as HTMLInputElement).disabled).toBe(true);
    expect((menu.getByRole('checkbox', { name: 'Name' }) as HTMLInputElement).disabled).toBe(true);
    await user.click(menu.getByRole('checkbox', { name: 'Channels' }));
    expect(t.queryByRole('columnheader', { name: 'Channels' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:alerts')).toContain('notify');
    await user.click(menu.getByRole('button', { name: 'Reset columns' }));
    expect(t.getByRole('columnheader', { name: 'Channels' })).toBeTruthy();
  });

  it('while the list loads it draws skeleton rows, and a failed list says so with the way to try again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/alerts',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } } : { body: { alerts: ALL } }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...routes()], hash: '#/alerts' });
    expect(await screen.findByRole('status', { name: 'Loading alerts' })).toBeTruthy();
    // Until the list answers the page cannot tell whose the button is, the header's or the empty state's: it draws none.
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull();
    expect(await screen.findByText('Alerts did not load')).toBeTruthy();
    expect(screen.getByText('the store is down')).toBeTruthy();
    // A list that failed still has the way to add an alert.
    expect(screen.getAllByRole('button', { name: 'New alert' })).toHaveLength(1);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(listed(await table())).toHaveLength(7);
  });

  it('shows a read user no checkboxes', async () => {
    renderWithApp({ routes: [READER, ...routes()], hash: '#/alerts' });
    await table();
    expect(screen.queryByRole('checkbox')).toBeNull();
  });
});

describe('alert panel', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  // panel waits for the alert's panel and for its rule, which shows once the list has answered.
  const panel = async (name = 'support-errors') => {
    const el = await screen.findByRole('complementary', { name });
    await waitFor(() => expect(el.querySelector('.al-words')).not.toBeNull());
    return within(el);
  };

  it('opens the panel with its chart and events', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();

    expect(p.getByText('Firing')).toBeTruthy();
    expect(p.getByRole('img', { name: 'Firing' }).getAttribute('data-tone')).toBe('fail');
    expect(p.getByText('1 of 7')).toBeTruthy();
    expect(p.getByText('Critical').className).toBe('chip');
    expect(p.getByText('Error rate is over 50% in the last 5 minutes')).toBeTruthy();
    // Details are the kit's rows of keys and values, their keys in the text font.
    const rows = p.getByLabelText('Details');
    expect(rows.className).toContain('kv plain');
    // The first rows are what the alert's row showed, under the list's own column names.
    expect([...rows.querySelectorAll('dt')].map((k) => k.textContent)).toEqual(['Value', 'Last change', 'Scope', 'By', 'Minimum calls', 'Holds for', 'Repeats', 'Channels']);
    const said = (key: string) => [...rows.querySelectorAll('dt')].find((k) => k.textContent === key)!.nextElementSibling as HTMLElement;
    // The value now, the list's chip, and before it whose value it is: the series it was read from, by name, and how
    // many series there are. The list's own cell has no room for the name and keeps the count alone. Then when the
    // state last changed: how long ago, then the minute. The newest event here is of another minute, so the row says
    // the time alone.
    expect(said('Value').textContent).toBe('fake-a, the worst of 2 series62%');
    expect(document.querySelector('.dtbl .al-value')!.textContent).toBe('2 series62%');
    expect(said('Value').querySelector('.chip')!.className).toBe('chip fail');
    expect(said('Last change').textContent).toBe(`12\u00a0min\u00a0ago${dateTime(before(12))}`);
    expect(said('Last change').querySelector('time')!.getAttribute('datetime')).toBe(before(12));
    // The scope is the list's: the kind, then the operation as a link to its page.
    expect(said('Scope').textContent).toBe('operation support.reply');
    expect(within(said('Scope')).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(rows.querySelector('.mono')).toBeNull();
    const details = rows.textContent!;
    for (const s of ['vendor', '20', '2 minutes', '4 hours']) expect(details).toContain(s);
    // Each channel in Details is the list's tag, a link to the channel in Settings > Notifications.
    expect([...said('Channels').querySelectorAll('a')].map((c) => `${c.className}:${c.textContent}:${c.getAttribute('href')}`))
      .toEqual(['chip ol:ops-hook:#/channels?edit=ops-hook', 'chip ol:pager:#/channels?edit=pager']);
    // The chart sits in the kit's chart card, and the events in a section of the kit's.
    const card = p.getByRole('heading', { name: 'Error rate by hour' }).closest('.cc')!;
    expect(card.textContent).toContain('The last 24 hours');
    // The chart is over the rule's rows: a person sees what happened before the settings.
    expect(card.compareDocumentPosition(rows) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(p.getByRole('heading', { name: 'Events' }).closest('.fsec')).not.toBeNull();

    const thr = await p.findByText('Threshold 50%');
    expect(card.contains(thr)).toBe(true);
    // The threshold is named in the legend under the plot, after the lines, with its dashed swatch. The line is
    // drawn, and the plot's own label, which would sit on it, has no words.
    expect(card.querySelector('.ch-thr line')).not.toBeNull();
    expect(card.querySelector('.ch-thr text')!.textContent).toBe('');
    // This alert is critical: its threshold is the plot's red, with no amber on the line or its swatch.
    expect(card.querySelector('.ch-thr line')!.getAttribute('style')).toBeNull();
    expect(card.querySelector('i.al-thr-k')!.className).toBe('al-thr-k');
    // A screen reader still gets it, in the caption of the chart's table.
    expect(card.querySelector('caption')!.textContent).toBe('error rate over the last 24 hours, with the threshold at 50%');
    const legend = p.getByRole('list', { name: 'Legend' });
    expect(legend.contains(thr)).toBe(true);
    expect(card.contains(legend)).toBe(true);
    expect([...legend.querySelectorAll('li')].map((l) => l.textContent)).toEqual(['fake-a', 'fake-b', 'Threshold 50%']);
    expect(legend.querySelector('li:last-child i')!.className).toBe('al-thr-k');
    // Two lines are told by their dots, in the lines' own colors.
    expect([...legend.querySelectorAll('li i')].slice(0, 2).map((i) => i.className)).toEqual(['ch-s1', 'ch-s2']);
    expect(card.querySelectorAll('.ch-legend')).toHaveLength(1);
    const queries = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query');
    expect(queries).toHaveLength(1);
    expect(JSON.parse(queries[0].body!)).toEqual({
      measures: ['error_rate', 'calls'], where: 'operation:support.reply', by: ['vendor'], since: '2026-11-24T12:00:00Z', until: '2026-11-25T12:00:00Z',
      interval: 'hour', grain: 'calls', limit: 50,
    });
    expect(screen.getByRole('complementary', { name: 'support-errors' }).querySelectorAll('path.ch-line')).toHaveLength(2);
    expect(p.getByRole('list', { name: 'Legend' }).textContent).toContain('fake-b');

    const events = within(await p.findByRole('list', { name: 'Events' }));
    expect(events.getAllByRole('listitem')).toHaveLength(20);
    const first = events.getAllByRole('listitem')[0];
    expect(first.textContent).toContain('fake-a');
    // An event says which state it left and which it entered beside the mark of the one entered, which the words
    // make silent, and the value at that moment as the list's chip, plain: the mark has said the state.
    const change = within(first).getByText('Pending to Firing');
    expect([change.className, change.getAttribute('data-tone')]).toEqual(['si-w al-ev-c', 'fail']);
    expect(change.querySelector('.si')!.getAttribute('aria-hidden')).toBe('true');
    expect(within(first).getByText('62%').className).toBe('chip');
    expect(first.querySelector('.al-ev2')!.textContent).toContain('62%against 50%');
    expect(first.querySelector('time')!.getAttribute('datetime')).toBe(before(80));
    expect(within(first).getByText('ops-hook: ok').className).not.toContain('al-warn');
    expect(within(first).getByText('pager: HTTP 503').className).toContain('al-warn');
    // An empty answer is a channel with nothing to say, not a failure.
    expect(within(first).getByText('team-slack').className).not.toContain('al-warn');
    const req = calls.find((c) => c.path === '/admin/v1/alerts/support-errors/events')!;
    expect(req.query.get('limit')).toBe('20');
    expect(req.query.get('before')).toBeNull();

    await user.click(p.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/alerts');
  });

  it('the last change says which state to which and the value then, from the event of that minute', async () => {
    // The newest event is the change the list dates the alert's state from.
    const changed: AlertEvent = { ...event(120), id: 121, from: 'pending', to: 'firing', value: 0.58, at: before(12) };
    const events: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/alerts\/([^/]+)\/events$/, reply: () => ({ body: { events: [changed, event(119)] } }) };
    renderWithApp({ routes: [events, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    const rows = p.getByLabelText('Details');
    const last = [...rows.querySelectorAll('dt')].find((k) => k.textContent === 'Last change')!.nextElementSibling as HTMLElement;
    await waitFor(() => expect(last.querySelector('.al-change')).not.toBeNull());
    // The states in the kit's words, the value at that moment as the list's chip, then how long ago, quiet, with
    // the minute in its tooltip.
    expect(last.querySelector('.al-change')!.textContent).toBe('Pending to Firing at 58%');
    expect(within(last).getByText('58%').className).toBe('chip');
    const time = last.querySelector('time')!;
    expect([time.textContent, time.getAttribute('datetime'), time.getAttribute('title'), time.className]).toEqual(['12\u00a0min\u00a0ago', before(12), dateTime(before(12)), 'al-at']);
  });

  it('load more sends before', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    const events = await p.findByRole('list', { name: 'Events' });
    await waitFor(() => expect(within(events).getAllByRole('listitem')).toHaveLength(20));

    await user.click(p.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(within(events).getAllByRole('listitem')).toHaveLength(23));
    const pages = calls.filter((c) => c.path === '/admin/v1/alerts/support-errors/events');
    expect(pages[1].query.get('before')).toBe('101');
    expect(pages[1].query.get('limit')).toBe('20');
    expect(p.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('draws the step into the current hour dashed', async () => {
    vi.setSystemTime(new Date('2026-11-25T12:20:00Z'));
    const res = { ...QUERY, rows: [...QUERY.rows, { keys: ['fake-a', '2026-11-25T12:00:00Z'], values: [0.4] }] };
    const query: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: res }) };
    const { calls } = renderWithApp({ routes: [query, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();

    expect(await p.findByText('Threshold 50%')).toBeTruthy();
    const q = JSON.parse(calls.find((c) => c.path === '/admin/v1/query')!.body!);
    expect([q.since, q.until]).toEqual(['2026-11-24T12:00:00Z', '2026-11-25T12:20:00Z']);

    const svg = screen.getByRole('complementary', { name: 'support-errors' }).querySelector('.al-chart svg')!;
    // fake-a has a value in the current hour: its line stops at 11:00 and a dashed step goes on to 12:00, the right edge.
    const a = svg.querySelector('path.ch-line[data-series="fake-a"]')!;
    expect(a.getAttribute('d')).not.toContain('714.0,');
    const open = svg.querySelectorAll('path.ch-open');
    expect(open).toHaveLength(1);
    expect(open[0].getAttribute('d')).toMatch(/^M[\d.]+,[\d.]+L714\.0,/);
    expect(open[0].getAttribute('class')).toContain('ch-s1');
    // fake-b has no row this hour, so it has no step to dash.
    expect(svg.querySelectorAll('path.ch-line:not(.ch-open)')).toHaveLength(2);
  });

  it('hovering the chart shows the hour and every series there, in the measure\'s unit', async () => {
    vi.setSystemTime(new Date('2026-11-25T12:20:00Z'));
    const res = { ...QUERY, rows: [...QUERY.rows, { keys: ['fake-a', '2026-11-25T12:00:00Z'], values: [0.4] }] };
    const query: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: res }) };
    renderWithApp({ routes: [query, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await p.findByText('Threshold 50%');
    const chart = screen.getByRole('complementary', { name: 'support-errors' }).querySelector('.al-chart')!;
    expect(chart.querySelector('.ch-tip.on')).toBeNull();
    // The chart's values are a table too, for a screen reader: a row per hour, a column per vendor.
    const values = within(chart as HTMLElement).getByRole('table');
    expect(values.parentElement!.className).toBe('ch-sr');
    expect(within(values).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'fake-a', 'fake-b']);
    expect(within(values).getAllByRole('rowheader')).toHaveLength(25);

    const hit = chart.querySelector('rect.ch-hit')!;
    hit.getBoundingClientRect = () => ({ left: 0, width: 240, top: 0, height: 168, right: 240, bottom: 168, x: 0, y: 0, toJSON: () => ({}) });
    // 25 hours across 240px: 230 is 11:00, where both vendors have a value, the larger first.
    fireEvent.pointerMove(hit, { clientX: 230 });
    const tip = chart.querySelector('.ch-tip.on')!;
    // The heading carries the date: the first and the last hour of the 24 are the same time of day.
    expect(tip.querySelector('.d')!.textContent).toBe(`${dateShort('2026-11-25T11:00:00Z')}, ${timeOfDay('2026-11-25T11:00:00Z').slice(0, 5)}`);
    expect([...tip.querySelectorAll('.r')].map((r) => r.textContent)).toEqual(['fake-a62%', 'fake-b2.0%']);
    expect(chart.querySelector('line.ch-hair')).toBeTruthy();
    // The running hour says so, with how far it has run (it is 12:20), and lists only the vendor that has calls in it.
    fireEvent.pointerMove(hit, { clientX: 240 });
    expect(chart.querySelector('.ch-tip.on .d')!.textContent).toBe(`This hour so far, ${timeOfDay('2026-11-25T12:20:00Z').slice(0, 5)}`);
    // The same hour a day earlier reads as its own day.
    fireEvent.pointerMove(hit, { clientX: 0 });
    expect(chart.querySelector('.ch-tip.on .d')!.textContent).toBe(`${dateShort('2026-11-24T12:00:00Z')}, ${timeOfDay('2026-11-24T12:00:00Z').slice(0, 5)}`);
    fireEvent.pointerMove(hit, { clientX: 240 });
    expect([...chart.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent)).toEqual(['fake-a40%']);
    fireEvent.pointerLeave(hit, { pointerType: 'mouse' });
    expect(chart.querySelector('.ch-tip.on')).toBeNull();
  });

  it('an alert with no split has one line named by its measure and no legend, and compare leaves out the threshold', async () => {
    const res = {
      columns: [{ name: 'hour', kind: 'time' }, { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true }],
      rows: [{ keys: ['2026-11-25T10:00:00Z'], values: [12.5] }, { keys: ['2026-11-25T11:00:00Z'], values: [1480] }],
      totals: { keys: [], values: [1492.5] }, filters: [], source: 'rollup', approximate: false,
    };
    const query: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: res }) };
    renderWithApp({ routes: [query, ...routes()], hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    const svg = await p.findByRole('img', { name: 'cost over the last 24 hours' });
    const chart = svg.closest('.al-chart')!;
    expect(svg.getAttribute('height')).toBe('168');
    expect(chart.querySelectorAll('path.ch-line')).toHaveLength(1);
    expect(p.queryByRole('list', { name: 'Legend' })).toBeNull();
    expect(chart.querySelector('.ch-thr')).toBeNull();
    // The chart stands on its own, outside a chart card, so it asks for the table of its values: a row per hour
    // for a screen reader, headed by the time and the line's name.
    const values = within(chart as HTMLElement).getByRole('table', { name: 'cost over the last 24 hours' });
    expect(within(values).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'cost']);
    expect(within(values).getAllByRole('rowheader').length).toBeGreaterThanOrEqual(24);
    expect(p.getByText(/The threshold is a percent change against the previous window/)).toBeTruthy();
    // The y labels are the measure's, short; a point is the measure's value, not a percent change.
    expect([...svg.querySelectorAll('g > text')].map((t) => t.textContent)).toEqual(['$0', '$500', '$1,000', '$1,500']);
    const hit = chart.querySelector('rect.ch-hit')!;
    hit.getBoundingClientRect = () => ({ left: 0, width: 240, top: 0, height: 168, right: 240, bottom: 168, x: 0, y: 0, toJSON: () => ({}) });
    fireEvent.pointerMove(hit, { clientX: 240 });
    expect([...chart.querySelectorAll('.ch-tip.on .r')].map((r) => r.textContent)).toEqual(['cost$1,480.00']);
  });

  it('a query error shows its message in place of the chart', async () => {
    const failing: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'measure error_rate is not built yet' } } }),
    };
    renderWithApp({ routes: [failing, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    expect(await p.findByText('measure error_rate is not built yet')).toBeTruthy();
    expect(p.queryByText('Threshold 50%')).toBeNull();
  });

  it('mute for 1 hour writes the object', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();

    // Mute is one button, at the end of the line that says the state, over a menu of the spans: the app mutes for
    // 1 hour up to 24 hours, nothing longer.
    const acts = screen.getByRole('complementary', { name: 'support-errors' }).querySelector('.al-top > .al-acts')!;
    expect(within(acts as HTMLElement).getAllByRole('button').map((b) => b.textContent)).toEqual(['Mute', 'Disable']);
    await user.click(p.getByRole('button', { name: 'Mute' }));
    expect(within(p.getByRole('menu', { name: 'Mute for' })).getAllByRole('menuitem').map((b) => b.textContent)).toEqual(['1 hour', '4 hours', '24 hours']);

    await user.click(p.getByRole('menuitem', { name: '1 hour' }));
    expect(p.queryByRole('menu')).toBeNull();
    await user.type(p.getByLabelText('Note (optional)'), 'quiet night');
    const listsBefore = lists(calls).length;
    // The page's one filled button is New alert: the note's Save is an outline button.
    expect(p.getByRole('button', { name: 'Save' }).className).not.toContain('pri');
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(toasts()).toEqual([]);
    await user.click(p.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const put = puts(calls)[0];
    expect(put.path).toBe('/admin/v1/objects/alert/support-errors');
    expect(put.headers['X-Bobr-Reason']).toBe('quiet night');
    const body = JSON.parse(put.body!) as { spec: AlertSpec; expected_version: number };
    expect(body.expected_version).toBe(7);
    expect(Math.abs(Date.parse(body.spec.muted_until!) - (Date.now() + 3_600_000))).toBeLessThan(60_000);
    expect(body.spec.mute_reason).toBe('quiet night');
    const { muted_until: _m, mute_reason: _r, ...rest } = body.spec;
    const { muted_until: _m2, mute_reason: _r2, ...was } = SUPPORT_SPEC;
    expect(rest).toEqual(was);
    await waitFor(() => expect(lists(calls).length).toBeGreaterThan(listsBefore));
    expect(p.queryByLabelText('Note (optional)')).toBeNull();
    // The write ends in a toast that says what it did, the alert's name in the code font.
    expect(toasts()).toEqual(['Muted the alert support-errors for 1 hour.']);
    // The alert's name is a name: the text face.
    expect([document.querySelector('.toasts .nm')!.textContent, document.querySelector('.toasts .mono')]).toEqual(['support-errors', null]);
  });

  it('unmute, disable and enable each end in a toast, and a write that fails has none', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    let p = await panel('cost-spike');
    await user.click(p.getByRole('button', { name: 'Unmute' }));
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(toasts()).toEqual(['Unmuted the alert cost-spike.']));
    await user.click(p.getByRole('button', { name: 'Disable' }));
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(toasts()).toContain('Turned off the alert cost-spike.'));

    window.location.hash = '#/alerts/old-check';
    p = await panel('old-check');
    await user.click(p.getByRole('button', { name: 'Enable' }));
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(toasts()).toContain('Turned on the alert old-check.'));
  });

  it('a mute with an empty note is sent with no header and no mute reason', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await muteFor(user, p, '4 hours');
    expect(p.getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const put = puts(calls)[0];
    expect(put.headers).not.toHaveProperty('X-Bobr-Reason');
    const body = JSON.parse(put.body!) as { spec: AlertSpec };
    expect(Math.abs(Date.parse(body.spec.muted_until!) - (Date.now() + 4 * 3_600_000))).toBeLessThan(60_000);
    expect(body.spec).not.toHaveProperty('mute_reason');
  });

  it('a note of only spaces is sent as none, and is no mute reason', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await muteFor(user, p, '1 hour');
    await user.type(p.getByLabelText('Note (optional)'), '   ');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect((JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec }).spec).not.toHaveProperty('mute_reason');
  });

  it('unmute with an empty note still clears the mute reason', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    await user.click(p.getByRole('button', { name: 'Unmute' }));
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    const body = JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec };
    expect(body.spec.muted_until).toBeNull();
    expect(body.spec.mute_reason).toBe('');
  });

  it('a 409 reloads and says so', async () => {
    const conflict = () => ({ status: 409, body: { error: { code: 'conflict', message: 'alert support-errors is at version 8, not 7' } } });
    const { calls, user } = renderWithApp({ routes: routes({ put: conflict }), hash: '#/alerts/support-errors' });
    const p = await panel();
    await muteFor(user, p, '24 hours');
    await user.type(p.getByLabelText('Note (optional)'), 'deploy');
    const listsBefore = lists(calls).length;
    await user.click(p.getByRole('button', { name: 'Save' }));
    const said = await p.findByText('This alert changed meanwhile. It has been reloaded; try again.');
    expect(said.getAttribute('role')).toBe('alert');
    expect(said.className).toContain('field-err');
    expect(lists(calls).length).toBeGreaterThan(listsBefore);
    // Nothing was saved, so no toast says so.
    expect(toasts()).toEqual([]);
  });

  it('another error shows the server message', async () => {
    const refused = () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this key needs the change role' } } });
    const { user } = renderWithApp({ routes: routes({ put: refused }), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Disable' }));
    await user.type(p.getByLabelText('Note (optional)'), 'noisy');
    await user.click(p.getByRole('button', { name: 'Save' }));
    expect(await p.findByText('this key needs the change role')).toBeTruthy();
  });

  it('disable writes disabled true', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Disable' }));
    await user.type(p.getByLabelText('Note (optional)'), 'too noisy');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const body = JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec };
    expect(body.spec.disabled).toBe(true);
    expect(body.spec.measure).toBe('error_rate');
  });

  it('enable on a disabled alert writes false', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/old-check' });
    const p = await panel('old-check');
    expect(p.getByText('Off')).toBeTruthy();
    expect(p.queryByRole('button', { name: 'Disable' })).toBeNull();
    await user.click(p.getByRole('button', { name: 'Enable' }));
    await user.type(p.getByLabelText('Note (optional)'), 'back on');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect((JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec; expected_version: number })).toMatchObject({ spec: { disabled: false }, expected_version: 4 });
  });

  it('unmute clears the mute', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    expect(p.getByText(/Muted until .*: planned backfill/)).toBeTruthy();
    expect(await p.findByText(/percent change against the previous window/)).toBeTruthy();
    expect(p.queryByText(/^Threshold/)).toBeNull(); // a compare alert's threshold is a change, so no line
    expect(p.queryByRole('button', { name: 'Mute' })).toBeNull();
    await user.click(p.getByRole('button', { name: 'Unmute' }));
    await user.type(p.getByLabelText('Note (optional)'), 'backfill done');
    await user.click(p.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    const body = JSON.parse(puts(calls)[0].body!) as { spec: AlertSpec };
    expect(body.spec.muted_until).toBeNull();
    expect(body.spec.mute_reason).toBe('');
    expect(body.spec.compare).toBe('previous');
  });

  it('shows a bad filter and an alert past the limit', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts/bad-filter' });
    const bad = await panel('bad-filter');
    // The kit's note lines: a warning for the filter, a plain one for an alert that is not checked.
    expect(bad.getByRole('alert').textContent).toBe('The filter does not parse: operation needs a value');
    expect(bad.getByRole('alert').className).toBe('note warn');

    window.location.hash = '#/alerts/zz-extra';
    const over = await panel('zz-extra');
    expect(over.getByText('Not evaluated: only the first 100 alerts by name are checked').closest('p')!.className).toBe('note');
    expect(over.getByLabelText('Details').textContent).toContain('ScopeWhole project');
    // An alert with no series has no value and no last change to show.
    expect(over.getByLabelText('Details').textContent).not.toMatch(/Value|Last change/);
    expect(over.getByLabelText('Details').textContent).toContain('one series');
  });

  it('a read user sees no actions', async () => {
    renderWithApp({ routes: [READER, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await p.findByRole('list', { name: 'Events' });
    for (const name of ['Mute', 'Disable', 'Edit', 'Unmute', 'Enable']) expect(p.queryByRole('button', { name })).toBeNull();
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull();
  });

  it('has the bar every peek has, in its order: Previous and Next, the action, Copy link, Close', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    await panel();
    const bar = [...(await screen.findByRole('complementary', { name: 'support-errors' })).querySelectorAll('.ph button')].map((b) => b.getAttribute('aria-label') ?? b.textContent);
    // Back (drawn where the peek covers its list), Previous and Next, then the alert's own action, Copy link and Close.
    // What Copy link copies is the test "copies its link from its bar, as every peek does".
    expect(bar).toEqual(['Back to the list', 'Previous', 'Next', 'Edit', 'Copy link', 'Close']);
  });

  it('edit opens the alert form over the panel', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    // Edit is in the peek's bar, not among the mute and disable buttons of its body.
    const button = p.getByRole('button', { name: 'Edit' });
    expect(button.closest('.pbody')).toBeNull();
    expect(button.closest('.al-acts')).toBeNull();
    await user.click(button);
    // The sheet is in the address, so a reload keeps it.
    expect(window.location.hash).toBe('#/alerts/support-errors?edit');
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    expectFormFirst(drawer);
    const editor = within(drawer);
    expect((editor.getByRole('spinbutton', { name: 'Value' }) as HTMLInputElement).value).toBe('50');
    expect((editor.getByRole('spinbutton', { name: 'Over the last' }) as HTMLInputElement).value).toBe('5');
    expect(editor.getByText(/^Version 7/)).toBeTruthy();
    await user.click(editor.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(window.location.hash).toBe('#/alerts/support-errors');
    expect(await panel()).toBeTruthy();
  });

  it('an address with edit opens the sheet over the peek, the list filter kept, and Cancel leaves the filter in place', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors?state=firing&edit' });
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    expect((within(drawer).getByRole('spinbutton', { name: 'Value' }) as HTMLInputElement).value).toBe('50');
    expect(chips()).toEqual(['State is Firing']);
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(window.location.hash).toBe('#/alerts/support-errors?state=firing');
    // Edit from the peek keeps the filter too.
    await user.click((await panel()).getByRole('button', { name: 'Edit' }));
    expect(window.location.hash).toBe('#/alerts/support-errors?state=firing&edit');
  });

  it('edit in the address opens nothing for a reader, or for a name no alert has', async () => {
    renderWithApp({ routes: [READER, ...routes()], hash: '#/alerts/support-errors?edit' });
    const p = await panel();
    await p.findByRole('list', { name: 'Events' });
    expect(screen.queryByRole('dialog')).toBeNull();

    window.location.hash = '#/alerts/ghost?edit';
    const el = await screen.findByRole('complementary', { name: 'ghost' });
    expect(await within(el).findByText('No alert named ghost')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('edit opens the alert as stored now', async () => {
    // Someone changed the alert through the CLI after the list loaded: the list still says version 7.
    const now: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/objects/alert/support-errors',
      reply: () => ({
        body: {
          project: 'demo', kind: 'alert', name: 'support-errors', version: 8, spec: { ...SUPPORT_SPEC, window: '10m' }, updated_at: before(1),
          updated_by: 'ops-agent',
        },
      }),
    };
    const { calls, user } = renderWithApp({ routes: [now, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const editor = within(await screen.findByRole('dialog', { name: 'alert support-errors' }));
    expect(editor.getByText(/^Version 8/)).toBeTruthy();
    expect((editor.getByRole('spinbutton', { name: 'Over the last' }) as HTMLInputElement).value).toBe('10');
    await user.click(editor.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(puts(calls)).toHaveLength(0);
  });

  it('edit says why when the alert cannot be read', async () => {
    const gone: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/alert/support-errors',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'alert support-errors does not exist' } } }),
    };
    const { user } = renderWithApp({ routes: [gone, ...routes()], hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const said = await p.findByText('alert support-errors does not exist');
    expect(said.getAttribute('role')).toBe('alert');
    expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull();
    // The sheet did not open, so its address is gone too.
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/support-errors'));
  });

  it('a save in the alert form reloads the list and the events, and the panel stays open', async () => {
    const put = (req: ApiRequest) => {
      const spec = (JSON.parse(req.body!) as { spec: AlertSpec }).spec;
      const object = { project: 'demo', kind: 'alert', name: 'support-errors', version: 8, spec };
      return { body: { object, change: { id: 0, project: 'demo', kind: 'alert', name: 'support-errors', version: 8, before: SUPPORT_SPEC, after: spec, reason: '' } } };
    };
    const { calls, user } = renderWithApp({ routes: routes({ put }), hash: '#/alerts/support-errors' });
    const p = await panel();
    await p.findByRole('list', { name: 'Events' });
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    const over = within(drawer).getByRole('spinbutton', { name: 'Over the last' });
    await user.clear(over);
    await user.type(over, '10');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const save = await screen.findByRole('button', { name: 'Save alert' });
    const listsBefore = lists(calls).length;
    const eventsBefore = calls.filter((c) => c.path.endsWith('/events')).length;
    expect(window.location.hash).toBe('#/alerts/support-errors?edit');
    const steps = history.length;
    await user.click(save);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // The saved alert takes the sheet's place in the history: Back does not open the sheet again.
    expect(history.length).toBe(steps);
    const saved = puts(calls).filter((c) => c.query.get('dry_run') !== 'true');
    expect(saved).toHaveLength(1);
    expect(JSON.parse(saved[0].body!)).toEqual({ spec: { ...SUPPORT_SPEC, window: '10m' }, expected_version: 7 });
    await waitFor(() => expect(lists(calls).length).toBeGreaterThan(listsBefore));
    await waitFor(() => expect(calls.filter((c) => c.path.endsWith('/events')).length).toBeGreaterThan(eventsBefore));
    expect(await panel()).toBeTruthy();
    expect(window.location.hash).toBe('#/alerts/support-errors');
  });

  // Edit is a step of the history, so Back closes the sheet. Leaving it undoes that step, saved or not: the app goes
  // back to the alert Edit was pressed on, so the history is as it was and one Back then closes the alert.
  it.each(['Cancel', 'Close', 'Escape'])('closes the alert form Edit opened by going back on %s: one Back then leaves the alert', async (leave) => {
    // back presses the browser's Back once and waits for the entry it lands on.
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    // go moves to an address as a link does: a new entry of the history.
    const go = (to: string) => act(() => {
      window.location.hash = to;
    });
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    await screen.findByRole('table', { name: 'Alerts' });
    go('#/alerts/support-errors');
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    expect(window.location.hash).toBe('#/alerts/support-errors?edit');
    const steps = history.length;
    if (leave === 'Escape') await user.keyboard('{Escape}');
    else await user.click(within(drawer).getByRole('button', { name: leave }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect([window.location.hash, history.length - steps]).toEqual(['#/alerts/support-errors', 0]);
    await back();
    expect([window.location.hash, history.length - steps]).toEqual(['#/alerts', 0]);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes an alert form the address alone opened in place of its entry: Back skips the form', async () => {
    // back presses the browser's Back once and waits for the entry it lands on.
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    // go moves to an address as a link does: a new entry of the history.
    const go = (to: string) => act(() => {
      window.location.hash = to;
    });
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    await screen.findByRole('table', { name: 'Alerts' });
    // Straight to the form's address, as a link to it goes: the alert was never under it.
    go('#/alerts/support-errors?edit');
    const drawer = await screen.findByRole('dialog', { name: 'alert support-errors' });
    const steps = history.length;
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect([window.location.hash, history.length - steps]).toEqual(['#/alerts/support-errors', 0]);
    await back();
    expect(window.location.hash).toBe('#/alerts');
  });

  it('Escape closes the alert form and leaves the panel open', async () => {
    const { calls, user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Edit' }));
    await screen.findByRole('dialog', { name: 'alert support-errors' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'alert support-errors' })).toBeNull());
    expect(await panel()).toBeTruthy();
    expect(window.location.hash).toBe('#/alerts/support-errors');
    expect(puts(calls)).toHaveLength(0);
  });

  it('steps through the shown rows with Next, Previous, J and K', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors' });
    const p = await panel();
    expect((p.getByRole('button', { name: 'Previous' }) as HTMLButtonElement).disabled).toBe(true);
    const steps = history.length;
    await user.click(p.getByRole('button', { name: 'Next' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/cost-spike'));
    const next = await panel('cost-spike');
    expect(next.getByText('2 of 7')).toBeTruthy();
    expect(next.getByRole('img', { name: 'Firing, muted' })).toBeTruthy();
    await user.keyboard('j');
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/bad-filter'));
    await panel('bad-filter');
    await user.keyboard('k');
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/cost-spike'));
    await user.click((await panel('cost-spike')).getByRole('button', { name: 'Previous' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/support-errors'));
    // Moving through the rows replaces the address: one Back leaves the peek.
    expect(history.length).toBe(steps);
  });

  it('closing keeps the list filter, and the last shown row has no Next', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike?state=muted' });
    const p = await panel('cost-spike');
    expect(p.getByText('1 of 1')).toBeTruthy();
    expect((p.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(p.getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts?state=muted'));
  });

  it('a new filter keeps the alert open: beside it the toolbar keeps Add filter and the status as a select, and the footer alone counts the rows', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    await panel('cost-spike');
    const bar = within(screen.getByRole('toolbar', { name: 'Alerts' }));
    await user.type(bar.getByRole('textbox', { name: 'Search alerts' }), 'cost{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/cost-spike?q=cost'));
    expect((await panel('cost-spike')).getByText('1 of 1')).toBeTruthy();
    // The count is said once, in the footer: the toolbar has no line of its own for it.
    expect(screen.getByRole('toolbar', { name: 'Alerts' }).querySelector('.tb-sum')).toBeNull();
    expect(foot()).toEqual(['1 of 7 alerts']);
    // A filter can still be added without closing the alert, by the list's own button: the row does not fold.
    expect(bar.queryByRole('button', { name: /^Filters/ })).toBeNull();
    await user.click(bar.getByRole('button', { name: 'Add filter' }));
    expect(screen.getByRole('dialog', { name: 'Add filter' })).toBeTruthy();
    await user.keyboard('{Escape}');
    // The status switch stays in the row too: beside an alert it is a select, with each state's count.
    const status = bar.getByRole('combobox', { name: 'Filter by status' }) as HTMLSelectElement;
    expect([...status.options].map((o) => o.textContent)[0]).toMatch(/^All \(\d+\)$/);
    expect(window.location.hash).toBe('#/alerts/cost-spike?q=cost');
  });

  it('an alert the filter leaves out still opens, with no position', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts/shop-latency?state=muted' });
    const p = await panel('shop-latency');
    expect(p.queryByRole('button', { name: 'Next' })).toBeNull();
    expect(p.queryByText(/^\d+ of \d+$/)).toBeNull();
  });

  it('a name no alert has says so, with the way back', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/ghost' });
    const el = await screen.findByRole('complementary', { name: 'ghost' });
    // A title, as "No dashboard named x" is: no period.
    expect(await within(el).findByText('No alert named ghost')).toBeTruthy();
    expect(within(el).queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(within(el).getByText('It may have been renamed or deleted.')).toBeTruthy();
    await user.click(within(el).getByRole('button', { name: 'Back to alerts' }));
    expect(window.location.hash).toBe('#/alerts');
  });

  it('an alert with no events says what the list will hold', async () => {
    const none: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/alerts\/([^/]+)\/events$/, reply: () => ({ body: { events: [] } }) };
    renderWithApp({ routes: [none, ...routes()], hash: '#/alerts/new-check' });
    const p = await panel('new-check');
    expect(await p.findByText('No state changes yet')).toBeTruthy();
    expect(p.getByText('A line is added here each time this alert starts or stops firing.')).toBeTruthy();
  });

  it('copies its link from its bar, as every peek does', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts/support-errors?state=firing' });
    const p = await panel();
    await user.click(p.getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    expect(location.href).toContain('#/alerts/support-errors?state=firing');
    await waitFor(() => expect(toasts()).toEqual(['Copied the link.']));
  });

  it('names the minimum by what it counts: the traces or the spans of an alert on a measure of theirs', async () => {
    const tools: AlertStatus = { name: 'tool-errors', version: 1, states: [], spec: { measure: 'tool_error_rate', window: '10m', condition: { op: '>', value: 0.1 }, min_calls: 5 } };
    const traces: AlertStatus = { name: 'trace-errors', version: 1, states: [], spec: { measure: 'trace_error_rate', window: '10m', condition: { op: '>', value: 0.1 } } };
    const keys = (p: ReturnType<typeof within>) => [...p.getByLabelText('Details').querySelectorAll('dt')].map((k) => `${k.textContent}: ${k.nextElementSibling!.textContent}`);
    renderWithApp({ routes: routes({ list: [tools, traces] }), hash: '#/alerts/tool-errors' });
    expect(keys(await panel('tool-errors'))).toContain('Minimum spans: 5');
    window.location.hash = '#/alerts/trace-errors';
    expect(keys(await panel('trace-errors'))).toContain('Minimum traces: 20');
  });

  it('a muted alert reads its state, Muted and its severity on one line, none of them a pill', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts/cost-spike' });
    const p = await panel('cost-spike');
    const top = screen.getByRole('complementary', { name: 'cost-spike' }).querySelector('.al-top')!;
    // The state is said once: the mark and its words. No amber pill repeats it beside the red mark.
    expect([...top.children].map((c) => `${c.className}:${c.textContent}`)).toEqual(['si-w:Firing, muted', 'chip:Warning', 'al-acts al-acts-top:UnmuteDisable']);
    expect(top.querySelector('.chip.warn')).toBeNull();
    // Details says where the alert goes when it names no channel.
    expect(p.getByLabelText('Details').textContent).toContain('Inbox only');
    // The mute and its reason are a note line of the kit's, with the date in the app's one format.
    const note = p.getByText(/^Muted until /).closest('p')!;
    expect(note.className).toBe('note');
    expect(note.textContent).toBe(`Muted until ${dateTime('2026-11-25T15:00:00Z')}: planned backfill`);
    expect(screen.getByRole('complementary', { name: 'cost-spike' }).querySelector('.st, .pill')).toBeNull();
  });
});
