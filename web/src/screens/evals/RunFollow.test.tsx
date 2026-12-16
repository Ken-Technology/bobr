// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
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

  it('still shows the error when the first read fails, and no page', async () => {
    renderWithApp({
      hash: '#/evals/runs/run-q3',
      routes: [{ method: 'GET', path: PATH, reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } }) }, ...fixtures],
    });
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'What was tested' })).toBeNull();
  });

  it('leaves Show more ready when a read of the cases while it follows the run fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const run = ending(99);
    let reads = 0;
    const cases: FixtureRoute = {
      method: 'GET', path: `${PATH}/cases`,
      reply: (req) => {
        reads++;
        if (req.query.get('cursor')) return new Promise(() => {}); // Show more: still on its way when the run is read again
        if (reads > 1) return { status: 503, body: { error: { code: 'unavailable', message: 'the server is restarting' } } };
        return { body: casePage('run-q3', { limit: 2 }) };
      },
    };
    const { user } = renderWithApp({ hash: '#/evals/runs/run-q3', routes: [run.route, cases, ...fixtures, calibrationRoute] });
    const more = await screen.findByRole('button', { name: /^Show \d+ more$/ });
    await user.click(more);
    expect(more.getAttribute('aria-disabled')).toBe('true');
    await act(() => vi.advanceTimersByTimeAsync(RUN_POLL));
    expect(reads).toBe(3);
    expect(screen.getByRole('button', { name: /^Show \d+ more$/ }).getAttribute('aria-disabled')).toBeNull();
  });
});
