// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { fireEvent, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import type { QueryResult, QuerySpec, SavedView } from '../analytics/analytics';
import { analyticsFixtures, answer, viewFixtures } from '../analytics/fixtures';
import { keyFixtures } from '../keys/fixtures';

// ledger answers the call list with one call: the project has sent some. The emptied demo answers none.
const ledger: FixtureRoute = {
  method: 'GET', path: '/admin/v1/calls',
  reply: () => ({ body: { calls: [{ id: 'row-1', call_id: 'call-1', operation: 'support.reply', model: 'small-1', vendor: 'fake-a', status: 'ok', attempt: 1, tier: 0, started_at: '2026-11-24T01:00:00Z' }], next_cursor: '' } }),
};
const routes = (): FixtureRoute[] => [ledger, ...analyticsFixtures(), ...keyFixtures()];
// quiet answers every query over no calls, as a range does that the project sent nothing in.
const quiet: FixtureRoute = {
  method: 'POST', path: '/admin/v1/query', reply: (req) => answer(JSON.parse(req.body ?? '{}') as QuerySpec, Date.now(), [], true),
};
const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rui@example.com', kind: 'user', role: 'read' } }),
};
const asked = (calls: ApiRequest[]): QuerySpec[] => calls.filter((c) => c.path === '/admin/v1/query').map((c) => JSON.parse(c.body ?? '{}') as QuerySpec);
// listCount is the question under an error rate's tile: how many calls its link lists (failedAttemptSpec). It is no
// chart's, so queries, the questions the charts ask, leaves it out.
const listCount = (q: QuerySpec) => q.grain === 'attempts' && q.measures?.join() === 'calls' && !q.interval;
const queries = (calls: ApiRequest[]): QuerySpec[] => asked(calls).filter((q) => !listCount(q));
const strip = () => within(screen.getByRole('navigation', { name: 'Dashboards' }));
const cards = () => screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent);
const box = (title: string) => screen.getByRole('heading', { level: 3, name: title }).closest('section')!;
const card = (title: string) => within(box(title));
// A card's total is the kit's header value: a.cc-v, a link to the calls behind the chart.
const total = (title: string) => box(title).querySelector<HTMLAnchorElement>('a.cc-v')!;
// The items of a card's legend. An item is a name, and a value after a comma when the series has one.
const legend = (title: string) => within(card(title).getByRole('list', { name: 'Legend' })).getAllByRole('listitem');
const names = (title: string) => legend(title).map((li) => li.textContent!.split(',')[0]);

describe('dashboards', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('opens Overview: the strip, four tiles and six cards from two queries', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards' });
    expect(within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Monitoring' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Monitoring' })).getByRole('link', { name: 'Dashboards' }).getAttribute('aria-current')).toBe('page');
    expect(strip().getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['Overview', '#/dashboards'], ['Cost and tokens', '#/dashboards/cost-and-tokens'], ['Latency', '#/dashboards/latency'],
      ['Errors', '#/dashboards/errors'], ['Vendors', '#/dashboards/vendors'], ['Cache', '#/dashboards/cache'], ['Agents', '#/dashboards/agents'],
      // The demo's person has one dashboard of her own, after bobr's seven.
      ['Support costs', '#/dashboards/support-costs'],
    ]);
    expect(strip().getByRole('link', { name: 'Overview' }).getAttribute('aria-current')).toBe('page');
    expect(cards()).toEqual(['Calls', 'Cost', 'Error rate', 'Latency p95', 'Fallback rate', 'Tokens']);
    // One query per grain, both for the window before too: the tiles compare.
    expect(queries(calls).map((q) => [q.grain, q.measures, q.by, q.interval, q.compare, q.limit])).toEqual([
      ['calls', ['calls', 'cost_usd', 'error_rate', 'call_latency_p95_ms', 'fallback_rate'], undefined, 'day', 'previous', 8],
      [undefined, ['calls', 'input_tokens', 'output_tokens'], undefined, 'day', 'previous', 8],
    ]);
    const tiles = screen.getAllByRole('link').filter((a) => a.classList.contains('tile'));
    expect(tiles.map((t) => t.getAttribute('aria-label')!.split(',')[0])).toEqual(['Calls', 'Cost', 'Error rate', 'Latency p95']);
    // Every tile of the row has the same lines: the number, and under it its change and the value of the window
    // before, on one line ("−4.1% · 13,040 before"). Which window that is stands in the tooltip and the tile's name;
    // the error rate says there what its link lists too.
    expect(tiles[0].getAttribute('aria-label')).toMatch(/^Calls, [\d,]+, [+−]?\d+\.\d%, [\d,]+ before, Compared with the 7 days before$/);
    expect(tiles[1].getAttribute('aria-label')).toMatch(/%, \$[\d,]+\.\d\d before, Compared with the 7 days before$/);
    expect(tiles[2].getAttribute('aria-label')).toMatch(/%, \d+\.\d% before, Compared with the 7 days before\. Opens [\d,]+ calls with a failed attempt$/);
    expect(tiles[3].getAttribute('aria-label')).toMatch(/%, \d+\.\d\u00a0s before, Compared with the 7 days before$/);
    for (const t of tiles) expect(t.textContent).not.toContain('vs ');
    // The one line is the kit's (StatTile noteBeside): the row has no class for it, and the screen's sheet no rule.
    expect(tiles[0].closest('.dash-tiles')!.className).toBe('tiles dash-tiles');
    expect(tiles.map((t) => t.className)).toEqual(['tile beside', 'tile beside', 'tile beside', 'tile beside']);
    expect(tiles.map((t) => t.querySelectorAll('.tile-d').length)).toEqual([2, 2, 2, 2]);
    expect(tiles[1].getAttribute('href')).toBe(`#/calls?since=${encodeURIComponent('2026-11-18T00:00:00Z')}&until=${encodeURIComponent('2026-11-25T00:00:00Z')}`);
    // The error rate counts the calls that ended failed or refused. Its link lists every call with an attempt that
    // failed, as the call list filters attempts: the tile says how many that is, counted for the link's own filter
    // and window.
    const window = { since: '2026-11-18T00:00:00Z', until: '2026-11-25T00:00:00Z' };
    const count = { grain: 'attempts', measures: ['calls'], where: '-status:ok', ...window } as QuerySpec;
    expect(asked(calls).filter(listCount)).toEqual([count]);
    const listed = (answer(count, Date.now()).body as { totals: { values: number[] } }).totals.values[0];
    const failed = (answer({ grain: 'calls', measures: ['failed_calls'], ...window }, Date.now()).body as { totals: { values: number[] } }).totals.values[0];
    expect(listed).toBeGreaterThan(failed);
    expect(tiles[2].getAttribute('aria-label')).toMatch(new RegExp(`^Error rate, \\d+\\.\\d%, [+−]?\\d+\\.\\d%, \\d+\\.\\d% before, Compared with the 7 days before\\. Opens ${listed.toLocaleString('en-US')} calls with a failed attempt$`));
    // The change is bold as in the tiles beside it, and the note line is the rate before, as its three neighbours'
    // is their value before: the count is that line's tooltip, and takes no line.
    const notes = [...tiles[2].querySelectorAll<HTMLElement>('.tile-d')];
    expect(notes.map((l) => l.querySelector('b')?.textContent ?? l.textContent)).toEqual([expect.stringMatching(/^[+−]?\d+\.\d%$/), expect.stringMatching(/^\d+\.\d% before$/)]);
    expect(notes[1].title).toBe(`Compared with the 7 days before. Opens ${listed.toLocaleString('en-US')} calls with a failed attempt`);
    expect(tiles.map((t) => [...t.querySelectorAll<HTMLElement>('.tile-d')].at(-1)!.title)).toEqual(['Compared with the 7 days before', 'Compared with the 7 days before', notes[1].title, 'Compared with the 7 days before']);
    expect(tiles[2].getAttribute('href')).toBe(`#/calls?q=${encodeURIComponent('-status:ok')}&since=${encodeURIComponent(window.since)}&until=${encodeURIComponent(window.until)}`);
    expect(card('Cost').getByText('Per day')).toBeTruthy();
    // Under the tiles' comparison a chart that is not split draws the window before as a second, dashed line.
    // The dashed step into the day that still runs is named beside it.
    expect(names('Cost')).toEqual(['Last 7 days', 'Previous 7 days', 'Today so far']);
    expect(legend('Cost')[1].textContent).toMatch(/^Previous 7 days, \$[\d,.]+$/);
    expect(box('Cost').querySelector('path[data-series="_before"]')).toBeTruthy();
    expect(names('Error rate')).toEqual(['Last 7 days', 'Previous 7 days', 'Today so far']);
    // The two measures of Tokens add up: stacked bars, each part named in the legend with its sum over the range.
    // The lighter bar of the day that still runs is named after them.
    expect(box('Tokens').querySelector('.ch-b')).toBeTruthy();
    expect(names('Tokens')).toEqual(['Input tokens', 'Output tokens', 'Today so far']);
    expect(legend('Tokens')[0].textContent).toMatch(/^Input tokens, [\d.,]+[kM]?$/);
    // Every chart in a card has the hidden table of its values, named by the card.
    expect(card('Cost').getByRole('table', { name: 'Cost' })).toBeTruthy();
    // No link to the calls carries a filter that is empty.
    expect([...document.querySelectorAll('a[href^="#/calls"]')].map((a) => a.getAttribute('href')).filter((h) => /[?&]q=(&|$)/.test(h!))).toEqual([]);
  });

  it('counts a call that was sent twice once on a card: in the rest of a chart split by vendor, and in the legend of a chart of two measures', async () => {
    // The ledger of this test, on the first two days of the range: 11 calls answered at once by four vendors, a call
    // that failed at fake-e and was answered by fake-f the same day, and one that failed at fake-a and was sent again
    // the next day. 13 calls, 15 attempts.
    type Attempt = { call: string; day: number; vendor: string };
    const once = (vendor: string, n: number): Attempt[] => Array.from({ length: n }, (_, i) => ({ call: `${vendor}-${i}`, day: 0, vendor }));
    const attempts: Attempt[] = [
      ...once('fake-a', 4), ...once('fake-b', 3), ...once('fake-c', 2), ...once('fake-d', 2),
      { call: 'x', day: 0, vendor: 'fake-e' }, { call: 'x', day: 0, vendor: 'fake-f' },
      { call: 'y', day: 0, vendor: 'fake-a' }, { call: 'y', day: 1, vendor: 'fake-a' },
    ];
    // The server's own count (internal/analytics/measures.go): attempts are rows, and calls at the attempts grain the
    // distinct calls of each key and bucket.
    const served: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req) => {
        const spec = JSON.parse(req.body ?? '{}') as QuerySpec;
        const value = (rows: Attempt[], m: string) => (m === 'calls' ? new Set(rows.map((a) => a.call)).size : rows.length);
        const groups = new Map<string, Attempt[]>();
        for (const a of attempts) {
          const keys = JSON.stringify([...(spec.by?.length ? [a.vendor] : []), ...(spec.interval ? [new Date(Date.parse(spec.since!) + a.day * 86_400_000).toISOString()] : [])]);
          groups.set(keys, [...(groups.get(keys) ?? []), a]);
        }
        return { body: {
          columns: [...(spec.by?.length ? [{ name: 'vendor', kind: 'key' }] : []), ...(spec.interval ? [{ name: 'day', kind: 'time' }] : []),
            ...spec.measures!.map((name) => ({ name, kind: 'measure', unit: 'count', additive: true }))],
          rows: [...groups].map(([keys, rows]) => ({ keys: JSON.parse(keys) as string[], values: spec.measures!.map((m) => value(rows, m)) })),
          totals: { keys: [], values: spec.measures!.map((m) => value(attempts, m)) }, filters: [], source: 'raw', approximate: false,
        } };
      },
    };
    const team: SavedView = {
      project: 'demo', name: 'team', owner: '', page: 'dashboard', query: {}, updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com',
      charts: [
        { title: 'Calls by vendor', type: 'line', span: 1, query: { measures: ['calls'], by: ['vendor'] } },
        { title: 'Calls and attempts', type: 'line', span: 1, query: { measures: ['calls', 'attempts'] } },
      ],
    };
    await renderSettled({ routes: [served, ...viewFixtures([team]), ...routes()], hash: '#/dashboards/team' });
    // The hidden table of a chart is what its plot draws: a column a series, a row a bucket.
    const drawn = (title: string) => {
      const [head, first] = within(card(title).getByRole('table', { name: title })).getAllByRole('row');
      return [within(head).getAllByRole('columnheader').slice(1).map((h) => h.textContent), within(first).getAllByRole('cell').map((c) => c.textContent)];
    };
    // The card names four vendors and counts two others. Those two keep a line each, of the one call each had: added
    // up they would be 2 calls where the day had 1.
    expect(names('Calls by vendor').slice(0, 5)).toEqual(['fake-a', 'fake-b', 'fake-c', 'fake-d', '2 others']);
    expect(drawn('Calls by vendor')).toEqual([['fake-a', 'fake-b', 'fake-c', 'fake-d', 'fake-e', 'fake-f'], ['5', '3', '2', '2', '1', '1']]);
    expect(total('Calls by vendor').textContent).toBe('13');
    // Each part of the other chart says the answer's own total: 13 calls, not the 14 its two days add up to.
    expect(legend('Calls and attempts').map((li) => li.textContent)).toEqual(['Calls, 13', 'Attempts, 15']);
  });

  it('writes a card\'s total short from a million up, the whole number in its title', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards' });
    // Tens of millions of tokens beside an axis that reads in millions: four digits and the unit.
    expect(total('Tokens').textContent).toMatch(/^\d{1,3}(\.\d{1,3})?M$/);
    expect(total('Tokens').querySelector('span')!.getAttribute('title')).toMatch(/^\d{1,3}(,\d{3}){2}$/);
    // A total under a million, and an amount of any size, is written whole.
    expect(total('Calls').textContent).toMatch(/^[\d,]+$/);
    expect(total('Calls').querySelector('[title]')).toBeNull();
    expect(total('Cost').textContent).toMatch(/^\$[\d,]+\.\d\d$/);
  });

  it('draws a grouped dashboard: each card split by the grouping, its total a link to the calls, its expand to the chart opened large', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens' });
    expect(cards()).toEqual(['Cost', 'Cost by model', 'Tokens', 'Cost per call', 'Reasoning tokens', 'Wasted cost']);
    // One question per answer it needs: the keys of the grouping over time (whose sums the charts over every call
    // read too), the models over the range, and every call over time on the calls grain, for cost per call.
    expect(queries(calls).map((q) => [q.grain, q.by, q.interval, q.order, q.compare])).toEqual([
      [undefined, ['operation'], 'day', '-cost_usd', undefined], [undefined, ['model'], undefined, '-cost_usd', undefined],
      ['calls', undefined, 'day', '-cost_usd', undefined],
    ]);
    expect(queries(calls)[0].measures).toEqual(['cost_usd', 'reasoning_tokens', 'input_tokens', 'output_tokens', 'wasted_cost_usd']);
    // The charts over every call draw one line, or the two parts of a bar, from the answer split by operation.
    expect(card('Wasted cost').getByText('Per day')).toBeTruthy();
    expect([...box('Wasted cost').querySelectorAll('.ch-legend li')].map((l) => l.textContent)).toEqual(['Wasted cost', 'Today so far']);
    expect([...box('Tokens').querySelectorAll('.ch-legend li')].map((l) => l.textContent!.split(',')[0])).toEqual(expect.arrayContaining(['Input tokens', 'Output tokens']));
    expect(card('Cost').getByText('By operation, per day')).toBeTruthy();
    // The parts of a sum are stacked bars: each day's bar is the day's spend, a part per key. Every such card names
    // the top 4 and counts the rest, whatever its measure: the legends are equally long, and a key that is zero
    // over the whole range is in the count.
    expect(box('Cost').querySelector('.ch-b')).toBeTruthy();
    expect(box('Reasoning tokens').querySelector('.ch-b')).toBeTruthy();
    // After the names, each legend says what the lighter bar of the day that still runs is.
    expect(names('Cost')).toEqual([expect.any(String), expect.any(String), expect.any(String), expect.any(String), expect.stringMatching(/^\d+ others$/), 'Today so far']);
    const keys = (title: string) => names(title).filter((name) => name !== 'Today so far');
    const reasoning = keys('Reasoning tokens');
    expect(reasoning.length).toBeLessThanOrEqual(5);
    expect(reasoning.length - 1 + parseInt(reasoning.at(-1)!, 10)).toBe(4 + parseInt(keys('Cost').at(-1)!, 10));
    // The others of a cost are one part, their sum.
    expect(box('Cost').querySelectorAll('.ch-other[data-series]')).toHaveLength(1);
    // The top spenders are a bar list: a row per model with its cost over the range, whatever the page groups by.
    expect(card('Cost by model').getByText('By model, in this range')).toBeTruthy();
    expect(box('Cost by model').querySelector('.ch')).toBeNull();
    expect(card('Cost by model').getAllByRole('link', { name: /large-1|small-1/ }).length).toBeGreaterThan(0);
    // The two measures of Tokens are the parts of their sum, each named with its total.
    expect(box('Tokens').querySelector('.ch-b')).toBeTruthy();
    expect(names('Tokens')).toEqual(['Input tokens', 'Output tokens', 'Today so far']);
    // A trend is one line for every call, which its card names: split by operation, all but one line would lie on
    // zero. Its legend names the line, then the dashed step into the day that still runs: the solid and the dashed.
    for (const title of ['Cost per call', 'Wasted cost']) {
      expect(box(title).querySelector('.ch-b'), title).toBeNull();
      expect(box(title).querySelectorAll('path[data-series]'), title).toHaveLength(1);
      expect(names(title), title).toEqual([title, 'Today so far']);
      expect(card(title).getByText('Per day'), title).toBeTruthy();
    }
    // A split chart has no comparison line, and its legend names carry no value.
    expect(box('Cost').querySelector('path[data-series="_before"]')).toBeNull();
    // The total is the card's header value, a link to the calls behind the chart.
    expect(total('Cost').textContent).toMatch(/^\$[\d,.]+$/);
    expect(total('Cost').getAttribute('href')).toBe(`#/calls?since=${encodeURIComponent('2026-11-18T00:00:00Z')}&until=${encodeURIComponent('2026-11-25T00:00:00Z')}`);
    expect(total('Wasted cost').getAttribute('href')).toContain(`q=${encodeURIComponent('-status:ok')}`);
    // That list is not what the number counts, so the link says what it opens; a cost's link has nothing to add.
    expect(total('Wasted cost').textContent).toMatch(/^\$[\d,.]+\. Opens the calls with a failed attempt$/);
    expect(total('Wasted cost').querySelector('.dash-opens')!.getAttribute('title')).toBe('Opens the calls with a failed attempt');
    expect(total('Cost').querySelector('.dash-opens')).toBeNull();
    // A legend name leads to that key's calls over the range; Others to the calls of the keys the chart does not name.
    // Every name of a legend of bars is a link; its last entry names the lighter bar of the day that still runs.
    expect(legend('Cost')).toHaveLength(6);
    expect(legend('Cost')[5].textContent).toBe('Today so far');
    const links = legend('Cost').slice(0, 5).map((li) => within(li).getByRole('link'));
    expect(links[0].getAttribute('href')).toContain(encodeURIComponent(`operation:${links[0].textContent}`));
    expect(links[0].getAttribute('href')).toContain(`until=${encodeURIComponent('2026-11-25T00:00:00Z')}`);
    expect(links[4].textContent).toMatch(/^\d+ others$/);
    expect(links[4].getAttribute('href')).toContain(encodeURIComponent(`-operation:${links.slice(0, 4).map((a) => a.textContent).join(',')}`));
    // The reading of a bucket (opened here by keyboard: the plot is one stop, the arrows move the reading) leads to
    // that bucket's calls, and each of its rows to its key's calls in that bucket.
    fireEvent.keyDown(card('Cost').getByRole('img', { name: 'Cost' }), { key: 'ArrowRight' });
    const day = `since=${encodeURIComponent('2026-11-18T00:00:00Z')}&until=${encodeURIComponent('2026-11-19T00:00:00Z')}`;
    const tip = box('Cost').querySelector('.ch-tip.on')!;
    expect(tip.querySelector('a.ch-tip-a')!.textContent).toBe('View calls');
    expect(tip.querySelector('a.ch-tip-a')!.getAttribute('href')).toBe(`#/calls?${day}`);
    const rows = [...tip.querySelectorAll('a.r')].map((a) => a.getAttribute('href')!);
    expect(rows.length).toBeGreaterThan(1);
    expect(rows.every((h) => h.includes('operation') && h.endsWith(day))).toBe(true);
    // A point of a chart that counts failures leads to the calls with an attempt that failed, and says so.
    fireEvent.keyDown(card('Wasted cost').getByRole('img', { name: 'Wasted cost' }), { key: 'ArrowRight' });
    const failing = box('Wasted cost').querySelector('.ch-tip.on a.ch-tip-a')!;
    expect(failing.textContent).toBe('View calls with a failed attempt');
    expect(failing.getAttribute('href')).toBe(`#/calls?q=${encodeURIComponent('-status:ok')}&${day}`);
    expect(card('Cost per call').getByRole('link', { name: 'Expand Cost per call' }).getAttribute('href')).toBe('#/dashboards/cost-and-tokens?chart=cost_per_call_usd');
    expect(screen.queryAllByRole('link').filter((a) => a.classList.contains('tile'))).toEqual([]);
  });

  it('regroups every chart from the bar, and keeps the grouping out of the address at its default', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/dashboards/cost-and-tokens' });
    await user.click(screen.getByRole('button', { name: 'Group by: Operation' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => [r.textContent, r.getAttribute('aria-checked')])).toEqual([
      ['Nothing', 'false'], ['Operation', 'true'], ['Model', 'false'], ['Vendor', 'false'], ['Caller', 'false'],
    ]);
    await user.click(screen.getByRole('menuitemradio', { name: 'Vendor' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?group=vendor');
    expect(await screen.findByRole('button', { name: 'Group by: Vendor' })).toBeTruthy();
    // The charts that are the parts of a sum follow the grouping; the models' list and the trends stay as they are.
    expect(queries(calls).slice(-3).map((q) => q.by)).toEqual([['vendor'], ['model'], undefined]);
    expect(card('Cost by model').getByText('By model, in this range')).toBeTruthy();
    expect(card('Cost').getByText('By vendor, per day')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Group by: Vendor' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Nothing' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens?group=none');
    await user.click(await screen.findByRole('button', { name: 'Group by: Nothing' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Operation' }));
    expect(location.hash).toBe('#/dashboards/cost-and-tokens');
  });

  it('changes the range for every chart, and another dashboard keeps the range and the filter', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/dashboards/vendors?group=model&where=operation%3Asupport.*' });
    expect(queries(calls).map((q) => [q.by, q.where, q.interval])).toEqual([[['model'], 'operation:support.*', 'day'], [['model'], 'operation:support.*', 'day']]);
    await user.click(screen.getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 24 hours' }));
    expect(location.hash).toBe('#/dashboards/vendors?range=24h&group=model&where=operation%3Asupport.*');
    expect(await screen.findByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
    expect(queries(calls).slice(-2).map((q) => [q.interval, q.since, q.until])).toEqual([
      ['hour', '2026-11-23T11:00:00Z', '2026-11-24T11:00:00Z'], ['hour', '2026-11-23T11:00:00Z', '2026-11-24T11:00:00Z'],
    ]);
    expect(card('Calls').getByText('By model, per hour')).toBeTruthy();
    // The strip carries the range and the filter, and leaves each dashboard its own grouping.
    expect(strip().getByRole('link', { name: 'Errors' }).getAttribute('href')).toBe('#/dashboards/errors?range=24h&where=operation%3Asupport.*');
    expect(strip().getByRole('link', { name: 'Overview' }).getAttribute('href')).toBe('#/dashboards?range=24h&where=operation%3Asupport.*');
  });

  it('says how many calls the error rate\'s link lists also when the window before has no calls: no tile says "before" then', async () => {
    // A project in its first days: the window before holds no call, so its counts are 0 and it has no rate and no
    // percentile to compare with.
    const query = analyticsFixtures().find((r) => r.method === 'POST' && r.path === '/admin/v1/query')!;
    const firstDays: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req, match) => {
        const res = query.reply(req, match) as { body: QueryResult };
        const none = res.body.columns.filter((c) => c.kind === 'measure').map((c) => (c.additive ? 0 : null));
        const blank = (r: QueryResult['totals']) => (r.previous ? { ...r, previous: none } : r);
        return { ...res, body: { ...res.body, rows: res.body.rows.map(blank), totals: blank(res.body.totals) } };
      },
    };
    const { calls } = await renderSettled({ routes: [firstDays, ...routes()], hash: '#/dashboards' });
    const tiles = screen.getAllByRole('link').filter((a) => a.classList.contains('tile'));
    const count = asked(calls).find(listCount)!;
    const listed = (answer(count, Date.now()).body as { totals: { values: number[] } }).totals.values[0];
    expect(listed).toBeGreaterThan(0);
    // The link lists every call with a failed attempt, which is more than the rate counts: the tile still says so.
    expect(tiles[2].getAttribute('aria-label')).toMatch(new RegExp(`^Error rate, \\d+\\.\\d%, ${listed.toLocaleString('en-US')} calls with a failed attempt$`));
    expect(tiles[2].getAttribute('href')).toBe(`#/calls?q=${encodeURIComponent('-status:ok')}&since=${encodeURIComponent(count.since!)}&until=${encodeURIComponent(count.until!)}`);
    // "N before" is said by every tile of the row or by none: here by none, and no tile has a change to say.
    const labels = tiles.map((t) => t.getAttribute('aria-label')!);
    expect(labels.filter((l) => / before$/.test(l))).toEqual([]);
    expect(labels[0]).toMatch(/^Calls, [\d,]+$/);
    expect(labels[1]).toMatch(/^Cost, \$[\d,]+\.\d\d$/);
    expect(labels[3]).toMatch(/^Latency p95, \d+\.\d\u00a0s$/);
  });

  it('shows a fixed window of the address as the chosen range', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards?since=2026-11-10T00:00:00Z&until=2026-11-12T00:00:00Z' });
    expect(screen.getByRole('button', { name: 'Time range: Nov 10, 00:00 - Nov 12, 00:00' })).toBeTruthy();
    expect(queries(calls).map((q) => [q.since, q.until, q.interval])).toEqual([
      ['2026-11-10T00:00:00Z', '2026-11-12T00:00:00Z', 'hour'], ['2026-11-10T00:00:00Z', '2026-11-12T00:00:00Z', 'hour'],
    ]);
    expect(screen.getAllByRole('link').filter((a) => a.classList.contains('tile'))[0].getAttribute('aria-label')).toMatch(/%, [\d,]+ before, Compared with the window before$/);
  });

  it('offers the last hour and a custom range in the range chip: a window of the address, or From and To as a fixed one', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/dashboards/vendors?where=operation%3Asupport.*' });
    await user.click(screen.getByRole('button', { name: 'Time range: Last 7 days' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days']);
    await user.click(screen.getByRole('menuitemradio', { name: 'Last hour' }));
    expect(location.hash).toBe('#/dashboards/vendors?range=1h&where=operation%3Asupport.*');
    // The chosen hour is the chip's own row, not a second one at the end of the list.
    await user.click(await screen.findByRole('button', { name: 'Time range: Last hour' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days']);
    await user.click(screen.getByRole('menuitem', { name: 'Custom range' }));
    fireEvent.change(screen.getByLabelText('From'), { target: { value: '2026-11-10T00:00' } });
    fireEvent.change(screen.getByLabelText('To'), { target: { value: '2026-11-12T06:30' } });
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    // The fixed window wins over the range, and the filter stays.
    expect(location.hash).toBe('#/dashboards/vendors?since=2026-11-10T00%3A00%3A00Z&until=2026-11-12T06%3A30%3A00Z&where=operation%3Asupport.*');
    expect(await screen.findByRole('button', { name: 'Time range: Nov 10, 00:00 - Nov 12, 06:30' })).toBeTruthy();
    expect(queries(calls).slice(-1).map((q) => [q.since, q.until])).toEqual([['2026-11-10T00:00:00Z', '2026-11-12T06:30:00Z']]);
  });

  it('draws a request that fails in its own cards, and asks every request again from one of them', async () => {
    const query = analyticsFixtures().find((r) => r.method === 'POST' && r.path === '/admin/v1/query')!;
    let down = true;
    // The calls request fails until told otherwise; the other is answered as the demo answers it.
    const flaky: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req, match) => (down && (JSON.parse(req.body ?? '{}') as QuerySpec).grain === 'calls'
        ? { status: 500, body: { error: { code: 'internal', message: 'the ledger is not answering' } } } : query.reply(req, match)),
    };
    const { calls, user } = await renderSettled({ routes: [flaky, ...routes()], hash: '#/dashboards' });
    expect(card('Calls').getByText('the ledger is not answering')).toBeTruthy();
    expect(box('Calls').querySelector('.cc-v')).toBeNull();
    // The card of the request that was answered draws, and a tile with no value says no "vs".
    expect(box('Tokens').querySelector('.ch-b')).toBeTruthy();
    const tiles = () => screen.getAllByRole('link').filter((a) => a.classList.contains('tile')).map((t) => t.getAttribute('aria-label'));
    expect(tiles()).toEqual(['Calls, –', 'Cost, –', 'Error rate, –', 'Latency p95, –']);
    down = false;
    const asked = queries(calls).length;
    await user.click(card('Calls').getByRole('button', { name: 'Try again' }));
    expect(await card('Calls').findByRole('list', { name: 'Legend' })).toBeTruthy();
    expect(queries(calls).length).toBe(asked + 2);
    expect(tiles()[0]).toMatch(/^Calls, [\d,]+, [+−]?\d+\.\d%, [\d,]+ before, Compared with the 7 days before$/);
  });

  it('says once when the server refuses the filter, and clears it', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/errors?where=nope%3Ax' });
    expect(screen.getByText('This filter cannot run')).toBeTruthy();
    expect(screen.getByText(/^unknown key nope; the keys are /)).toBeTruthy();
    expect(screen.queryAllByRole('heading', { level: 3 })).toEqual([]);
    await user.click(screen.getByRole('button', { name: 'Clear filter' }));
    expect(location.hash).toBe('#/dashboards/errors');
    expect(await screen.findByRole('heading', { level: 3, name: 'Error rate' })).toBeTruthy();
  });

  it('says when a filter matches no call, and when the range has none', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/latency?where=operation%3Anothing.here' });
    expect(screen.getByText('No calls match this filter')).toBeTruthy();
    expect(screen.getByText('Clear the filter to see every call in the range.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filter' }));
    expect(location.hash).toBe('#/dashboards/latency');
  });

  it('sends a project with no call at all to its first call', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards', search: '?fixture=empty' });
    expect(screen.getByText('No calls yet')).toBeTruthy();
    expect(screen.getByText('Every call that goes through the gateway is counted here within a minute.')).toBeTruthy();
    // The page's one filled button is the call list's own: it opens the quickstart.
    const send = screen.getByRole('link', { name: 'Send a call' });
    expect(send.getAttribute('href')).toBe('#/quickstart');
    expect(send.classList.contains('pri')).toBe(true);
    expect(document.querySelectorAll('.dash .btn.pri')).toHaveLength(1);
    expect(screen.getByRole('link', { name: 'Read the quickstart' }).getAttribute('target')).toBe('_blank');
    // Asking again is not the way on from a project that has sent nothing.
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
    expect(screen.queryByText('No calls in this range')).toBeNull();
    expect(strip().getAllByRole('link')).toHaveLength(7);
    // It asked for one call, of any time, to know.
    const asked = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/calls');
    expect(asked.map((c) => [...c.query.entries()])).toEqual([[['limit', '1']]]);
  });

  it('is the same on every preset of a project with no call', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards/agents?range=24h', search: '?fixture=empty' });
    expect(screen.getByText('No calls yet')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Send a call' })).toBeTruthy();
  });

  it('says a range has no calls, with a way to ask again, when the project has some', async () => {
    const { calls, user } = await renderSettled({ routes: [quiet, ...routes()], hash: '#/dashboards?range=24h' });
    expect(screen.getByText('No calls in this range')).toBeTruthy();
    expect(screen.getByText('Calls made through bobr show up here within a minute.')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
    const asked = queries(calls).length;
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(queries(calls).length).toBe(asked + 2);
  });

  it('asks nothing about the first call while a filter is what leaves the page empty', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards/latency?where=operation%3Anothing.here' });
    expect(screen.getByText('No calls match this filter')).toBeTruthy();
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/calls')).toBe(false);
  });

  it('falls back to the range\'s own words when the call list does not answer', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } }) };
    await renderSettled({ routes: [down, ...analyticsFixtures()], hash: '#/dashboards', search: '?fixture=empty' });
    expect(screen.getByText('No calls in this range')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
  });

  it('narrows Agents to the agents for who may list the keys', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards/agents' });
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/keys')).toBe(true);
    const sent = queries(calls);
    expect(sent).toHaveLength(2);
    expect(sent.map((q) => [q.by, q.where])).toEqual([
      [['caller'], 'caller:admin,pr-reviewer,ide-assist,ci-deploy,ops-agent,shop-search,dashboard-reader,triage-agent,support-bot'], [['caller'], 'caller:admin,pr-reviewer,ide-assist,ci-deploy,ops-agent,shop-search,dashboard-reader,triage-agent,support-bot'],
    ]);
    expect(card('Cost').getByText('By agent, per day')).toBeTruthy();
    // The bar names the grouping as the cards do: the callers here are the agents.
    expect(screen.getByRole('button', { name: 'Group by: Agent' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Group by: Caller' })).toBeNull();
    expect(within(card('Cost').getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent))
      .toEqual(['pr-reviewer', 'ide-assist', 'support-bot', 'shop-search', '2 others', 'Today so far']);
    // The page's own filter comes after the agents' names.
    expect(total('Cost').getAttribute('href')).toContain(encodeURIComponent('caller:admin,pr-reviewer'));
  });

  it('shows every caller on Agents to who may not list the keys', async () => {
    const { calls } = await renderSettled({ routes: [reader, ...routes()], hash: '#/dashboards/agents' });
    expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
    expect(queries(calls).map((q) => [q.by, q.where])).toEqual([[['caller'], undefined], [['caller'], undefined]]);
    expect(card('Cost').getByText('By caller, per day')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Group by: Caller' })).toBeTruthy();
    expect(within(card('Cost').getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent))
      // Every caller, an agent or not: the card names the four that spent most and counts the rest.
      .toEqual(['pr-reviewer', 'ide-assist', 'dee@example.com', 'checkout-web', '6 others', 'Today so far']);
  });

  it('calls a caller an agent only where the callers are the agents: the menu\'s row, and a card split by caller', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/dashboards/agents?group=operation' });
    // Grouped by something else, a card says that, not "By agent".
    expect(card('Cost').getByText('By operation, per day')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Group by: Operation' }));
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Nothing', 'Operation', 'Model', 'Vendor', 'Agent']);
    await user.click(screen.getByRole('menuitemradio', { name: 'Agent' }));
    // Caller is the preset's own grouping, so it leaves the address.
    expect(location.hash).toBe('#/dashboards/agents');
    expect(await card('Cost').findByText('By agent, per day')).toBeTruthy();
  });

  it('says when no dashboard has the name', async () => {
    const { calls } = await renderSettled({ routes: routes(), hash: '#/dashboards/nope' });
    expect(screen.getByText('No dashboard named nope')).toBeTruthy();
    // Marked gone, which keeps an address that names no dashboard out of Recently viewed.
    expect(screen.getByText('No dashboard named nope').closest('.empty')?.hasAttribute('data-gone')).toBe(true);
    expect(screen.getByRole('link', { name: 'Open Overview' }).getAttribute('href')).toBe('#/dashboards');
    expect(queries(calls)).toEqual([]);
    expect(strip().queryByRole('link', { current: 'page' })).toBeNull();
  });

  it('leaves a dashboard for another without the chart an address described', async () => {
    await renderSettled({ routes: routes(), hash: '#/dashboards?range=24h&measure=errors&by=vendor' });
    expect(strip().getByRole('link', { name: 'Errors' }).getAttribute('href')).toBe('#/dashboards/errors?range=24h');
  });
});
