// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as datasetFixtures } from '../datasets/fixtures';
import type { EvalRunDetail } from './evals';
import { calibrationRoute, fixtures } from './fixtures';
import { casePage } from './fixtures.cases';
import { RUN_POLL } from './useWhileRunning';

const PATH = '/admin/v1/eval/runs/run-q3';
// detail is the demo's own run route (fixtures.ts, the first GET whose pattern matches PATH); ending answers it
// with run-q3 ended once it has been read `after` times.
const detail = fixtures.find((r) => r.method === 'GET' && r.path instanceof RegExp && r.path.test(PATH))!;
function ending(after: number): { route: FixtureRoute; reads: () => number } {
  let n = 0;
  return {
    reads: () => n,
    route: {
      method: 'GET', path: PATH,
      reply: async (req) => {
        n++;
        const res = await detail.reply(req, PATH.match(detail.path as RegExp));
        return n <= after ? res : { ...res, body: { ...(res.body as EvalRunDetail), status: 'done' } };
      },
    },
  };
}

afterEach(() => vi.useRealTimers());

describe('a running run', () => {
  it('says how far it is after its status mark, in What was tested and in a bar under the result', async () => {
    renderWithApp({ hash: '#/evals/runs/run-q3', routes: [...fixtures, ...datasetFixtures, calibrationRoute] });
    // run-q3 reads the dev split of support-gold: 34 of its 40 cases.
    const header = (await screen.findByRole('heading', { level: 1 })).closest('header') as HTMLElement;
    expect(await within(header).findByText('Running · 9 of 34')).toBeTruthy();
    expect(screen.getByText(/9 of 34 cases so far, the dev split/)).toBeTruthy();
    const bar = screen.getByRole('progressbar', { name: 'Cases with a result' });
    expect([bar.getAttribute('aria-valuenow'), bar.getAttribute('aria-valuemax')]).toEqual(['9', '34']);
    expect((bar.firstElementChild as HTMLElement).style.width).toMatch(/^26\.47/);
  });

  it('shows no progress once it has more cases with a result than its split has now', async () => {
    // The dataset was edited during the run: its dev split now has 5 cases, under the 9 run-q3 has a result for.
    const shrunk: FixtureRoute = {
      method: 'GET', path: '/admin/v1/eval/datasets/support-gold',
      reply: () => ({ body: { name: 'support-gold', cases: 40, dev: 5, holdout: 35 } }),
    };
    const { calls } = renderWithApp({ hash: '#/evals/runs/run-q3', routes: [shrunk, ...fixtures, ...datasetFixtures, calibrationRoute] });
    expect(await screen.findByText(/9 of 40 cases so far, the dev split/)).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/eval/datasets/support-gold')).toBe(true));
    const header = screen.getByRole('heading', { level: 1 }).closest('header') as HTMLElement;
    expect(within(header).getByText('Running')).toBeTruthy();
    expect(within(header).queryByText(/Running ·/)).toBeNull();
    expect(screen.queryByRole('progressbar')).toBeNull();
  });

  it('is read again with its checks and cases every few seconds, once more when it ends, then no more', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const run = ending(2);
    const { calls } = renderWithApp({ hash: '#/evals/runs/run-q3', routes: [run.route, ...fixtures, calibrationRoute] });
    expect(await screen.findByText(/9 of 40 cases so far, the dev split/)).toBeTruthy();
    const count = (p: string) => calls.filter((c) => c.method === 'GET' && c.path === p).length;
    const before = { checks: count(`${PATH}/checks`), cases: count(`${PATH}/cases`) };
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(run.reads()).toBeGreaterThanOrEqual(3);
    expect(count(`${PATH}/checks`)).toBeGreaterThan(before.checks);
    expect(count(`${PATH}/cases`)).toBeGreaterThan(before.cases);
    const ended = run.reads();
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL * 3));
    expect(run.reads()).toBe(ended);
    expect(screen.queryByText(/so far/)).toBeNull();
  });

  it('keeps an open case and a picked filter while it follows the run', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const run = ending(99);
    const { user } = renderWithApp({ hash: '#/evals/runs/run-q3?case=c01', routes: [run.route, ...fixtures, calibrationRoute] });
    const panel = await screen.findByRole('region', { name: 'Case c01' });
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(run.reads()).toBeGreaterThanOrEqual(3);
    expect(panel.isConnected).toBe(true);
    expect(within(panel).getAllByText('variant:concise').length).toBeGreaterThan(0);
    await user.click(screen.getByRole('button', { name: /^Errors/ }));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(screen.getByRole('button', { name: /^Errors/ }).getAttribute('aria-pressed')).toBe('true');
  });

  it('keeps the page and goes on following it when one read fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let n = 0;
    const flaky: FixtureRoute = {
      method: 'GET', path: PATH,
      reply: async (req) => {
        n++;
        if (n === 2) return { status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } };
        return detail.reply(req, PATH.match(detail.path as RegExp));
      },
    };
    const { calls } = renderWithApp({ hash: '#/evals/runs/run-q3', routes: [flaky, ...fixtures, calibrationRoute] });
    const tested = await screen.findByRole('region', { name: 'What was tested' });
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(n).toBe(2);
    expect(tested.isConnected).toBe(true);
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    const cases = calls.filter((c) => c.method === 'GET' && c.path === `${PATH}/cases`).length;
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(n).toBe(3);
    expect(tested.isConnected).toBe(true);
    expect(calls.filter((c) => c.method === 'GET' && c.path === `${PATH}/cases`).length).toBeGreaterThan(cases);
  });

  it('says a read of the run failed while it keeps the page, until a read succeeds', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let n = 0;
    const flaky: FixtureRoute = {
      method: 'GET', path: PATH,
      reply: async (req) => {
        n++;
        if (n === 2) return { status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } };
        return detail.reply(req, PATH.match(detail.path as RegExp));
      },
    };
    renderWithApp({ hash: '#/evals/runs/run-q3', routes: [flaky, ...fixtures, calibrationRoute] });
    await screen.findByRole('region', { name: 'What was tested' });
    expect(screen.queryByText(/^Could not refresh this run/)).toBeNull();
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(n).toBe(2);
    const stale = screen.getByText('Could not refresh this run: the server is restarting. The page shows what it read last, and tries again in a few seconds.');
    expect(stale.getAttribute('role')).toBe('status');
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(n).toBe(3);
    expect(screen.queryByText(/^Could not refresh this run/)).toBeNull();
  });

  // A read again starts with no error: the line stays while it is in flight, so it does not blink off on each tick
  // while the server is down, and goes only once a read answers.
  it('keeps saying the read failed while the next read is in flight', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let n = 0;
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const flaky: FixtureRoute = {
      method: 'GET', path: PATH,
      reply: async (req) => {
        n++;
        if (n === 2) return { status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } };
        if (n === 3) await held;
        return detail.reply(req, PATH.match(detail.path as RegExp));
      },
    };
    renderWithApp({ hash: '#/evals/runs/run-q3', routes: [flaky, ...fixtures, calibrationRoute] });
    await screen.findByRole('region', { name: 'What was tested' });
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(screen.getByText(/^Could not refresh this run: the server is restarting\./)).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(n).toBe(3);
    expect(screen.getByText(/^Could not refresh this run: the server is restarting\./)).toBeTruthy();
    await act(async () => {
      release();
      await vi.advanceTimersByTimeAsync(10);
    });
    await waitFor(() => expect(screen.queryByText(/^Could not refresh this run/)).toBeNull());
  });

  it('keeps the diff and the results by check when a read of them fails while it follows the run', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const run = ending(99);
    const down = { status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } };
    const reads = { diff: 0, checks: 0 };
    const demoChecks = fixtures.find((r) => r.method === 'GET' && r.path instanceof RegExp && r.path.test(`${PATH}/checks`))!;
    const diff: FixtureRoute = {
      method: 'GET', path: `${PATH}/diff`,
      reply: () => (++reads.diff > 1 ? down : { body: {
        diffs: [{ candidate: 'variant:concise', baseline: 'variant:default', n: 9, diff: 0.02, low: -0.1, high: 0.14, flips: [] }],
        code_diffs: [], pairwise: [] } }),
    };
    const checks: FixtureRoute = {
      method: 'GET', path: `${PATH}/checks`,
      reply: (req) => (++reads.checks > 1 ? down : demoChecks.reply(req, `${PATH}/checks`.match(demoChecks.path as RegExp))),
    };
    renderWithApp({ hash: '#/evals/runs/run-q3', routes: [run.route, diff, checks, ...fixtures, calibrationRoute] });
    expect(await screen.findByText('variant:concise vs variant:default')).toBeTruthy();
    expect(await screen.findByRole('heading', { name: 'Results by check' })).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(reads.diff).toBeGreaterThanOrEqual(3);
    expect(reads.checks).toBeGreaterThanOrEqual(3);
    expect(screen.getByText('variant:concise vs variant:default')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Results by check' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  // The cases route answers 4 a page here, whatever the limit: a refresh reads PAGE (50) of them, at least as many
  // as show, and keeps the rows after the last one it read.
  it('keeps the cases a person loaded with Load more while it follows the run', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const run = ending(99);
    expect(casePage('run-q3').counts.all).toBe(9); // 4 a page: 4, then 8, then 9
    const cases: FixtureRoute = {
      method: 'GET', path: `${PATH}/cases`,
      reply: (req) => ({ body: casePage('run-q3', { cursor: req.query.get('cursor') ?? undefined, limit: 4 }) }),
    };
    const { calls, user } = renderWithApp({ hash: '#/evals/runs/run-q3', routes: [run.route, cases, ...fixtures, calibrationRoute] });
    const rows = () => document.querySelectorAll('table[aria-label="Cases"] > tbody > tr.dtbl-row').length;
    await user.click(await screen.findByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows()).toBe(8));
    await user.click(await screen.findByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows()).toBe(9));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    const reads = calls.filter((c) => c.method === 'GET' && c.path === `${PATH}/cases`);
    expect(reads.at(-1)!.query.get('cursor')).toBeNull();
    expect(reads.at(-1)!.query.get('limit')).toBe('50');
    expect(rows()).toBe(9);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('still shows the error when the first read fails, and no page', async () => {
    renderWithApp({
      hash: '#/evals/runs/run-q3',
      routes: [{ method: 'GET', path: PATH, reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } }) }, ...fixtures],
    });
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'What was tested' })).toBeNull();
  });

  it('leaves Load more ready when a read of the cases while it follows the run fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const run = ending(99);
    let reads = 0;
    const cases: FixtureRoute = {
      method: 'GET', path: `${PATH}/cases`,
      reply: (req) => {
        reads++;
        if (req.query.get('cursor')) return new Promise(() => {}); // Load more: still on its way when the run is read again
        if (reads > 1) return { status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } };
        return { body: casePage('run-q3', { limit: 2 }) };
      },
    };
    const { user } = renderWithApp({ hash: '#/evals/runs/run-q3', routes: [run.route, cases, ...fixtures, calibrationRoute] });
    const more = await screen.findByRole('button', { name: 'Load more' });
    await user.click(more);
    expect(more.getAttribute('aria-disabled')).toBe('true');
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(reads).toBe(3);
    expect(screen.getByRole('button', { name: 'Load more' }).getAttribute('aria-disabled')).toBeNull();
  });
});
