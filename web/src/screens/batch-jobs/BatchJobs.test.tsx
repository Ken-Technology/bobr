// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, timeOfDay } from '../../lib/format';
import { PHONE } from '../../lib/usePhone';
import { recent } from '../../shell/recent';
import { statusOf } from '../../ui/status';
import { shortId } from './batch';
import { batchData, batchRoutes, T0 } from './fixtures';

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
    // The operation is a tag that opens the operation; the ETA is the short form.
    expect(within(running).getByRole('link', { name: 'catalog.tag' }).className).toContain('chip');
    expect(cellOf(running, 9)).toBe('16 min');
    for (const text of ['sync 30', 'batch 70', money(run.cost_usd), money(run.savings_usd), timeOfDay(run.deadline_at!).slice(0, 5)]) {
      expect(running.textContent).toContain(text);
    }
    expect(running.textContent!.indexOf('sync 30')).toBeLessThan(running.textContent!.indexOf('batch 70'));
    const escalated = screen.getByText('support.reply').closest('tr')!;
    expect(within(escalated).getByRole('img', { name: statusOf('completed').word }).getAttribute('data-tone')).toBe(statusOf('completed').tone);
    for (const text of ['50 of 50', money(esc.cost_usd), money(esc.savings_usd), money(esc.superseded_usd)]) {
      expect(escalated.textContent).toContain(text);
    }
    for (const head of ['State', 'Job', 'Operation', 'Done', 'Lanes', 'Cost', 'Savings', 'Hedge tax', 'Deadline', 'ETA']) {
      expect(screen.getByRole('columnheader', { name: head })).toBeTruthy();
    }
    const bar = within(screen.getByRole('toolbar', { name: 'Batch jobs' }));
    expect(bar.getByRole('textbox', { name: 'Search jobs' })).toBeTruthy();
    expect(bar.getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(bar.getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(bar.getByRole('button', { name: /^Row height/ })).toBeTruthy();
    // Two of three jobs are in: the count says so, beside Load more.
    expect(screen.getByText('2 batch jobs loaded')).toBeTruthy();
    // Nothing can be created here, so no button is the filled one.
    expect(document.querySelector('.btn.pri')).toBeNull();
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
    expect(screen.getByText('1 of 2 batch jobs loaded')).toBeTruthy();
    expect(listCalls(calls).every((c) => c.query.get('q') === null)).toBe(true);
  });

  it('a search that matches no loaded job offers the next page', async () => {
    const { user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch?q=docs' });
    const box = (await screen.findByText('No job matches yet')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Only the newest 2 are loaded, so an older job may still match.');
    expect(within(box).getByRole('link', { name: 'Clear filters' }).getAttribute('href')).toBe('#/batch');
    await user.click(within(box).getByRole('button', { name: 'Load more' }));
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

  it('the job page shows the money line and the escalation', async () => {
    const d = data();
    const esc = d.escalated;
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${esc.job.id}` });
    const line = await screen.findByTestId('money-line');
    for (const [label, usd] of [['Cost', 0.95], ['Sync equivalent', 0.84], ['Savings', -0.11], ['Hedge tax', 0.11]] as const) {
      expect(within(line).getByText(label).parentElement!.textContent).toContain(money(usd));
    }
    expect(screen.getByRole('heading', { name: '7d2e6b05' })).toBeTruthy();
    expect(document.querySelector('.hdr a.crumb')!.getAttribute('href')).toBe('#/batch');
    // The whole id is a chip that copies it. The state is said once, in the header, as the kit's mark and word.
    const hdr = within(document.querySelector('.hdr') as HTMLElement);
    expect(hdr.getByRole('button', { name: `Copy the id ${esc.job.id}` })).toBeTruthy();
    const done = statusOf('completed');
    expect(hdr.getByText(done.word).closest('[data-tone]')!.getAttribute('data-tone')).toBe(done.tone);
    const info = document.querySelector('.bj-info') as HTMLElement;
    expect(info.textContent).not.toContain(done.word);
    // The operation is a tag that opens the operation.
    expect(within(info).getByRole('link', { name: esc.job.operation }).className).toContain('chip');

    const [batch, sync] = esc.chunks;
    const batchBar = `bar-${batch.id}`;
    const syncBar = `bar-${sync.id}`;
    await screen.findByTestId(batchBar);
    expect(screen.getByTestId(batchBar).getAttribute('class')).toContain('lane-batch');
    expect(screen.getByTestId(syncBar).getAttribute('class')).toContain('lane-sync');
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
    expect(counts.textContent).toContain('50 of 50 rows done');
    expect(counts.textContent).toContain('50 succeeded');

    const events = within(screen.getByRole('table', { name: 'Events' }));
    const escalated = events.getByText('escalated').closest('tr')!;
    expect(escalated.textContent).toContain(`From fake-a@batch · To fake-a@sync · Estimate ${money(0.84)}`);
    expect(escalated.textContent).toContain(shortId(batch.id));
    const kinds = events.getAllByRole('row').slice(1).map((r) => r.children[1].querySelector('.dtbl-v')!.textContent);
    expect(kinds).toEqual(['created', 'started', 'planned', 'submitted', 'cancel_ahead', 'escalated', 'ingested', 'completed']);
  });

  it('a phone keeps the one table, which the kit draws as two-line rows', async () => {
    phone();
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: '#/batch' });
    const table = await screen.findByRole('table', { name: 'Batch jobs' });
    expect(screen.queryByRole('list', { name: 'Batch jobs' })).toBeNull();
    expect(within(table).getByRole('link', { name: '8c0f5a17' }).getAttribute('href')).toBe(`#/batch/${d.jobs[0].id}`);
    // The row keeps what the old phone card held; these four are left to a wider screen.
    expect([...table.querySelectorAll('thead th.hide-phone')].map((h) => h.textContent)).toEqual(['Lanes', 'Savings', 'Hedge tax', 'ETA']);
  });

  it('a phone keeps the events table, which the kit draws as two-line rows', async () => {
    phone();
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.escalated.job.id}` });
    const events = within(await screen.findByRole('table', { name: 'Events' }));
    expect(screen.queryByRole('list', { name: 'Events' })).toBeNull();
    expect(events.getAllByRole('rowheader')).toHaveLength(8);
    const escalated = events.getByText('escalated').closest('tr')!;
    expect(escalated.textContent).toContain('50');
    expect(escalated.textContent).toContain(`From fake-a@batch · To fake-a@sync · Estimate ${money(0.84)}`);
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

  it('says why savings are below zero when the hedge tax was paid', async () => {
    const d = data();
    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.escalated.job.id}` });
    await screen.findByTestId('money-line');
    expect(screen.getByText(WHY)).toBeTruthy();
    cleanup();

    renderWithApp({ routes: batchRoutes(d), hash: `#/batch/${d.completed.job.id}` });
    await screen.findByTestId('money-line');
    expect(screen.queryByText(WHY)).toBeNull();
  });

  it('an unknown job says so and links to every job', async () => {
    const id = '00000000-0000-7000-8000-000000000000';
    renderWithApp({ routes: batchRoutes(data()), hash: `#/batch/${id}` });
    expect(await screen.findByText('No batch job with this id')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All jobs' }).getAttribute('href')).toBe('#/batch');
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
    expect(link.getAttribute('href')).toBe(`#/calls?job_id=${id}`);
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
    expect(await screen.findByText('This server does not explain batch jobs yet.')).toBeTruthy();
    expect(screen.getByTestId('money-line').textContent).toContain(money(0.95));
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
    expect(within(box).getByRole('link', { name: 'Read how to send a batch' }).getAttribute('href')).toMatch(/docs\/batch\.md$/);
    expect(within(box).queryAllByRole('button')).toHaveLength(0);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });
});
