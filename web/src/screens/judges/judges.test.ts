// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { calibrations } from './fixtures';
import {
  barOf, belowBar, type Calibration, type CalibrationAnswer, choiceOrder, type CriterionMetrics, driftPoints, fewestLabels, fmtKappa,
  heldOutWords, type JudgeTrust, type JudgeWhat, kappaWords, lowestBound, rangeWords, statusTone, trustWords, VERSION_WORDS, versionStatuses,
  weakestCriterion,
} from './judges';

const BAR = barOf(undefined);

function criterion(over: Partial<CriterionMetrics>): CriterionMetrics {
  return {
    criterion: 'c', held_out: 40, weighted: false, kappa: 0.8, kappa_lower: 0.7, kappa_upper: 0.9, accuracy: 0.9,
    choices: ['yes', 'no'], confusion: [[1, 0], [0, 1]], precision: {}, recall: {}, ...over,
  };
}

function cal(id: string, version: number, day: number, lowers: (number | null)[], over: Partial<Calibration> = {}): Calibration {
  return {
    id, judge: 'j', judge_version: version, rubric_version: 1, judge_model_version: 1, status: 'advisory', reason: `reason ${id}`,
    created_at: `2026-11-${String(day).padStart(2, '0')}T09:00:00Z`,
    metrics: {
      criteria: lowers.map((l, i) => criterion({ criterion: `c${i}`, kappa_lower: l, held_out: 10 + i })),
      people_alpha: null, people_items: 0, bias: { length_corr_diff: null, same_family: null, flip_rate: null },
      dev: { pairs: 0, disagreements: 0, grader_errors: 0 }, choice_keys: {},
    },
    ...over,
  };
}

const answer = (over: Partial<CalibrationAnswer>): CalibrationAnswer => ({
  judge: 'j', version: 3, status: 'advisory', reason: 'model judge-1 changed', calibration: null, history: [], ...over,
});

describe('versionStatuses', () => {
  it('gives the newest version the answer\'s own status, an older one its newest calibration, else uncalibrated', () => {
    const a = answer({
      status: 'advisory', reason: 'model judge-1 changed',
      calibration: cal('c3', 3, 24, [0.7], { status: 'gate', reason: '' }),
      history: [cal('c2b', 2, 22, [0.7], { status: 'gate', reason: '' }), cal('c2a', 2, 20, [0.5], { status: 'advisory', reason: 'old' })],
    });
    expect(versionStatuses(a)).toEqual([
      { version: 3, status: 'advisory', reason: 'model judge-1 changed', calibrated: '2026-11-24T09:00:00Z' },
      { version: 2, status: 'gate', reason: undefined, calibrated: '2026-11-22T09:00:00Z' },
      { version: 1, status: 'uncalibrated' },
    ]);
  });

  it('keeps the newest version\'s status from the answer even with no calibration', () => {
    expect(versionStatuses(answer({ version: 1, status: 'uncalibrated', reason: '' }))).toEqual([{ version: 1, status: 'uncalibrated', reason: undefined, calibrated: undefined }]);
  });

  it('dates a version by when its calibration run measured it, not when a copy was carried forward', () => {
    const measured = cal('m', 3, 20, [0.7], { run_id: 'run-c1', status: 'gate', reason: '' });
    const carried = cal('c', 3, 24, [0.7], { run_id: 'run-c1', rubric_version: 2, status: 'gate', reason: '' });
    const demoted = cal('d', 2, 23, [0.7]); // a demotion's copy has no run: its own time
    const a = answer({ version: 3, status: 'gate', reason: '', calibration: carried, history: [carried, demoted, measured] });
    const [v3, v2] = versionStatuses(a);
    expect(v3.calibrated).toBe('2026-11-20T09:00:00Z');
    expect(v2.calibrated).toBe('2026-11-23T09:00:00Z');
  });

  it('reads the fixtures: helpful v2 advisory, v1 never calibrated', () => {
    const lines = versionStatuses(calibrations.helpful);
    expect(lines.map((l) => [l.version, l.status, l.calibrated ?? null])).toEqual([[2, 'advisory', '2026-11-24T09:00:00Z'], [1, 'uncalibrated', null]]);
  });
});

describe('belowBar', () => {
  it('is empty at the bar', () => {
    expect(belowBar(criterion({ held_out: 30, kappa_lower: 0.6 }), BAR)).toEqual([]);
  });

  it('names too few labels', () => {
    expect(belowBar(criterion({ held_out: 29, kappa_lower: 0.9 }), BAR)).toEqual(['too few labels']);
  });

  it('names a lowest likely agreement under the bar', () => {
    expect(belowBar(criterion({ held_out: 40, kappa_lower: 0.59 }), BAR)).toEqual(['lowest likely agreement under 0.60']);
  });

  it('names a missing lowest likely agreement as under the bar', () => {
    expect(belowBar(criterion({ held_out: 40, kappa_lower: null }), BAR)).toEqual(['lowest likely agreement under 0.60']);
    // Even with a bar of 0, which a null lower bound would pass if it counted as 0.
    const zero = barOf({ criteria: [], calibration: { min_kappa: 0 } });
    expect(belowBar(criterion({ held_out: 40, kappa_lower: null }), zero)).toEqual(['lowest likely agreement under 0.00']);
    expect(belowBar(criterion({ held_out: 40, kappa_lower: 0 }), zero)).toEqual([]);
  });

  it('names both, and uses the rubric\'s own bar', () => {
    const bar = barOf({ criteria: [], calibration: { min_labels: 20, min_kappa: 0.7 } });
    expect(belowBar(criterion({ held_out: 19, kappa_lower: 0.65 }), bar)).toEqual(['too few labels', 'lowest likely agreement under 0.70']);
    expect(belowBar(criterion({ held_out: 20, kappa_lower: 0.7 }), bar)).toEqual([]);
  });
});

describe('barOf', () => {
  it('fills the defaults: 30 labels, kappa 0.6', () => {
    expect(barOf(undefined)).toEqual({ min_labels: 30, min_kappa: 0.6, double_label_share: 0 });
    expect(barOf({ criteria: [], calibration: { min_labels: 0, min_kappa: null } })).toEqual({ min_labels: 30, min_kappa: 0.6, double_label_share: 0 });
    expect(barOf({ criteria: [], calibration: { min_labels: 12, min_kappa: 0, double_label_share: 0.1 } })).toEqual({ min_labels: 12, min_kappa: 0, double_label_share: 0.1 });
  });
});

describe('lowestBound and fewestLabels', () => {
  it('pick the lowest lower bound and the fewest held-out labels over criteria', () => {
    const c = cal('x', 1, 1, [0.8, null, 0.55]);
    expect(lowestBound(c)).toBe(0.55);
    expect(fewestLabels(c)).toBe(10);
    expect(lowestBound(cal('y', 1, 1, [null]))).toBeNull();
    expect(fewestLabels(cal('z', 1, 1, []))).toBeNull();
  });
});

describe('driftPoints', () => {
  it('runs oldest first over the newest version only, the lowest bound of each, leaving out a calibration with none', () => {
    const a = answer({
      version: 2,
      calibration: cal('n', 2, 24, [0.7, 0.42]),
      history: [cal('m', 2, 23, [null]), cal('l', 2, 22, [0.63]), cal('old', 1, 21, [0.9]), cal('k', 2, 20, [0.66, 0.8])],
    });
    expect(driftPoints(a)).toEqual([
      { at: '2026-11-20T09:00:00Z', lower: 0.66 },
      { at: '2026-11-22T09:00:00Z', lower: 0.63 },
      { at: '2026-11-24T09:00:00Z', lower: 0.42 },
    ]);
  });

  it('counts a calibration the history repeats once', () => {
    const n = cal('n', 1, 24, [0.5]);
    expect(driftPoints(answer({ version: 1, calibration: n, history: [n] }))).toHaveLength(1);
  });

  it('is empty with no calibration', () => {
    expect(driftPoints(calibrations['helpful-pair'])).toEqual([]);
  });

  it('orders by time, not by text', () => {
    // Go drops trailing zeros, so .5Z sorts before 00Z as text though it is later; +02:00 is two hours earlier.
    const a = answer({
      version: 2,
      calibration: cal('late', 2, 24, [0.5], { created_at: '2026-11-24T09:00:00.5Z' }),
      history: [
        cal('mid', 2, 24, [0.6]), cal('early', 2, 24, [0.7], { created_at: '2026-11-24T10:00:00+02:00' }),
        cal('v1-old', 1, 24, [0.7], { status: 'advisory' }), cal('v1-new', 1, 24, [0.7], { status: 'gate', reason: '', created_at: '2026-11-24T09:00:00.5Z' }),
      ],
    });
    expect(driftPoints(a).map((p) => p.lower)).toEqual([0.7, 0.6, 0.5]);
    expect(versionStatuses(a)[1]).toEqual({ version: 1, status: 'gate', reason: undefined, calibrated: '2026-11-24T09:00:00.5Z' });
  });
});

describe('formatting', () => {
  it('writes kappas with 2 decimals and tones each status', () => {
    expect(fmtKappa(0.4213)).toBe('0.42');
    expect(fmtKappa(1)).toBe('1.00');
    expect(fmtKappa(null)).toBe('-');
    expect(statusTone('gate')).toBe('green');
    expect(statusTone('advisory')).toBe('amber');
    expect(statusTone('uncalibrated')).toBe('outline');
  });

  it('orders a matrix by the rubric\'s choices, then the calibration\'s own', () => {
    const c = criterion({ choices: ['no', 'maybe', 'yes'] });
    expect(choiceOrder(c, ['yes', 'no'])).toEqual([{ key: 'yes', at: 2 }, { key: 'no', at: 0 }, { key: 'maybe', at: 1 }]);
    expect(choiceOrder(c)).toEqual([{ key: 'no', at: 0 }, { key: 'maybe', at: 1 }, { key: 'yes', at: 2 }]);
  });
});

describe('trustWords', () => {
  const trust = (over: Partial<JudgeTrust> = {}): JudgeTrust => ({
    counts: false, status: 'advisory', reason: '', labels: 19, agreed: 19, min_labels: 30, kappa: 1, kappa_estimate: 1, min_kappa: 0.6,
    labels_now: 34, to_go: 11, calibrated_at: '2026-11-24T09:00:00Z', run: 'run-cal-1', ...over,
  });
  const what = (over: Partial<JudgeWhat> = {}): JudgeWhat => ({
    rubric: 'helpful', rubric_version: 1, criteria: [], kind: 'classify', model: 'judge-1', reasoning: false, ...over,
  });

  it('says a judge at gate counts, with its numbers', () => {
    expect(trustWords(trust({ counts: true, status: 'gate', labels: 34, agreed: 32, kappa: 0.81, kappa_estimate: 0.9, to_go: 0 }), what())).toEqual({
      title: 'Trusted: its scores count',
      detail: 'It agrees with people on 32 of 34 held-out answers. Agreement 0.90, lowest likely 0.81, needs 0.60.',
      tone: 'ok',
    });
  });

  it('says how many labels are still needed', () => {
    expect(trustWords(trust(), what())).toEqual({
      title: 'Not trusted yet: it agrees with people on 19 of 19 held-out answers, but 30 are needed before its scores count',
      detail: 'Only held-out answers count, about half of what people label. Label more, then calibrate it again.',
      tone: 'warn',
    });
    expect(trustWords(trust({ labels: 1, agreed: 1, to_go: 29 }), what()).title)
      .toBe('Not trusted yet: it agrees with people on 1 of 1 held-out answer, but 30 are needed before its scores count');
  });

  it('checks the labels before the kappa, as the server does', () => {
    expect(trustWords(trust({ labels: 12, agreed: 9, kappa: 0.42, to_go: 18 }), what()).title)
      .toBe('Not trusted yet: it agrees with people on 9 of 12 held-out answers, but 30 are needed before its scores count');
  });

  it('says a judge that agrees too seldom, or whose kappa could not be measured', () => {
    expect(trustWords(trust({ labels: 34, agreed: 25, kappa: 0.42, to_go: 0 }), what())).toEqual({
      title: 'Not trusted: it agrees with people too seldom',
      detail: 'It agrees with people on 25 of 34 held-out answers. Agreement 1.00, lowest likely 0.42, needs 0.60.',
      tone: 'warn',
    });
    expect(trustWords(trust({ labels: 34, agreed: 30, kappa: null, to_go: 0 }), what()).detail)
      .toBe('Its agreement could not be measured on these answers. It needs 0.60.');
  });

  it('says a judge never calibrated', () => {
    const never = trust({
      status: 'uncalibrated', labels: 0, agreed: 0, kappa: null, kappa_estimate: null, to_go: 30, calibrated_at: undefined, run: undefined,
    });
    expect(trustWords(never, what())).toEqual({
      title: 'Not trusted yet: it has not been calibrated',
      detail: 'Label answers, then calibrate it against them.',
      tone: 'warn',
    });
    // The held-out labels people already gave count toward to_go: short of the bar, label more.
    expect(trustWords({ ...never, labels: 19, to_go: 11 }, what()).detail).toBe('Label answers, then calibrate it against them.');
    // At the bar, calibrating is the next step.
    expect(trustWords({ ...never, labels: 31, to_go: 0, labels_now: 64 }, what())).toEqual({
      title: 'Not trusted yet: it has not been calibrated',
      detail: 'It has the held-out labels it needs. Calibrate it against them.',
      tone: 'warn',
    });
  });

  it('says a judge changed since its last calibration', () => {
    // The model or the rubric's choices changed: the status reads uncalibrated, with no reason.
    expect(trustWords(trust({ status: 'uncalibrated', labels: 34, to_go: 0 }), what())).toEqual({
      title: 'Not trusted: it changed since its last calibration',
      detail: "Its model or its rubric's choices changed after it was calibrated. Calibrate it again.",
      tone: 'warn',
    });
    // A gate judge demoted after its model changed keeps numbers that meet the bar.
    expect(trustWords(trust({ labels: 34, agreed: 33, kappa: 0.8, to_go: 0, reason: 'model judge-1 changed' }), what())).toEqual({
      title: 'Not trusted: it changed since its last calibration',
      detail: 'Model judge-1 changed. Calibrate it again.',
      tone: 'warn',
    });
  });

  it('says a runner judge is not run, before anything else', () => {
    expect(trustWords(trust({ status: 'uncalibrated', calibrated_at: undefined }), what({ model: undefined, runner: 'cli/small-1' }))).toEqual({
      title: 'Not run: bobr runs no runner judge',
      detail: 'A run or calibration that uses it is refused. Give it a model or a panel to use it.',
      tone: 'none',
    });
  });

  it('says a pairwise judge is not calibrated yet', () => {
    expect(trustWords(trust({ status: 'uncalibrated', calibrated_at: undefined }), what({ kind: 'pairwise' }))).toEqual({
      title: 'Not trusted: a judge that compares two answers is not calibrated yet',
      detail: 'Runs show its verdicts and never count them.',
      tone: 'none',
    });
  });
});

describe('heldOutWords', () => {
  it('reads short of the bar as "of", and past it as how many with the bar beside', () => {
    expect(heldOutWords(19, 30)).toBe('19 of 30 held-out labels');
    expect(heldOutWords(30, 30)).toBe('30 held-out labels (30 needed)');
    expect(heldOutWords(32, 20)).toBe('32 held-out labels (20 needed)');
    expect(heldOutWords(1, 1)).toBe('1 held-out label (1 needed)');
    expect(heldOutWords(1_200)).toBe('1,200 held-out labels');
  });
});

describe('kappaWords', () => {
  it('gives the agreement, its lowest likely value the bar checks, and the bar, each with 2 decimals', () => {
    expect(kappaWords(0.93, 0.76, 0.6)).toBe('Agreement 0.93, lowest likely 0.76, needs 0.60');
    expect(kappaWords(null, 0.76, 0.6)).toBe('Agreement: lowest likely 0.76, needs 0.60');
    expect(kappaWords(0.93, null, 0.6)).toBe('No agreement measured yet, needs 0.60');
  });

  it('says a range in words', () => {
    expect(rangeWords(0.42, 0.88)).toBe('likely between 0.42 and 0.88');
    expect(rangeWords(1, 1)).toBe('likely 1.00');
  });

  it('names a version as the trust card does', () => {
    expect([VERSION_WORDS.gate, VERSION_WORDS.advisory, VERSION_WORDS.uncalibrated]).toEqual(['trusted', 'not trusted yet', 'not calibrated']);
  });
});

describe('weakestCriterion', () => {
  it('is the criterion with the lowest lower bound, the first on a tie, and none without bounds', () => {
    const c = cal('w', 1, 1, []);
    c.metrics.criteria = [
      criterion({ criterion: 'a', kappa: 0.9, kappa_lower: 0.7 }),
      criterion({ criterion: 'b', kappa: 0.71, kappa_lower: 0.42 }),
      criterion({ criterion: 'c', kappa: 0.5, kappa_lower: 0.42 }),
      criterion({ criterion: 'd', kappa: null, kappa_lower: null }),
    ];
    expect(weakestCriterion(c)?.criterion).toBe('b');
    expect(weakestCriterion(c)?.kappa).toBe(0.71);
    expect(weakestCriterion(cal('y', 1, 1, [null]))).toBeNull();
    expect(weakestCriterion(cal('z', 1, 1, []))).toBeNull();
  });
});
