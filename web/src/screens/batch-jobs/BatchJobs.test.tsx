// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, oneCost, utcStamp, utcTime, utcWhen } from '../../lib/format';
import { PHONE } from '../../lib/usePhone';
import { recent } from '../../shell/recent';
import { statusOf } from '../../ui/status';
import { shortId } from './batch';
import { batchData, batchRoutes, fixtures, T0 } from './fixtures';

// sheet is the screen's stylesheet without its comments; no @types/node here, so the import is typed as what it uses.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/batch-jobs.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const NOW = new Date(T0 + 30 * 60_000);
const data = () => batchData(NOW);
const listCalls = (calls: { path: string; query: URLSearchParams }[]) => calls.filter((c) => c.path === '/admin/v1/batch/jobs');

// num reads a numeric attribute of the element with the test id.
const num = (testId: string, attr: string) => Number(screen.getByTestId(testId).getAttribute(attr));
// apex is a mark's tip: the first point of its triangle.
const apex = (testId: string) => Number(screen.getByTestId(testId).getAttribute('points')!.split(' ')[0].split(',')[0]);
const rightEdge = (testId: string) => num(testId, 'x') + num(testId, 'width');
// phone makes the window a phone's width.
const phone = () =>
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
const WHY = 'Escalated to sync, so the hedge tax was paid with no batch discount.';

describe('batch jobs', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('leaves out what the job\'s page says where the window has no room: the hedge tax and the ETA under 1280px, the lanes under 1152px', async () => {
    const w = windowOf(1280);
    renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    const has = (name: RegExp) => screen.queryByRole('columnheader', { name }) !== null;
    const shown = () => [/^Lanes/, /^Hedge tax/, /^ETA/].map(has);
    expect(shown()).toEqual([true, true, true]);
    w.resize(1279);
    expect(shown()).toEqual([true, false, false]);
    w.resize(1151);
    expect(shown()).toEqual([false, false, false]);
    // What the job cost, what it saved and when it is due stay at every width.
    expect([/^Cost/, /^Savings/, /^Deadline/].map(has)).toEqual([true, true, true]);
  });

  it('writes each column of amounts with one precision: the cost, the savings and the hedge tax', async () => {
    // One job cost under a cent, saved under a cent and paid a hedge tax under a cent: every row of each column
    // has that amount's decimals (the kit's costDecimals), so the digits end on one edge.
    const d = data();
    d.jobs[0] = { ...d.jobs[0], cost_usd: 0.0042, savings_usd: 0.0021, superseded_usd: 0.0015 };
    renderWithApp({ routes: batchRoutes(d, 50), hash: '#/batch' });
    await screen.findByText('38 of 100');
    const rows = [...screen.getByRole('table').querySelectorAll<HTMLElement>('tbody tr')];
    const column = (i: number) => rows.map((tr) => tr.children[i].querySelector('.dtbl-v')!.textContent);
    expect(column(5)).toEqual(d.jobs.map((j) => money(j.cost_usd, 4)));
    expect(column(5)[0]).toBe('$0.0042');
    expect(column(5)[1]).toBe('$0.9500');
    expect(rows.map((tr) => tr.children[5].querySelector('.chip')!.className)).toEqual(rows.map(() => 'chip nums'));
    expect(column(6)).toEqual(d.jobs.map((j) => (j.savings_usd < 0 ? `−${money(-j.savings_usd, 4)}` : money(j.savings_usd, 4))));
    expect(column(6)[1]).toBe('−$0.1100');
    expect(column(7)).toEqual(d.jobs.map((j) => money(j.superseded_usd, 4)));
  });

  it('the Batch tab of Calls opens the list', async () => {
    const d = data();
    const { user } = renderWithApp({ routes: batchRoutes(d), hash: '#/calls' });
    const tabs = within(await screen.findByRole('navigation', { name: 'Calls' }));
    await user.click(tabs.getByRole('link', { name: 'Batch' }));
    expect(window.location.hash).toBe('#/batch');

    const running = (await screen.findByText('38 of 100')).closest('tr')!;
    const [run, esc] = d.jobs;
    const cellOf = (tr: HTMLElement, i: number) => tr.children[i].querySelector('.dtbl-v')!.textContent;
    // The short id is the row's header cell and its link; the state is the kit's mark, named by statusOf's word.
    expect(within(running).getByRole('rowheader').textContent).toBe('8c0f5a17');
    expect(within(running).getByRole('link', { name: '8c0f5a17' }).getAttribute('href')).toBe(`#/batch/${run.id}`);
    expect(within(running).getByRole('img', { name: statusOf('running').word }).getAttribute('data-tone')).toBe(statusOf('running').tone);
    // The operation is a plain name that opens the operation, as in every list; the ETA is the short form.
    const op = within(running).getByRole('link', { name: 'catalog.tag' });
    expect([op.className, op.getAttribute('href')]).toEqual(['ent', '#/operations/catalog.tag']);
    expect(cellOf(running, 9)).toBe('16 min');
    for (const text of ['sync 30', 'batch 70', oneCost(run.cost_usd), oneCost(run.savings_usd), utcTime(run.deadline_at!, false)]) {
      expect(running.textContent).toContain(text);
    }
    expect(running.textContent!.indexOf('sync 30')).toBeLessThan(running.textContent!.indexOf('batch 70'));
    // The deadline is 3 h after a start at 10:20 UTC, and reads in UTC in any browser's zone. Every deadline has
    // one format, the date and the time, today's too: a column of them reads down as one.
    expect(cellOf(running, 8)).toBe(utcStamp(run.deadline_at!));
    expect(cellOf(running, 8)).toMatch(/^[A-Z][a-z]{2} \d+, 13:20$/);
    expect(cellOf(screen.getByText('support.reply').closest('tr')!, 8)).toBe(utcStamp(esc.deadline_at!));
    expect(cellOf(screen.getByText('support.reply').closest('tr')!, 8)).toMatch(/^[A-Z][a-z]{2} \d+, \d\d:\d\d$/);
    // The lanes are plain words. What the job cost, what it saved and its hedge tax are one job's amounts: each is
    // the kit's cost chip, at the right of its column as a call's cost is, with the digits of its column.
    expect(within(running).getByText('sync 30 · batch 70')).toBeTruthy();
    expect([...running.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual([run.cost_usd, run.savings_usd, run.superseded_usd].map(oneCost));
    expect(running.children[5].querySelector('.chip')).toBeTruthy();
    for (const i of [5, 6, 7]) expect(running.children[i].classList.contains('r'), String(i)).toBe(true);
    expect(document.querySelector('.bj [class*="lane-"]')).toBeNull();
    const escalated = screen.getByText('support.reply').closest('tr')!;
    expect(within(escalated).getByRole('img', { name: statusOf('completed').word }).getAttribute('data-tone')).toBe(statusOf('completed').tone);
    for (const text of ['50 of 50', oneCost(esc.cost_usd), oneCost(esc.superseded_usd)]) {
      expect(escalated.textContent).toContain(text);
    }
    // A job that cost more than sync has a loss: a true minus sign, in the failing tone. A saving has neither.
    const loss = within(escalated).getByText('−$0.1100').closest('.chip')!;
    expect(loss.className).toBe('chip fail nums');
    expect(loss.querySelector('svg')).toBeTruthy();
    expect(running.querySelector('.chip.fail')).toBeNull();
    for (const head of ['State', 'Job', 'Operation', 'Done', 'Lanes', 'Cost', 'Savings', 'Deadline (UTC)']) {
      expect(screen.getByRole('columnheader', { name: head })).toBeTruthy();
    }
    // A header's explanation is the kit's help mark after its name (the column's help), as on Calls: it opens on
    // focus and on a press too, not under a pointer only.
    for (const [head, help] of [['Hedge tax', 'Paid for late answers that lost to a faster lane'], ['ETA', 'Time left, projected from the rows done so far']]) {
      const th = screen.getAllByRole('columnheader').find((h) => h.textContent!.startsWith(head))!;
      const mark = th.querySelector<HTMLElement>('.dtbl-help .term')!;
      expect(document.getElementById(mark.getAttribute('aria-describedby')!)!.textContent).toBe(help);
      expect(th.querySelector('[title]')).toBeNull();
    }
    const bar = within(screen.getByRole('toolbar', { name: 'Batch jobs' }));
    expect(bar.getByRole('textbox', { name: 'Search jobs' })).toBeTruthy();
    expect(bar.getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(bar.getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(bar.getByRole('button', { name: /^Row height/ })).toBeTruthy();
    // Two of three jobs are in: the count says so, beside Load more.
    expect(screen.getByText('2 loaded')).toBeTruthy();
    // The header's one filled button is the one Calls and Traces have.
    const send = screen.getByRole('link', { name: 'Send a call' });
    expect(send.closest('.hdr-bar .acts')).toBeTruthy();
    expect([...document.querySelectorAll('.btn.pri')]).toEqual([send]);
  });

  it('has the field picker in its search: a pick writes the key, and Enter filters the list by it', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    await user.click(screen.getByRole('button', { name: 'Filter by a field' }));
    await user.click(within(screen.getByRole('menu', { name: 'Filter by a field' })).getByRole('menuitem', { name: /^State/ }));
    const search = screen.getByRole<HTMLInputElement>('textbox', { name: 'Search jobs' });
    expect([search.value, document.activeElement]).toEqual(['state:', search]);
    await user.type(search, 'running{Enter}');
    await vi.waitFor(() => expect(window.location.hash).toBe('#/batch?state=running'));
  });

  it('the scope switch opens the targets, and no second row of tabs is left', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    const scope = within(screen.getByRole('group', { name: 'Scope' }));
    expect(scope.getByRole('button', { name: 'Jobs' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByRole('link', { name: 'Targets' })).toBeNull(); // the sub-tabs row is gone
    expect(screen.queryByRole('group', { name: 'State' })).toBeNull(); // and so is the state switch
    await user.click(scope.getByRole('button', { name: 'Targets' }));
    expect(window.location.hash).toBe('#/batch-targets');
  });

  it('the state filter asks the list route', async () => {
    const { calls, user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    expect(listCalls(calls)[0].query.get('state')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const panel = within(await screen.findByRole('dialog', { name: 'Add filter' }));
    await user.selectOptions(panel.getByRole('combobox', { name: 'Field' }), 'state');
    await user.selectOptions(panel.getByRole('combobox', { name: 'Value' }), 'running');
    await user.click(panel.getByRole('button', { name: 'Add' }));
    expect(window.location.hash).toBe('#/batch?state=running');
    await vi.waitFor(() => expect(listCalls(calls).some((c) => c.query.get('state') === 'running')).toBe(true));
    await vi.waitFor(() => expect(screen.queryByText('support.reply')).toBeNull());
    expect(await screen.findByText('catalog.tag')).toBeTruthy();
    expect(screen.getByText('1 batch job')).toBeTruthy();

    // The filter is a chip; removing it shows every job again.
    const chip = `Remove filter: State is ${statusOf('running').word}`;
    await user.click(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: chip }));
    expect(window.location.hash).toBe('#/batch');
    expect(await screen.findByText('support.reply')).toBeTruthy();
  });

  it('an old link with a state opens filtered; a state no job can be in is not asked for, and matches no job', async () => {
    const { calls } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch?state=completed' });
    await screen.findByText('50 of 50');
    expect(listCalls(calls)[0].query.get('state')).toBe('completed');
    expect(screen.getByRole('button', { name: `Remove filter: State is ${statusOf('completed').word}` })).toBeTruthy();
    cleanup();

    const again = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch?state=bogus' });
    // The list is the filtered one with no job, not every job; older jobs are not offered, as none would match.
    expect(await screen.findByText('No batch jobs match')).toBeTruthy();
    expect(listCalls(again.calls)[0].query.get('state')).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove filter: State is bogus' })).toBeTruthy();
    expect((screen.getByRole('textbox', { name: 'Search jobs' }) as HTMLInputElement).value).toBe('');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    await again.user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await screen.findByText('38 of 100');
    // Typed in the search field, the same state is refused with the reason, and the jobs stay.
    await again.user.type(screen.getByRole('textbox', { name: 'Search jobs' }), 'state:bogus{Enter}');
    expect((await screen.findByRole('alert')).textContent).toMatch(/^State takes /);
    expect(screen.getByText('38 of 100')).toBeTruthy();
  });

  it('the operation filter asks the list route, also when it is typed into the search field', async () => {
    const { calls, user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    await user.type(screen.getByRole('textbox', { name: 'Search jobs' }), 'operation:support.reply{Enter}');
    expect(window.location.hash).toBe('#/batch?operation=support.reply');
    await vi.waitFor(() => expect(listCalls(calls).at(-1)!.query.get('operation')).toBe('support.reply'));
    await vi.waitFor(() => expect(screen.queryByText('catalog.tag')).toBeNull());
    expect(await screen.findByText('50 of 50')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Remove filter: Operation is support.reply' })).toBeTruthy();
    expect((screen.getByRole('textbox', { name: 'Search jobs' }) as HTMLInputElement).value).toBe('');
  });

  it('the search help offers the one typed form the route takes', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    const help = await screen.findByRole('dialog', { name: 'Search help' });
    expect([...help.querySelectorAll('dt')].map((t) => t.textContent)).toEqual(['key:value']);
  });

  it('the search narrows the loaded jobs, stays in the address and is not sent to the server', async () => {
    const { calls, user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    await user.type(screen.getByRole('textbox', { name: 'Search jobs' }), 'catalog');
    await vi.waitFor(() => expect(window.location.hash).toBe('#/batch?q=catalog'));
    await vi.waitFor(() => expect(screen.queryByText('support.reply')).toBeNull());
    expect(screen.getByText('catalog.tag')).toBeTruthy();
    expect(screen.getByText('1 of 2 loaded')).toBeTruthy();
    expect(listCalls(calls).every((c) => c.query.get('q') === null)).toBe(true);
  });

  it('a search that matches no loaded job offers the next page', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch?q=docs' });
    const box = (await screen.findByText('No job matches yet')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Only the newest 2 are loaded, so an older job may still match.');
    expect(within(box).getByRole('link', { name: 'Clear filters' }).getAttribute('href')).toBe('#/batch');
    // It stands in the list's place, centred as every list's empty state is, not under the table's header.
    expect(box.parentElement!.className).toBe('lbody');
    expect(screen.queryByRole('table', { name: 'Batch jobs' })).toBeNull();
    // One button, the older jobs, outlined: the page's filled one is the header's "Send a call".
    const more = within(box).getByRole('button', { name: 'Search older rows' });
    expect(more.className).toBe('btn out');
    expect(box.querySelectorAll('.btn')).toHaveLength(1);
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Send a call']);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    await user.click(more);
    expect(await screen.findByText('docs.summarize')).toBeTruthy();
    expect(screen.queryByText('catalog.tag')).toBeNull();
    expect(screen.getByText('1 of 3 batch jobs')).toBeTruthy();
  });

  it('a filter that matches nothing offers to clear it', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch?state=draft' });
    const box = (await screen.findByText('No batch jobs match')).closest('.empty') as HTMLElement;
    expect(screen.queryByRole('table', { name: 'Batch jobs' })).toBeNull();
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    expect(window.location.hash).toBe('#/batch');
    expect(await screen.findByText('38 of 100')).toBeTruthy();
  });

  it('the columns menu hides a column and remembers it; the state and the job always show', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const hedge = await screen.findByRole('checkbox', { name: 'Hedge tax' });
    expect((screen.getByRole('checkbox', { name: 'State' }) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole('checkbox', { name: 'Job' }) as HTMLInputElement).disabled).toBe(true);
    await user.click(hedge);
    expect(screen.queryByRole('columnheader', { name: 'Hedge tax' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:batch-jobs')).toContain('hedge');
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
  });

  it('load more passes the cursor', async () => {
    const { calls, user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    expect(screen.queryByText('docs.summarize')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('docs.summarize')).toBeTruthy();
    expect(listCalls(calls).at(-1)!.query.get('cursor')).toBe('2');
    expect(screen.getByText('catalog.tag')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it("the demo serves its three jobs on one page, with no next cursor: nothing more exists, so no Load more stands under them", async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/batch' });
    // The demo's jobs run operations of its registry, so each job's link opens an operation that is there.
    expect(await screen.findByText('support.draft')).toBeTruthy();
    expect(screen.getByText('support.classify')).toBeTruthy();
    // The footer counts them as the whole list, not as the part loaded so far.
    expect(document.querySelector('.lbody-foot')!.textContent).toBe('3 batch jobs');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(listCalls(calls)).toHaveLength(1);
    cleanup();
    // A page size of its own still pages, for a test of Load more: one job, then the next from the cursor.
    const paged = renderWithApp({ routes: batchRoutes(data(), 1), hash: '#/batch' });
    await screen.findByText('38 of 100');
    expect(screen.getByText('1 loaded')).toBeTruthy();
    await paged.user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByText('2 loaded');
    expect(listCalls(paged.calls).at(-1)!.query.get('cursor')).toBe('1');
  });

  it('the job page shows the money line and the escalation', async () => {
    const d = data();
    const esc = d.escalated;
    const { user } = renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${esc.job.id}` });
    const line = await screen.findByTestId('money-line');
    for (const [label, usd] of [['Cost', '$0.9500'], ['Sync equivalent', '$0.8400'], ['Savings', '−$0.1100'], ['Hedge tax', '$0.1100']] as const) {
      expect(within(line).getByText(label).parentElement!.textContent).toContain(usd);
    }
    // The loss is in the failing tone, and only it: the Savings tile's number takes the kit tile's tone.
    expect([...line.querySelectorAll('.tile')].map((t) => t.querySelector('.tile-v')!.className)).toEqual(['tile-v', 'tile-v', 'tile-v fail', 'tile-v']);
    // The four tiles are even: each says under its number what the number is.
    expect([...line.querySelectorAll('.tile')].map((t) => t.querySelector('.tile-d')?.textContent)).toEqual([
      'What the rows cost on the lanes they ran', 'What every row would have cost on sync', 'Sync equivalent minus cost', 'Paid for late answers that lost to a faster lane',
    ]);
    // The title is what the job runs, and the id stands beside it as the chip that copies it.
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(esc.job.operation);
    expect(document.querySelector('.hdr a.crumb')!.getAttribute('href')).toBe('#/batch');
    // The whole id is a chip that copies it. The state is said once, in the header, as the kit's mark and word.
    const hdr = within(document.querySelector('.hdr') as HTMLElement);
    const chip = hdr.getByRole('button', { name: `Copy the id ${esc.job.id}` });
    await user.click(chip);
    expect(await navigator.clipboard.readText()).toBe(esc.job.id);
    // The chip shows the id's last eight characters, the short id the line over the title and the list's Job column
    // write. jsdom lays nothing out, so the sheet says it: the kit's chip keeps an id's last four letters whole, and
    // here the part before them is four letters wide and shows its end.
    expect(document.querySelector('.crumb-here')!.textContent).toBe(shortId(esc.job.id));
    expect(chip.querySelector('.idchip-z')!.textContent).toBe(shortId(esc.job.id).slice(-4));
    expect(chip.querySelector('.idchip-a')!.textContent!.slice(-4)).toBe(shortId(esc.job.id).slice(0, 4));
    expect(chip.querySelector('.idchip-v')!.getAttribute('title')).toBe(esc.job.id);
    expect(await sheet()).toContain('.bj .hdr-bar > .idchip.mid .idchip-a{flex:none;display:flex;justify-content:flex-end;width:calc(4ch - .04em);text-overflow:clip}');
    const done = statusOf('completed');
    expect(hdr.getByText(done.word).closest('[data-tone]')!.getAttribute('data-tone')).toBe(done.tone);
    const info = document.querySelector('.bj-info') as HTMLElement;
    expect(info.textContent).not.toContain(done.word);
    // The operation is a tag that opens the operation.
    expect(within(info).getByRole('link', { name: esc.job.operation }).className).toContain('chip');
    // Who made it is the record's chip too, with its icon, as the operation beside it is.
    const by = within(info).getByRole('link', { name: esc.job.created_by });
    expect([by.className, !!by.querySelector('svg'), by.parentElement!.textContent]).toEqual(['chip ol', true, `By ${esc.job.created_by}`]);
    // The lane and the deadline, in UTC and said so: the job started at 10:00 UTC and had 6 minutes.
    expect(info.textContent).toContain('Lanes sync 50');
    expect(within(info).getByText('sync 50').className).toBe('bj-lanes');
    expect(info.textContent).toContain(`Deadline ${utcStamp(esc.job.deadline_at!)} UTC`);
    expect(utcStamp(esc.job.deadline_at!)).toMatch(/^[A-Z][a-z]{2} \d+, 10:06$/);
    // The job's calls are a button of the header, not words in this line.
    expect(within(info).queryByText('Calls of this job')).toBeNull();

    const [batch, sync] = esc.chunks;
    const batchBar = `bar-${batch.id}`;
    const syncBar = `bar-${sync.id}`;
    await screen.findByTestId(batchBar);
    // The chart sits in the kit's chart card. A bar is told by its words, "fake-a@batch": both lanes are one colour.
    const card = screen.getByRole('region', { name: 'Timeline' });
    expect(card.className).toContain('cc');
    expect(card.contains(screen.getByTestId(batchBar))).toBe(true);
    expect(screen.getByTestId(batchBar).getAttribute('data-lane')).toBe('batch');
    expect(screen.getByTestId(syncBar).getAttribute('data-lane')).toBe('sync');
    expect(screen.getByTestId(batchBar).getAttribute('class')).toBe(screen.getByTestId(syncBar).getAttribute('class'));
    expect([...card.querySelectorAll('svg text.bj-label')].map((t) => t.textContent)).toEqual(['fake-a@batch, 50 rows', 'fake-a@sync, 50 rows']);
    expect([...within(card).getByRole('list', { name: 'Legend' }).querySelectorAll('li')].map((li) => li.textContent)).toEqual(['Cancel point', 'Last moment', 'Deadline']);
    expect(screen.getByTestId(batchBar).querySelector('title')!.textContent).toContain('fake-a@batch');
    expect(screen.getByTestId(batchBar).querySelector('title')!.textContent).toContain('50 rows');

    const cancel = apex('mark-cancel_point-0');
    expect(screen.queryByTestId('mark-cancel_point-1')).toBeNull();
    expect(rightEdge(batchBar)).toBeCloseTo(cancel, 3);
    expect(num(syncBar, 'x')).toBeGreaterThanOrEqual(cancel - 0.001);
    expect(apex('mark-last_moment-0')).toBeGreaterThan(cancel);
    const deadline = num('deadline', 'x1');
    expect(deadline).toBeGreaterThan(rightEdge(batchBar));
    expect(deadline).toBeGreaterThan(rightEdge(syncBar));
    expect(screen.getByTestId('mark-cancel_point-0').getAttribute('class')).toContain('mark-cancel_point');
    expect(screen.getByTestId('mark-last_moment-0').getAttribute('class')).toContain('mark-last_moment');

    const counts = screen.getByTestId('counts');
    // The rows done are said once, and each state by the kit's word for it.
    expect(counts.textContent).toContain('50 of 50 rows done');
    expect(counts.textContent!.match(/50 of 50/g)).toHaveLength(1);
    expect([...counts.querySelectorAll('.bj-state')].map((el) => el.textContent)).toEqual(['Queued 0', 'Running 0', 'Succeeded 50', 'Failed 0', 'Canceled 0']);
    // No row failed, so nothing is red.
    expect(counts.querySelector('.bad')).toBeNull();

    const events = within(screen.getByRole('table', { name: 'Events' }));
    const escalated = events.getByText('Escalated').closest('tr')!;
    expect(escalated.textContent).toContain(`From fake-a@batch · To fake-a@sync · Estimate ${oneCost(0.84)}`);
    expect(escalated.textContent).toContain(shortId(batch.id));
    // A kind is in words, as a sentence starts, not the event's own name in the code font.
    const kinds = events.getAllByRole('row').slice(1).map((r) => r.children[1].querySelector('.dtbl-v')!.textContent);
    expect(kinds).toEqual(['Created', 'Started', 'Planned', 'Submitted', 'Cancel ahead', 'Escalated', 'Ingested', 'Completed']);
    expect(events.getByText('Cancel ahead').closest('td')!.className).not.toContain('mono');
    // The times are UTC, as the lists write them, and the column says so.
    expect(events.getByRole('columnheader', { name: 'Time (UTC)' })).toBeTruthy();
    expect(escalated.children[0].textContent).toBe(utcWhen(esc.events[5].at, NOW));
    expect(escalated.children[0].textContent).toBe('10:04:00');
  });

  it('a job of another day keeps the seconds of its events: steps seconds apart do not read as one minute', async () => {
    const d = data();
    const esc = d.escalated;
    // The job ran yesterday, and two of its events are 40 seconds apart in one minute.
    const at = (kind: string, iso: string) => {
      esc.events.find((e) => e.kind === kind)!.at = iso;
    };
    at('planned', '2026-11-25T10:00:05Z');
    at('submitted', '2026-11-25T10:00:45Z');
    vi.setSystemTime(new Date(NOW.getTime() + 24 * 3_600_000));
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${esc.job.id}` });
    const events = within(await screen.findByRole('table', { name: 'Events' }));
    const timeOf = (kind: string) => events.getByText(kind).closest('tr')!.children[0].textContent;
    expect([timeOf('Planned'), timeOf('Submitted'), timeOf('Escalated')]).toEqual(['Nov 25, 10:00:05', 'Nov 25, 10:00:45', 'Nov 25, 10:04:00']);
  });

  it("draws the rows done as the kit's Progress, in the list and on the job's page, with no bar of its own", async () => {
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: '#/batch' });
    const running = (await screen.findByText('38 of 100')).closest('tr')!;
    // The kit's bar: a progressbar a screen reader hears as "Rows done", 38 of 100, beside the same numbers in words.
    const bar = within(running).getByRole('progressbar', { name: 'Rows done' });
    expect(bar.className).toBe('prog bj-prog');
    expect([bar.getAttribute('aria-valuenow'), bar.getAttribute('aria-valuemax')]).toEqual(['38', '100']);
    expect((bar.firstElementChild as HTMLElement).style.width).toBe('38%');
    expect(bar.parentElement!.className).toBe('bj-done');
    expect(document.querySelector('.bj-track, .bj-fill')).toBeNull();
    cleanup();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.running.job.id}` });
    const counts = await screen.findByTestId('counts');
    expect(within(counts).getByRole('progressbar', { name: 'Rows done' }).getAttribute('aria-valuenow')).toBe('38');
    // The sheet lays the bar out beside its count and hides it in a phone row; the track and the fill are the kit's.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/batch-jobs.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).not.toMatch(/bj-track|bj-fill|var\(--track\)/);
    expect(css).toContain('.bj .dtbl .bj-done > .bj-prog{display:none}');
    // In the list every bar has one length, whatever the count beside it says: the counts start at one edge.
    expect(css).toContain('.bj .dtbl .bj-done > .bj-prog{flex:0 0 56px;min-width:0}');
  });

  it("keeps a row on one line with the columns' own nowrap, and an event's detail free to wrap", async () => {
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: '#/batch' });
    const running = (await screen.findByText('38 of 100')).closest('tr')!;
    // The kit's class for a nowrap column, on every cell of a job's row.
    expect([...running.children].every((cell) => cell.classList.contains('dtbl-nw'))).toBe(true);
    expect(running.children.length).toBe(10);
    cleanup();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.running.job.id}` });
    const event = within(await screen.findByRole('table', { name: 'Events' })).getAllByRole('row')[1];
    // An event stays on one line but for its detail, the last cell, which wraps.
    expect([...event.children].map((cell) => cell.classList.contains('dtbl-nw'))).toEqual([true, true, true, true, false]);
    // No rule of the sheet finds a table by its name to say so.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/batch-jobs.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).not.toMatch(/\[aria-label=[^{]*\{[^}]*white-space:nowrap/);
  });

  it('a failed row count is red only above zero', async () => {
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.running.job.id}` });
    const counts = await screen.findByTestId('counts');
    expect(counts.textContent!.match(/38 of 100/g)).toHaveLength(1);
    expect([...counts.querySelectorAll('.bad')].map((el) => el.textContent)).toEqual(['Failed 2']);
    cleanup();

    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.escalated.job.id}` });
    expect((await screen.findByTestId('counts')).querySelector('.bad')).toBeNull();
  });

  it('a phone keeps the one table, which the kit draws as two-line rows', async () => {
    phone();
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: '#/batch' });
    const table = await screen.findByRole('table', { name: 'Batch jobs' });
    expect(screen.queryByRole('list', { name: 'Batch jobs' })).toBeNull();
    expect(within(table).getByRole('link', { name: '8c0f5a17' }).getAttribute('href')).toBe(`#/batch/${d.jobs[0].id}`);
    // The row keeps what the old phone card held; these four are left to a wider screen.
    // A header with an explanation holds it in a mark after its word, so the word is read by itself.
    const word = (h: Element) => {
      const own = h.cloneNode(true) as Element;
      own.querySelectorAll('.dtbl-help').forEach((m) => m.remove());
      return own.textContent;
    };
    expect([...table.querySelectorAll('thead th.hide-phone')].map(word)).toEqual(['Lanes', 'Savings', 'Hedge tax', 'ETA']);
    // A row's second line is the operation, the rows done and the deadline: its label is the word alone, so the
    // line does not wrap, and the list's footer says the zone.
    const running = within(table).getByRole('link', { name: '8c0f5a17' }).closest('tr')!;
    expect([...running.querySelectorAll('.dtbl-named > .dtbl-lbl')].map((l) => l.textContent)).toEqual(['Done', 'Deadline']);
    expect(running.textContent).toContain('13:20');
    expect(screen.getByText('Times in UTC')).toBeTruthy();
  });

  it('a phone keeps the events table, which the kit draws as two-line rows', async () => {
    phone();
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.escalated.job.id}` });
    const events = within(await screen.findByRole('table', { name: 'Events' }));
    expect(screen.queryByRole('list', { name: 'Events' })).toBeNull();
    expect(events.getAllByRole('rowheader')).toHaveLength(8);
    const escalated = events.getByText('Escalated').closest('tr')!;
    expect(escalated.textContent).toContain('50');
    expect(escalated.textContent).toContain(`From fake-a@batch · To fake-a@sync · Estimate ${oneCost(0.84)}`);
  });

  it('a job with no event yet says so and offers a refresh', async () => {
    const d = data();
    const id = d.running.job.id;
    const quiet: FixtureRoute = { method: 'GET', path: `/admin/v1/batch/jobs/${id}/explain`, reply: () => ({ body: { ...d.running, events: [] } }) };
    renderWithApp({ routes: [quiet, ...batchRoutes(d)], hash: `#/batch/${id}` });
    const box = (await screen.findByText('No events yet')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('The job writes one as it plans, submits and finishes its chunks.');
    expect(within(box).getByRole('button', { name: 'Refresh' })).toBeTruthy();
  });

  it('a job that has sent no rows says so in the chart card', async () => {
    const d = data();
    const id = d.running.job.id;
    const bare: FixtureRoute = { method: 'GET', path: `/admin/v1/batch/jobs/${id}/explain`, reply: () => ({ body: { ...d.running, chunks: [] } }) };
    renderWithApp({ routes: [bare, ...batchRoutes(d)], hash: `#/batch/${id}` });
    const card = await screen.findByRole('region', { name: 'Timeline' });
    // The kit's empty state: only the job sending rows fills the chart, so it offers no step.
    expect([...card.querySelector('.empty')!.children].map((el) => [el.className, el.textContent])).toEqual([
      ['empty-i', ''],
      ['empty-t', 'No chunks yet'],
      ['empty-b', 'Each chunk shows here from submit to end once the job has sent its first rows.'],
    ]);
    expect(card.querySelector('svg[role="img"]')).toBeNull();
  });

  it('opens the timeline large, with its chunks as a table, and gives the focus back', async () => {
    const d = data();
    const { user } = renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.escalated.job.id}` });
    const card = await screen.findByRole('region', { name: 'Timeline' });
    const expand = within(card).getByRole('button', { name: 'Expand Timeline' });
    await user.click(expand);
    const large = screen.getByRole('dialog', { name: 'Timeline' });
    expect(within(large).getByRole('img', { name: 'Chunks over time, in UTC' })).toBeTruthy();
    // What a bar says on hover is a row here: its target, the vendor's model, its rows, its start, its end and its marks.
    const table = within(large).getByRole('table', { name: 'Chunks' });
    expect(within(large).getAllByRole('table')).toHaveLength(1);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Target', 'Vendor model', 'Rows', 'Start (UTC)', 'End (UTC)', 'Marks']);
    const cells = (tr: HTMLElement) => [...tr.children].map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
    const [batch, sync] = within(table).getAllByRole('row').slice(1).map(cells);
    expect([batch[0], batch[2], batch[4], batch[5]]).toEqual(['fake-a@batch', '50', '10:03:00', 'Cancel point 10:03:00, Last moment 10:04:00']);
    expect(sync[0]).toBe('fake-a@sync');
    // The deadline is the table's last line, for a reader who has the table and not the plot.
    expect(within(table).getByText('Deadline 10:06:00 UTC')).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Timeline' })).toBeNull();
    expect(document.activeElement).toBe(expand);
  });

  it('a job with no chunk has no timeline to open', async () => {
    const d = data();
    const id = d.running.job.id;
    const bare: FixtureRoute = { method: 'GET', path: `/admin/v1/batch/jobs/${id}/explain`, reply: () => ({ body: { ...d.running, chunks: [] } }) };
    renderWithApp({ routes: [bare, ...batchRoutes(d)], hash: `#/batch/${id}` });
    await screen.findByRole('region', { name: 'Timeline' });
    expect(screen.queryByRole('button', { name: 'Expand Timeline' })).toBeNull();
  });

  it('says why savings are below zero when the hedge tax was paid', async () => {
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.escalated.job.id}` });
    await screen.findByTestId('money-line');
    // The kit's note line, not a paragraph of the screen's own.
    expect(screen.getByText(WHY).closest('p')!.classList.contains('note')).toBe(true);
    cleanup();

    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.completed.job.id}` });
    await screen.findByTestId('money-line');
    expect(screen.queryByText(WHY)).toBeNull();
  });

  it('an unknown job says so and links to every job', async () => {
    const id = '00000000-0000-7000-8000-000000000000';
    renderWithApp({ routes: batchRoutes(data()), hash: `#/batch/${id}` });
    // The kit's missing state, as a missing call and trace have it: an icon, a title with no period, a sentence and
    // the one filled button, back to the list.
    const box = (await screen.findByText('No batch job with this id')).closest('.empty') as HTMLElement;
    expect(box.hasAttribute('data-gone')).toBe(true);
    expect(box.querySelector('.empty-i')).toBeTruthy();
    const back = within(box).getByRole('link', { name: 'Back to Batch jobs' });
    expect(back.getAttribute('href')).toBe('#/batch');
    expect(back.className).toContain('pri');
    expect(screen.queryByRole('link', { name: 'All jobs' })).toBeNull();
    expect(screen.getByText('The id in the address matches no job on this server.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Copy the id/ })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Batch job' })).toBeTruthy();
    // A job that is not there is no page to come back to: Search does not list it under Recently viewed.
    await waitFor(() => expect(recent('demo', 'ana@example.com')).toEqual([]));
    expect(screen.queryByText(/not found/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('the demo jobs that ran have events', async () => {
    const d = data();
    expect(d.running.events.map((e) => e.kind)).toEqual(['created', 'started', 'planned', 'submitted']);
    expect(d.completed.events.map((e) => e.kind)).toEqual(['created', 'started', 'planned', 'submitted', 'completed']);
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.running.job.id}` });
    const events = within(await screen.findByRole('table', { name: 'Events' }));
    expect(events.getByText('Vendor batch batch_demo_0002')).toBeTruthy();
    expect(screen.queryByText('No events yet')).toBeNull();
  });

  it('the job page links to its calls', async () => {
    const d = data();
    const id = d.escalated.job.id;
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${id}` });
    const link = await screen.findByRole('link', { name: 'Calls of this job' });
    // The link names its range, All time: a job older than the call list's last 24 hours still lists its calls.
    expect(link.getAttribute('href')).toBe(`#/calls?job_id=${id}&range=all`);
    // It is an outline button of the page's header, beside Refresh: a link a person sees as one.
    expect(link.classList.contains('btn')).toBe(true);
    expect(link.closest('.hdr')).toBeTruthy();
    expect(link.closest('.bj-info')).toBeNull();
  });

  it('explain not built', async () => {
    const d = data();
    const id = d.escalated.job.id;
    const notBuilt: FixtureRoute = {
      method: 'GET',
      path: `/admin/v1/batch/jobs/${id}/explain`,
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'batch explain is not built yet' } } }),
    };
    renderWithApp({ routes: [notBuilt, ...batchRoutes(d)], hash: `#/batch/${id}` });
    // One wording for a part a server has not built, in the kit's note line.
    const note = await screen.findByText('The timeline and the events are not on this server yet.');
    expect(note.closest('p')!.classList.contains('note')).toBe(true);
    expect(screen.queryByRole('region', { name: 'Timeline' })).toBeNull();
    expect(screen.getByTestId('money-line').textContent).toContain(oneCost(0.95));
    expect(screen.getByTestId('counts').textContent).toContain('50 of 50 rows done');
    expect(screen.queryByText('batch explain is not built yet')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.queryByTestId('deadline')).toBeNull();
    expect(screen.queryByRole('table', { name: 'Events' })).toBeNull();
  });

  it('an empty list says how jobs are made and links the batch guide', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/batch/jobs', reply: () => ({ body: { jobs: [] } }) };
    renderWithApp({ routes: [empty], hash: '#/batch' });
    const box = (await screen.findByText('No batch jobs yet')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Jobs are created with bobr batch submit, the API or an SDK.');
    expect(box.querySelector('.empty-i')).toBeTruthy();
    // The one action of the state is the filled one.
    const guide = within(box).getByRole('link', { name: 'Read how to send a batch' });
    expect(guide.getAttribute('href')).toMatch(/docs\/batch\.md$/);
    expect(guide.className).toContain('pri');
    expect(box.querySelectorAll('.btn')).toHaveLength(1);
    expect(screen.queryByRole('link', { name: 'Send a call' })).toBeNull();
    expect(within(box).queryAllByRole('button')).toHaveLength(0);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });
});
