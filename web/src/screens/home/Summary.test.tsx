// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { screen, waitFor, within } from '@testing-library/react';
import { beforeAll, describe, expect, it } from 'vitest';
import { api } from '../../api/client';
import type { APIKey, ApiObject, SpendReport } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { costDecimals, count, money, percent } from '../../lib/format';
import { renderSettled } from '../../test/render';
import { statusOf } from '../../ui/status';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import { clientLabel } from '../agents/clients';
import { type BudgetList, shownState, STATE_WORDS, usedText } from '../budgets/budgets';
import { summaryStatus, type TraceSummary } from '../traces/list';
import { agentRows, budgetRows, modelOf, operationRows, tilesOf, usedLine } from './summary';

// The tests run on Node, which reads TZ again when it is set.
declare const process: { env: Record<string, string | undefined> };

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
let nodeFs: unknown;
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  nodeFs = fs;
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/home.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});
// rule is the declarations of one selector of Home's stylesheet, as written.
const rule = (selector: string) => css.split('\n').find((line) => line.trim().startsWith(`${selector}{`))?.trim().slice(selector.length) ?? '';

type Sent = { method: string; path: string; query: URLSearchParams; body?: string };
const queries = (calls: Sent[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query').map((c) => JSON.parse(c.body!) as QuerySpec);
const callerSpend = (calls: Sent[]) => calls.find((c) => c.path === '/admin/v1/spend' && c.query.get('by') === 'caller')!;
// sent is Home's own requests in the order they went out: the row's six routes, the summary's three, and the four
// lists the Operations table's Model column reads once the table has rows.
const REGISTRY = ['operation', 'group', 'settings', 'family'].map((kind) => `/admin/v1/objects/${kind}`);
const OWN = ['/admin/v1/objects/vendor', '/admin/v1/objects/model', '/admin/v1/calls', '/admin/v1/keys', '/admin/v1/budgets', '/admin/v1/eval/runs',
  '/admin/v1/query', '/admin/v1/spend', '/admin/v1/traces', ...REGISTRY];
const MODELS = REGISTRY.map((path) => `GET ${path}`);
// card is the card a name opens when the pointer rests on it, once it is drawn.
const card = (name: string) => screen.findByRole('dialog', { name });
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
    // The link at the right of its heading is the one every block has there, to its whole list: the calls.
    const all = within(block).getByRole('link', { name: 'All calls' });
    expect([all.getAttribute('href'), all.className, all.parentElement!.className]).toEqual(['#/calls', 'qlink', 'blk-h']);
    // The quiet way to the sheet that sends a call leads to no list: it has a line of its own under the tiles.
    const send = within(block).getByRole('link', { name: 'Send another call' });
    expect([send.getAttribute('href'), send.className, send.parentElement!.className]).toEqual(['#/quickstart', 'qlink', 'hm-send']);
    expect(block.querySelector('.tiles')!.compareDocumentPosition(send) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The page is the kit's column, with the blocks in order.
    const column = document.querySelector('main .content')!;
    expect([...column.querySelectorAll(':scope > section, :scope > .hm-grid > section')].map((s) => s.querySelector('h2')!.textContent)).toEqual(
      ['Needs you', 'Last 24 hours', 'Agents', 'Operations', 'Recent traces', 'Budgets']);
  });

  it("lists the week's connected agents, the spend route's numbers, a status first and a pill where one is not green", async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: demo });
    const since = callerSpend(calls).query.get('since')!;
    const keys = await api.get<APIKey[]>('/admin/v1/keys');
    const rows = agentRows(keys, await api.get<SpendReport>('/admin/v1/spend', { by: 'caller', since, limit: 1000 }), await api.get<BudgetList>('/admin/v1/budgets'), new Date());
    expect(rows.length).toBe(keys.filter((k) => !k.revoked_at && k.client).length);
    const name = TABLES[0];
    // A list of agents heads its name column "Agent", as the Agents list does: "Caller" is a column of a list of calls.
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

  it('ends the Agents and the Operations tables with a link to the whole list, which says how many operations there are', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    const operations = (await api.get<ApiObject[]>('/admin/v1/objects/operation')).length;
    const foot = (table: string) => {
      const a = screen.getByRole('table', { name: table }).querySelector<HTMLAnchorElement>('tfoot.dtbl-bfoot a')!;
      return [a.textContent, a.getAttribute('href')];
    };
    // The table shows the five that spent most: its last line says where the others are. The Agents list also holds
    // the keys with a role that were made for no client, which are no rows here, so that line names no number.
    expect(foot(TABLES[0])).toEqual(['All agents', '#/agents']);
    await waitFor(() => expect(foot(TABLES[1])).toEqual([`All ${count(operations)} operations`, '#/operations']));
    // The traces and the budgets have no such line: the traces are read five at a time.
    expect(screen.getByRole('table', { name: TABLES[2] }).querySelector('tfoot')).toBeNull();
    expect(screen.getByRole('table', { name: TABLES[3] }).querySelector('tfoot')).toBeNull();
  });

  it('writes the costs of the traces at one precision, the decimals the smallest of them needs', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    const traces = (await api.get<{ traces: TraceSummary[] }>('/admin/v1/traces', { limit: 5 })).traces;
    const digits = costDecimals(traces.map((t) => t.cost_usd));
    expect(rowsOf(TABLES[2]).map((r) => r.children[3].querySelector('.chip')!.textContent)).toEqual(traces.map((t) => money(t.cost_usd, digits)));
  });

  it('links every block to its whole list at the right of its heading, none with a count, and nothing else stands there', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    // The heading is the kit's (ui/BlockHead): the link reads "See all" and names its list for a screen reader.
    // Needs you leads to the Inbox, which its heading does not name, so its link is the words alone; the day's
    // numbers are no list, so their link names the one behind them, "All calls".
    const all = [...document.querySelectorAll<HTMLAnchorElement>('.blk-h > a.qlink')];
    expect(all.map((a) => [a.closest('section')!.querySelector('h2')!.textContent, a.textContent, a.getAttribute('aria-label'), a.getAttribute('href')])).toEqual([
      ['Needs you', 'See all', null, '#/inbox'], ['Last 24 hours', 'All calls', null, '#/calls'],
      ['Agents', 'See all', 'See all Agents', '#/agents'], ['Operations', 'See all', 'See all Operations', '#/operations'],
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
    expect(headers(name)).toEqual(['Status', 'Operation', 'Model', 'Calls', 'Spend']);
    expect(rowsOf(name).map((r) => [markOf(r), nameOf(r), whyOf(r), valueOf(r, 3), valueOf(r, 4)])).toEqual(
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
    // A trace's time and cost are the kit's measure chips, at the right of their columns, as its start is.
    for (const r of rowsOf(name)) {
      expect([2, 3, 4].map((i) => r.children[i].classList.contains('r'))).toEqual([true, true, true]);
      expect([2, 3].map((i) => r.children[i].querySelector('.dtbl-v > .chip') !== null)).toEqual([true, true]);
    }
    // The name's address is the trace beside the trace list, where a click anywhere in its row goes too: the link
    // itself goes there, with no click handler in between. The trace's own page is a link of its card.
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
    // The state is the Budgets page's own, in the kit's words for it, in the row's mark: the used cell has the
    // percent and its line (usedLine), and its tooltip the share, the amounts and the state in one sentence.
    expect(rows.some((b) => shownState(b.spec, b.state) !== 'ok')).toBe(true);
    const lineOf = (b: (typeof rows)[number]) => `${usedLine(b).text}${usedLine(b).over ? `, ${usedLine(b).over!.word}` : ''}`;
    expect(rowsOf(name).map((r) => [markOf(r), nameOf(r), r.querySelector('.hm-used b')!.textContent, r.querySelector('.hm-used small')!.textContent,
      r.querySelector('.hm-used')!.getAttribute('title')])).toEqual(
      rows.map((b) => {
        const st = shownState(b.spec, b.state);
        // the mark's name is the kit's word for a budget's state: a budget that is over says it is not blocking
        return [statusOf(st, { of: 'budget' }).word, b.name, percent(b.used), lineOf(b),
          `${percent(b.used)} used: ${usedText(b)}${st === 'ok' ? '' : `, ${STATE_WORDS[st]}`}`];
      }));
    expect(rowsOf(name).some((r) => whyOf(r) !== undefined)).toBe(false);
    expect(link(rowsOf(name)[0]).getAttribute('href')).toBe(`#/budget/${rows[0].name}`);
    expect(within(screen.getByRole('region', { name: 'Budgets' })).getByRole('link', { name: 'See all Budgets' }).getAttribute('href')).toBe('#/budgets');
    // A row is the bar across the cell and, under it, the percent, then the amounts.
    for (const r of rowsOf(name)) {
      // the name may go on to a second line after a dot, and at a hyphen before a letter, as on the Budgets list:
      // its text is whole, and so is its tooltip
      expect([link(r).className, link(r).title]).toEqual(['ent hm-long', nameOf(r)]);
      expect(link(r).querySelectorAll('wbr')).toHaveLength(nameOf(r)!.match(/[./](?=.)|-(?=[A-Za-z])/g)?.length ?? 0);
      const used = r.querySelector('.hm-used')!;
      expect([...used.children].map((c) => c.className)).toEqual(['mtr sm hm-mtr', 'hm-used-t']);
      expect([...used.children[1].children].map((c) => c.tagName)).toEqual(['B', 'SMALL']);
      // The bar is the kit's meter, named by its budget, and says the share the percent beside it says.
      const bar = within(r).getByRole('meter');
      expect([bar, bar.getAttribute('aria-label'), bar.getAttribute('aria-valuetext')]).toEqual([used.children[0], `${nameOf(r)} used`, used.querySelector('b')!.textContent]);
    }
  });

  it("never cuts a budget's name or its amounts: the name goes on to a second line, and so do amounts too long for one", () => {
    expect(rule('.hm-used')).toContain('flex-direction:column');
    // No padding of its own: the bar and the line under it fit the table's row.
    expect(rule('.hm-used')).not.toContain('padding');
    expect(rule('.hm-mtr')).toContain('width:100%');
    // The amounts wrap, at every width: no rule keeps them on one line or ends them in an ellipsis.
    expect(rule('.hm-used-t')).toContain('white-space:normal');
    for (const part of ['nowrap', 'overflow:hidden', 'text-overflow']) expect(rule('.hm-used-t')).not.toContain(part);
    // The name wraps at every width too, in lines short enough for two to fit the row every table has. It breaks
    // where the name has a place to (the test above), and inside a part only when the part is wider than the cell.
    const phoneAt = css.lastIndexOf('@media (max-width:767px)');
    const long = rule('.hm-grid .dtbl .hm-long');
    for (const part of ['display:inline-block', 'max-width:100%', 'line-height:17px', 'white-space:normal', 'overflow-wrap:anywhere']) expect(long).toContain(part);
    for (const part of ['overflow:hidden', 'text-overflow']) expect(long).not.toContain(part);
    // The rule stands outside every width's block: its line starts at the margin.
    expect(css.split('\n').filter((line) => line.includes('.hm-long'))).toEqual([`.hm-grid .dtbl .hm-long${long}`]);
    expect(phoneAt).toBeGreaterThan(css.indexOf('.hm-grid .dtbl .hm-long{'));
    // What a budget past its limit does to its calls is never broken, and has the bar's color: red, or amber.
    expect([rule('.hm-over'), rule('.hm-over.hm-through')]).toEqual(['{font-weight:500;color:var(--red);white-space:nowrap}', '{color:var(--amber)}']);
    // A phone row keeps the short bar and the percent, as the mock's does.
    const phone = css.slice(phoneAt);
    expect(phone).toContain('.hm-used small{display:none}');
    expect(phone).toContain('.hm-used{flex-direction:row;');
  });

  it("names the model each operation's calls run on, as the Operations list works it out, in a tag that opens the model", async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    const name = TABLES[1];
    const [operations, groups, settings] = await Promise.all(['operation', 'group', 'settings'].map((kind) => api.get<ApiObject[]>(`/admin/v1/objects/${kind}`)));
    const want = rowsOf(name).map((r) => modelOf(nameOf(r)!, operations, groups, settings));
    expect(want.filter(Boolean).length).toBeGreaterThan(0);
    await waitFor(() => expect(rowsOf(name).map((r) => r.children[2].querySelector('a.chip.ol')?.textContent)).toEqual(want));
    const tag = rowsOf(name)[want.findIndex(Boolean)].children[2].querySelector<HTMLAnchorElement>('a.chip.ol')!;
    expect(tag.getAttribute('href')).toBe(`#/models/${tag.textContent}`);
    // The tag is the model's name in the text face after the kind's icon, as every list tags a model.
    expect([tag.querySelector('svg') !== null, tag.querySelector('.mono')]).toEqual([true, null]);
  });

  it('opens a card from every name: an agent, an operation, a model, a trace and a budget', async () => {
    const { user } = await renderSettled({ hash: '#/home', routes: demo });
    const agent = rowsOf(TABLES[0])[0];
    await user.hover(link(agent));
    const a = await card(`Agent ${nameOf(agent)}`);
    // The kit's card of an agent, the one the Agents list and every other name of an agent opens: what the row
    // does not say (its quota where it has one, its last failed attempt) and the two ways on. The row's own client,
    // calls and spend are not said again.
    await waitFor(() => expect(a.querySelector('.hc-rows')!.textContent).toMatch(/Last failed attempt(?!Loading)/));
    expect(within(a).getAllByRole('link').map((l) => l.textContent).filter((l) => /^(Open|Calls)/.test(l ?? ''))).toEqual(['Open agent', 'Calls, last 24 hours']);
    expect(within(a).getByRole('link', { name: 'Open agent' }).getAttribute('href')).toBe(`#/agents/${nameOf(agent)}`);
    expect(within(a).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href')).toMatch(new RegExp(`^#/calls\\?q=caller%3A${nameOf(agent)}(%2C[\\w-]+)*&since=`));
    expect(a.querySelector('.hc-chips')).toBeNull();
    expect(a.textContent).not.toMatch(/this week|Client/);

    const op = rowsOf(TABLES[1])[0];
    await user.hover(link(op));
    const o = await card(`Operation ${nameOf(op)}`);
    await waitFor(() => expect(within(o).getByRole('link', { name: 'Open operation' }).getAttribute('href')).toBe(`#/operations/${nameOf(op)}`));

    const tag = await waitFor(() => {
      const found = table(TABLES[1]).querySelector<HTMLAnchorElement>('a.chip.ol');
      expect(found).toBeTruthy();
      return found!;
    });
    await user.hover(tag);
    expect(await card(`Model ${tag.textContent}`)).toBeTruthy();

    const trace = rowsOf(TABLES[2])[0];
    await user.hover(link(trace));
    const t = await card(`Trace ${link(trace).getAttribute('href')!.split('=').pop()}`);
    expect(t.querySelector('.hc-h b')!.textContent).toBe(nameOf(trace));
    expect(within(t).getAllByRole('link').map((l) => [l.textContent, l.getAttribute('href')])).toEqual([
      ['Open beside the list', link(trace).getAttribute('href')], ['Open trace', link(trace).getAttribute('href')!.replace('#/traces?peek=', '#/traces/t/')],
    ]);
    // A trace a step of which failed names the step in its card, where a narrow row leaves the pill out.
    if (whyOf(trace)) expect(t.querySelector('.hc-rows')!.textContent).toContain('Failed step');

    const budget = rowsOf(TABLES[3])[0];
    await user.hover(link(budget));
    const b = await card(`Budget ${nameOf(budget)}`);
    expect(within(b).getByRole('link', { name: 'Open budget' }).getAttribute('href')).toBe(`#/budget/${nameOf(budget)}`);
    // The card says what the budget spent of its limit, the amounts the cell's tooltip starts with: the row's own
    // line may say what happens past the limit instead.
    const amounts = budget.querySelector('.hm-used')!.getAttribute('title')!.split(' used: ')[1];
    expect([b.querySelector('.hc-chips')!.textContent!.length > 0, amounts.startsWith(b.querySelector('.hc-chips')!.textContent!)]).toEqual([true, true]);
  });

  it("opens a trace beside the trace list from its name too: the name's own address, which a click follows and a new tab opens", async () => {
    const { user } = await renderSettled({ hash: '#/home', routes: demo });
    const a = link(rowsOf(TABLES[2])[0]);
    const to = a.getAttribute('href')!;
    expect(to).toMatch(/^#\/traces\?peek=[0-9a-f]+$/);
    // Nothing stands between the click and the address: the link is not cancelled, so a held key or the middle
    // button opens the same place in a new tab.
    const click = new MouseEvent('click', { bubbles: true, cancelable: true, metaKey: true });
    a.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(false);
    await user.click(a);
    await waitFor(() => expect(location.hash).toBe(to));
  });

  it('draws every name as a linked name of the kit, in the text font unless it is an id', async () => {
    await renderSettled({ hash: '#/home', routes: demo });
    for (const name of TABLES) {
      for (const r of rowsOf(name)) expect(link(r).className.split(' ')[0], `${name}: ${nameOf(r)}`).toBe('ent');
      for (const r of rowsOf(name)) expect(link(r).className, `${name}: ${nameOf(r)}`).not.toContain('mono');
    }
  });

  it('never cuts the pill after a name, and leaves it out of a row too narrow for the name and the pill', () => {
    expect(rule('.hm-why')).not.toMatch(/max-width|text-overflow|overflow:hidden/);
    expect(rule('.hm-why')).toContain('white-space:nowrap');
    // The name's line wraps and shows one row: a pill that does not fit beside the name is on the second row, out
    // of sight, and the name keeps the whole line. Only a name longer than the line itself is cut.
    const line = rule('.hm-grid .dtbl .dtbl-name');
    for (const part of ['flex-wrap:wrap', 'height:24px', 'overflow:hidden', 'max-width:none']) expect(line).toContain(part);
    expect(rule('.hm-grid .dtbl .dtbl-name > *')).toContain('height:24px');
    expect(rule('.hm-grid .dtbl .dtbl-n')).toContain('max-width:100%');
    // The table gives the name the room the other columns leave (max-width:0 in a cell as wide as the table leaves).
    expect(rule('.hm-grid .dtbl .dtbl-row > .dtbl-title')).toContain('max-width:0');
    // On a phone a row with a pill keeps its middle cells, which the kit's one-line row would drop for the pill: a
    // trace with a failed step shows its duration as every other trace does, and its pill where it still fits.
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toContain('.hm-grid .dtbl.brief .dtbl-row:has(.dtbl-after) > td:not(.dtbl-ic):not(.dtbl-aside):not(.dtbl-nil):not(.hide-phone){display:inline-flex}');
  });

  it('leaves the number\'s gutter and a tile\'s chevron to the kit, which now carries both, with no rule of its own', () => {
    const fs = nodeFs as { readFileSync(path: string, encoding: 'utf8'): string };
    const kit = (name: string) => fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // A brief table keeps a number at the right 14px clear of the words before it: "Claude Code" once ran into the
    // calls beside it. The rule is the kit's, for every brief table.
    expect(kit('datatable.css')).toContain('.dtbl.brief > * > tr > :is(th,td):not(.r) + :is(th,td).r{padding-left:14px}');
    expect(css).not.toContain(':is(th,td):not(.r) + :is(th,td).r');
    // A tile that is a link shows its chevron at rest at every width: the kit's rule too.
    expect(kit('cards.css')).toContain('.tile-l .go{margin-left:auto;color:var(--faint);transition:color 150ms var(--ease)}');
    expect(kit('cards.css')).not.toMatch(/\.tile[^{]*\.go\{[^}]*opacity/);
    expect(css).not.toContain('.go');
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

  it('sends fourteen requests of its own while the row shows: the row first, then the tiles, the callers, the operations and the traces, then the lists behind the Model column', async () => {
    // The demo has every step done, so its row hides before a test can count: an eval run is taken away.
    const open: FixtureRoute[] = [get('/admin/v1/eval/runs', { runs: [] }), ...demo];
    const { calls } = await renderSettled({ hash: '#/home', routes: open });
    expect(screen.getByRole('region', { name: 'Get started' })).toBeTruthy();
    expect(sent(calls)).toEqual([
      'GET /admin/v1/objects/vendor', 'GET /admin/v1/objects/model', 'GET /admin/v1/calls', 'GET /admin/v1/keys', 'GET /admin/v1/budgets', 'GET /admin/v1/eval/runs',
      'POST /admin/v1/query', 'GET /admin/v1/spend?by=caller', 'POST /admin/v1/query', 'GET /admin/v1/traces', ...MODELS,
    ]);
    expect(queries(calls).map((s) => s.by)).toEqual([undefined, ['operation']]);
  });

  it('sends eleven with the row hidden: the keys, the budgets and the newest call that went through, then the four, then the lists behind the Model column', async () => {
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
    expect(sent(calls)).toEqual(['GET /admin/v1/keys', 'GET /admin/v1/budgets', 'GET /admin/v1/calls', 'POST /admin/v1/query', 'GET /admin/v1/spend?by=caller', 'POST /admin/v1/query', 'GET /admin/v1/traces', ...MODELS]);
    // The one read of the calls asks for the newest that went through: it names the way to the sheet that sends one.
    expect(calls.filter((c) => c.path === '/admin/v1/calls').map((c) => c.query.toString())).toEqual(['status=ok&limit=1']);
    for (const name of TABLES) expect(rowsOf(name).length).toBeGreaterThan(0);
  });

  it('shows a person who is no admin no Agents table, and reads neither the keys nor the callers: twelve requests', async () => {
    const open: FixtureRoute[] = [signedInAs('read'), get('/admin/v1/eval/runs', { runs: [] }), ...demo];
    const { calls } = await renderSettled({ hash: '#/home', routes: open });
    expect(screen.queryByRole('region', { name: 'Agents' })).toBeNull();
    expect(screen.getByRole('table', { name: TABLES[1] })).toBeTruthy();
    expect(sent(calls)).toEqual([
      'GET /admin/v1/objects/vendor', 'GET /admin/v1/objects/model', 'GET /admin/v1/calls', 'GET /admin/v1/budgets', 'GET /admin/v1/eval/runs',
      'POST /admin/v1/query', 'POST /admin/v1/query', 'GET /admin/v1/traces', ...MODELS,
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
    const { calls } = await renderSettled({ hash: '#/home', routes: nothing });
    const block = screen.getByRole('region', { name: 'Last 24 hours' });
    expect(within(block).queryByRole('link')).toBeNull();
    // Each tile is its name and a dash. Why is said once for the four, beside the heading, and nowhere else on the page.
    expect(within(block).getAllByRole('group').map((g) => g.getAttribute('aria-label'))).toEqual(
      ['Spend', 'Calls', 'Error rate', 'p95 latency'].map((l) => `${l}, –`));
    expect(block.querySelector('.tile-d')).toBeNull();
    expect(block.querySelector('.blk-h .blk-sub')!.textContent).toBe('No calls yet');
    expect(document.querySelector('main')!.textContent!.match(/No calls/g)).toHaveLength(1);
    expect(within(block).queryByText('against the 24 hours before')).toBeNull();
    expect(screen.getByText('Nothing to list yet')).toBeTruthy();
    // The row above fills its next step, so the block offers that same step, in the step's words and to the
    // step's address, as an outline button beside the quiet link to the written quickstart: one next step on the page.
    const next = screen.getByRole('region', { name: 'Get started' }).querySelector<HTMLAnchorElement>('a.stepc.next')!;
    expect([next.querySelector('b')!.textContent, next.getAttribute('href')]).toEqual(['Add a vendor key', '#/vendors']);
    const empty = screen.getByText('Agents, operations, traces and budgets show here after the first call.').closest('.empty')!;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    const links = [...empty.querySelectorAll('a')];
    expect(links.map((a) => [a.textContent, a.className, a.getAttribute('href'), a.target])).toEqual([
      ['Add a vendor key', 'btn out sm', '#/vendors', ''],
      ['Read the quickstart', 'qlink', 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md', '_blank']]);
    for (const name of TABLES) expect(screen.queryByRole('table', { name })).toBeNull();
    // With no operation to list, the Model column's lists are not read.
    expect(calls.filter((c) => REGISTRY.includes(c.path))).toEqual([]);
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
    // The budget that blocks is red in its mark and its bar, and the line under the bar says what that does to
    // its calls; the cell's tooltip is the whole sentence.
    const row = rowsOf(TABLES[3])[0];
    const bar = within(row).getByRole('meter', { name: 'quota.caller.ci-deploy used' });
    expect([markOf(row), toneOf(row), bar.querySelector('i')!.className, bar.getAttribute('aria-valuenow'), row.querySelector('.hm-used-t')!.textContent,
      row.querySelector('.hm-used')!.getAttribute('title')]).toEqual(
      ['Blocking', 'fail', 'mtr-fill fail', '100', '100% of $50.00, blocked', '100% used: $50.00 of $50.00, blocking']);
    expect(valueOf(row, 3)).toBe('Jan 1');
  });

  it('says what a budget past its limit does to its calls, in the words and the colors of a quota on the Agents list', async () => {
    const budget = (name: string, used: number, spec: Record<string, unknown>, state: string, more: Record<string, unknown> = {}) => ({
      name, spec: { limit: 50, window: 'month', ...spec }, state, spent: 50 * used, limit: 50, used, bucket_counts: {}, resets_at: '2027-01-01T12:00:00Z', ...more,
    });
    const budgets = [
      // Past its limit: one that blocks, one that only watches, one that runs its calls on another model.
      budget('quota.caller.ci-deploy', 1.03, { hard: true, match: { caller: ['ci-deploy'] } }, 'exhausted'),
      budget('quota.caller.ide-assist', 1.3, { mode: 'observe', match: { caller: ['ide-assist'] } }, 'over'),
      budget('support-monthly', 1.1, { switch_to: 'small-1', match: { group: ['support'] } }, 'over'),
      // Counted in calls, and split by tenant: the limit is in the budget's own unit, and a split keeps its amounts.
      budget('metered-op', 1.2, { metric: 'calls', mode: 'observe', match: { operation: ['support.reply'] } }, 'over', { spent: 60 }),
      budget('tenant-cap', 1.05, { mode: 'observe', split_by: ['tenant'] }, 'over', { bucket_counts: { over: 1, ok: 2 } }),
    ];
    await renderSettled({ hash: '#/home', routes: withRoute('/admin/v1/budgets', { budgets }) });
    const lines = Object.fromEntries(rowsOf(TABLES[3]).map((r) => {
      const over = r.querySelector('.hm-used-t small > span');
      return [nameOf(r), [r.querySelector('.hm-used-t')!.textContent, over?.textContent, over?.className, within(r).getByRole('meter').querySelector('i')!.className]];
    }));
    expect(lines).toEqual({
      'quota.caller.ci-deploy': ['103% of $50.00, blocked', 'blocked', 'hm-over', 'mtr-fill fail'],
      'quota.caller.ide-assist': ['130% of $50.00, still calling', 'still calling', 'hm-over hm-through', 'mtr-fill warn'],
      'support-monthly': ['110% of $50.00, switched', 'switched', 'hm-over hm-through', 'mtr-fill warn'],
      'metered-op': ['120% of 50 calls, still calling', 'still calling', 'hm-over hm-through', 'mtr-fill warn'],
      'tenant-cap': ['105% $52.50 across 3 tenants, $50.00 each, still calling', 'still calling', 'hm-over hm-through', 'mtr-fill warn'],
    });
    // A budget under its limit says what it spent of it, and no word after.
    const under = budget('fake-a-monthly', 0.41, { match: { vendor: ['fake-a'] } }, 'ok');
    expect([usedLine(under as never), usedLine({ ...under, state: 'alert', used: 0.9, spent: 45 } as never)]).toEqual([{ text: '$20.50 of $50.00' }, { text: '$45.00 of $50.00' }]);
  });

  it("says a budget's reset day in the budget's time zone, in its row and in its card, wherever the browser is", async () => {
    const budget = (name: string, timezone: string | undefined, resets_at: string) => ({
      name, spec: { limit: 50, window: 'month', timezone, match: { vendor: ['fake-a'] } }, state: 'ok', spent: 5, limit: 50, used: 0.1, bucket_counts: {}, resets_at,
    });
    // Midnight of Jan 1 in each budget's zone. West of UTC the first two are still Dec 31 on the browser's clock,
    // and the third is Dec 31 on every clock but its own.
    const budgets = [budget('utc-monthly', 'UTC', '2027-01-01T00:00:00Z'), budget('plain-monthly', undefined, '2027-01-01T00:00:00Z'), budget('tokyo-monthly', 'Asia/Tokyo', '2026-12-31T15:00:00Z')];
    const tz = process.env.TZ;
    process.env.TZ = 'America/New_York';
    try {
      const { user } = await renderSettled({ hash: '#/home', routes: withRoute('/admin/v1/budgets', { budgets }) });
      const rows = rowsOf(TABLES[3]);
      expect(rows.map((r) => [nameOf(r), valueOf(r, 3)]).sort()).toEqual([['plain-monthly', 'Jan 1'], ['tokyo-monthly', 'Jan 1'], ['utc-monthly', 'Jan 1']]);
      const row = rows.find((r) => nameOf(r) === 'utc-monthly')!;
      await user.hover(link(row));
      const c = await card('Budget utc-monthly');
      expect(within(c).getByText('Resets').nextElementSibling!.textContent).toBe('Jan 1');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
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

  it("works out an operation's model from its own setting, its group's and the project's default, and draws a dash where none is set", async () => {
    const ops = { columns: [{ name: 'operation', kind: 'key' }, ...['cost_usd', 'calls', 'error_rate', 'fallback_rate'].map((name) => ({ name, kind: 'measure' }))],
      rows: ['own.op', 'grouped.op', 'default.op', 'family.op', 'unknown.op'].map((name, i) => ({ keys: [name], values: [9 - i, 50, 0, 0] })),
      totals: { keys: [], values: [35, 250, 0, 0] } };
    const object = (name: string, spec: unknown) => ({ name, version: 1, spec, updated_at: '2026-12-01T00:00:00Z', updated_by: 'ana@example.com' });
    const routes: FixtureRoute[] = [
      get('/admin/v1/objects/operation', [
        object('own.op', { group: 'support', type: 'chat', settings: { model: 'large-1' } }), object('grouped.op', { group: 'support', type: 'chat' }),
        object('default.op', { group: 'search', type: 'chat' }), object('family.op', { group: 'search', type: 'chat', settings: { model: 'large' } }),
      ]),
      get('/admin/v1/objects/group', [object('support', { settings: { model: 'small-1' } }), object('search', {})]),
      get('/admin/v1/objects/settings', [object('project', { defaults: { model: 'mid-1' } })]),
      get('/admin/v1/objects/family', [object('large', { current: 'large-1', models: ['large-1'] })]),
      ...nothing.map((r): FixtureRoute => (r.path === '/admin/v1/query' ? { ...r, reply: (req) => ({ body: (JSON.parse(req.body!) as QuerySpec).by ? ops : ZERO }) } : r)),
    ];
    await renderSettled({ hash: '#/home', routes });
    const cell = (r: HTMLElement) => r.children[2].querySelector('.dtbl-v')!;
    await waitFor(() => expect(rowsOf(TABLES[1]).map((r) => [nameOf(r), cell(r).textContent, cell(r).querySelector('a')?.getAttribute('href')])).toEqual([
      ['own.op', 'large-1', '#/models/large-1'], ['grouped.op', 'small-1', '#/models/small-1'], ['default.op', 'mid-1', '#/models/mid-1'],
      // A family is tagged as a family and opens the family's page; an operation the registry does not hold has the dash.
      ['family.op', 'large', '#/families/large'], ['unknown.op', '–', undefined],
    ]));
  });

  it('keeps the Operations table when the lists behind its Model column cannot be read: the cells have the dash', async () => {
    const ops = { columns: [{ name: 'operation', kind: 'key' }, ...['cost_usd', 'calls', 'error_rate', 'fallback_rate'].map((name) => ({ name, kind: 'measure' }))],
      rows: [{ keys: ['support.reply'], values: [9, 50, 0, 0] }], totals: { keys: [], values: [9, 50, 0, 0] } };
    const routes = nothing.map((r): FixtureRoute => (r.path === '/admin/v1/query' ? { ...r, reply: (req) => ({ body: (JSON.parse(req.body!) as QuerySpec).by ? ops : ZERO }) } : r));
    await renderSettled({ hash: '#/home', routes });
    await waitFor(() => expect(rowsOf(TABLES[1]).map((r) => [nameOf(r), r.children[2].querySelector('.dtbl-v')!.textContent])).toEqual([['support.reply', '–']]));
    expect(within(screen.getByRole('region', { name: 'Operations' })).queryByRole('button', { name: 'Try again' })).toBeNull();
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
