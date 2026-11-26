// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, moneyShort, timeOfDay } from '../../lib/format';
import { shortId } from './batch';
import { batchData, batchRoutes, T0 } from './fixtures';
import { nav } from './index';

const NOW = new Date(T0 + 30 * 60_000);
const data = () => batchData(NOW);
const listCalls = (calls: { path: string; query: URLSearchParams }[]) => calls.filter((c) => c.path === '/admin/v1/batch/jobs');

// num reads a numeric attribute of the element with the test id.
const num = (testId: string, attr: string) => Number(screen.getByTestId(testId).getAttribute(attr));
// apex is a mark's tip: the first point of its triangle.
const apex = (testId: string) => Number(screen.getByTestId(testId).getAttribute('points')!.split(' ')[0].split(',')[0]);
const rightEdge = (testId: string) => num(testId, 'x') + num(testId, 'width');

describe('batch jobs', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('the Batch nav entry opens the list', async () => {
    expect(nav).toEqual([{ path: 'batch', label: 'Batch', icon: 'stack', order: 62 }]);
    const d = data();
    const { user } = renderWithApp({ routes: batchRoutes(d), hash: '#/spend' });
    const side = within(await screen.findByRole('navigation', { name: 'Sections' }));
    await user.click(side.getByRole('link', { name: 'Batch' }));
    expect(window.location.hash).toBe('#/batch');

    const running = (await screen.findByText('38 of 100')).closest('tr')!;
    const [run, esc] = d.jobs;
    expect(within(running).getByRole('link', { name: '8c0f5a17' }).getAttribute('href')).toBe(`#/batch/${run.id}`);
    for (const text of ['catalog.tag', 'running', 'sync 30', 'batch 70', moneyShort(run.cost_usd), moneyShort(run.savings_usd),
      timeOfDay(run.deadline_at!).slice(0, 5), 'about 16 min']) {
      expect(running.textContent).toContain(text);
    }
    expect(running.textContent!.indexOf('sync 30')).toBeLessThan(running.textContent!.indexOf('batch 70'));
    const escalated = screen.getByText('support.reply').closest('tr')!;
    for (const text of ['completed', '50 of 50', moneyShort(esc.cost_usd), moneyShort(esc.savings_usd), moneyShort(esc.superseded_usd)]) {
      expect(escalated.textContent).toContain(text);
    }
    for (const head of ['Job', 'Operation', 'State', 'Done', 'Lanes', 'Cost', 'Savings', 'Hedge tax', 'Deadline', 'ETA']) {
      expect(screen.getByRole('columnheader', { name: head })).toBeTruthy();
    }
    expect(screen.getByRole('link', { name: 'Jobs' }).getAttribute('href')).toBe('#/batch');
    expect(screen.getByRole('link', { name: 'Targets' }).getAttribute('href')).toBe('#/batch-targets');
  });

  it('the state filter asks the list route', async () => {
    const { calls, user } = renderWithApp({ routes: batchRoutes(data()), hash: '#/batch' });
    await screen.findByText('38 of 100');
    expect(listCalls(calls)[0].query.get('state')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Running' }));
    expect(window.location.hash).toBe('#/batch?state=running');
    await vi.waitFor(() => expect(listCalls(calls).some((c) => c.query.get('state') === 'running')).toBe(true));
    await vi.waitFor(() => expect(screen.queryByText('support.reply')).toBeNull());
    expect(screen.getByText('catalog.tag')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Running' }).getAttribute('aria-pressed')).toBe('true');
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
    expect(escalated.textContent).toContain('rows: 50, from: fake-a@batch, to: fake-a@sync, est_usd: $0.84');
    expect(escalated.textContent).toContain(shortId(batch.id));
    const kinds = events.getAllByRole('row').slice(1).map((r) => r.children[1].textContent);
    expect(kinds).toEqual(['created', 'started', 'planned', 'submitted', 'cancel_ahead', 'escalated', 'ingested', 'completed']);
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

  it('an empty list says how jobs are made', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/batch/jobs', reply: () => ({ body: { jobs: [] } }) };
    renderWithApp({ routes: [empty], hash: '#/batch' });
    const box = (await screen.findByText('No batch jobs yet')).closest('.empty')!;
    expect(box.textContent).toContain('Jobs are created with bobr batch submit, the API or an SDK.');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });
});
