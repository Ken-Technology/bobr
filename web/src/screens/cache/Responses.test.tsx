// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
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
const rowOf = (operation: string) => screen.getByRole('button', { name: new RegExp(`^${operation.replace('.', '\\.')}:`) });
const drawer = (operation: string) => screen.findByRole('complementary', { name: operation });

describe('cache: responses', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-25T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows the figures and the table sorted by saved USD', async () => {
    renderWithApp({ routes: [stats()], hash: '#/cache' });
    const table = await screen.findByRole('list', { name: 'Operations' });

    const figure = (label: string) => screen.getByText(label, { selector: '.cr-fig .lb' }).nextElementSibling!.textContent;
    expect(figure('Hit rate')).toBe('53%');          // 70 hits of 70 + 60 misses + 2 refreshes
    expect(figure('Saved')).toBe('$5.70');
    expect(figure('Time saved')).toBe('2.0 h');      // 7,200,000 ms
    expect(figure('Entries')).toBe('65');
    expect(figure('Size')).toBe('1.5 MB');

    const rows = within(table).getAllByRole('button');
    expect(rows.map((r) => r.querySelector('.cr-op')!.textContent)).toEqual(['support.reply', 'support.classify']);
    // The reason is a line of its own under the count, so its words wrap in the column instead of running into the next.
    expect(rows.map((r) => [r.querySelector('[data-k="Bypasses"]')!.textContent, r.querySelector('.cr-why')!.textContent])).toEqual([
      ['10the request has tools', 'the request has tools'],
      ['8the request samples above temperature 0', 'the request samples above temperature 0'],
    ]);
    expect(rows[0].textContent).toContain('$4.50');
    expect(rows[0].textContent).toContain('25%');    // 10 of 10 + 30

    expect(screen.getAllByRole('link', { name: 'Prompt cache' })[0].getAttribute('href')).toBe('#/prompt-cache');
    expect(screen.getAllByRole('link', { name: 'Responses' })[0].getAttribute('aria-current')).toBe('page');
  });

  // search.rerank embeds: a call whose inputs the cache answered only in part is partial, and has its column.
  it('gives partial calls a column with their share, so a row adds up to its calls', async () => {
    const rerank = op('search.rerank', {
      calls: 200, statuses: { hit: 54, miss: 128, bypass: 8, refresh: 0, partial: 10 }, bypass_reasons: { sampling: 8 }, saved_usd: 0.5,
    });
    renderWithApp({ routes: [stats([rerank, REPLY])], hash: '#/cache' });
    const table = await screen.findByRole('list', { name: 'Operations' });
    expect(document.querySelector('.cr-th')!.textContent).toBe('OperationCallsHitsMissesBypassesRefreshesPartialHit rateSaved');

    const [reply, row] = within(table).getAllByRole('button');   // by saved USD
    const cell = (r: HTMLElement, k: string) => r.querySelector(`[data-k="${k}"]`)!.textContent!;
    expect(cell(row, 'Partial')).toBe('10 · 5.0%');
    const parts = ['Hits', 'Misses', 'Bypasses', 'Refreshes', 'Partial'].map((k) => parseInt(cell(row, k).replace(/,/g, ''), 10));
    expect(parts.reduce((a, b) => a + b, 0)).toBe(200);
    expect(row.getAttribute('aria-label')).toContain('0 refreshes, 10 partial (5.0%), hit rate');
    expect(cell(reply, 'Partial')).toBe('0');                     // none: no share
  });

  it('asks for the window the segmented control names', async () => {
    const { calls, user } = renderWithApp({ routes: [stats()], hash: '#/cache' });
    await screen.findByRole('list', { name: 'Operations' });
    expect(pageStats(calls)[0].query.get('since')).toBe('2026-11-18T12:00:00Z');
    expect(pageStats(calls)[0].query.get('until')).toBe('2026-11-25T12:00:00Z');
    expect(screen.getByRole('button', { name: '7 d' }).getAttribute('aria-pressed')).toBe('true');

    await user.click(screen.getByRole('button', { name: '24 h' }));
    expect(window.location.hash).toBe('#/cache?window=24h');
    await waitFor(() => expect(pageStats(calls).at(-1)!.query.get('since')).toBe('2026-11-24T12:00:00Z'));
    expect(pageStats(calls).at(-1)!.query.get('until')).toBe('2026-11-25T12:00:00Z');
    expect(screen.getByRole('button', { name: '24 h' }).getAttribute('aria-pressed')).toBe('true');
    // The Responses tab, in the row under the header, keeps the window.
    expect(screen.getAllByRole('link', { name: 'Responses' }).map((a) => a.getAttribute('href'))).toEqual(['#/cache?window=24h']);

    cleanup();
    const again = renderWithApp({ routes: [stats()], hash: '#/cache?window=30d' });
    await screen.findByRole('list', { name: 'Operations' });
    expect(pageStats(again.calls)[0].query.get('since')).toBe('2026-10-26T12:00:00Z');
    expect(screen.getByRole('button', { name: '30 d' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('opens the drawer with the daily mix and the bypass reasons', async () => {
    const { calls, user } = renderWithApp({ routes: [stats(), resolve('tenant')], hash: '#/cache' });
    await screen.findByRole('list', { name: 'Operations' });

    await user.click(rowOf('support.reply'));
    expect(window.location.hash).toBe('#/cache/support.reply?window=7d');
    const panel = await drawer('support.reply');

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
    expect(await within(panel).findByRole('img', { name: 'Nov 25: 2 hits, 2 misses, 1 bypass, 0 refreshes, 0 partial, 0 other' })).toBeTruthy();
    expect(within(panel).getAllByRole('img', { name: /^Nov \d+:/ })).toHaveLength(8);

    const reasons = within(within(panel).getByRole('list', { name: 'Bypass reasons' })).getAllByRole('listitem');
    expect(reasons.map((li) => li.textContent)).toEqual(['the request has tools7', 'the call is sensitive3']);
    expect(within(panel).queryByText('tools')).toBeNull(); // the code itself is on hover only
    expect(within(panel).getByText('the request has tools').getAttribute('title')).toBe('tools');

    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/cache?window=7d');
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
    const panel = await drawer('support.reply');
    expect(await screen.findByText('the ledger did not answer')).toBeTruthy();
    await within(panel).findByRole('img', { name: 'Nov 25: 2 hits, 2 misses, 1 bypass, 0 refreshes, 0 partial, 0 other' });
    expect(within(panel).queryByText('No call bypassed the cache in this window.')).toBeNull();
    expect(within(panel).queryByRole('list', { name: 'Bypass reasons' })).toBeNull();
  });

  it("counts an operation's calls in its drawer when every one was off", async () => {
    renderWithApp({ routes: [stats([REPLY, op('support.off', { calls: 10, statuses: { off: 10 } })]), resolve('tenant')], hash: '#/cache/support.off?window=7d' });
    const panel = await drawer('support.off');
    expect(await within(panel).findByText('10 calls · - hit rate · $0.00 saved')).toBeTruthy();
    expect(within(screen.getByRole('list', { name: 'Operations' })).getAllByRole('button')).toHaveLength(1);
  });

  it("warns when the operation's answers are shared by every tenant", async () => {
    const { calls } = renderWithApp({ routes: [stats(), resolve('project')], hash: '#/cache/support.reply?window=7d' });
    expect(await within(await drawer('support.reply')).findByText(WARNING)).toBeTruthy();
    const asked = calls.find((c) => c.path === '/admin/v1/resolve')!;
    expect(asked.query.get('operation')).toBe('support.reply');
    expect(asked.query.get('fallback')).toBe('true');

    for (const scope of ['tenant', 'fail'] as const) {
      cleanup();
      renderWithApp({ routes: [stats(), resolve(scope)], hash: '#/cache/support.reply?window=7d' });
      await within(await drawer('support.reply')).findByRole('list', { name: 'Bypass reasons' });
      await expect(screen.findByText(WARNING, {}, { timeout: 150 })).rejects.toThrow();
      expect(screen.queryByText('the registry did not answer')).toBeNull();
    }
  });

  it('purges with the note left empty, sent as no header', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: [signedInAs('change'), stats(), resolve('tenant'), purge(writes)], hash: '#/cache/support.reply?window=7d' });
    const panel = await drawer('support.reply');
    await user.click(await within(panel).findByRole('button', { name: 'Check' }));
    const purgeButton = await within(panel).findByRole('button', { name: 'Purge 3 entries' });
    expect(purgeButton.hasAttribute('disabled')).toBe(false);
    await user.click(purgeButton);
    expect(await within(panel).findByText(/Deleted 3 entries/)).toBeTruthy();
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
    const panel = await drawer('support.reply');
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
    expect(await within(panel).findByText(/Deleted 3 entries/)).toBeTruthy();
    expect(within(panel).getByText(/change 77/)).toBeTruthy();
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
    const panel = await drawer('support.reply');
    await user.type(await within(panel).findByLabelText('Note (optional)'), 'clean up');
    await user.click(within(panel).getByRole('button', { name: 'Check' }));
    expect(await within(panel).findByText('the reason is too long')).toBeTruthy();
    expect(within(panel).queryByRole('button', { name: /^Purge/ })).toBeNull();
  });

  it('hides Purge from a reader', async () => {
    renderWithApp({ routes: [signedInAs('read'), stats(), resolve('tenant')], hash: '#/cache/support.reply?window=7d' });
    const panel = await drawer('support.reply');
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
    expect(screen.queryByText('GET /admin/v1/cache/stats is not built yet')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('shows an empty state when no call used the cache', async () => {
    // Every call of support.off was off and nothing is stored: it is not a use of the cache.
    renderWithApp({ routes: [stats([op('support.idle'), op('support.off', { calls: 10, statuses: { off: 10 } })])], hash: '#/cache' });
    expect(await screen.findByText('No call used the response cache in this window.')).toBeTruthy();
    const how = screen.getByText(/press Edit on its Settings card/);
    expect(how.textContent).toBe('Open an operation under Operations, press Edit on its Settings card, and turn on Response cache under Cache.');
    expect(within(how).getByRole('link', { name: 'Operations' }).getAttribute('href')).toBe('#/operations');
    expect(document.body.textContent).not.toContain('bobr op set');
    expect(screen.queryByRole('list', { name: 'Operations' })).toBeNull();
  });

  it('shows any other error with a retry', async () => {
    const broken: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/cache/stats',
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } }),
    };
    renderWithApp({ routes: [broken], hash: '#/cache' });
    expect(await screen.findByText('the ledger did not answer')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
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
