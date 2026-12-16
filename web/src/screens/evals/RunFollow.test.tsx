// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { EvalRunDetail } from './evals';
import { calibrationRoute, fixtures } from './fixtures';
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
});
