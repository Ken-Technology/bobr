// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// POST /admin/v1/eval/judges/{name}/calibrate and the calibration run it starts, for `pnpm demo` and the
// tests. helpful finishes while the request waits (201, with its calibration as it is); tone takes longer
// (202, run run-cal-t5), and its run reads running once, then done. A pairwise judge is refused, as the
// server refuses it; any other judge is not found.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { runs as evalRuns } from '../evals/fixtures.data';
import { calibrations, nameOf, notFound } from './fixtures.data';

type EvalRun = components['schemas']['EvalRun'];

// toneRun is tone's calibration run at a status.
export const toneRun = (status: EvalRun['status']): EvalRun => ({
  id: 'run-cal-t5', project: 'demo', kind: 'calibration', specs: {}, split: 'all', repeats: 1, candidates: [],
  executor: 'server', status, cap_usd: 1, spent_usd: status === 'running' ? 0.011 : 0.0264,
  created_by: 'ana@example.com', created_by_kind: 'user', created_at: new Date().toISOString(),
});

// reads counts the run's reads since the last calibration started: the first answers running, the next done.
let reads = 0;

export const calibrateFixtures: FixtureRoute[] = [
  {
    method: 'POST',
    path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/calibrate$/,
    reply: (_req, m) => {
      const name = nameOf(m);
      if (name === 'helpful') return { status: 201, body: calibrations.helpful };
      if (name === 'tone') {
        reads = 0;
        // pnpm demo: the evals screen's run route answers before this screen's, from its runs map, so the
        // run goes there too. It reads running for 5 seconds, then done.
        const started = Date.now();
        Object.defineProperty(evalRuns, 'run-cal-t5', {
          configurable: true,
          enumerable: true,
          get: () => toneRun(Date.now() - started >= 5000 ? 'done' : 'running'),
        });
        return { status: 202, body: toneRun('running') };
      }
      if (name === 'helpful-pair') {
        return { status: 400, body: { error: { code: 'invalid', message: 'pairwise judges stay advisory: they are not calibrated yet' } } };
      }
      return notFound(`judge ${name}`);
    },
  },
  { method: 'GET', path: '/admin/v1/eval/runs/run-cal-t5', reply: () => ({ body: toneRun(++reads >= 2 ? 'done' : 'running') }) },
];
