// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { crDays, crWindow } from './data';
import { fixtures } from './fixtures';
import type { CacheOperationStats, CachePurgeResult, CacheStats, Resolved } from './types';

const WARNING = 'Every tenant of this project shares these answers: a hit tells one tenant that another sent the same text.';

function op(operation: string, o: Partial<CacheOperationStats> = {}): CacheOperationStats {
  return { operation, calls: 0, statuses: {}, hit_rate: 0, bypass_reasons: {}, saved_usd: 0, saved_ms: 0, entries: 0, bytes: 0, ...o };
}

const CLASSIFY = op('support.classify', {
  calls: 100, statuses: { hit: 60, miss: 30, bypass: 8, refresh: 2 }, bypass_reasons: { sampling: 5, tools: 3 },
  saved_usd: 1.2, saved_ms: 1_800_000, entries: 40, bytes: 512 * 1024,
});
const REPLY = op('support.reply', {
  calls: 50, statuses: { hit: 10, miss: 30, bypass: 10 }, bypass_reasons: { sensitive: 3, tools: 7 },
  saved_usd: 4.5, saved_ms: 5_400_000, entries: 25, bytes: 1024 * 1024,
});

// stats answers the whole window with ops, and one operation's day with five calls.
function stats(ops: CacheOperationStats[] = [CLASSIFY, REPLY]): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/cache/stats',
    reply: (req) => {
      const q = req.query;
      const one = q.get('operation');
      const operations = one ? [op(one, { calls: 5, statuses: { hit: 2, miss: 2, bypass: 1 }, bypass_reasons: { tools: 1 } })] : ops;
      return { body: { since: q.get('since')!, until: q.get('until')!, operations } satisfies CacheStats };
    },
  };
}

// EVER is where all time starts, as the page asks for it.
const EVER = '1970-01-01T00:00:00Z';

// statsOnlyEver answers every range with no operation and all time with ops: a project whose cache was last
// used before the range.
function statsOnlyEver(ops: CacheOperationStats[] = [CLASSIFY, REPLY]): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/cache/stats',
    reply: (req) => ({ body: { since: req.query.get('since')!, until: req.query.get('until')!, operations: req.query.get('since') === EVER ? ops : [] } satisfies CacheStats }),
  };
}

function resolve(scope: 'tenant' | 'project' | 'fail'): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/resolve',
    reply: (req) => (scope === 'fail'
      ? { status: 500, body: { error: { code: 'internal', message: 'the registry did not answer' } } }
      : { body: { operation: req.query.get('operation')!, settings: { cache: { response: true, scope } } } as Partial<Resolved> }),
  };
}

function purge(writes: ApiRequest[], answer?: { status: number; message: string }): FixtureRoute {
  return {
    method: 'POST',
    path: '/admin/v1/cache/purge',
    reply: (req) => {
      writes.push(req);
      if (answer) return { status: answer.status, body: { error: { code: 'invalid', message: answer.message } } };
      const dry = req.query.get('dry_run') === 'true';
      return { body: { deleted: 3, change_id: dry ? 0 : 77 } satisfies CachePurgeResult };
    },
  };
}

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const pageStats = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/cache/stats' && !c.query.has('operation'));
const list = () => screen.getByRole('table', { name: 'Operations' });
const table = () => screen.findByRole('table', { name: 'Operations' });
// names are the operations in the order the table draws them.
const names = () => within(list()).getAllByRole('rowheader').map((h) => h.textContent);
// rowOf is the operation's row of the table.
const rowOf = (operation: string) => within(list()).getByRole('rowheader', { name: operation }).closest('tr')!;
// cells are a row's values after the name, in column order: Calls, Hits, Misses, Bypasses, Refreshes, Partial, Hit rate, Saved.
const cells = (row: Element) => [...row.querySelectorAll('td .dtbl-v')].map((v) => v.textContent ?? '');
const bar = () => screen.getByRole('toolbar', { name: 'Response cache' });
// The address in two parts, since a filter adds parameters in its own order.
const path = () => window.location.hash.split('?')[0];
const param = (key: string) => new URLSearchParams(window.location.hash.split('?')[1] ?? '').get(key);
const peekOf = (operation: string) => screen.findByRole('complementary', { name: operation });
// reasonsOf is the peek's bypass reasons, rows of a reason and its count; pairs reads such rows.
const reasonsOf = (panel: HTMLElement) => within(panel).getByRole('region', { name: 'Bypass reasons' }).querySelector<HTMLElement>('dl')!;
const pairs = (dl: HTMLElement) => [...dl.querySelectorAll('dt')].map((dt) => [dt.textContent, dt.nextElementSibling!.textContent]);

describe('cache: responses', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-25T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows the figures as tiles and the table sorted by saved USD', async () => {
    renderWithApp({ routes: [stats()], hash: '#/cache' });
    const t = await table();

    // 70 hits of 70 + 60 misses + 2 refreshes; 7,200,000 ms
    for (const name of ['Hit rate, 53%', 'Saved, $5.70', 'Time saved, 2.0 h', 'Entries, 65', 'Size, 1.5 MB']) {
      expect(screen.getByRole('group', { name })).toBeTruthy();
    }

    expect(within(t).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(
      ['Operation', 'Calls', 'Hits', 'Misses', 'Bypasses', 'Refreshes', 'Partial', 'Hit rate', 'Saved']);
    expect(within(t).getByRole('columnheader', { name: 'Saved' }).getAttribute('aria-sort')).toBe('descending');
    expect(names()).toEqual(['support.reply', 'support.classify']);
    expect(rowOf('support.reply').querySelector('.mono')).toBeNull();   // a name is plain text
    expect(within(rowOf('support.reply')).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/cache/support.reply');
    // Bypasses is the count alone, on one line: the reasons are in the peek.
    expect([cells(rowOf('support.reply'))[3], cells(rowOf('support.classify'))[3]]).toEqual(['10', '8']);
    expect(list().textContent).not.toContain('the request has tools');
    expect(rowOf('support.reply').querySelector('small')).toBeNull();
    expect(cells(rowOf('support.reply')).slice(6)).toEqual(['25%', '$4.50']);   // 10 of 10 + 30
    // The list body's count, then the range, as on every list of this section.
    expect(document.querySelector('.lbody-foot')!.textContent).toBe('2 operationsIn the last 7 days');
  });

  it('writes every saved amount of the column with one precision', async () => {
    // One operation saved under a cent: every row of the column has its four decimals (the kit's costDecimals),
    // so the digits end on one edge. The amounts stay plain numbers.
    renderWithApp({ routes: [stats([CLASSIFY, REPLY, op('search.embed', { calls: 4, statuses: { hit: 2, miss: 2 }, saved_usd: 0.0042 })])], hash: '#/cache' });
    await table();
    const saved = (operation: string) => cells(rowOf(operation)).at(-1);
    expect(['support.reply', 'support.classify', 'search.embed'].map(saved)).toEqual(['$4.5000', '$1.2000', '$0.0042']);
    expect(rowOf('search.embed').querySelector('.chip')).toBeNull();
  });

  it('switches between the two caches in the toolbar, with no second row of tabs', async () => {
    const { user } = renderWithApp({ routes: [stats()], hash: '#/cache?range=24h' });
    await table();
    const scope = within(bar()).getByRole('group', { name: 'Scope' });
    expect(within(scope).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual(
      [['Responses', 'true'], ['Prompt cache', 'false']]);
    expect(scope.classList.contains('pk-hide')).toBe(true);
    expect(document.querySelector('.tabs.subnav')).toBeNull();   // the header's tabs are the only row
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Send a call']);   // the header's
    await user.click(within(scope).getByRole('button', { name: 'Responses' }));
    expect(window.location.hash).toBe('#/cache?range=24h');      // the one that is on does nothing
    await user.click(within(scope).getByRole('button', { name: 'Prompt cache' }));
    expect(window.location.hash).toBe('#/prompt-cache');
  });

  // search.rerank embeds: a call whose inputs the cache answered only in part is partial, and has its column.
  it('gives partial calls a column with their share, so a row adds up to its calls', async () => {
    const rerank = op('search.rerank', {
      calls: 200, statuses: { hit: 54, miss: 128, bypass: 8, refresh: 0, partial: 10 }, bypass_reasons: { sampling: 8 }, saved_usd: 0.5,
    });
    renderWithApp({ routes: [stats([rerank, REPLY])], hash: '#/cache' });
    await table();
    const row = cells(rowOf('search.rerank'));
    expect(row[5]).toBe('10 · 5.0%');
    const parts = row.slice(1, 6).map((t) => parseInt(t.replace(/,/g, ''), 10));   // Hits, Misses, Bypasses, Refreshes, Partial
    expect(parts.reduce((a, b) => a + b, 0)).toBe(200);
    expect(cells(rowOf('support.reply'))[5]).toBe('0');                             // none: no share
  });

  it('asks for the range the chip names', async () => {
    const { calls, user } = renderWithApp({ routes: [stats()], hash: '#/cache' });
    await table();
    expect(pageStats(calls)[0].query.get('since')).toBe('2026-11-18T12:00:00Z');
    expect(pageStats(calls)[0].query.get('until')).toBe('2026-11-25T12:00:00Z');

    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 7 days' }));
    // The list Calls and Traces have, then the kit's custom range.
    expect(screen.getAllByRole('menuitemradio').map((r) => r.textContent)).toEqual(['Last hour', 'Last 24 hours', 'Last 7 days', 'Last 30 days', 'All time']);
    expect(screen.getByRole('menuitem', { name: 'Custom range' })).toBeTruthy();
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 24 hours' }));
    expect(window.location.hash).toBe('#/cache?range=24h');
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-11-24T12:00:00Z'));
    expect(pageStats(calls).at(-1)!.query.get('until')).toBe('2026-11-25T12:00:00Z');
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();

    // 7 days is the page's own range: the address says nothing of it.
    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 7 days' }));
    expect(window.location.hash).toBe('#/cache');

    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last hour' }));
    expect(window.location.hash).toBe('#/cache?range=1h');
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-11-25T11:00:00Z'));

    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last hour' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'All time' }));
    expect(window.location.hash).toBe('#/cache?range=all');
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe(EVER));
    expect(pageStats(calls).at(-1)!.query.get('until')).toBe('2026-11-25T12:00:00Z');
  });

  it('still opens the range of an address written with ?window=, and writes it as ?range= from there on', async () => {
    const { calls, user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache?window=30d' });
    await table();
    expect(pageStats(calls)[0].query.get('since')).toBe('2026-10-26T12:00:00Z');
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 30 days' })).toBeTruthy();
    await user.click(rowOf('support.reply'));
    expect(window.location.hash).toBe('#/cache/support.reply?range=30d');
  });

  it('takes a custom range from the chip, keeps it in the address as since and until, and asks for it', async () => {
    const { calls, user } = renderWithApp({ routes: [stats()], hash: '#/cache' });
    await table();
    await user.click(within(bar()).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(screen.getByRole('menuitem', { name: 'Custom range' }));
    const panel = screen.getByRole('dialog', { name: 'Time range' });
    await user.type(within(panel).getByLabelText('From'), '2026-11-20T00:00');
    await user.type(within(panel).getByLabelText('To'), '2026-11-22T06:30');
    await user.click(within(panel).getByRole('button', { name: 'Apply' }));
    expect([path(), param('since'), param('until'), param('range')]).toEqual(['#/cache', '2026-11-20T00:00:00Z', '2026-11-22T06:30:00Z', null]);
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-11-20T00:00:00Z'));
    expect(pageStats(calls).at(-1)!.query.get('until')).toBe('2026-11-22T06:30:00Z');
    // The dates are one more row of the chip, the one that is on.
    await user.click(within(bar()).getByRole('button', { name: /^Time range: Nov 20/ }));
    expect(screen.getByRole('menuitemradio', { name: 'Nov 20, 00:00 - Nov 22, 06:30 UTC' }).getAttribute('aria-checked')).toBe('true');
    // A named range takes the dates' place.
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 30 days' }));
    expect(window.location.hash).toBe('#/cache?range=30d');
  });

  it('asks for the dates of an address written by hand as times the server reads', async () => {
    const { calls } = renderWithApp({ routes: [stats()], hash: '#/cache?since=2026-11-20&until=2026-11-22' });
    await table();
    expect([pageStats(calls)[0].query.get('since'), pageStats(calls)[0].query.get('until')]).toEqual(['2026-11-20T00:00:00Z', '2026-11-22T00:00:00Z']);
    expect(within(bar()).getByRole('button', { name: 'Time range: Nov 20, 00:00 - Nov 22, 00:00 UTC' })).toBeTruthy();
  });

  it('searches the operations by name in the address, and says when none matches', async () => {
    const { user } = renderWithApp({ routes: [stats()], hash: '#/cache?window=7d' });
    await table();
    const box = screen.getByRole('textbox', { name: 'Search operations' });
    await user.type(box, 'CLASS');
    expect(names()).toEqual(['support.classify']);
    expect([path(), param('q'), param('window')]).toEqual(['#/cache', 'CLASS', '7d']);
    expect(screen.getByText('1 of 2 operations')).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Saved, $5.70' })).toBeTruthy();   // the tiles stay the whole range's

    await user.type(box, 'zz');
    expect(await screen.findByText('No operations match')).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Saved, $5.70' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await table();
    expect(names()).toHaveLength(2);
    expect([param('q'), param('window')]).toEqual([null, '7d']);
  });

  it('filters by a field, from a link and from a typed term, and keeps the filter through a peek', async () => {
    // A link from another page: one exact value under the field's key.
    const { user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache?reason=sensitive' });
    await table();
    expect(names()).toEqual(['support.reply']);          // only support.reply bypassed for a sensitive call
    expect(bar().textContent).toContain('the call is sensitive');           // the builder's chip, in the reason's words

    await user.click(rowOf('support.reply'));
    expect([path(), param('reason'), param('range')]).toEqual(['#/cache/support.reply', 'sensitive', null]);
    const panel = await peekOf('support.reply');
    expect(within(panel).getByText('1 of 1')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect([path(), param('reason')]).toEqual(['#/cache', 'sensitive']);

    cleanup();
    const typed = renderWithApp({ routes: [stats()], hash: '#/cache' });
    await table();
    // A term is read when it is committed, not while it is typed.
    await typed.user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'calls:>=100{Enter}');
    await table();
    expect(names()).toEqual(['support.classify']);       // 100 calls; support.reply has 50
    expect(param('q')).toBe('calls:>=100');
  });

  it('sorts by a header, and keeps the sort in the address', async () => {
    const { user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache?range=24h' });
    const t = await table();
    // A total's first press puts the highest first; a name's, A first.
    await user.click(within(t).getByRole('button', { name: 'Calls' }));
    expect(within(t).getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    expect(within(t).getByRole('columnheader', { name: 'Saved' }).getAttribute('aria-sort')).toBeNull();
    expect(names()).toEqual(['support.classify', 'support.reply']);   // 100, 50
    expect([path(), param('sort'), param('range')]).toEqual(['#/cache', '-calls', '24h']);
    await user.click(within(t).getByRole('button', { name: 'Calls' }));
    expect(names()).toEqual(['support.reply', 'support.classify']);
    expect(param('sort')).toBe('calls');
    await user.click(within(t).getByRole('button', { name: 'Operation' }));
    expect(within(t).getByRole('columnheader', { name: 'Operation' }).getAttribute('aria-sort')).toBe('ascending');
    expect(names()).toEqual(['support.classify', 'support.reply']);
    expect(param('sort')).toBe('operation');

    // The sort stays through a search, a filter cleared and an open row, and Back undoes one press.
    await user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'support');
    expect([param('q'), param('sort'), param('range')]).toEqual(['support', 'operation', '24h']);
    await user.click(rowOf('support.reply'));
    expect([path(), param('sort')]).toEqual(['#/cache/support.reply', 'operation']);
    expect(within(await peekOf('support.reply')).getByText('2 of 2')).toBeTruthy();

    // The most saved first is the page's own order: the address says nothing of it.
    await user.click(within(list()).getByRole('button', { name: 'Saved' }));
    expect(within(list()).getByRole('columnheader', { name: 'Saved' }).getAttribute('aria-sort')).toBe('descending');
    expect(param('sort')).toBeNull();
  });

  it('opens sorted as the address says, and by the most saved for a column it does not have', async () => {
    renderWithApp({ routes: [stats()], hash: '#/cache?sort=-calls' });
    const t = await table();
    expect(within(t).getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    expect(names()).toEqual(['support.classify', 'support.reply']);
    expect(within(rowOf('support.reply')).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/cache/support.reply?sort=-calls');

    cleanup();
    renderWithApp({ routes: [stats()], hash: '#/cache?sort=-price' });
    expect(within(await table()).getByRole('columnheader', { name: 'Saved' }).getAttribute('aria-sort')).toBe('descending');
    expect(names()).toEqual(['support.reply', 'support.classify']);
  });

  // The stylesheet is read from disk: Vitest hands a test every stylesheet as an empty string.
  it('leaves the sort arrow where the kit draws it: before the label of a column of numbers, inside the column', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/cache.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // After the label it hung in the cell's padding, past the numbers under "Saved" and at the page's edge.
    expect(css).not.toContain('dtbl-sort');
    // The page hand-rolls no part the kit has: no red label of its own, no list or warning box of its own.
    expect(css).not.toMatch(/cr-danger|cr-warn|cr-err|cr-reasons|cr-why/);
    expect(css).not.toContain('--red');
  });

  it('hides a column from the columns menu and keeps it hidden, and has the row height', async () => {
    const { user } = renderWithApp({ routes: [stats()], hash: '#/cache' });
    const t = await table();
    expect(within(bar()).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect(screen.getByRole('checkbox', { name: 'Operation' }).hasAttribute('disabled')).toBe(true);
    await user.click(screen.getByRole('checkbox', { name: 'Refreshes' }));
    expect(within(t).queryByRole('columnheader', { name: 'Refreshes' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:cache')).toContain('refreshes');
    await user.keyboard('{Escape}');

    // Leaving the page and coming back draws the list anew from storage.
    await user.click(within(bar()).getByRole('button', { name: 'Prompt cache' }));
    await waitFor(() => expect(window.location.hash).toBe('#/prompt-cache'));
    await user.click(within(await screen.findByRole('toolbar', { name: 'Prompt cache' })).getByRole('button', { name: 'Responses' }));
    const back = await table();
    expect(within(back).queryByRole('columnheader', { name: 'Refreshes' })).toBeNull();
    expect(within(back).getByRole('columnheader', { name: 'Partial' })).toBeTruthy();
  });

  it('opens the operation beside the list with the daily mix and the bypass reasons', async () => {
    const { calls, user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache' });
    await table();

    await user.click(rowOf('support.reply'));
    expect(window.location.hash).toBe('#/cache/support.reply');
    const panel = await peekOf('support.reply');
    expect(rowOf('support.reply').getAttribute('aria-current')).toBe('true');
    expect(within(panel).getByText('1 of 2')).toBeTruthy();
    // The operation's page is the peek's full page, the link of its bar as a trace's peek has one, not a fact
    // beside the name: the bar keeps its room for the position.
    const full = within(panel).getByRole('link', { name: 'Open full page' });
    expect(full.getAttribute('href')).toBe('#/operations/support.reply');
    expect(full.className).toBe('ibtn pk-full');
    expect(panel.querySelector('.pk-meta')).toBeNull();
    expect(within(panel).queryByText('Open operation')).toBeNull();

    // Nov 18 from 12:00 to Nov 25 at 12:00: eight UTC days, asked together.
    const days = calls.filter((c) => c.path === '/admin/v1/cache/stats' && c.query.get('operation') === 'support.reply');
    expect(days.map((c) => [c.query.get('since'), c.query.get('until')])).toEqual([
      ['2026-11-18T12:00:00Z', '2026-11-19T00:00:00Z'],
      ['2026-11-19T00:00:00Z', '2026-11-20T00:00:00Z'],
      ['2026-11-20T00:00:00Z', '2026-11-21T00:00:00Z'],
      ['2026-11-21T00:00:00Z', '2026-11-22T00:00:00Z'],
      ['2026-11-22T00:00:00Z', '2026-11-23T00:00:00Z'],
      ['2026-11-23T00:00:00Z', '2026-11-24T00:00:00Z'],
      ['2026-11-24T00:00:00Z', '2026-11-25T00:00:00Z'],
      ['2026-11-25T00:00:00Z', '2026-11-25T12:00:00Z'],
    ]);
    // One chart, its days in the hidden table: a row per day, a column per part.
    const mix = await within(within(panel).getByRole('region', { name: 'Daily status mix' })).findByRole('table', { name: 'Daily status mix' });
    expect(within(mix).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Time', 'Hits', 'Misses', 'Bypasses', 'Refreshes', 'Partial', 'Other']);
    const dayRows = within(mix).getAllByRole('row').slice(1).map((r) => [...r.children].map((c) => c.textContent));
    expect(dayRows).toHaveLength(8);
    expect(dayRows[7]).toEqual(['Nov 25', '2', '2', '1', '0', '0', '0']);
    // The legend holds each part's total over the days the bars draw (eight days, one bypass each), which a
    // phone's row leaves out. The range has no more days than the chart, so the card says nothing of a cut.
    expect(within(panel).getByRole('list', { name: 'Legend' }).textContent).toContain('Bypasses, 8');
    expect(within(panel).queryByText('Newest 30 days')).toBeNull();

    // The reasons are the kit's rows of a key and a value: the reason in words, then its count.
    const reasons = reasonsOf(panel);
    expect(reasons.classList.contains('kv')).toBe(true);
    expect(pairs(reasons)).toEqual([['the request has tools', '7'], ['the call is sensitive', '3']]);
    expect(within(panel).queryByText('tools')).toBeNull(); // the code itself is on hover only
    expect(within(panel).getByText('the request has tools').getAttribute('title')).toBe('tools');

    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/cache');
  });

  it('over a range longer than 30 days the chart says it holds the newest 30, and its legend sums those days', async () => {
    renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache/support.reply?range=all' });
    const panel = await peekOf('support.reply');
    const card = within(panel).getByRole('region', { name: 'Daily status mix' });
    const mix = await within(card).findByRole('table', { name: 'Daily status mix' });
    const dayRows = within(mix).getAllByRole('row').slice(1).map((r) => [...r.children].map((c) => c.textContent));
    expect(dayRows).toHaveLength(30);
    expect([dayRows[0][0], dayRows[29][0]]).toEqual(['Oct 27', 'Nov 25']);
    // The card says which days it draws, under its title.
    expect(card.querySelector('.cc-t p')?.textContent).toBe('Newest 30 days');
    // The bars are 30 days of two hits, two misses and one bypass, and the legend says their sums: not the
    // whole range's 10 hits, 30 misses and 10 bypasses, which the line above the card and the list's row hold.
    const legend = within(card).getByRole('list', { name: 'Legend' }).textContent;
    expect(legend).toContain('Hits, 60');
    expect(legend).toContain('Misses, 60');
    expect(legend).toContain('Bypasses, 30');
    expect(panel.querySelector('.cr-sum')?.textContent).toBe('50 calls · 25% hit rate · $4.50 saved');
  });

  it('walks the rows with Previous and Next in the order the table shows, in place of the address, and closes on Escape', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), stats(), resolve('tenant'), purge(writes)], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    expect(await within(panel).findByText('1 of 2')).toBeTruthy();
    expect(within(panel).getByRole('button', { name: 'Previous' }).hasAttribute('disabled')).toBe(true);
    await user.click(await within(panel).findByRole('button', { name: 'Check' }));
    expect(await within(panel).findByText('3 entries would be deleted')).toBeTruthy();

    const steps = window.history.length;
    await user.click(within(panel).getByRole('button', { name: 'Next' }));
    expect(window.location.hash).toBe('#/cache/support.classify');
    expect(window.history.length).toBe(steps);                       // Next replaces the address
    const next = await peekOf('support.classify');
    expect(next).toBe(panel);                                        // the peek is not drawn anew
    expect(within(next).getByText('2 of 2')).toBeTruthy();
    expect(within(next).getByRole('button', { name: 'Next' }).hasAttribute('disabled')).toBe(true);
    // The count was the other operation's: the purge form starts over.
    expect(within(next).queryByText('3 entries would be deleted')).toBeNull();
    expect(rowOf('support.classify').getAttribute('aria-current')).toBe('true');

    // By name, support.classify is the first row.
    await user.click(within(list()).getByRole('button', { name: 'Operation' }));
    expect(within(next).getByText('1 of 2')).toBeTruthy();

    // A search that hides the open row leaves it open, with no place among the rows.
    await user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'reply');
    expect(path()).toBe('#/cache/support.classify');
    expect(within(next).queryByRole('button', { name: 'Next' })).toBeNull();

    await user.click(next);
    await user.keyboard('{Escape}');
    expect([path(), param('q'), param('sort')]).toEqual(['#/cache', 'reply', 'operation']);
  });

  it('keeps the range in reach in the peek, and copies its link', async () => {
    const { calls, user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    // The toolbar's chip is hidden beside a peek; the peek has its own, at the head of the chart it rules. The
    // bar keeps its room for the name and the link to the operation's page.
    expect(within(panel.querySelector<HTMLElement>('.ph')!).queryByRole('button', { name: /^Time range/ })).toBeNull();
    await user.click(within(within(panel).getByRole('region', { name: 'Daily status mix' })).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 30 days' }));
    expect(window.location.hash).toBe('#/cache/support.reply?range=30d');
    expect(await within(await peekOf('support.reply')).findByRole('button', { name: 'Time range: Last 30 days' })).toBeTruthy();
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-10-26T12:00:00Z'));

    await user.click(within(panel).getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    // The peek says it, once, in its own words: the screen writes no toast for it.
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(document.querySelectorAll('.toast')).toHaveLength(1);
  });

  it("says nothing of bypasses before the window's stats answer", async () => {
    const day = stats();
    const broken: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/cache/stats',
      reply: (req, m) => (req.query.has('operation')
        ? day.reply(req, m)
        : { status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } }),
    };
    renderWithApp({ routes: [broken, resolve('tenant')], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    expect(await screen.findByText('the ledger did not answer')).toBeTruthy();
    await within(panel).findByRole('table', { name: 'Daily status mix' });
    expect(within(panel).queryByText('No call bypassed the cache in this range.')).toBeNull();
    expect(within(panel).getByRole('region', { name: 'Bypass reasons' }).querySelector('dl')).toBeNull();
  });

  it('says an operation with no call in the range has none, what would show, and where the operation is', async () => {
    renderWithApp({ routes: [stats([REPLY]), resolve('tenant')], hash: '#/cache/support.quiet?window=7d' });
    const panel = await peekOf('support.quiet');
    const empty = (await within(panel).findByText('No calls in this range')).closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe("This operation's calls, hit rate and savings show here once it is called in this range.");
    expect([...empty.querySelectorAll('.empty-a a')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Open the operation', '#/operations/support.quiet']]);
    // The chart and the range it is drawn for stay under it.
    await within(panel).findByRole('table', { name: 'Daily status mix' });
  });

  it("counts an operation's calls in its drawer when every one was off", async () => {
    renderWithApp({ routes: [stats([REPLY, op('support.off', { calls: 10, statuses: { off: 10 } })]), resolve('tenant')], hash: '#/cache/support.off?window=7d' });
    const panel = await peekOf('support.off');
    expect(await within(panel).findByText(`10 calls · ${NONE} hit rate · $0.00 saved`)).toBeTruthy();
    expect(names()).toEqual(['support.reply']);
    // The table does not list it, so it has no place among the rows.
    expect(within(panel).queryByRole('button', { name: 'Previous' })).toBeNull();
    expect(within(panel).queryByRole('button', { name: 'Next' })).toBeNull();
  });

  it("warns when the operation's answers are shared by every tenant", async () => {
    const { calls } = renderWithApp({ routes: [stats(), resolve('project')], hash: '#/cache/support.reply?window=7d' });
    const warning = await within(await peekOf('support.reply')).findByText(WARNING);
    // The kit's warning note: the amber tint, an icon, and the words in the text's own color.
    expect(warning.closest('.note')!.className).toBe('note warn cr-shared');
    expect(warning.closest('.note')!.querySelector('svg')).toBeTruthy();
    const asked = calls.find((c) => c.path === '/admin/v1/resolve')!;
    expect(asked.query.get('operation')).toBe('support.reply');
    expect(asked.query.get('fallback')).toBe('true');

    for (const scope of ['tenant', 'fail'] as const) {
      cleanup();
      renderWithApp({ routes: [stats(), resolve(scope)], hash: '#/cache/support.reply?window=7d' });
      await waitFor(async () => expect(reasonsOf(await peekOf('support.reply'))).toBeTruthy());
      await expect(screen.findByText(WARNING, {}, { timeout: 150 })).rejects.toThrow();
      expect(screen.queryByText('the registry did not answer')).toBeNull();
    }
  });

  it('purges with the note left empty, sent as no header', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), stats(), resolve('tenant'), purge(writes)], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    await user.click(await within(panel).findByRole('button', { name: 'Check' }));
    const purgeButton = await within(panel).findByRole('button', { name: 'Purge 3 entries' });
    expect(purgeButton.hasAttribute('disabled')).toBe(false);
    // The purge itself is the kit's danger button, never the filled one and no class of the page's own.
    expect(purgeButton.className).toBe('btn gh dng sm');
    await user.click(purgeButton);
    // The page says so in a toast, not inside the peek.
    expect((await within(document.querySelector<HTMLElement>('.toasts')!).findByText('Purged 3 entries of support.reply (change 77).')).closest('[role="status"]')).toBeTruthy();
    expect(within(panel).queryByText(/Deleted|Purged/)).toBeNull();
    expect(writes).toHaveLength(2);
    expect(writes[1].query.has('dry_run')).toBe(false);
    expect(writes[1].headers).not.toHaveProperty('X-Bobr-Reason');
  });

  it('purges after a dry run, with an optional note', async () => {
    const writes: ApiRequest[] = [];
    const { calls, user } = renderWithApp({
      routes: [signedInAs('change'), stats(), resolve('tenant'), purge(writes)],
      hash: '#/cache/support.reply?window=7d',
    });
    const panel = await peekOf('support.reply');
    const check = await within(panel).findByRole('button', { name: 'Check' });
    // The note is optional: Check is on with it empty, and the dry run goes with no header.
    expect(check.hasAttribute('disabled')).toBe(false);
    expect(within(panel).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    expect(within(panel).queryByText('Stored on the change row.')).toBeNull();
    await user.click(check);
    expect(await within(panel).findByText('3 entries would be deleted')).toBeTruthy();
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(writes[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect(JSON.parse(writes[0].body!)).toEqual({ operation: 'support.reply' });

    await user.type(within(panel).getByLabelText('Note (optional)'), 'stale answers after the prompt fix');
    const before = pageStats(calls).length;
    await user.click(within(panel).getByRole('button', { name: 'Purge 3 entries' }));
    expect(await screen.findByText('Purged 3 entries of support.reply (change 77).')).toBeTruthy();
    expect(within(panel).queryByText('3 entries would be deleted')).toBeNull();
    expect((within(panel).getByLabelText('Note (optional)') as HTMLTextAreaElement | HTMLInputElement).value).toBe('');
    expect(window.location.hash).toBe('#/cache/support.reply?window=7d');   // a purge leaves the address as it is
    expect(writes).toHaveLength(2);
    expect(writes[1].query.has('dry_run')).toBe(false);
    expect(writes[1].headers['X-Bobr-Reason']).toBe('stale answers after the prompt fix');
    expect(JSON.parse(writes[1].body!)).toEqual({ operation: 'support.reply' });
    await waitFor(() => expect(pageStats(calls).length).toBeGreaterThan(before));
  });

  it('shows why a purge failed', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({
      routes: [signedInAs('admin'), stats(), resolve('tenant'), purge(writes, { status: 400, message: 'the reason is too long' })],
      hash: '#/cache/support.reply?window=7d',
    });
    const panel = await peekOf('support.reply');
    await user.type(await within(panel).findByLabelText('Note (optional)'), 'clean up');
    await user.click(within(panel).getByRole('button', { name: 'Check' }));
    expect(await within(panel).findByText('the reason is too long')).toBeTruthy();
    // The kit's failing note, as an alert: red, with the failing icon and its word, which names the step that
    // failed (the dry run here), and no red line of the page's own.
    const failed = within(panel).getByRole('alert');
    expect(failed.textContent).toBe('Check failed: the reason is too long');
    expect(failed.className).toBe('note fail');
    expect(failed.querySelector('b')!.textContent).toBe('Check failed:');
    expect(failed.querySelector('svg')).toBeTruthy();
    expect(document.querySelector('.toast')).toBeNull();          // a failure stays in the form
    expect(within(panel).queryByRole('button', { name: /^Purge/ })).toBeNull();
  });

  it('names the purge itself when it is the step that failed', async () => {
    const writes: ApiRequest[] = [];
    // The dry run counts; the purge after it is refused.
    const refuses: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/cache/purge',
      reply: (req) => {
        writes.push(req);
        return req.query.get('dry_run') === 'true'
          ? { body: { deleted: 3, change_id: 0 } satisfies CachePurgeResult }
          : { status: 503, body: { error: { code: 'unavailable', message: 'the store is down' } } };
      },
    };
    const { user } = renderWithApp({ routes: [signedInAs('admin'), stats(), resolve('tenant'), refuses], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    await user.click(await within(panel).findByRole('button', { name: 'Check' }));
    await user.click(await within(panel).findByRole('button', { name: 'Purge 3 entries' }));
    const failed = await within(panel).findByRole('alert');
    expect(failed.textContent).toBe('Purge failed: the store is down');
    expect(failed.className).toBe('note fail');
    expect(writes).toHaveLength(2);
    expect(document.querySelector('.toast')).toBeNull();
    // A new try takes the old failure away while it runs.
    await user.click(within(panel).getByRole('button', { name: 'Check' }));
    expect(await within(panel).findByText('3 entries would be deleted')).toBeTruthy();
    expect(within(panel).queryByRole('alert')).toBeNull();
  });

  it('hides Purge from a reader', async () => {
    renderWithApp({ routes: [signedInAs('read'), stats(), resolve('tenant')], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    await waitFor(() => expect(reasonsOf(panel)).toBeTruthy());
    expect(within(panel).queryByRole('button', { name: 'Check' })).toBeNull();
    expect(within(panel).queryByLabelText('Note (optional)')).toBeNull();
    expect(within(panel).queryByText('Purge')).toBeNull();
  });

  it('says when the stats are not on this server yet', async () => {
    const stub: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/cache/stats',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'GET /admin/v1/cache/stats is not built yet' } } }),
    };
    renderWithApp({ routes: [stub], hash: '#/cache' });
    // A title without a period, one sentence, an icon and the one way on.
    expect(await screen.findByText('Response cache stats are not on this server yet')).toBeTruthy();
    expect(screen.getByText('This server does not report what the response cache saved yet.')).toBeTruthy();
    expect(document.querySelector('.cr-state .empty-i svg')).toBeTruthy();
    expect(screen.queryByRole('group', { name: /^Hit rate/ })).toBeNull();          // no tiles
    const back = screen.getByRole('link', { name: 'Back to Calls' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/calls', 'btn pri']);
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(screen.queryByText('GET /admin/v1/cache/stats is not built yet')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('shows the first-run state, with one filled action and no tiles, when no call ever used the cache', async () => {
    // Every call of support.off was off and nothing is stored: it is not a use of the cache.
    const { calls } = renderWithApp({ routes: [stats([op('support.idle'), op('support.off', { calls: 10, statuses: { off: 10 } })])], hash: '#/cache' });
    expect(await screen.findByText('No cached calls yet')).toBeTruthy();
    expect(screen.getByText('Open an operation, press Edit on its Settings card, and turn on Response cache under Cache.')).toBeTruthy();
    expect(document.querySelector('.empty .empty-i svg')).toBeTruthy();
    const action = screen.getByRole('link', { name: 'Open Operations' });
    expect([action.getAttribute('href'), action.className]).toEqual(['#/operations', 'btn pri']);   // the kit's Button, filled
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);
    // Five tiles of nothing say nothing: an empty project has none.
    expect(screen.queryByRole('group', { name: /^(Hit rate|Saved|Time saved|Entries|Size)/ })).toBeNull();
    expect(document.querySelector('.cr-tiles')).toBeNull();
    expect(document.body.textContent).not.toContain('bobr op set');
    expect(screen.queryByRole('table', { name: 'Operations' })).toBeNull();
    // The page looked over all time before it said "yet".
    expect(pageStats(calls).map((c) => c.query.get('since'))).toEqual(['2026-11-18T12:00:00Z', EVER]);
  });

  // What the emptied demo answers: no operation at all.
  it('shows the same first-run state when the server lists no operation', async () => {
    renderWithApp({ routes: [stats([])], hash: '#/cache' });
    expect(await screen.findByText('No cached calls yet')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Operations' })).toBeTruthy();
    expect(document.querySelector('.cr-tiles')).toBeNull();
  });

  it('says a range with no cached call is narrowed, never the first-run state, and offers a wider one', async () => {
    const { user } = renderWithApp({ routes: [statsOnlyEver()], hash: '#/cache?range=24h&sort=-calls' });
    expect(await screen.findByText('No cached calls in this range')).toBeTruthy();
    expect(screen.getByText('No call used the response cache in the last 24 hours.')).toBeTruthy();
    expect(screen.queryByText('No cached calls yet')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open Operations' })).toBeNull();
    expect(document.querySelector('.cr-tiles')).toBeNull();
    const wider = screen.getByRole('link', { name: 'Show the last 30 days' });
    expect([wider.getAttribute('href'), wider.className]).toEqual(['#/cache?range=30d&sort=-calls', 'btn pri']);
    expect(document.querySelectorAll('.btn.pri')).toHaveLength(1);

    // 30 days hold nothing either: all time is the next to look in, and there the rows are.
    await user.click(wider);
    const all = await screen.findByRole('link', { name: 'Show all time' });
    expect(screen.getByText('No call used the response cache in the last 30 days.')).toBeTruthy();
    expect(all.getAttribute('href')).toBe('#/cache?range=all&sort=-calls');
    await user.click(all);
    await table();
    expect(names()).toEqual(['support.classify', 'support.reply']);
    expect(screen.getByRole('group', { name: 'Saved, $5.70' })).toBeTruthy();
  });

  it('says the same of custom dates with no cached call', async () => {
    renderWithApp({ routes: [statsOnlyEver()], hash: '#/cache?since=2026-11-20T00:00:00Z&until=2026-11-22T00:00:00Z' });
    expect(await screen.findByText('No cached calls in this range')).toBeTruthy();
    expect(screen.getByText('No call used the response cache in this range.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Show all time' }).getAttribute('href')).toBe('#/cache?range=all');
  });

  it('asks once for all time, and says "yet" there with no wider range to offer', async () => {
    const { calls } = renderWithApp({ routes: [stats([])], hash: '#/cache?range=all' });
    expect(await screen.findByText('No cached calls yet')).toBeTruthy();
    expect(screen.queryByRole('link', { name: /^Show/ })).toBeNull();
    expect(pageStats(calls).map((c) => c.query.get('since'))).toEqual([EVER]);
  });

  it('says the look over all time failed, with a retry, and neither that the cache was used nor that it never was', async () => {
    // The range holds nothing, and the look over all time, which would tell a narrowed list from a first run, fails.
    let down = true;
    const flaky: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/cache/stats',
      reply: (req) => {
        const ever = req.query.get('since') === EVER;
        if (ever && down) return { status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } };
        return { body: { since: req.query.get('since')!, until: req.query.get('until')!, operations: [] } satisfies CacheStats };
      },
    };
    const { calls, user } = renderWithApp({ routes: [flaky], hash: '#/cache?range=24h' });
    const alert = await screen.findByRole('alert');
    expect(alert.querySelector('.empty-t')?.textContent).toBe('Operations did not load');
    expect(alert.textContent).toContain('the ledger did not answer');
    expect(screen.queryByText('No cached calls in this range')).toBeNull();
    expect(screen.queryByText('No cached calls yet')).toBeNull();
    expect(screen.queryByRole('link', { name: /^Show/ })).toBeNull();
    expect(document.querySelector('.cr-tiles')).toBeNull();

    // Try again asks the look again, not the range, which answered. This cache was never used: the first run.
    down = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No cached calls yet')).toBeTruthy();
    expect(pageStats(calls).map((c) => c.query.get('since') === EVER)).toEqual([false, true, true]);
  });

  it('shows any other error with a retry', async () => {
    const broken: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/cache/stats',
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } }),
    };
    renderWithApp({ routes: [broken], hash: '#/cache' });
    expect(await screen.findByText('the ledger did not answer')).toBeTruthy();
    expect(screen.getByText('Operations did not load')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: /^Hit rate/ })).toBeNull();          // a failed request draws no tiles
  });
});

describe('cache: demo fixtures', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-25T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  const ask = async (method: string, path: string, query: Record<string, string>, body?: unknown, reason = 'demo') => {
    const route = fixtures.find((f) => f.method === method && f.path === path)!;
    const headers: Record<string, string> = reason ? { 'X-Bobr-Reason': reason } : {};
    const out = await route.reply({ method, path, query: new URLSearchParams(query), headers, body: body === undefined ? undefined : JSON.stringify(body) }, null);
    return out as { status?: number; body: never };
  };
  const statsOf = async (query: Record<string, string>) => (await ask('GET', '/admin/v1/cache/stats', query)).body as CacheStats;

  it('give the same numbers on every load, a window being the sum of its days', async () => {
    const w = crWindow('7d', new Date());
    const window = await statsOf(w);
    expect(await statsOf(w)).toEqual(window);
    expect(window.operations.map((o) => o.operation)).toContain('help.faq');
    for (const o of window.operations) {
      let calls = 0;
      let hits = 0;
      for (const d of crDays(w.since, w.until)) {
        const [day] = (await statsOf({ operation: o.operation, since: d.since, until: d.until })).operations;
        expect(day.operation).toBe(o.operation);
        calls += day.calls;
        hits += day.statuses.hit ?? 0;
      }
      expect([o.operation, calls, hits]).toEqual([o.operation, o.calls, o.statuses.hit ?? 0]);
      const named = Object.values(o.statuses).reduce((a, b) => a + b, 0);
      expect(named).toBe(o.calls);
      expect(Object.values(o.bypass_reasons).reduce((a, b) => a + b, 0)).toBe(o.statuses.bypass ?? 0);
    }
  });

  it('give the same numbers to every load in the same hour', async () => {
    vi.setSystemTime(new Date('2026-11-25T12:10:07Z'));
    const first = await statsOf(crWindow('7d', new Date()));
    vi.setSystemTime(new Date('2026-11-25T12:51:43Z'));
    const later = await statsOf(crWindow('7d', new Date()));
    expect(later.operations).toEqual(first.operations);
    vi.setSystemTime(new Date('2026-11-25T13:00:00Z'));
    const next = await statsOf(crWindow('7d', new Date()));
    expect(next.operations.find((o) => o.operation === 'support.reply')!.calls)
      .not.toBe(first.operations.find((o) => o.operation === 'support.reply')!.calls);
  });

  it('hold 90 days of calls, so all time is those days and not every day since 1970', async () => {
    const until = '2026-11-25T12:00:00Z';
    const ever = await statsOf({ since: '1970-01-01T00:00:00Z', until });
    const held = await statsOf({ since: '2026-08-27T00:00:00Z', until });   // 90 UTC days before Nov 25
    expect(ever.operations).toEqual(held.operations);
    const month = await statsOf(crWindow('30d', new Date()));
    expect(ever.operations[0].calls).toBeGreaterThan(month.operations[0].calls);
  });

  it('count a purge on a dry run, and empty the operation on a real one', async () => {
    const w = crWindow('24h', new Date());
    const before = (await statsOf({ ...w, operation: 'support.reply' })).operations[0].entries;
    expect(before).toBeGreaterThan(0);
    expect((await ask('POST', '/admin/v1/cache/purge', {}, { operation: 'support.reply', all: true })).status).toBe(400);

    // A purge with no note goes through.
    const dry = (await ask('POST', '/admin/v1/cache/purge', { dry_run: 'true' }, { operation: 'support.reply' }, '')).body as CachePurgeResult;
    expect(dry).toEqual({ deleted: before, change_id: 0 });
    expect((await statsOf({ ...w, operation: 'support.reply' })).operations[0].entries).toBe(before);

    const real = (await ask('POST', '/admin/v1/cache/purge', {}, { operation: 'support.reply' })).body as CachePurgeResult;
    expect(real.deleted).toBe(before);
    expect(real.change_id).toBeGreaterThan(0);
    expect((await statsOf({ ...w, operation: 'support.reply' })).operations[0].entries).toBe(0);
  });
});
