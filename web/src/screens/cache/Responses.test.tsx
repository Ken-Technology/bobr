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
    expect(within(rowOf('support.reply')).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/cache/support.reply?window=7d');
    // The reason is a line of its own under the count, with its code on hover.
    expect([cells(rowOf('support.reply'))[3], cells(rowOf('support.classify'))[3]]).toEqual(
      ['10the request has tools', '8the request samples above temperature 0']);
    expect(rowOf('support.reply').querySelector('.cr-why')!.getAttribute('title')).toBe('tools');
    expect(cells(rowOf('support.reply')).slice(6)).toEqual(['25%', '$4.50']);   // 10 of 10 + 30
    expect(screen.getByText('2 operations')).toBeTruthy();                      // the list body's count
  });

  it('switches between the two caches in the toolbar, with no second row of tabs', async () => {
    const { user } = renderWithApp({ routes: [stats()], hash: '#/cache?window=24h' });
    await table();
    const scope = within(bar()).getByRole('group', { name: 'Scope' });
    expect(within(scope).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual(
      [['Responses', 'true'], ['Prompt cache', 'false']]);
    expect(scope.classList.contains('pk-hide')).toBe(true);
    expect(document.querySelector('.tabs.subnav')).toBeNull();   // the header's tabs are the only row
    expect(document.querySelector('.btn.pri')).toBeNull();       // no filled button on this page
    await user.click(within(scope).getByRole('button', { name: 'Responses' }));
    expect(window.location.hash).toBe('#/cache?window=24h');     // the one that is on does nothing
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
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 24 hours' }));
    expect(window.location.hash).toBe('#/cache?window=24h');
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-11-24T12:00:00Z'));
    expect(pageStats(calls).at(-1)!.query.get('until')).toBe('2026-11-25T12:00:00Z');
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();

    cleanup();
    const again = renderWithApp({ routes: [stats()], hash: '#/cache?window=30d' });
    await table();
    expect(pageStats(again.calls)[0].query.get('since')).toBe('2026-10-26T12:00:00Z');
    expect(within(bar()).getByRole('button', { name: 'Time range: Last 30 days' })).toBeTruthy();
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
    expect([path(), param('reason'), param('window')]).toEqual(['#/cache/support.reply', 'sensitive', '7d']);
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

  it('sorts by a header', async () => {
    const { user } = renderWithApp({ routes: [stats()], hash: '#/cache' });
    const t = await table();
    // A total's first press puts the highest first; a name's, A first.
    await user.click(within(t).getByRole('button', { name: 'Calls' }));
    expect(within(t).getByRole('columnheader', { name: 'Calls' }).getAttribute('aria-sort')).toBe('descending');
    expect(within(t).getByRole('columnheader', { name: 'Saved' }).getAttribute('aria-sort')).toBeNull();
    expect(names()).toEqual(['support.classify', 'support.reply']);   // 100, 50
    await user.click(within(t).getByRole('button', { name: 'Calls' }));
    expect(names()).toEqual(['support.reply', 'support.classify']);
    await user.click(within(t).getByRole('button', { name: 'Operation' }));
    expect(within(t).getByRole('columnheader', { name: 'Operation' }).getAttribute('aria-sort')).toBe('ascending');
    expect(names()).toEqual(['support.classify', 'support.reply']);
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
    expect(window.location.hash).toBe('#/cache/support.reply?window=7d');
    const panel = await peekOf('support.reply');
    expect(rowOf('support.reply').getAttribute('aria-current')).toBe('true');
    expect(within(panel).getByText('1 of 2')).toBeTruthy();
    expect(within(panel).getByRole('link', { name: 'Open operation' }).getAttribute('href')).toBe('#/operations/support.reply');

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
    // The legend holds the range's totals, which a phone's row leaves out.
    expect(within(panel).getByRole('list', { name: 'Legend' }).textContent).toContain('Bypasses, 10');

    const reasons = within(within(panel).getByRole('list', { name: 'Bypass reasons' })).getAllByRole('listitem');
    expect(reasons.map((li) => li.textContent)).toEqual(['the request has tools7', 'the call is sensitive3']);
    expect(within(panel).queryByText('tools')).toBeNull(); // the code itself is on hover only
    expect(within(panel).getByText('the request has tools').getAttribute('title')).toBe('tools');

    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/cache?window=7d');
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
    expect(window.location.hash).toBe('#/cache/support.classify?window=7d');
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
    expect([path(), param('q'), param('window')]).toEqual(['#/cache', 'reply', '7d']);
  });

  it('keeps the range in reach in the peek, and copies its link', async () => {
    const { calls, user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    // The toolbar's chip is hidden beside a peek; the peek has its own, at the head of the chart it rules. The
    // bar keeps its room for the name and the link to the operation's page.
    expect(within(panel.querySelector<HTMLElement>('.ph')!).queryByRole('button', { name: /^Time range/ })).toBeNull();
    await user.click(within(within(panel).getByRole('region', { name: 'Daily status mix' })).getByRole('button', { name: 'Time range: Last 7 days' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Last 30 days' }));
    expect(window.location.hash).toBe('#/cache/support.reply?window=30d');
    expect(await within(await peekOf('support.reply')).findByRole('button', { name: 'Time range: Last 30 days' })).toBeTruthy();
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-10-26T12:00:00Z'));

    await user.click(within(panel).getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    expect(await screen.findByText('Copied the link to this operation.')).toBeTruthy();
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
    expect(within(panel).queryByRole('list', { name: 'Bypass reasons' })).toBeNull();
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
    expect(await within(await peekOf('support.reply')).findByText(WARNING)).toBeTruthy();
    const asked = calls.find((c) => c.path === '/admin/v1/resolve')!;
    expect(asked.query.get('operation')).toBe('support.reply');
    expect(asked.query.get('fallback')).toBe('true');

    for (const scope of ['tenant', 'fail'] as const) {
      cleanup();
      renderWithApp({ routes: [stats(), resolve(scope)], hash: '#/cache/support.reply?window=7d' });
      await within(await peekOf('support.reply')).findByRole('list', { name: 'Bypass reasons' });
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
    await user.click(purgeButton);
    // The page says so in a toast, not inside the peek. The second button is not the filled one.
    expect(purgeButton.classList.contains('pri')).toBe(false);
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
    expect(window.location.hash).toBe('#/cache/support.reply?window=7d');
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
    expect(within(panel).getByText('the reason is too long').getAttribute('role')).toBe('alert');
    expect(document.querySelector('.toast')).toBeNull();          // a failure stays in the form
    expect(within(panel).queryByRole('button', { name: /^Purge/ })).toBeNull();
  });

  it('hides Purge from a reader', async () => {
    renderWithApp({ routes: [signedInAs('read'), stats(), resolve('tenant')], hash: '#/cache/support.reply?window=7d' });
    const panel = await peekOf('support.reply');
    await within(panel).findByRole('list', { name: 'Bypass reasons' });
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
    expect(await screen.findByText("The response cache's stats are not on this server yet.")).toBeTruthy();
    expect(document.querySelector('.cr-state .empty-i svg')).toBeTruthy();
    expect(screen.queryByRole('group', { name: /^Hit rate/ })).toBeNull();          // no tiles, no action
    expect(document.querySelector('.cr-state .empty-a')).toBeNull();
    expect(screen.queryByText('GET /admin/v1/cache/stats is not built yet')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('shows an empty state with one action when no call used the cache', async () => {
    // Every call of support.off was off and nothing is stored: it is not a use of the cache.
    renderWithApp({ routes: [stats([op('support.idle'), op('support.off', { calls: 10, statuses: { off: 10 } })])], hash: '#/cache' });
    expect(await screen.findByText('No cached calls in this range')).toBeTruthy();
    expect(screen.getByText('Open an operation, press Edit on its Settings card, and turn on Response cache under Cache.')).toBeTruthy();
    expect(document.querySelector('.empty .empty-i svg')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Operations' }).getAttribute('href')).toBe('#/operations');
    expect(screen.getByRole('group', { name: `Hit rate, ${NONE}` }).classList.contains('blank')).toBe(true);
    expect(document.body.textContent).not.toContain('bobr op set');
    expect(screen.queryByRole('table', { name: 'Operations' })).toBeNull();
  });

  // What the emptied demo answers: no operation at all.
  it('shows the same empty state when the server lists no operation', async () => {
    renderWithApp({ routes: [stats([])], hash: '#/cache' });
    expect(await screen.findByText('No cached calls in this range')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Operations' })).toBeTruthy();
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
