// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented judges for `pnpm demo` and the tests: helpful (advisory, too few held-out labels), tone
// (advisory, its kappa lower bound under the bar, drifting down) and helpful-pair (pairwise, never
// calibrated). Nobody labels yet, so no fixture judge is at gate; the tests reach gate with a route of their own.
import type { FixtureRoute } from '../../fixtures/transport';
import type { CalibrationAnswer, Calibration, JudgeObject, RubricObject } from './judges';

const at = (day: number) => `2026-11-${String(day).padStart(2, '0')}T09:00:00Z`;
const by = 'ana@example.com';

export const judgeObjects = [
  {
    project: 'demo', kind: 'judge', name: 'helpful', version: 2, updated_at: at(18), updated_by: by,
    spec: { rubric: 'helpful', kind: 'classify', model: 'judge-1', max_tokens: 300 },
  },
  {
    project: 'demo', kind: 'judge', name: 'tone', version: 1, updated_at: at(16), updated_by: by,
    spec: { rubric: 'tone', kind: 'classify', model: 'judge-2' },
  },
  {
    project: 'demo', kind: 'judge', name: 'helpful-pair', version: 1, updated_at: at(19), updated_by: by,
    spec: { rubric: 'helpful', kind: 'pairwise', model: 'judge-pair' },
  },
] satisfies JudgeObject[];

export const rubricObjects = [
  {
    project: 'demo', kind: 'rubric', name: 'helpful', version: 1, updated_at: at(15), updated_by: by,
    spec: {
      instructions: 'Judge the reply to a support question.',
      criteria: [{ name: 'helpful', question: 'Does the reply answer what the customer asked?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }],
    },
  },
  {
    project: 'demo', kind: 'rubric', name: 'tone', version: 1, updated_at: at(15), updated_by: by,
    spec: {
      criteria: [{
        name: 'warmth', question: 'How warm is the reply?', ordinal: true,
        choices: [{ key: 'cold', score: 0 }, { key: 'neutral', score: 0.5 }, { key: 'warm', score: 1 }],
      }],
      codes: [{ key: 'too_formal', description: 'Reads like a legal notice' }],
    },
  },
] satisfies RubricObject[];

// helpfulCal is one calibration of helpful v2 with held labels held-out labels, all agreeing.
function helpfulCal(id: string, day: number, held: number, yes: number): Calibration {
  return {
    id, judge: 'helpful', judge_version: 2, rubric_version: 1, judge_model_version: 1, run_id: `run-${id}`,
    status: 'advisory', reason: 'too few held-out labels', created_at: at(day),
    metrics: {
      criteria: [{
        criterion: 'helpful', held_out: held, weighted: false, kappa: 1, kappa_lower: 1, kappa_upper: 1, accuracy: 1,
        choices: ['yes', 'no'], confusion: [[yes, 0], [0, held - yes]], precision: { yes: 1, no: 1 }, recall: { yes: 1, no: 1 },
      }],
      people_alpha: null, people_items: 0,
      bias: { length_corr_diff: 0.05, same_family: false, flip_rate: null },
      dev: { pairs: 15, disagreements: 1, grader_errors: 1 },
      choice_keys: { helpful: ['yes', 'no'] },
    },
  };
}

// toneCal is one calibration of tone v1 whose lowest kappa lower bound is lower.
function toneCal(id: string, day: number, held: number, lower: number): Calibration {
  return {
    id, judge: 'tone', judge_version: 1, rubric_version: 1, judge_model_version: 1, run_id: `run-${id}`,
    status: 'advisory', reason: lower < 0.6 ? 'kappa lower bound under 0.6' : 'too few held-out labels', created_at: at(day),
    metrics: {
      criteria: [{
        criterion: 'warmth', held_out: held, weighted: true, kappa: 0.71, kappa_lower: lower, kappa_upper: 0.88, accuracy: 0.75,
        choices: ['cold', 'neutral', 'warm'], confusion: [[3, 1, 0], [0, 4, 1], [0, 1, 2]],
        precision: { cold: 1, neutral: 0.6667, warm: 0.6667 }, recall: { cold: 0.75, neutral: 0.8, warm: 0.6667 },
        codes: { too_formal: 0.83 },
      }],
      people_alpha: 0.64, people_items: 8,
      bias: { length_corr_diff: 0.27, same_family: true, flip_rate: null },
      dev: { pairs: 10, disagreements: 3, grader_errors: 0 },
      choice_keys: { warmth: ['cold', 'neutral', 'warm'] },
    },
  };
}

export const calibrations = {
  helpful: {
    judge: 'helpful', version: 2, status: 'advisory', reason: 'too few held-out labels',
    calibration: helpfulCal('cal-h3', 24, 19, 17),
    history: [helpfulCal('cal-h2', 22, 14, 12), helpfulCal('cal-h1', 20, 9, 8)],
  },
  tone: {
    judge: 'tone', version: 1, status: 'advisory', reason: 'kappa lower bound under 0.6',
    calibration: toneCal('cal-t4', 24, 12, 0.42),
    history: [toneCal('cal-t3', 23, 12, 0.58), toneCal('cal-t2', 22, 11, 0.63), toneCal('cal-t1', 21, 10, 0.66)],
  },
  'helpful-pair': { judge: 'helpful-pair', version: 1, status: 'uncalibrated', reason: '', calibration: null, history: [] },
} satisfies Record<string, CalibrationAnswer>;

const notFound = (what: string) => ({ status: 404, body: { error: { code: 'not_found', message: `${what} not found` } } });
const nameOf = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);
const rubricNames = rubricObjects.map((r) => r.name).join('|');

export const fixtures: FixtureRoute[] = [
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
  // Only this screen's rubrics, so a rubric another screen's fixtures hold still reaches them.
  {
    method: 'GET',
    path: new RegExp(`^/admin/v1/objects/rubric/(${rubricNames})$`),
    reply: (_req, m) => ({ body: rubricObjects.find((r) => r.name === nameOf(m)) }),
  },
];
