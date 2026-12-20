// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges' overviews, GET /admin/v1/eval/judges/{name}, for `pnpm demo` and the tests. Each trust is
// what the server works out from the judge's calibration in fixtures.data.ts: labels is the fewest
// held-out labels of any criterion, agreed the diagonal of that criterion's confusion matrix, kappa the
// lowest kappa lower bound, to_go min_labels minus labels. With no calibration, labels is the held-out
// labels people gave so far. labels_now counts held-out and dev labels. A judge the record does not hold at
// its version (a new judge, or a new version a write made) is worked out from the judge as it is now.
import type { FixtureRoute } from '../../fixtures/transport';
import { calibrations, judgeObjects, nameOf, notFound, rubricObjects } from './fixtures.data';
import type { CalibrationAnswer, JudgeObject, JudgeOverview, JudgeSpec } from './judges';

const criteriaOf = (rubric: string) => rubricObjects.find((r) => r.name === rubric)!.spec.criteria;

export const overviews = {
  // helpful v2: 19 of 30 held-out labels, all 19 agreed (17 yes, 2 no), so 11 to go.
  helpful: {
    judge: 'helpful', version: 2, used_by: ['support-quality'],
    trust: {
      counts: false, status: 'advisory', reason: 'too few held-out labels', labels: 19, agreed: 19, min_labels: 30,
      kappa: 1, kappa_estimate: 1, min_kappa: 0.6, labels_now: 34, to_go: 11, calibrated_at: calibrations.helpful.calibration.created_at, run: 'run-cal-h3',
    },
    what: { rubric: 'helpful', rubric_version: 1, criteria: criteriaOf('helpful'), kind: 'classify', model: 'small-2', thinking: 'low', reasoning: true },
    calibration: calibrations.helpful,
  },
  // tone v1: 12 of 30 held-out labels, 9 agreed (3 cold, 4 neutral, 2 warm), kappa 0.71 with a lower bound of 0.42, so 18 to go.
  tone: {
    judge: 'tone', version: 1, used_by: [],
    trust: {
      counts: false, status: 'advisory', reason: 'kappa lower bound under 0.6', labels: 12, agreed: 9, min_labels: 30,
      kappa: 0.42, kappa_estimate: 0.71, min_kappa: 0.6, labels_now: 22, to_go: 18, calibrated_at: calibrations.tone.calibration.created_at, run: 'run-cal-t4',
    },
    what: { rubric: 'tone', rubric_version: 1, criteria: criteriaOf('tone'), kind: 'classify', model: 'mid-1', reasoning: false },
    calibration: calibrations.tone,
  },
  // helpful-pair v1: compares two answers, never calibrated. Its rubric helpful has the 19 held-out labels
  // helpful's calibration counted, so 11 to go.
  'helpful-pair': {
    judge: 'helpful-pair', version: 1, used_by: ['support-pairwise'],
    trust: {
      counts: false, status: 'uncalibrated', reason: '', labels: 19, agreed: 0, min_labels: 30,
      kappa: null, kappa_estimate: null, min_kappa: 0.6, labels_now: 34, to_go: 11,
    },
    what: { rubric: 'helpful', rubric_version: 1, criteria: criteriaOf('helpful'), kind: 'pairwise', model: 'small-2', reasoning: false },
    calibration: calibrations['helpful-pair'],
  },
} satisfies Record<string, JudgeOverview>;

// overviewOf is a judge's overview as the server works it out: the stored one while the judge is at its version,
// else a fresh one from the judge as it is now (a new judge, or a new version made by a write), uncalibrated,
// with its rubric's questions as they are now.
function overviewOf(name: string): JudgeOverview | undefined {
  const j = (judgeObjects as JudgeObject[]).find((o) => o.name === name);
  if (!j) return undefined;
  const stored = (overviews as Record<string, JudgeOverview>)[name];
  if (stored && stored.version === j.version) return stored;
  const rubric = rubricObjects.find((r) => r.name === j.spec.rubric);
  const s: JudgeSpec = j.spec;
  return {
    judge: name, version: j.version, used_by: stored?.used_by ?? [],
    trust: {
      counts: false, status: 'uncalibrated', reason: '', labels: 0, agreed: 0, min_labels: 30, kappa: null, kappa_estimate: null, min_kappa: 0.6,
      labels_now: 0, to_go: 30,
    },
    what: {
      rubric: s.rubric, rubric_version: rubric?.version ?? 1, criteria: rubric?.spec.criteria ?? [], kind: s.kind, reasoning: !!s.reasoning,
      ...(s.model ? { model: s.model } : {}), ...(s.panel ? { panel: s.panel } : {}), ...(s.runner ? { runner: s.runner } : {}),
      ...(s.thinking ? { thinking: s.thinking } : {}),
    },
    calibration: (calibrations as Record<string, CalibrationAnswer>)[name]
      ?? { judge: name, version: j.version, status: 'uncalibrated', reason: '', calibration: null, history: [] },
  };
}

// overviewFixtures answers GET /admin/v1/eval/judges/{name} (anchored with $, so it never answers a
// path under it) for every judge in judgeObjects, and 404 for any other, as the server does.
export const overviewFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/judges\/([^/]+)$/,
    reply: (_req, m) => {
      const o = overviewOf(nameOf(m));
      return o ? { body: o } : notFound(`judge ${nameOf(m)}`);
    },
  },
];
