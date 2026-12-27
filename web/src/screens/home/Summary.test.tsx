// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { screen, waitFor, within } from '@testing-library/react';
import { beforeAll, describe, expect, it } from 'vitest';
import { api } from '../../api/client';
import type { APIKey, SpendReport } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { count, money, percent } from '../../lib/format';
import { renderSettled } from '../../test/render';
import { statusOf } from '../../ui/status';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import { clientLabel } from '../agents/clients';
import { type BudgetList, shownState, STATE_WORDS, usedText } from '../budgets/budgets';
import { kindOf } from '../keys/spenders';
import { summaryStatus, type TraceSummary } from '../traces/list';
import { agentRows, budgetRows, operationRows, tilesOf } from './summary';

const demo = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../*/fixtures.ts', { eager: true })).flatMap((m) => m.fixtures ?? []);
const get = (path: string, body: unknown): FixtureRoute => ({ method: 'GET', path, reply: () => ({ body }) });
const signedInAs = (role: 'read' | 'admin'): FixtureRoute =>
  get('/admin/v1/me', { project: 'demo', name: 'bo@example.com', kind: 'user', role });

// One table by its name, and what its rows draw. A row is the status cell, the name cell (a row header: the
// row's link, and the pill after it), then the other columns in order; a cell's value sits in .dtbl-v beside its
// hidden label.
const table = (name: string) => screen.getByRole('table', { name });
const rowsOf = (name: string) => [...table(name).querySelectorAll<HTMLElement>('tbody > tr.dtbl-row')];
const headers = (name: string) => within(table(name)).getAllByRole('columnheader').map((h) => h.textContent);
const link = (r: HTMLElement) => within(within(r).getByRole('rowheader')).getByRole('link');
const nameOf = (r: HTMLElement) => link(r).textContent;
const whyOf = (r: HTMLElement) => within(r).getByRole('rowheader').querySelector('.chip')?.textContent;
const markOf = (r: HTMLElement) => r.querySelector('.dtbl-ic [role="img"]')!.getAttribute('aria-label');
const toneOf = (r: HTMLElement) => r.querySelector('.dtbl-ic [role="img"]')!.getAttribute('data-tone');
const valueOf = (r: HTMLElement, column: number) => (r.children[column].querySelector('.dtbl-v') ?? r.children[column]).textContent;

// The stylesheet as written, without its comments: vitest hands a test no CSS, so it is read from the disk.
let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/home.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});
// rule is the declarations of one selector of Home's stylesheet, as written.
const rule = (selector: string) => css.split('\n').find((line) => line.trim().startsWith(`${selector}{`))?.trim().slice(selector.length) ?? '';

type Sent = { method: string; path: string; query: URLSearchParams; body?: string };
const queries = (calls: Sent[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body!) as QuerySpec);
const callerSpend = (calls: Sent[]) => calls.find((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'caller')!;
// sent is Home's own requests in the order they went out: the row's six routes and the summary's three.
const OWN = ['/admin/v1/objects/vendor', '/admin/v1/objects/model', '/admin/v1/calls', '/admin/v1/keys', '/admin/v1/budgets', '/admin/v1/eval/runs',
  '/admin/v1/query', '/admin/v1/spend', '/admin/v1/traces'];
const sent = (calls: Sent[]) => calls.filter((c) => OWN.includes(c.path)).map((c) => `${c.method} ${c.path}${c.query.get('by') ? `?by=${c.query.get('by')}` : ''}`);
// A trace's mark by the status the trace list gives its row.
const MARK: Record<string, string> = { ok: 'Success', error: 'Error', recovered: 'Recovered' };
const TABLES = ['Agents by spend this week', 'Operations by spend this week', 'Recent traces', 'Budgets nearest their limit'];

describe("Home's summary on the demo", () => {
  it('shows the four tiles of the last 24 hours as the query answers them, each a link to its chart', async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: demo });
    const spec = queries(calls).find((s) => s.compare === 'previous')!;
    expect(spec.window).toBeUndefined();
    expect(Date.parse(spec.until!) - Date.parse(spec.since!)).toBe(86_400_000);
    const tiles = tilesOf(await api.send<QueryResult>('POST', '/admin/v1/query', spec));
    expect(tiles.every((t) => t.href)).toBe(true);
    const block = screen.getByRole('region', { name: 'Last 24 hours' });
    expect(within(block).getByText('against the 24 hours before')).toBeTruthy();
    expect(within(block.querySelector<HTMLElement>('.tiles')!).getAllByRole('link').map((a) => [a.getAttribute('aria-label'), a.getAttribute('href')])).toEqual(
      tiles.map((t) => [[t.label, t.value, t.delta?.text, t.hint].filter(Boolean).join(', '), t.href]));
    // The one other link of the block is the quiet way to the sheet that sends a call, at the right of its heading.
    const send = within(block).getByRole('link', { name: 'Send another call' });
    expect([send.getAttribute('href'), send.className, send.parentElement!.className]).toEqual(['#/quickstart', 'qlink', 'blk-h']);
    // The page is the kit's column, with the blocks in order.
    const column = document.querySelector('main .content')!;
    expect([...column.querySelectorAll(':scope > section, :scope > .hm-grid > section')].map((s) => s.querySelector('h2')!.textContent)).toEqual(
      ['Needs you', 'Last 24 hours', 'Agents', 'Operations', 'Recent traces', 'Budgets']);
  });

  it("lists the week's agents with the keys page's kinds, the spend route's numbers, a status first and a pill where one is not green", async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: demo });
    const since = callerSpend(calls).query.get('since')!;
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    const rows = agentRows(keys, await api.get<SpendReport>('/admin/v1/spend', { by: 'caller', since, limit: 1000 }), await api.get<BudgetList>('/admin/v1/budgets'), new Date());
    expect(rows.length).toBe(keys.filter((k) => !k.revoked_at && kindOf(k) === 'agent').length);
    const name = TABLES[0];
    expect(headers(name)).toEqual(['Status', 'Agent', 'Client', 'Calls', 'Spend']);
    expect(rowsOf(name).map((r) => [nameOf(r), whyOf(r), valueOf(r, 3), valueOf(r, 4)])).toEqual(
      rows.slice(0, 5).map((a) => [a.name, a.why?.text, count(a.calls), money(a.cost)]));
    // The client reads as the Agents list reads it: its icon and its words, never the slug the key holds.
    expect(rows.some((a) => a.client && clientLabel(a.client) !== a.client)).toBe(true);
    expect(rowsOf(name).map((r) => [r.children[2].querySelector('.hm-client')?.textContent, r.children[2].querySelectorAll('.hm-client > svg').length])).toEqual(
      rows.slice(0, 5).map((a) => (a.client ? [clientLabel(a.client), 1] : [undefined, 0])));
    for (const r of rowsOf(name)) expect(markOf(r)).toMatch(/^(Blocked|Not used yet|Active|Stale|Idle)/);
    expect(link(rowsOf(name)[0]).getAttribute('href')).toBe(`#/agents/${rows[0].name}`);
    const block = screen.getByRole('region', { name: 'Agents' });
    expect(within(block).getByRole('link', { name: 'See all Agents' }).getAttribute('href')).toBe('#/agents');
  });

  it('links every block to its whole list in the same words, none with a count', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    // The heading is the kit's (ui/BlockHead): the link reads "See all" and names its list for a screen reader.
    // Needs you leads to the Inbox, which its heading does not name, so its link is the words alone.
    const all = [...document.querySelectorAll<HTMLAnchorElement>('.blk-h > a.qlink')].filter((a) => a.textContent !== 'Send another call');
    expect(all.map((a) => [a.closest('section')!.querySelector('h2')!.textContent, a.textContent, a.getAttribute('aria-label'), a.getAttribute('href')])).toEqual([
      ['Needs you', 'See all', null, '#/inbox'], ['Agents', 'See all', 'See all Agents', '#/agents'], ['Operations', 'See all', 'See all Operations', '#/operations'],
      ['Recent traces', 'See all', 'See all Recent traces', '#/traces'], ['Budgets', 'See all', 'See all Budgets', '#/budgets'],
    ]);
    // No heading says how many its list holds: the operations and the traces are read five at a time.
    expect(document.querySelector('.blk-h .blk-n')).toBeNull();
  });

  it("draws its block headings and its budget bars with the kit's parts, and keeps no rule of its own for them", async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    const blocks = [...document.querySelectorAll('main .content section[aria-labelledby]')].filter((b) => !b.classList.contains('cl'));
    expect(blocks.length).toBeGreaterThanOrEqual(5);
    for (const b of blocks) {
      const head = b.firstElementChild!;
      expect([head.className, head.querySelector('h2')!.id]).toEqual(['blk-h', b.getAttribute('aria-labelledby')]);
    }
    expect(document.querySelectorAll('.hm-used > .mtr.sm.hm-mtr[role="meter"]').length).toBeGreaterThan(0);
    for (const gone of ['.hm-blk-h', '.hm-sub', '.hm-bar']) expect(css, gone).not.toContain(gone);
  });

  it("lists the week's operations by spend as the query answers them", async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: demo });
    const spec = queries(calls).find((s) => s.by?.[0] === 'operation')!;
    expect([spec.limit, spec.order, spec.since]).toEqual([5, '-cost_usd', callerSpend(calls).query.get('since')]);
    const rows = operationRows(await api.send<QueryResult>('POST', '/admin/v1/query', spec));
    expect(rows.length).toBeGreaterThan(0);
    const name = TABLES[1];
    expect(headers(name)).toEqual(['Status', 'Operation', 'Calls', 'Spend']);
    expect(rowsOf(name).map((r) => [markOf(r), nameOf(r), whyOf(r), valueOf(r, 2), valueOf(r, 3)])).toEqual(
      rows.map((o) => [o.label, o.name, o.why?.text, count(o.calls), money(o.cost)]));
    expect(link(rowsOf(name)[0]).getAttribute('href')).toBe(`#/operations/${rows[0].name}`);
    expect(within(screen.getByRole('region', { name: 'Operations' })).getByRole('link', { name: 'See all Operations' }).getAttribute('href')).toBe('#/operations');
  });

  it('lists the five newest traces with their status, each opening beside the trace list', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    const { traces } = await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: 5 });
    expect(traces).toHaveLength(5);
    const name = TABLES[2];
    expect(headers(name)).toEqual(['Status', 'Trace', 'Duration', 'Cost', 'Started']);
    expect(rowsOf(name).map((r) => [markOf(r), nameOf(r), whyOf(r), link(r).getAttribute('href')])).toEqual(traces.map((t) => [
      MARK[summaryStatus(t)], t.name || t.trace_id,
      t.failed_steps.length === 0 ? undefined : t.failed_steps.length === 1 ? t.failed_steps[0] : `${t.failed_steps[0]} +${count(t.failed_steps.length - 1)}`,
      `#/traces?peek=${t.trace_id}`,
    ]));
    expect(within(screen.getByRole('region', { name: 'Recent traces' })).getByRole('link', { name: 'See all Recent traces' }).getAttribute('href')).toBe('#/traces');
  });

  it('lists the budgets nearest their limit as the budgets list has them, from one read', async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: demo });
    expect(calls.filter((c) => c.path === '/admin/v1/budgets')).toHaveLength(1);
    const list = await api.get<BudgetList>('/admin/v1/budgets');
    const rows = budgetRows(list);
    const name = TABLES[3];
    expect(headers(name)).toEqual(['Status', 'Budget', 'Used', 'Resets']);
    // The state is the Budgets page's own, in the kit's words for it, and the used cell says it after the amounts.
    expect(rowsOf(name).map((r) => [markOf(r), nameOf(r), r.querySelector('.hm-used b')!.textContent, r.querySelector('.hm-used small')!.textContent])).toEqual(
      rows.map((b) => {
        const st = shownState(b.spec, b.state);
        // the mark's name is the kit's word for a budget's state: a budget that is over says it is not blocking
        return [statusOf(st, { of: 'budget' }).word, b.name, percent(b.used), st === 'ok' ? usedText(b) : `${usedText(b)}, ${STATE_WORDS[st]}`];
      }));
    expect(rowsOf(name).some((r) => whyOf(r) !== undefined)).toBe(false);
    expect(link(rowsOf(name)[0]).getAttribute('href')).toBe(`#/budget/${rows[0].name}`);
    expect(within(screen.getByRole('region', { name: 'Budgets' })).getByRole('link', { name: 'See all Budgets' }).getAttribute('href')).toBe('#/budgets');
    // A row is one line: the bar, the percent and the words side by side, the words cut where the cell ends and
    // whole in their title.
    for (const r of rowsOf(name)) {
      const used = r.querySelector('.hm-used')!;
      expect([...used.children].map((c) => c.tagName)).toEqual(['SPAN', 'B', 'SMALL']);
      expect(used.querySelector('small')!.title).toBe(used.querySelector('small')!.textContent);
      // The bar is the kit's meter, named by its budget, and says the share the percent beside it says.
      const bar = within(r).getByRole('meter');
      expect([bar, bar.getAttribute('aria-label'), bar.getAttribute('aria-valuetext')]).toEqual([used.children[0], `${nameOf(r)} used`, used.querySelector('b')!.textContent]);
    }
    expect(rule('.hm-used small')).toContain('white-space:nowrap');
    expect(rule('.hm-used small')).toContain('text-overflow:ellipsis');
    expect(rule('.hm-used')).toContain('align-items:center');
  });

  it('never cuts the pill after a name: the name is cut in the room the pill leaves', () => {
    expect(rule('.hm-why')).not.toMatch(/max-width|text-overflow|overflow:hidden/);
    expect(rule('.hm-why')).toContain('white-space:nowrap');
    // The table cuts the name (max-width:0 in a cell as wide as the table leaves) and never shrinks what follows it.
    expect(rule('.hm-grid .dtbl .dtbl-row > .dtbl-title')).toContain('max-width:0');
  });

  it('opens a row from anywhere in it, and by Enter', async () => {
    const { user } = await renderSettled({ hash: '#/home', routes: demo });
    const row = rowsOf(TABLES[3])[0];
    const to = link(row).getAttribute('href')!;
    expect(row.tabIndex).toBe(0);
    row.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe(to));
  });

  it('draws each as a brief table with no sort, and no filled button', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    for (const name of TABLES) {
      expect(table(name).className).toContain('brief');
      expect(within(table(name)).queryAllByRole('button')).toEqual([]);
    }
    // Needs you above keeps the Inbox's own buttons; nothing the summary adds is filled.
    expect(document.querySelector('.hm-grid .btn.pri, .tiles .btn.pri')).toBeNull();
  });

  it('sends ten requests of its own while the row shows: the row first, then the tiles, the callers, the operations and the traces', async () => {
    // The demo has every step done, so its row hides before a test can count: an eval run is taken away.
    const open: FixtureRoute[] = [get('/admin/v1/eval/runs', { runs: [] }), ...demo];
    const { calls } = await renderSettled({ hash: '#/home', routes: open });
    expect(screen.getByRole('region', { name: 'Get started' })).toBeTruthy();
    expect(sent(calls)).toEqual([
      'GET /admin/v1/objects/vendor', 'GET /admin/v1/objects/model', 'GET /admin/v1/calls', 'GET /admin/v1/keys', 'GET /admin/v1/budgets', 'GET /admin/v1/eval/runs',
      'POST /admin/v1/query', 'GET /admin/v1/spend?by=caller', 'POST /admin/v1/query', 'GET /admin/v1/traces',
    ]);
    expect(queries(calls).map((s) => s.by)).toEqual([undefined, ['operation']]);
  });

  it('sends six with the row hidden: the keys and the budgets, then the four', async () => {
    // renderSettled clears the storage first, so the answer that signs the person in hides the row before Home mounts.
    const me: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => {
        localStorage.setItem('bobr-home-start:demo', 'true');
        return { body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } };
      },
    };
    const { calls } = await renderSettled({ hash: '#/home', routes: [me, ...demo] });
    expect(screen.queryByRole('region', { name: 'Get started' })).toBeNull();
    expect(sent(calls)).toEqual(['GET /admin/v1/keys', 'GET /admin/v1/budgets', 'POST /admin/v1/query', 'GET /admin/v1/spend?by=caller', 'POST /admin/v1/query', 'GET /admin/v1/traces']);
    for (const name of TABLES) expect(rowsOf(name).length).toBeGreaterThan(0);
  });

  it('shows a person who is no admin no Agents table, and reads neither the keys nor the callers: eight requests', async () => {
    const open: FixtureRoute[] = [signedInAs('read'), get('/admin/v1/eval/runs', { runs: [] }), ...demo];
    const { calls } = await renderSettled({ hash: '#/home', routes: open });
    expect(screen.queryByRole('region', { name: 'Agents' })).toBeNull();
    expect(screen.getByRole('table', { name: TABLES[1] })).toBeTruthy();
    expect(sent(calls)).toEqual([
      'GET /admin/v1/objects/vendor', 'GET /admin/v1/objects/model', 'GET /admin/v1/calls', 'GET /admin/v1/budgets', 'GET /admin/v1/eval/runs',
      'POST /admin/v1/query', 'POST /admin/v1/query', 'GET /admin/v1/traces',
    ]);
  });
});

describe("Home's summary on a project with less", () => {
  const NO_ROWS = { rows: [], total: { calls: 0, cost_usd: 0 } };
  // The answer to both queries of a project with no call: no row, every total nothing.
  const ZERO = { columns: ['cost_usd', 'calls', 'error_rate', 'call_latency_p95_ms'].map((name) => ({ name, kind: 'measure' })), rows: [],
    totals: { keys: [], values: [0, 0, null, null], previous: [0, 0, null, null], delta: [0, 0, 0, 0] } };
  const nothing: FixtureRoute[] = [
    get('/admin/v1/inbox', { items: [], counts: { open: 0, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [], truncated: false }),
    get('/admin/v1/objects/vendor', []), get('/admin/v1/objects/model', []), get('/admin/v1/calls', { calls: [], next_cursor: '' }),
    get('/admin/v1/keys', []), get('/admin/v1/budgets', { budgets: [] }), get('/admin/v1/eval/runs', { runs: [] }),
    { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: ZERO }) },
    get('/admin/v1/spend', NO_ROWS), get('/admin/v1/traces', { traces: [] }),
  ];
  const TRACE = { trace_id: 't1', name: 'support.answer', started_at: new Date().toISOString(), ended_at: new Date().toISOString(), duration_ms: 1200,
    status: 'ok', cost_usd: 0.01, spans: 3, calls: 1, tags: [], failed_steps: [] };
  const withRoute = (path: string, body: unknown) => nothing.map((r) => (r.path === path ? get(path, body) : r));

  it('shows a new project four blank tiles and one compact block, under the steps', async () => {
    await renderSettled({ hash: '#/home', routes: nothing });
    const block = screen.getByRole('region', { name: 'Last 24 hours' });
    expect(within(block).queryByRole('link')).toBeNull();
    expect(within(block).getAllByRole('group').map((g) => g.getAttribute('aria-label'))).toEqual(
      ['Spend', 'Calls', 'Error rate', 'p95 latency'].map((l) => `${l}, –, No calls in 24 hours`));
    expect(within(block).queryByText('against the 24 hours before')).toBeNull();
    expect(screen.getByText('Nothing to list yet')).toBeTruthy();
    // The row above holds the next step, so the block's one way on is quiet: the written quickstart.
    const empty = screen.getByText('Agents, operations, traces and budgets show here after the first call.').closest('.empty')!;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(empty.querySelector('.btn')).toBeNull();
    const links = [...empty.querySelectorAll('a')];
    expect(links.map((a) => [a.textContent, a.className, a.getAttribute('href'), a.target])).toEqual(
      [['Read the quickstart', 'qlink', 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md', '_blank']]);
    for (const name of TABLES) expect(screen.queryByRole('table', { name })).toBeNull();
    expect(screen.getByRole('region', { name: 'Get started' }).compareDocumentPosition(block) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The page's one filled thing is the next step: no filled button in the summary.
    expect(document.querySelector('main .btn.pri')).toBeNull();
  });

  it('offers the first call itself in the block once the steps are dismissed: the page has no other filled button', async () => {
    const { user } = await renderSettled({ hash: '#/home', routes: nothing });
    await user.click(within(screen.getByRole('region', { name: 'Get started' })).getByRole('button', { name: 'Dismiss' }));
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Get started' })).toBeNull());
    const empty = screen.getByText('Nothing to list yet').closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe('Agents, operations, traces and budgets show here after the first call.');
    const action = within(empty as HTMLElement).getByRole('link', { name: 'Send your first call' });
    expect(action.getAttribute('href')).toBe('#/quickstart');
    expect(action.classList.contains('pri')).toBe(true);
    expect(empty.querySelectorAll('a,button')).toHaveLength(1);
    expect(document.querySelectorAll('main .btn.pri')).toHaveLength(1);
  });

  it('gives an empty table its own empty state with one action, when another table has rows', async () => {
    await renderSettled({ hash: '#/home', routes: withRoute('/admin/v1/traces', { traces: [TRACE] }) });
    expect(screen.queryByText('Nothing to list yet')).toBeNull();
    const want: [string, string, string, string, string][] = [
      ['Agents', 'No agents yet', 'An agent is a key a coding tool or a script calls with.', 'Connect an agent', '#/agents?connect='],
      ['Operations', 'No spend this week', 'An operation shows here once it is called.', 'Open Operations', '#/operations'],
      ['Budgets', 'No budgets yet', 'A budget caps what an agent or an operation spends.', 'Set a budget', '#/budgets'],
    ];
    for (const [name, title, text, action, to] of want) {
      const block = screen.getByRole('region', { name });
      expect(within(block).getByText(title)).toBeTruthy();
      expect(within(block).getByText(text)).toBeTruthy();
      const a = within(block).getByRole('link', { name: action });
      expect([a.getAttribute('href'), a.className]).toEqual([to, 'btn out sm']);
    }
    expect(rowsOf('Recent traces').map((r) => [markOf(r), nameOf(r), whyOf(r)])).toEqual([['Success', 'support.answer', undefined]]);
  });

  it('gives the traces table its empty state too, and a failed trace its failed step in red', async () => {
    const quota = { name: 'quota.caller.ci-deploy', spec: { limit: 50, window: 'month', hard: true, match: { caller: ['ci-deploy'] } }, state: 'exhausted',
      spent: 50, limit: 50, used: 1, bucket_counts: {}, resets_at: '2027-01-01T12:00:00Z' };
    await renderSettled({ hash: '#/home', routes: withRoute('/admin/v1/budgets', { budgets: [quota] }) });
    const block = screen.getByRole('region', { name: 'Recent traces' });
    expect(within(block).getByText('No traces yet')).toBeTruthy();
    // A call sent alone through the gateway has a trace page and is not listed: the block says where it is.
    expect(within(block).getByText('A trace lists once your app sends spans. A call on its own shows under Calls.')).toBeTruthy();
    expect(within(block).getByRole('link', { name: 'Open Traces' }).getAttribute('href')).toBe('#/traces');
    // The budget that blocks is red, and says so in words.
    const row = rowsOf(TABLES[3])[0];
    const bar = within(row).getByRole('meter', { name: 'quota.caller.ci-deploy used' });
    expect([markOf(row), toneOf(row), bar.querySelector('i')!.className, bar.getAttribute('aria-valuenow'), row.querySelector('.hm-used small')!.textContent]).toEqual(
      ['Blocking', 'fail', 'mtr-fill fail', '100', '$50.00 of $50.00, blocking']);
    expect(valueOf(row, 3)).toBe('Jan 1');
  });

  it("draws a budget's bar in the color of the state the server gave it: a budget exactly at its alert mark is amber, as its mark is", async () => {
    // 2.4 of 3 is a hair under 0.8 in floating point: the share alone reads it as under the mark.
    const used = 2.4 / 3;
    expect(used).toBeLessThan(0.8);
    const marked = { name: 'fake-a-monthly', spec: { limit: 3, window: 'month', alert_at: [0.8], match: { vendor: ['fake-a'] } }, state: 'alert',
      spent: 2.4, limit: 3, used, bucket_counts: {}, resets_at: '2027-01-01T12:00:00Z' };
    await renderSettled({ hash: '#/home', routes: withRoute('/admin/v1/budgets', { budgets: [marked] }) });
    const row = rowsOf(TABLES[3])[0];
    const bar = within(row).getByRole('meter', { name: 'fake-a-monthly used' });
    expect([toneOf(row), bar.querySelector('i')!.className]).toEqual(['warn', 'mtr-fill warn']);
  });

  it('gives a trace the status the trace list gives it: recovered in amber when a step under it failed, an error when it failed itself', async () => {
    const recovered = { ...TRACE, trace_id: 't2', name: 'invoke_agent support-bot', status: 'error', failed_steps: ['execute_tool refund'] };
    const own = { ...TRACE, trace_id: 't3', name: 'invoke_agent billing-bot', status: 'error', failed_steps: ['execute_tool charge', 'invoke_agent billing-bot'] };
    const bare = { ...TRACE, trace_id: 't4', name: 'support.reply', status: 'error', failed_steps: [] };
    await renderSettled({ hash: '#/home', routes: withRoute('/admin/v1/traces', { traces: [recovered, own, bare, TRACE] }) });
    // The row opens beside the trace list, whose row for the same trace says the same: the list's own rule.
    expect(rowsOf('Recent traces').map((r) => [markOf(r), toneOf(r), nameOf(r), whyOf(r)])).toEqual([
      ['Recovered', 'warn', 'invoke_agent support-bot', 'execute_tool refund'],
      ['Error', 'fail', 'invoke_agent billing-bot', 'execute_tool charge +1'],
      ['Error', 'fail', 'support.reply', undefined],
      ['Success', 'ok', 'support.answer', undefined],
    ]);
  });

  it('marks an agent and an operation that are not green, and says why after the name', async () => {
    const quota = { name: 'quota.caller.ci-deploy', spec: { limit: 50, window: 'month', hard: true, match: { caller: ['ci-deploy'] } }, state: 'exhausted',
      spent: 50, limit: 50, used: 1, bucket_counts: {} };
    const keys = [
      { id: 'k1', project: 'demo', name: 'ci-deploy', role: 'change', client: 'codex', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', last_used_at: new Date().toISOString() },
      { id: 'k2', project: 'demo', name: 'night-batch', role: 'call', client: 'cursor', prefix: 'bobr_y', created_at: '2026-03-01T00:00:00Z', last_used_at: '2026-03-02T12:00:00Z' },
      { id: 'k3', project: 'demo', name: 'support-bot', role: 'call', client: 'claude-code', prefix: 'bobr_z', created_at: '2026-03-01T00:00:00Z', last_used_at: new Date().toISOString() },
    ];
    const ops = { columns: [{ name: 'operation', kind: 'key' }, ...['cost_usd', 'calls', 'error_rate', 'fallback_rate'].map((name) => ({ name, kind: 'measure' }))],
      rows: [{ keys: ['support.reply'], values: [9, 50, 0.062, 0] }, { keys: ['search.embed'], values: [3, 70, 0, 0.12] }, { keys: ['_other'], values: [1, 1, 0, 0] }],
      totals: { keys: [], values: [13, 121, 0.03, 0.07] } };
    const routes = nothing.map((r): FixtureRoute => {
      if (r.path === '/admin/v1/keys') return get(r.path as string, keys);
      if (r.path === '/admin/v1/budgets') return get(r.path as string, { budgets: [quota] });
      if (r.path === '/admin/v1/spend') return get(r.path as string, { rows: [{ key: 'support-bot', calls: 40, cost_usd: 2.5 }], total: {} });
      if (r.path === '/admin/v1/query') return { ...r, reply: (req) => ({ body: (JSON.parse(req.body!) as QuerySpec).by ? ops : ZERO }) };
      return r;
    });
    await renderSettled({ hash: '#/home', routes });
    expect(rowsOf(TABLES[0]).map((r) => [nameOf(r), toneOf(r), markOf(r), whyOf(r), within(r).getByRole('rowheader').querySelector('.chip')?.className, valueOf(r, 2)])).toEqual([
      ['support-bot', 'ok', 'Active: used just now', undefined, undefined, 'Claude Code'],
      ['ci-deploy', 'fail', 'Blocked: its quota is used up', 'quota blocked', 'chip fail sm hm-why', 'Codex'],
      ['night-batch', 'warn', 'Stale: last used Mar 2', 'stale', 'chip warn sm hm-why', 'Cursor'],
    ]);
    expect(rowsOf(TABLES[1]).map((r) => [nameOf(r), toneOf(r), markOf(r), whyOf(r)])).toEqual([
      ['support.reply', 'fail', 'Failing: 6.2% of its calls failed this week', '6.2% errors'],
      ['search.embed', 'warn', 'Falling back: 12% of its calls took more than one attempt', 'fallback'],
    ]);
  });

  it('says a read was refused in its own block, with Try again, and keeps the other blocks', async () => {
    const broken = nothing.filter((r) => r.path !== '/admin/v1/query');
    await renderSettled({ hash: '#/home', routes: broken });
    expect(within(screen.getByRole('region', { name: 'Last 24 hours' })).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(within(screen.getByRole('region', { name: 'Operations' })).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(within(screen.getByRole('region', { name: 'Budgets' })).getByText('No budgets yet')).toBeTruthy();
    expect(screen.queryByText('Nothing to list yet')).toBeNull();
  });
});
