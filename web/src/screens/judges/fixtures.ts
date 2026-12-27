// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges screen's routes for `pnpm demo` and the tests: each page part's routes first, so a part's
// route answers before an older, wider one, then the list, one judge, a calibration, the rubrics and a
// rubric. The data lives in fixtures.data.ts; the list's bulk writes and one judge's write and delete
// (fixtures.bulk.ts) write into it and into the evals screen's suites, and the rubric drawer's writes
// (fixtures.rubrics.ts) into it, the labels screen's rubrics and the overviews.
import type { FixtureRoute } from '../../fixtures/transport';
import { suiteObjects } from '../evals/fixtures';
import { rubricObjects as labelRubrics } from '../labels/fixtures';
import { judgeBulkFixtures } from './fixtures.bulk';
import { calibrateFixtures } from './fixtures.calibrate';
import { calibrations, judgeObjects, nameOf, notFound, rubricNames, rubricObjects } from './fixtures.data';
import { disagreementFixtures } from './fixtures.disagreements';
import { overviewFixtures, overviews } from './fixtures.overview';
import { rubricWriteFixtures } from './fixtures.rubrics';
import { verdictFixtures } from './fixtures.verdicts';
import type { CalibrationAnswer, JudgeOverview } from './judges';

export { calibrations, judgeObjects, rubricObjects } from './fixtures.data';
export { overviews } from './fixtures.overview';

export const fixtures: FixtureRoute[] = [
  ...rubricWriteFixtures({ rubrics: rubricObjects, labelRubrics, judges: judgeObjects, overviews: overviews as Record<string, JudgeOverview> }),
  ...judgeBulkFixtures(judgeObjects, calibrations, suiteObjects),
  ...overviewFixtures,
  ...disagreementFixtures,
  ...verdictFixtures,
  ...calibrateFixtures,
  { method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: judgeObjects }) },
  {
    method: 'GET',
    path: /^\/admin\/v1\/objects\/judge\/([^/]+)$/,
    reply: (_req, m) => {
      const o = judgeObjects.find((j) => j.name === nameOf(m));
      return o ? { body: o } : notFound(`judge ${nameOf(m)}`);
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/calibration$/,
    reply: (_req, m) => {
      const c = (calibrations as Record<string, CalibrationAnswer>)[nameOf(m)];
      return c ? { body: c } : notFound(`judge ${nameOf(m)}`);
    },
  },
  // Every rubric of this screen, for the judge drawer's rubric picker. A rubric write puts its rubric here.
  { method: 'GET', path: '/admin/v1/objects/rubric', reply: () => ({ body: rubricObjects }) },
  // Only this screen's rubrics, so a rubric another screen's fixtures hold still reaches them.
  {
    method: 'GET',
    path: new RegExp(`^/admin/v1/objects/rubric/(${rubricNames})$`),
    reply: (_req, m) => ({ body: rubricObjects.find((r) => r.name === nameOf(m)) }),
  },
];

// The demo's routes of this screen. The evals fixture owns every eval run there, the calibration run this
// screen starts too (fixtures.calibrate.ts puts it in the evals fixture's runs).
export const demo: FixtureRoute[] = fixtures.filter((r) => r.path !== '/admin/v1/eval/runs/run-cal-t5');
