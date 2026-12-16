// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges' overviews, GET /admin/v1/eval/judges/{name}, for `pnpm demo` and the tests. Each trust is
// what the server works out from the judge's calibration in fixtures.data.ts: labels is the fewest
// held-out labels of any criterion, agreed the diagonal of that criterion's confusion matrix, kappa the
// lowest kappa lower bound, to_go min_labels minus labels. With no calibration, labels is the held-out
// labels people gave so far. labels_now counts held-out and dev labels.
import type { FixtureRoute } from '../../fixtures/transport';
import { calibrations, nameOf, notFound, rubricObjects } from './fixtures.data';
import type { JudgeOverview } from './judges';

const criteriaOf = (rubric: string) => rubricObjects.find((r) => r.name === rubric)!.spec.criteria;

export const overviews = {
  // helpful v2: 19 of 30 held-out labels, all 19 agreed (17 yes, 2 no), so 11 to go.
  helpful: {
    judge: 'helpful', version: 2, used_by: ['support-quality'],
    trust: {
      counts: false, status: 'advisory', reason: 'too few held-out labels', labels: 19, agreed: 19, min_labels: 30,
      kappa: 1, min_kappa: 0.6, labels_now: 34, to_go: 11, calibrated_at: calibrations.helpful.calibration.created_at, run: 'run-cal-h3',
    },
    what: { rubric: 'helpful', rubric_version: 1, criteria: criteriaOf('helpful'), kind: 'classify', model: 'judge-1', thinking: 'low', reasoning: true },
    calibration: calibrations.helpful,
  },
  // tone v1: 12 of 30 held-out labels, 9 agreed (3 cold, 4 neutral, 2 warm), kappa lower bound 0.42, so 18 to go.
  tone: {
    judge: 'tone', version: 1, used_by: [],
    trust: {
      counts: false, status: 'advisory', reason: 'kappa lower bound under 0.6', labels: 12, agreed: 9, min_labels: 30,
      kappa: 0.42, min_kappa: 0.6, labels_now: 22, to_go: 18, calibrated_at: calibrations.tone.calibration.created_at, run: 'run-cal-t4',
    },
    what: { rubric: 'tone', rubric_version: 1, criteria: criteriaOf('tone'), kind: 'classify', model: 'judge-2', reasoning: false },
    calibration: calibrations.tone,
  },
  // helpful-pair v1: compares two answers, never calibrated. Its rubric helpful has the 19 held-out labels
  // helpful's calibration counted, so 11 to go.
  'helpful-pair': {
    judge: 'helpful-pair', version: 1, used_by: ['support-pairwise'],
    trust: {
      counts: false, status: 'uncalibrated', reason: '', labels: 19, agreed: 0, min_labels: 30,
      kappa: null, min_kappa: 0.6, labels_now: 34, to_go: 11,
    },
    what: { rubric: 'helpful', rubric_version: 1, criteria: criteriaOf('helpful'), kind: 'pairwise', model: 'judge-pair', reasoning: false },
    calibration: calibrations['helpful-pair'],
  },
} satisfies Record<string, JudgeOverview>;

// overviewFixtures answers GET /admin/v1/eval/judges/{name} (anchored with $, so it never answers a
// path under it) for the judges above, and 404 for any other, as the server does.
export const overviewFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/judges\/([^/]+)$/,
    reply: (_req, m) => {
      const o = (overviews as Record<string, JudgeOverview>)[nameOf(m)];
      return o ? { body: o } : notFound(`judge ${nameOf(m)}`);
    },
  },
];
