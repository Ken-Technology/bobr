// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The routes of a run's results by check, answered before the screen's other routes. run-q2 and run-q3
// have results by check; every other run answers none, and an unknown run 404s.
import type { FixtureRoute } from '../../fixtures/transport';
import type { RunCheckResults, RunCheckRow, RunCheckSide } from './checks';
import { notFound, runs } from './fixtures.data';

const side = (candidate: string, cases: number, passed: number, errors = 0): RunCheckSide =>
  ({ candidate, cases, passed, errors, mean: cases ? passed / cases : null });
const D = 'variant:default';
const C = 'variant:concise';

const checkRows: Record<string, RunCheckRow[]> = {
  'run-q2': [
    { name: 'format', kind: 'code', sides: [side(D, 34, 34), side(C, 34, 34)] },
    { name: 'helpful', criterion: 'helpful', kind: 'judge', sides: [side(D, 33, 31, 1), side(C, 33, 32, 1)] },
    { name: 'helpful', criterion: 'helpful', kind: 'people', sides: [side(D, 5, 4), side(C, 0, 0)] },
  ],
  'run-q3': [
    { name: 'format', kind: 'code', sides: [side(D, 9, 9), side(C, 9, 9)] },
    { name: 'helpful', criterion: 'helpful', kind: 'judge', sides: [side(D, 8, 8, 1), side(C, 8, 8, 1)] },
  ],
};

export const checkFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/runs\/([^/]+)\/checks$/,
    reply: (_req, m) => {
      const id = decodeURIComponent(m![1]);
      if (!runs[id]) return notFound(`run ${id}`);
      const body: RunCheckResults = { run: id, item_pass: 0.5, checks: checkRows[id] ?? [] };
      return { body };
    },
  },
];
