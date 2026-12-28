// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { inboxItems, inboxRoutes } from '../inbox/fixtures';
import { sentenceText } from '../inbox/Sentence';
import type { InboxItem, InboxList } from '../inbox/types';
import { navigate } from '../../shell/route';
import { AGAIN_MS, SUMMARY_MS } from './Home';
import { QUICKSTART } from './links';
import { byUrgency } from './NeedsYou';

const get = (path: string, body: unknown): FixtureRoute => ({ method: 'GET', path, reply: () => ({ body }) });
const NO_INBOX = get('/admin/v1/inbox', { items: [], counts: { open: 0, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [], truncated: false });
const signedInAs = (role: 'read' | 'admin'): FixtureRoute =>
  get('/admin/v1/me', { project: 'demo', name: 'bo@example.com', kind: 'user', role });

// project answers the row's six reads, nothing by default or what a test puts in, and then the summary's three
// routes with nothing.
const project = (has: { vendors?: unknown[]; models?: unknown[]; calls?: unknown[]; keys?: unknown[]; budgets?: unknown[]; runs?: unknown[] } = {}): FixtureRoute[] => [
  get('/admin/v1/objects/vendor', has.vendors ?? []),
  get('/admin/v1/objects/model', has.models ?? []),
  get('/admin/v1/calls', { calls: has.calls ?? [], next_cursor: '' }),
  get('/admin/v1/keys', has.keys ?? []),
  get('/admin/v1/budgets', { budgets: has.budgets ?? [] }),
  get('/admin/v1/eval/runs', { runs: has.runs ?? [] }),
  { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: { columns: [], rows: [], totals: { keys: [], values: [] } } }) },
  get('/admin/v1/spend', { rows: [], total: {} }),
  get('/admin/v1/traces', { traces: [] }),
];
const VENDOR = { kind: 'vendor', name: 'fake-a', version: 1, spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', key_ref: 'fake-a-key' } };
const MODEL = { kind: 'model', name: 'large-1', version: 1, spec: { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'large-1' }] }] } };
const CALL = { call_id: 'c1', status: 'ok', vendor: 'fake-a', started_at: new Date().toISOString() };
// A whole budget row, as the API sends it: the Budgets table draws it.
const QUOTA = { name: 'quota.caller.support-bot', spec: { limit: 5, hard: true, match: { caller: ['support-bot'] } }, state: 'ok', spent: 1, limit: 5, used: 0.2, bucket_counts: {} };
const EVERYTHING = {
  vendors: [VENDOR],
  models: [MODEL],
  calls: [CALL],
  keys: [{ id: 'k1', project: 'demo', name: 'support-bot', role: 'change', client: 'claude-code', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', last_used_at: new Date().toISOString() }],
  budgets: [QUOTA],
  runs: [{ id: 'r1', created_at: new Date().toISOString() }],
};
const ROW = ['/admin/v1/objects/vendor', '/admin/v1/objects/model', '/admin/v1/calls', '/admin/v1/keys', '/admin/v1/budgets', '/admin/v1/eval/runs'];
const KEY = 'bobr-home-start:demo';
// The checklist: one region named by its title, one list, one .stepc per step.
const started = () => screen.queryByRole('region', { name: 'Get started' });
const cards = () => [...started()!.querySelectorAll<HTMLElement>('.cl-steps > li > .stepc')];
const names = () => cards().map((c) => c.querySelector('b')!.textContent);

describe('Home', () => {
  it('opens for an empty address, under the project in the breadcrumb line, with no header button', async () => {
    await renderSettled({ hash: '#', routes: [NO_INBOX, ...project()] });
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Home' }).getAttribute('aria-current')).toBe('page');
    const line = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(line).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['demo', '#/home']]);
    expect(line.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('Home');
    // No actions holder is drawn when the page passes none, and nothing on the page is a filled button.
    expect(document.querySelector('header.hdr .acts')).toBeNull();
    expect(document.querySelector('main .btn.pri')).toBeNull();
  });

  it('shows six cards on a new project, none done, the first one filled', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project()] });
    expect(started()!.className).toBe('cl');
    expect(within(started()!).getAllByRole('list')).toHaveLength(1);
    expect(within(started()!).getByText('0 of 6 done')).toBeTruthy();
    expect(names()).toEqual(['Add a vendor key', 'Add a model', 'Send your first call', 'Connect an agent', 'Set a budget', 'Run your first eval']);
    expect(cards().map((c) => c.className)).toEqual(['stepc next', 'stepc', 'stepc', 'stepc', 'stepc', 'stepc']);
    expect(cards().map((c) => c.getAttribute('href'))).toEqual(['#/vendors', '#/models', '#/quickstart', '#/agents?connect=', '#/budgets', '#/evals']);
    expect(within(started()!).queryByRole('img', { name: 'Done' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull();
  });

  it('names one next step on a project with nothing to list, the one the row fills: the block under the row has no button', async () => {
    const seen: (string | null)[][] = [];
    for (const has of [{}, { vendors: [VENDOR] }, { vendors: [VENDOR], models: [MODEL] }]) {
      await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project(has)] });
      const block = screen.getByText('Nothing to list yet').closest('.empty')!;
      expect([...block.querySelectorAll('a,button')].map((a) => [a.textContent, a.className])).toEqual([['Read the quickstart', 'qlink']]);
      expect(document.querySelector('main .btn.pri')).toBeNull();
      const filled = started()!.querySelectorAll<HTMLAnchorElement>('a.stepc.next');
      expect(filled).toHaveLength(1);
      // The page leads to the step's address once: from the step.
      expect(document.querySelectorAll(`main a[href="${filled[0].getAttribute('href')}"]`)).toHaveLength(1);
      seen.push([filled[0].querySelector('b')!.textContent, filled[0].getAttribute('href')]);
      cleanup();
    }
    expect(seen).toEqual([['Add a vendor key', '#/vendors'], ['Add a model', '#/models'], ['Send your first call', '#/quickstart']]);
  });

  it('checks a step the project has, with its fact, and fills the next one', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR] })] });
    expect(cards().map((c) => c.className).slice(0, 3)).toEqual(['stepc done', 'stepc next', 'stepc']);
    expect(within(cards()[0]).getByRole('img', { name: 'Done' })).toBeTruthy();
    expect(cards()[0].textContent).toContain('1 vendor');
    expect(within(started()!).getByText('1 of 6 done')).toBeTruthy();
    expect(names()[1]).toBe('Add a model');
    // No call yet: still the grid.
    expect(started()!.className).toBe('cl');
  });

  it('folds to one row once the project has a call, with the next step still a link', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR], models: [MODEL], calls: [CALL] })] });
    expect(started()!.className).toBe('cl fold');
    expect(within(started()!).getByText('3 of 6 done')).toBeTruthy();
    expect(cards().map((c) => c.className)).toEqual(['stepc done', 'stepc done', 'stepc done', 'stepc next', 'stepc', 'stepc']);
    expect(cards()[2].getAttribute('href')).toBe('#/calls');
    expect(cards()[3].getAttribute('href')).toBe('#/agents?connect=');
  });

  it("does not check Connect an agent for the project's own admin key, which signing in marks as used", async () => {
    const own = { id: 'k0', project: 'demo', name: 'admin', role: 'admin', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', last_used_at: new Date().toISOString() };
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ keys: [own] })] });
    expect(within(started()!).getByText('0 of 6 done')).toBeTruthy();
    expect([cards()[3].className, cards()[3].getAttribute('href')]).toEqual(['stepc', '#/agents?connect=']);
    expect(cards()[3].textContent).not.toContain('1 agent');
  });

  it('leaves Send your first call open while no call went through, and reads the last one that did when the newest failed', async () => {
    const refused = { call_id: 'c2', status: 'refused', started_at: new Date().toISOString() };
    const ledger = (passed: unknown[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/calls',
      reply: (req) => ({ body: { calls: req.query.get('status') === 'ok' ? passed : [refused], next_cursor: '' } }) });
    const asks = (calls: { path: string; query: URLSearchParams }[]) => calls.filter((c) => c.path === '/admin/v1/calls').map((c) => [c.query.get('status'), c.query.get('limit')]);
    const keyless = { ...VENDOR, spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' } };

    const none = await renderSettled({ hash: '#/home', routes: [NO_INBOX, ledger([]), ...project({ vendors: [keyless], models: [MODEL] })] });
    await waitFor(() => expect(cards().map((c) => c.className).slice(0, 3)).toEqual(['stepc next', 'stepc done', 'stepc']));
    expect(cards()[2].getAttribute('href')).toBe('#/quickstart');
    expect(started()!.className).toBe('cl');
    expect(asks(none.calls)).toEqual([[null, '1'], ['ok', '1']]);
    // The ledger holds a call, so the day's tiles do not say the project never had one.
    expect(within(screen.getByRole('region', { name: 'Last 24 hours' })).getAllByText('No calls')).toHaveLength(4);
    cleanup();

    // One went through before it: the step is done, and so is the vendor that took it with no key.
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ledger([CALL]), ...project({ vendors: [keyless], models: [MODEL] })] });
    await waitFor(() => expect(cards().map((c) => c.className).slice(0, 4)).toEqual(['stepc done', 'stepc done', 'stepc done', 'stepc next']));
    expect(started()!.className).toBe('cl fold');
  });

  it("lists no agent for the project's own admin key: the table offers Connect an agent, as the step does", async () => {
    const own = { id: 'k0', project: 'demo', name: 'admin', role: 'admin', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', last_used_at: new Date().toISOString() };
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ keys: [own], budgets: [QUOTA] })] });
    const agents = screen.getByRole('region', { name: 'Agents' });
    expect(within(agents).queryByRole('table')).toBeNull();
    expect(within(agents).getByText('No agents yet')).toBeTruthy();
    expect(within(agents).getByRole('link', { name: 'Connect an agent' }).getAttribute('href')).toBe('#/agents?connect=');
  });

  describe('the way to the sheet that sends a call', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });
    const send = () => within(screen.getByRole('region', { name: 'Last 24 hours' })).queryByRole('link', { name: /^Send / });
    // slot is the links at the right of the day's heading, in their order.
    const slot = () => screen.getByRole('region', { name: 'Last 24 hours' }).querySelectorAll<HTMLAnchorElement>('.blk-h a');
    // said is what the four tiles say under their dash, and the heading's own muted line.
    const said = () => {
      const block = screen.getByRole('region', { name: 'Last 24 hours' });
      return [[...block.querySelectorAll('.tile .tile-d')].map((d) => d.textContent), block.querySelector('.blk-h .blk-sub')?.textContent];
    };
    const four = (words: string) => [[words, words, words, words], undefined];
    const CALLS = { columns: [{ name: 'calls', kind: 'measure' }], rows: [], totals: { keys: [], values: [3] } };
    const answering = (body: unknown): FixtureRoute => ({ method: 'POST', path: '/admin/v1/query', reply: () => ({ body }) });
    const hiddenRow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => {
        localStorage.setItem(KEY, 'true');
        return { body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } };
      },
    };

    it('is the card itself before the first call: no second link to the same sheet', async () => {
      await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR] })] });
      expect(cards()[2].getAttribute('href')).toBe('#/quickstart');
      expect(send()).toBeNull();
    });

    it('is a quiet "Send another call" in the day\'s heading once the card leads to the calls, before "All calls"', async () => {
      await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR], models: [MODEL], calls: [CALL] })] });
      expect(cards()[2].getAttribute('href')).toBe('#/calls');
      expect([send()!.className, send()!.parentElement!.className]).toEqual(['qlink', 'blk-end']);
      // The last link is the one every block has there, to its whole list: the calls.
      expect([...slot()].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Send another call', '#/quickstart'], ['All calls', '#/calls']]);
      // Nothing stands under the tiles.
      expect(screen.getByRole('region', { name: 'Last 24 hours' }).lastElementChild!.className).toBe('tiles');
      // Still no filled button of Home's own: the one fill is the next step.
      expect(document.querySelector('main .btn.pri')).toBeNull();
    });

    it('has no "All calls" in a project the row knows has no call: there is none to list', async () => {
      await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR] })] });
      expect([...slot()]).toEqual([]);
    });

    it('is "Send your first call" after a first call that did not go through, the name the step and the sheet have', async () => {
      const refused = { call_id: 'c2', status: 'refused', started_at: new Date().toISOString() };
      // The row is hidden, so only the newest call that went through is asked for: there is none.
      const ledger: FixtureRoute = { method: 'GET', path: '/admin/v1/calls',
        reply: (req) => ({ body: { calls: req.query.get('status') === 'ok' ? [] : [refused], next_cursor: '' } }) };
      // The day has calls, every one refused: that a call was sent does not make the next one "another".
      const { user } = await renderSettled({ hash: '#/home', routes: [hiddenRow, NO_INBOX, ledger, answering(CALLS), ...project({ budgets: [QUOTA] })] });
      expect(send()!.textContent).toBe('Send your first call');
      await user.click(send()!);
      const sheet = await screen.findByRole('dialog', { name: 'Send your first call' });
      expect(within(sheet).getByRole('heading', { level: 2 }).textContent).toBe('Send your first call');
    });

    it("leaves the heading's muted line out on a phone, where it does not fit beside the heading's link", async () => {
      const day = { columns: [{ name: 'cost_usd', kind: 'measure' }, { name: 'calls', kind: 'measure' }], rows: [], totals: { keys: [], values: [1.5, 3] } };
      const routes = [NO_INBOX, answering(day), ...project({ calls: [CALL] })];
      await renderSettled({ hash: '#/home', routes });
      const block = () => screen.getByRole('region', { name: 'Last 24 hours' });
      expect(within(block()).getByText('against the 24 hours before')).toBeTruthy();
      cleanup();
      vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
      await renderSettled({ hash: '#/home', routes });
      expect([...slot()].map((a) => a.textContent)).toEqual(['Send another call', 'All calls']);
      expect(within(block()).queryByText('against the 24 hours before')).toBeNull();
    });

    it('stays once the row is hidden, named by whether a call ever went through, not by the day', async () => {
      const day = { columns: [{ name: 'calls', kind: 'measure' }], rows: [], totals: { keys: [], values: [0] } };
      await renderSettled({ hash: '#/home', routes: [hiddenRow, NO_INBOX, answering(day), ...project({ budgets: [QUOTA] })] });
      expect(started()).toBeNull();
      expect([send()!.textContent, send()!.getAttribute('href')]).toEqual(['Send your first call', '#/quickstart']);
      // With the row hidden the ledger is not read, so the tiles say only what the day's query says: no calls.
      expect(said()).toEqual(four('No calls'));
      cleanup();
      vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
      await renderSettled({ hash: '#/home', routes: [hiddenRow, NO_INBOX, answering(day), ...project({ budgets: [QUOTA] })] });
      expect([send()!.textContent, said()]).toEqual(['Send your first call', four('No calls')]);
      vi.unstubAllGlobals();
      cleanup();
      // A call went through, on a day before this one: the day has none, and the next call is another.
      await renderSettled({ hash: '#/home', routes: [hiddenRow, NO_INBOX, answering(day), ...project({ budgets: [QUOTA], calls: [CALL] })] });
      expect([send()!.textContent, said()]).toEqual(['Send another call', four('No calls')]);
    });

    it('is left out where the row is hidden and nothing is listed: the block below holds the page\'s one way to the sheet, filled', async () => {
      const day = { columns: [{ name: 'calls', kind: 'measure' }], rows: [], totals: { keys: [], values: [0] } };
      await renderSettled({ hash: '#/home', routes: [hiddenRow, NO_INBOX, answering(day), ...project()] });
      expect(send()).toBeNull();
      const ways = [...document.querySelectorAll<HTMLAnchorElement>(`main a[href="${QUICKSTART}"]`)];
      expect(ways.map((a) => [a.textContent, a.className])).toEqual([['Send your first call', 'btn pri sm']]);
      expect(said()).toEqual(four('No calls'));
    });
  });

  describe('reading again', () => {
    afterEach(() => {
      vi.restoreAllMocks();
      vi.useRealTimers();
    });
    const TRACE = { trace_id: 't1', name: 'support.reply', status: 'ok', started_at: new Date().toISOString(), duration_ms: 1200, cost_usd: 0.002, failed_steps: [] };
    const traces = () => screen.getByRole('region', { name: 'Recent traces' });
    const asked = (calls: { path: string }[], path: string) => calls.filter((c) => c.path === path).length;
    // The page opens at OPENED on the clock its returns are timed by; comeBack is the window taking the focus ms
    // later, by default later than the least time between two reads.
    const OPENED = Date.parse('2026-03-10T12:00:00Z');
    const open = (routes: FixtureRoute[]) => {
      vi.spyOn(Date, 'now').mockReturnValue(OPENED);
      return renderSettled({ hash: '#/home', routes });
    };
    const comeBack = async (ms = AGAIN_MS) => {
      vi.spyOn(Date, 'now').mockReturnValue(OPENED + ms);
      await act(async () => {
        window.dispatchEvent(new Event('focus'));
      });
    };

    it('reads the page again when the person comes back to it, and lists the trace that came in meanwhile', async () => {
      let list: unknown[] = [];
      const routes = [NO_INBOX, get('/admin/v1/keys', []), { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: list } }) } as FixtureRoute,
        ...project({ vendors: [VENDOR], budgets: [QUOTA] })];
      const { calls } = await open(routes);
      expect(within(traces()).getByText('No traces yet')).toBeTruthy();
      list = [TRACE];
      // At once after the page opened is too soon: its reads are that new.
      await comeBack(AGAIN_MS - 1);
      expect(asked(calls, '/admin/v1/traces')).toBe(1);
      await comeBack();
      expect(within(screen.getByRole('table', { name: 'Recent traces' })).getByRole('link', { name: 'support.reply' })).toBeTruthy();
      expect([...ROW, '/admin/v1/spend', '/admin/v1/traces'].map((p) => asked(calls, p))).toEqual([2, 2, 2, 2, 2, 2, 2, 2]);
      expect(asked(calls, '/admin/v1/query')).toBe(4);
      // The tab showing again and the window taking the focus are one return.
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(asked(calls, '/admin/v1/traces')).toBe(2);
    });

    it('keeps the row and the tables on the screen while the new answers are on their way', async () => {
      let hold: Promise<void> | undefined;
      let release = () => undefined as void;
      const held = (path: string, body: unknown): FixtureRoute => ({ method: 'GET', path, reply: async () => {
        await hold;
        return { body };
      } });
      const routes = [NO_INBOX, held('/admin/v1/objects/vendor', [VENDOR]), held('/admin/v1/budgets', { budgets: [QUOTA] }), held('/admin/v1/traces', { traces: [TRACE] }), ...project()];
      const { calls } = await open(routes);
      expect(within(started()!).getByText('2 of 6 done')).toBeTruthy();
      hold = new Promise<void>((done) => {
        release = done;
      });
      await comeBack();
      expect(asked(calls, '/admin/v1/objects/vendor')).toBe(2);
      // Asked and not answered yet: nothing left the page.
      expect(within(started()!).getByText('2 of 6 done')).toBeTruthy();
      expect(screen.getByRole('table', { name: 'Recent traces' })).toBeTruthy();
      expect(screen.getByRole('table', { name: 'Budgets nearest their limit' })).toBeTruthy();
      await act(async () => {
        release();
      });
      expect(within(started()!).getByText('2 of 6 done')).toBeTruthy();
    });

    it("reads the traces once more a moment after the page opens: a new trace's summary is written within seconds", async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
      let list: unknown[] = [];
      const routes = [NO_INBOX, { method: 'GET', path: '/admin/v1/traces', reply: () => ({ body: { traces: list } }) } as FixtureRoute, ...project({ budgets: [QUOTA] })];
      const { calls } = await open(routes);
      expect(within(traces()).getByText('No traces yet')).toBeTruthy();
      list = [TRACE];
      await act(async () => {
        await vi.advanceTimersByTimeAsync(SUMMARY_MS - 1);
      });
      expect(asked(calls, '/admin/v1/traces')).toBe(1);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1);
      });
      expect(asked(calls, '/admin/v1/traces')).toBe(2);
      expect(within(screen.getByRole('table', { name: 'Recent traces' })).getByRole('link', { name: 'support.reply' })).toBeTruthy();
      // Only the traces: the other reads are asked once.
      expect(ROW.map((p) => asked(calls, p))).toEqual([1, 1, 1, 1, 1, 1]);
    });
  });

  it("counts an agent's quota as a budget", async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ budgets: [QUOTA] })] });
    const budget = cards()[4];
    expect([budget.className, budget.querySelector('b')!.textContent]).toEqual(['stepc done', 'Set a budget']);
    expect(budget.textContent).toContain('1 budget');
  });

  it("sends the row's six requests once each, in the row's order, and shares the sidebar's inbox read", async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project()] });
    expect(calls.filter((c) => ROW.includes(c.path)).map((c) => c.path)).toEqual(ROW);
    expect(calls.filter((c) => c.path === '/admin/v1/calls' || c.path === '/admin/v1/eval/runs').map((c) => c.query.get('limit'))).toEqual(['1', '1']);
    expect(calls.filter((c) => c.path === '/admin/v1/inbox').map((c) => c.query.get('limit'))).toEqual(['3']);
    // Everything Home sends is what the app sends here and not at an address with no screen.
    const here = calls.map((c) => `${c.method} ${c.path}`);
    cleanup();
    const shell = (await renderSettled({ hash: '#/nothing', routes: [NO_INBOX] })).calls.map((c) => `${c.method} ${c.path}`);
    expect(here.filter((c) => !shell.includes(c))).toEqual([
      ...ROW.map((p) => `GET ${p}`), 'POST /admin/v1/query', 'GET /admin/v1/spend', 'POST /admin/v1/query', 'GET /admin/v1/traces',
    ]);
  });

  it('leaves out Connect an agent, and the keys read, for a person who is no admin', async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: [signedInAs('read'), NO_INBOX, ...project()] });
    expect(within(started()!).getByText('0 of 5 done')).toBeTruthy();
    expect(names()).not.toContain('Connect an agent');
    expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
  });

  it('leaves out a step whose read failed, and keeps the row', async () => {
    const routes = [NO_INBOX, ...project(EVERYTHING).filter((r) => r.path !== '/admin/v1/budgets')];
    await renderSettled({ hash: '#/home', routes });
    expect(within(started()!).getByText('5 of 5 done')).toBeTruthy();
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it('hides the row on Dismiss, for this project, and Undo shows it again', async () => {
    const { user } = await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project()] });
    await user.click(within(started()!).getByRole('button', { name: 'Dismiss' }));
    expect(started()).toBeNull();
    expect(localStorage.getItem(KEY)).toBe('true');
    const said = screen.getByText('Hid Get started.').closest('.toast') as HTMLElement;
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(started()).toBeTruthy());
    expect(localStorage.getItem(KEY)).toBe('false');
  });

  it('hides the row once every step is done, and remembers it', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project(EVERYTHING)] });
    await waitFor(() => expect(localStorage.getItem(KEY)).toBe('true'));
    expect(started()).toBeNull();
  });

  it("sends only the keys and the budgets of the row's requests while the row is hidden, which the tables list, and asks for the newest call that went through", async () => {
    // renderSettled clears the storage first, so the answer that signs the person in hides the row before Home mounts.
    const me: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => {
        localStorage.setItem(KEY, 'true');
        return { body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } };
      },
    };
    const { calls } = await renderSettled({ hash: '#/home', routes: [me, NO_INBOX, ...project()] });
    expect(started()).toBeNull();
    // The one read of the calls is not the row's newest call: it asks whether a call ever went through, which names
    // the way to the sheet that sends one.
    expect(calls.filter((c) => ROW.includes(c.path)).map((c) => `${c.path}${c.path === '/admin/v1/calls' ? `?${c.query}` : ''}`)).toEqual(
      ['/admin/v1/keys', '/admin/v1/budgets', '/admin/v1/calls?status=ok&limit=1']);
  });

  it('stays as it is under the sheet that sends a call: not drawn anew, and none of its lists read again until the sheet closes', async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project(EVERYTHING)] });
    const page = document.querySelector('.hm')!;
    const region = screen.getByRole('region', { name: 'Budgets' });
    // Home's reads that the sheet does not make itself (it reads the models and the newest call for its own steps).
    // The traces are left out: Home reads them once more by its own timer (SUMMARY_MS).
    const HOME = ['/admin/v1/objects/vendor', '/admin/v1/budgets', '/admin/v1/eval/runs', '/admin/v1/query', '/admin/v1/spend'];
    const mine = () => calls.filter((c) => HOME.includes(c.path)).map((c) => `${c.method} ${c.path}`);
    const before = mine();
    expect(before).toHaveLength(6);
    // The sheet has its own address, and opens over Home.
    act(() => navigate(QUICKSTART));
    await screen.findByRole('dialog', { name: /^Send / });
    await act(async () => {});
    expect(document.querySelector('.hm')).toBe(page);
    expect(screen.getByRole('region', { name: 'Budgets' })).toBe(region);
    expect(mine()).toEqual(before);
    // Closing it leaves Home in place too, and Home reads again: the key and the call made in the sheet are new.
    // Every step is done here, so the row is hidden and its own reads (the vendors, the eval runs) are not made.
    act(() => history.back());
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /^Send / })).toBeNull());
    await act(async () => {});
    expect(location.hash).toBe('#/home');
    expect(document.querySelector('.hm')).toBe(page);
    expect(mine().slice(before.length).sort()).toEqual(['GET /admin/v1/budgets', 'GET /admin/v1/spend', 'POST /admin/v1/query', 'POST /admin/v1/query']);
  });

  it('reads again when the sheet over it closes, however soon, and shows the key and the call made there', async () => {
    const has: Parameters<typeof project>[0] = { vendors: [VENDOR], models: [MODEL] };
    const live = (path: string, body: () => unknown): FixtureRoute => ({ method: 'GET', path, reply: () => ({ body: body() }) });
    const routes = [NO_INBOX, live('/admin/v1/calls', () => ({ calls: has.calls ?? [], next_cursor: '' })), live('/admin/v1/keys', () => has.keys ?? []), ...project(has)];
    const { calls, user } = await renderSettled({ hash: '#/home', routes });
    const asked = (path: string) => calls.filter((c) => c.path === path).length;
    expect(within(started()!).getByText('2 of 6 done')).toBeTruthy();
    expect(asked('/admin/v1/budgets')).toBe(1);
    // The card opens the sheet, over Home. A key is made and a call sent while it is open.
    await user.click(within(started()!).getByRole('link', { name: /Send your first call/ }));
    const sheet = await screen.findByRole('dialog', { name: 'Send your first call' });
    has.keys = EVERYTHING.keys;
    has.calls = [CALL];
    expect(asked('/admin/v1/budgets')).toBe(1);
    // Closed at once: no wait between two reads holds this one back, as it does a window that takes the focus.
    await user.click(within(sheet).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(location.hash).toBe('#/home');
    await waitFor(() => expect(asked('/admin/v1/budgets')).toBe(2));
    // The call is sent: the row folds, with the steps the project has now.
    expect(await within(started()!).findByText('4 of 6 done')).toBeTruthy();
    // And the return to the window right after is the same return: nothing is read a third time.
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(asked('/admin/v1/budgets')).toBe(2);
  });

  describe('Needs you', () => {
    const block = () => screen.getByRole('region', { name: 'Needs you' });
    const rows = () => within(block()).getAllByRole('listitem');
    const said = (li: HTMLElement) => li.querySelector('.hm-it-s')!.textContent;

    it('lists the three most urgent open items the Inbox has, above Get started, with the count and a link to the rest', async () => {
      const { calls } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(), ...project()] });
      // Read before anything else asks the inbox: the sidebar's three newest, and the newest of the one kind that
      // fails now and has an item they do not hold.
      expect(calls.filter((c) => c.path === '/admin/v1/inbox').map((c) => [c.query.get('kind'), c.query.get('limit')]))
        .toEqual([[null, '3'], ['vendor_key', '3']]);
      const first = await api.get<InboxList>('/admin/v1/inbox', { limit: 4 });
      // What fails now comes first, newest first: the firing alert, the Inbox's second item, then the refused vendor
      // key, its fourth. The newest of the rest follows them.
      expect(first.items.map((it) => it.kind)).toEqual(['new_version', 'alert', 'new_model', 'vendor_key']);
      expect(rows().map(said)).toEqual([first.items[1], first.items[3], first.items[0]].map((it) => sentenceText(it.title)));
      expect(rows().map((li) => li.querySelector('.hm-it-i [role="img"]')!.getAttribute('data-tone'))).toEqual(['fail', 'fail', 'warn']);
      expect(within(block()).getByText(`3 of ${first.counts.open}`)).toBeTruthy();
      // The link says "See all", as every block's does: the count stands beside the heading.
      const all = within(block()).getByRole('link', { name: 'See all' });
      expect([all.getAttribute('href'), all.className]).toEqual(['#/inbox', 'qlink']);
      // Above the row: it comes first in the page.
      expect(block().compareDocumentPosition(started()!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      // The sidebar's count is the same number.
      const nav = screen.getByRole('navigation', { name: 'Sections' });
      expect(within(nav).getByRole('link', { name: /Inbox/ }).querySelector('.count')?.textContent).toBe(String(first.counts.open));
    });

    // behind is a project whose newest open items are all suggestions, with n firing alerts older than every one.
    const behind = (n: number) => {
      const demo = inboxItems(new Date());
      const at = (it: InboxItem, id: string, hoursAgo: number): InboxItem => {
        const t = new Date(Date.now() - hoursAgo * 3_600_000).toISOString();
        return { ...it, id, created_at: t, updated_at: t };
      };
      const suggestion = demo.find((it) => it.kind === 'new_model' && it.state === 'open')!;
      const alert = demo.find((it) => it.kind === 'alert')!;
      return [
        ...[1, 2, 3, 4].map((h) => at({ ...suggestion, title: `fake-a lists nimbus-${h}.` }, `new_model:fake-a/nimbus-${h}`, h)),
        ...Array.from({ length: n }, (_, i) => at({ ...alert, title: `The alert old-${i + 1} is firing.` }, `alert:old-${i + 1}`, 100 + i)),
      ];
    };
    const kindsAsked = (calls: { path: string; query: URLSearchParams }[]) =>
      calls.filter((c) => c.path === '/admin/v1/inbox').map((c) => c.query.get('kind'));

    it('shows a firing alert however many newer suggestions stand before it in the Inbox', async () => {
      const { calls } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(behind(1)), ...project()] });
      expect(rows().map(said)).toEqual(['The alert old-1 is firing.', 'fake-a lists nimbus-1.', 'fake-a lists nimbus-2.']);
      expect(within(block()).getByText('3 of 5')).toBeTruthy();
      expect(kindsAsked(calls)).toEqual([null, 'alert']);
    });

    it('never lists more than three, and lists the newest of many firing alerts', async () => {
      await renderSettled({ hash: '#/home', routes: [...inboxRoutes(behind(5)), ...project()] });
      expect(rows().map(said)).toEqual(['The alert old-1 is firing.', 'The alert old-2 is firing.', 'The alert old-3 is firing.']);
    });

    it('takes a dismissed alert out and brings the next one in, and stops asking once none is left behind', async () => {
      const { user, calls } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(behind(1)), ...project()] });
      await user.click(within(rows()[0]).getByRole('button', { name: 'Dismiss' }));
      await waitFor(() => expect(rows().map(said)).toEqual(['fake-a lists nimbus-1.', 'fake-a lists nimbus-2.', 'fake-a lists nimbus-3.']));
      expect(within(block()).getByText('3 of 4')).toBeTruthy();
      expect(kindsAsked(calls)).toEqual([null, 'alert', null]);
    });

    it('lists the newest three when the read of what fails now is refused', async () => {
      const list = inboxRoutes(behind(1)).find((r) => r.method === 'GET' && r.path === '/admin/v1/inbox')!;
      const refuse: FixtureRoute = {
        ...list, reply: (req, m) => (req.query.has('kind') ? { status: 500, body: { error: { code: 'internal', message: 'no' } } } : list.reply(req, m)),
      };
      await renderSettled({ hash: '#/home', routes: [refuse, ...project()] });
      expect(rows().map(said)).toEqual(['fake-a lists nimbus-1.', 'fake-a lists nimbus-2.', 'fake-a lists nimbus-3.']);
    });

    it('gives each item a status and its own actions, and a toast with Undo after Dismiss', async () => {
      const { user, calls } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(), ...project()] });
      for (const li of rows()) {
        const mark = li.querySelector('.hm-it-i [role="img"]')!;
        expect(['Failing fail', 'Waiting warn']).toContain(`${mark.getAttribute('aria-label')} ${mark.getAttribute('data-tone')}`);
        expect(within(li).getByRole('button', { name: 'Dismiss' })).toBeTruthy();
        // Home's one filled button is the next step of Get started: an item's actions are drawn as outlines.
        expect(li.querySelector('.hm-it-a > div')?.className).toBe('ib-acts ib-outline');
      }
      const before = said(rows()[0]);
      await user.click(within(rows()[0]).getByRole('button', { name: 'Dismiss' }));
      await waitFor(() => expect(rows().map(said)).not.toContain(before));
      expect(calls.some((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/dismiss')).toBe(true);
      // The toast is the Inbox's own, in its words.
      const undo = await screen.findByRole('button', { name: 'Undo' });
      expect(undo.closest('.toast')?.querySelector('.toast-m')?.textContent).toBe('Dismissed 1 item. It is under Dismissed.');
      await user.click(undo);
      await waitFor(() => expect(said(rows()[0])).toBe(before));
    });

    it('sorts what it lists by how bad it is: red, then amber, then the rest, the newest first inside each', () => {
      const at = (id: string, kind: string, state: string, minutesAgo: number) =>
        ({ id, kind, state, created_at: new Date(Date.UTC(2026, 0, 2, 12, -minutesAgo)).toISOString() }) as unknown as InboxItem;
      const items = [at('new', 'new_model', 'open', 1), at('done', 'new_model', 'applied', 2), at('key', 'vendor_key', 'open', 30),
        at('older', 'price_change', 'open', 40), at('alert', 'alert', 'open', 5)];
      expect(byUrgency(items).map((it) => it.id)).toEqual(['alert', 'key', 'new', 'older', 'done']);
      // The list it was given is left as it came.
      expect(items.map((it) => it.id)).toEqual(['new', 'done', 'key', 'older', 'alert']);
    });

    it('draws Dismiss on a phone as the x at the top right of its item, and from 768px up as the word in the box of actions', async () => {
      // A wide screen: the word, last in the box of the item's actions, and no icon button.
      await renderSettled({ hash: '#/home', routes: [...inboxRoutes(), ...project()] });
      for (const li of rows()) {
        const dismiss = within(li).getByRole('button', { name: 'Dismiss' });
        expect([dismiss.textContent, dismiss.className, dismiss.parentElement, li.querySelector('.ibtn')]).toEqual(['Dismiss', 'btn gh sm', li.querySelector('.hm-it-a > div')!.lastElementChild!.parentElement, null]);
      }
      cleanup();
      vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
      try {
        const { user, calls } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(), ...project()] });
        for (const li of rows()) {
          // One Dismiss per item: the kit's icon button with the x, named for a screen reader and in its tooltip,
          // a child of the item itself and its last, after the box of the other actions, which holds no Dismiss.
          const dismiss = within(li).getByRole('button', { name: 'Dismiss' });
          expect([dismiss.className, dismiss.title, dismiss.textContent, dismiss.querySelectorAll('svg').length, li.lastElementChild]).toEqual(['ibtn hm-it-x', 'Dismiss', '', 1, dismiss]);
          const box = li.querySelector('.hm-it-a > div')!;
          expect(box.className).toBe('ib-acts ib-outline');
          expect(box.children.length).toBeGreaterThan(0);
          expect([...box.children].map((c) => c.textContent)).not.toContain('Dismiss');
        }
        // It dismisses as the word does: the same request, and the Inbox's toast with its Undo.
        const before = said(rows()[0]);
        await user.click(within(rows()[0]).getByRole('button', { name: 'Dismiss' }));
        await waitFor(() => expect(rows().map(said)).not.toContain(before));
        expect(calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/dismiss')).toHaveLength(1);
        const undo = await screen.findByRole('button', { name: 'Undo' });
        expect(undo.closest('.toast')?.querySelector('.toast-m')?.textContent).toBe('Dismissed 1 item. It is under Dismissed.');
        await user.click(undo);
        await waitFor(() => expect(said(rows()[0])).toBe(before));
      } finally {
        vi.unstubAllGlobals();
      }
      // The x is 32px square and drawn in the item's first line, before the box, on a phone only.
      const fs = await import(/* @vite-ignore */ 'node:fs' as string) as { readFileSync(path: string, encoding: 'utf8'): string };
      const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/home.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
      const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
      expect(phone).toContain('.hm-it-x{width:32px;height:32px;');
      expect(phone).toContain('.hm-it-a{order:1;');
      expect(css.slice(0, css.lastIndexOf('@media (max-width:767px)'))).not.toContain('.hm-it-x');
    });

    it('lists the two most urgent on a phone, with how many more the Inbox holds as the way to them', async () => {
      const phone = () => vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
      const links = () => [...block().querySelectorAll<HTMLAnchorElement>('a.qlink')].map((a) => [a.textContent, a.getAttribute('href'), a.closest('.blk-h') !== null]);
      phone();
      try {
        // behind(1) is five open items: three stay behind the two.
        const { user } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(behind(1)), ...project()] });
        expect(rows().map(said)).toEqual(['The alert old-1 is firing.', 'fake-a lists nimbus-1.']);
        expect(within(block()).getByText('2 of 5')).toBeTruthy();
        // The count leads there, once: the heading has no second link to the Inbox.
        expect(links()).toEqual([['3 more in the Inbox', '#/inbox', false]]);
        // One is dismissed: the next one comes up, and the count is one less.
        await user.click(within(rows()[0]).getByRole('button', { name: 'Dismiss' }));
        await waitFor(() => expect(rows().map(said)).toEqual(['fake-a lists nimbus-1.', 'fake-a lists nimbus-2.']));
        expect(links()).toEqual([['2 more in the Inbox', '#/inbox', false]]);
        cleanup();
        // Two open items are all there are: nothing more to count, so the heading keeps its link.
        await renderSettled({ hash: '#/home', routes: [...inboxRoutes(behind(0).slice(0, 2)), ...project()] });
        expect(rows()).toHaveLength(2);
        expect(links()).toEqual([['See all', '#/inbox', true]]);
      } finally {
        vi.unstubAllGlobals();
      }
      cleanup();
      // A wide screen lists three, and its heading leads to the rest.
      await renderSettled({ hash: '#/home', routes: [...inboxRoutes(behind(1)), ...project()] });
      expect([rows().length, links()]).toEqual([3, [['See all', '#/inbox', true]]]);
    });

    it('writes every name of an item in the face of its sentence, a vendor\'s id for a model too', async () => {
      const fs = await import(/* @vite-ignore */ 'node:fs' as string) as { readFileSync(path: string, encoding: 'utf8'): string };
      const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/home.css`, 'utf8');
      expect(css).toContain('.hm-it-s .mono{font:inherit;letter-spacing:inherit}');
    });

    it('shows a person with the read role no Dismiss, on a phone either', async () => {
      vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
      try {
        await renderSettled({ hash: '#/home', routes: [signedInAs('read'), ...inboxRoutes(), ...project()] });
        expect(within(block()).queryByRole('button', { name: 'Dismiss' })).toBeNull();
      } finally {
        vi.unstubAllGlobals();
        cleanup();
      }
    });

    it('shows a person with the read role no Dismiss', async () => {
      await renderSettled({ hash: '#/home', routes: [signedInAs('read'), ...inboxRoutes(), ...project()] });
      expect(within(block()).queryByRole('button', { name: 'Dismiss' })).toBeNull();
      expect(within(rows()[0]).getAllByRole('link').length).toBeGreaterThan(0);
    });
  });
});
