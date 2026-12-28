// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { NONE } from '../../lib/format';
import {
  codeDiffOf,
  diffTone,
  type EvalRun,
  type GateDecision,
  decidedBy,
  decidedText,
  fmtBetween,
  fmtDiff,
  fmtInterval,
  fmtScore,
  gateCandidate,
  headline,
  judgesBelowGate,
  judgesOf,
  lastDone,
  type PairedDiff,
  plural,
  recorded,
  runStatus,
  seesHoldout,
  trendPoints,
  trendText,
} from './evals';
import { runs as fixtureRuns } from './fixtures';

function run(id: string, over: Partial<EvalRun> = {}): EvalRun {
  return {
    ...fixtureRuns['run-q1'],
    id,
    ...over,
  };
}

const summaryWith = (score: number | null) => ({
  candidates: [{ ...fixtureRuns['run-q1'].summary!.candidates[0], score, low: score, high: score }],
});

const diff = (over: Partial<PairedDiff>): PairedDiff => ({ candidate: 'a', baseline: 'b', n: 10, diff: 0, low: -0.1, high: 0.1, ...over });

describe('trendPoints', () => {
  it('keeps done runs of kind run and rescore with a score, oldest first', () => {
    const rs = [
      run('new', { created_at: '2026-11-24T00:00:00Z', summary: summaryWith(0.9) }),
      run('running', { status: 'running', summary: null }),
      run('calib', { kind: 'calibration', summary: summaryWith(0.5) }),
      run('noscore', { summary: summaryWith(null) }),
      run('rescored', { kind: 'rescore', created_at: '2026-11-22T00:00:00Z', summary: summaryWith(0.8) }),
      run('old', { created_at: '2026-11-20T00:00:00Z', summary: summaryWith(0.7) }),
    ];
    expect(trendPoints(rs).map((p) => [p.id, p.score])).toEqual([['old', 0.7], ['rescored', 0.8], ['new', 0.9]]);
  });

  it("takes a run's challenger score, not its baseline's", () => {
    const q2 = fixtureRuns['run-q2'];
    expect(q2.summary!.candidates[0].candidate).toBe(q2.baseline);
    expect(trendPoints([q2]).map((p) => [p.id, p.score, p.low, p.high])).toEqual([['run-q2', 0.97, 0.847, 0.995]]);
  });

  it("reads the run's verdict when the list carries one, and marks a code checks score", () => {
    const withVerdict = { ...run('v', { summary: summaryWith(0.9) }), verdict: { score: 1, low: 0.898, high: 1, measure: 'code_score' as const } };
    const fullScore = { ...run('f', { summary: summaryWith(0.9) }), verdict: { score: 0.8, low: 0.7, high: 0.9, measure: 'score' as const } };
    const noScore = { ...run('n', { summary: summaryWith(0.6) }), verdict: { score: null, low: null, high: null, measure: 'code_score' as const } };
    expect(trendPoints([withVerdict, fullScore, noScore]).map((p) => [p.id, p.score, p.low, p.high, p.codeChecks])).toEqual([
      ['n', 0.6, 0.6, 0.6, false],
      ['f', 0.8, 0.7, 0.9, false],
      ['v', 1, 0.898, 1, true],
    ]);
  });

  it('keeps at most the newest 20', () => {
    const rs = Array.from({ length: 25 }, (_, i) => run(`r${i}`, { summary: summaryWith(0.5) }));
    const ids = trendPoints(rs).map((p) => p.id);
    expect(ids).toHaveLength(20);
    expect(ids[0]).toBe('r19');
    expect(ids[19]).toBe('r0');
  });
});

describe('trendText', () => {
  const pt = (score: number, codeChecks: boolean) => ({ score, codeChecks });
  it('says when the scores are on the code checks', () => {
    expect(trendText([pt(0.9, false), pt(0.97, false)])).toBe('0.970, 0.900-0.970 over 2 runs');
    expect(trendText([pt(1, true), pt(1, true), pt(1, true)])).toBe('1.000, 1.000-1.000 over 3 runs, on the code checks');
    expect(trendText([pt(0.9, false), pt(1, true), pt(1, true)])).toBe('1.000, 0.900-1.000 over 3 runs, 2 of them on the code checks');
    expect(trendText([pt(1, true)])).toBe('1.000, on the code checks');
    expect(trendText([pt(1, false)])).toBe('1.000');
  });
});

describe('picking runs', () => {
  it('lastDone is the newest done run with a summary', () => {
    expect(lastDone([run('a', { status: 'running', summary: null }), run('b', { summary: null }), run('c'), run('d')])?.id).toBe('c');
    expect(lastDone([run('a', { status: 'failed' })])).toBeUndefined();
  });

  it('gateCandidate is the newest done run with a baseline, never an imported one', () => {
    const rs = [
      run('running', { status: 'running', baseline: 'b' }),
      run('nobase'),
      run('imported', { kind: 'import', baseline: 'b' }),
      run('based', { baseline: 'b' }),
      run('older', { baseline: 'b' }),
    ];
    expect(gateCandidate(rs)?.id).toBe('based');
    expect(gateCandidate([run('nobase')])).toBeUndefined();
  });
});

describe('headline', () => {
  const cand = (candidate: string) => ({ ...fixtureRuns['run-q1'].summary!.candidates[0], candidate });

  it('is the first candidate that is not the baseline', () => {
    const summary = { candidates: [cand('variant:default'), cand('model:a'), cand('model:b')] };
    expect(headline({ baseline: 'variant:default', summary })?.candidate).toBe('model:a');
  });

  it('is the first candidate without a baseline, or when only the baseline has a summary', () => {
    expect(headline({ summary: { candidates: [cand('model:a'), cand('model:b')] } })?.candidate).toBe('model:a');
    expect(headline({ baseline: 'variant:default', summary: { candidates: [cand('variant:default')] } })?.candidate).toBe('variant:default');
    expect(headline({ summary: null })).toBeUndefined();
  });
});

describe('judgesOf', () => {
  it('names each judge once, in scorer order, and skips code scorers', () => {
    expect(judgesOf({
      scorers: [
        { name: 'format', type: 'regex', pattern: 'x' },
        { name: 'b', type: 'judge', judge: 'beta' },
        { name: 'p', type: 'pairwise', judge: 'alpha' },
        { name: 'b2', type: 'judge', judge: 'beta' },
      ],
    })).toEqual(['beta', 'alpha']);
    expect(judgesOf({ scorers: [{ name: 'format', type: 'regex', pattern: 'x' }] })).toEqual([]);
    expect(judgesOf(undefined)).toEqual([]);
  });
});

describe('diffTone', () => {
  it('is worse when the interval is below 0, better above, else no clear difference', () => {
    expect(diffTone({ low: -0.2, high: -0.01 })).toEqual({ tone: 'fail', text: 'worse' });
    expect(diffTone({ low: 0.01, high: 0.2 })).toEqual({ tone: 'ok', text: 'better' });
    expect(diffTone({ low: -0.061, high: 0.121 })).toEqual({ tone: 'none', text: 'no clear difference' });
    expect(diffTone({ low: null, high: null })).toEqual({ tone: 'none', text: 'no clear difference' });
  });
});

describe('seesHoldout', () => {
  it('lets people and admin keys see held-out detail', () => {
    expect(seesHoldout({ project: 'demo', name: 'ana@example.com', kind: 'user', role: 'read' })).toBe(true);
    expect(seesHoldout({ project: 'demo', name: 'ci', kind: 'key', role: 'admin' })).toBe(true);
    expect(seesHoldout({ project: 'demo', name: 'ci', kind: 'key', role: 'change' })).toBe(false);
    expect(seesHoldout(undefined)).toBe(false);
  });
});

describe('codeDiffOf', () => {
  it('finds the code diff of the same pair', () => {
    const d = diff({ candidate: 'a', baseline: 'b' });
    const code = diff({ candidate: 'a', baseline: 'b', diff: 0 });
    expect(codeDiffOf({ candidates: [], code_diffs: [diff({ candidate: 'x', baseline: 'b' }), code] }, d)).toBe(code);
    expect(codeDiffOf({ candidates: [], code_diffs: [diff({ candidate: 'x', baseline: 'b' })] }, d)).toBeUndefined();
    expect(codeDiffOf({ candidates: [] }, d)).toBeUndefined();
    expect(codeDiffOf(null, d)).toBeUndefined();
  });
});

describe('runStatus', () => {
  it('colors each status and adds the stop reason', () => {
    expect(runStatus({ status: 'done' })).toEqual({ tone: 'green', text: 'done' });
    expect(runStatus({ status: 'running' })).toEqual({ tone: 'neutral', text: 'running' });
    expect(runStatus({ status: 'paused', stop_reason: 'budget' })).toEqual({ tone: 'amber', text: 'paused: budget' });
    expect(runStatus({ status: 'stopped', stop_reason: 'budget' })).toEqual({ tone: 'amber', text: 'stopped: budget' });
    expect(runStatus({ status: 'failed' })).toEqual({ tone: 'fail', text: 'failed' });
  });
});

describe('formats', () => {
  it("writes scores, intervals and diffs with a real minus sign, and the table's dash for none", () => {
    expect(fmtScore(0.93939)).toBe('0.939');
    expect(fmtScore(1)).toBe('1.000');
    expect(fmtScore(-0.061)).toBe('\u22120.061');
    // A score that rounds to nothing has no sign.
    expect(fmtScore(-0.0001)).toBe('0.000');
    expect(fmtScore(null)).toBe(NONE);
    expect(fmtInterval(0.804, 0.983)).toBe('[0.804, 0.983]');
    expect(fmtInterval(-0.061, 0.121)).toBe('[\u22120.061, 0.121]');
    expect(fmtInterval(null, null)).toBe(NONE);
    expect(fmtInterval(0.1, undefined)).toBe(NONE);
    // The same range in words, as a page writes it beside its value: "0.939, between 0.804 and 0.983".
    expect(fmtBetween(0.804, 0.983)).toBe('between 0.804 and 0.983');
    expect(fmtBetween(-0.061, 0.121)).toBe('between \u22120.061 and 0.121');
    expect(fmtBetween(0, 0)).toBe('between 0.000 and 0.000');
    expect(fmtBetween(null, null)).toBe(NONE);
    expect(fmtBetween(0.1, undefined)).toBe(NONE);
    expect(fmtDiff(0.03)).toBe('+0.030');
    expect(fmtDiff(-0.012)).toBe('\u22120.012');
    // As the kit's delta: a change that rounds to nothing has no sign.
    expect(fmtDiff(0)).toBe('0.000');
    expect(fmtDiff(-0.0001)).toBe('0.000');
    expect(fmtDiff(null)).toBe(NONE);
    // Never the hyphen a keyboard types: it reads as a dash, and an empty cell's dash as a minus.
    for (const said of [fmtScore(-1), fmtInterval(-1, -0.5), fmtDiff(-1), fmtScore(null), fmtDiff(undefined)]) expect(said).not.toContain('-');
  });
});

describe('the gate and the numbers a run recorded', () => {
  it("reads the judges the gate leaves out from the server's reasons", () => {
    const below = judgesBelowGate({
      answer: 'undecided',
      reasons: [
        'decided on the code checks',
        'judge helpful v2 is advisory (too few held-out labels): its scores are shown, not counted',
        'judge tone v1 is uncalibrated: its scores are shown, not counted',
        'the run is still running',
      ],
    });
    expect([...below]).toEqual([['helpful', 'advisory'], ['tone', 'uncalibrated']]);
    expect(judgesBelowGate(undefined).size).toBe(0);
  });

  it('counts a 0 as not recorded only on an imported run', () => {
    expect(recorded(0, true)).toBe(false);
    expect(recorded(0, false)).toBe(true);
    expect(recorded(0.2, true)).toBe(true);
    expect(recorded(null, false)).toBe(false);
  });
});

describe('plural', () => {
  it('writes a count and its noun', () => {
    expect(plural(1, 'repeat')).toBe('1 repeat');
    expect(plural(34, 'case')).toBe('34 cases');
    expect(plural(2, 'loss', 'losses')).toBe('2 losses');
    expect(plural(1200, 'case')).toBe('1,200 cases');
  });
});

describe('who decided a result', () => {
  const suite = (scorers: { name: string; type: string; judge?: string }[]) => ({ specs: { suite: { scorers } } }) as unknown as Pick<EvalRun, 'specs'>;
  const gate = { reasons: ['judge helpful v2 is advisory (too few held-out labels): its scores are shown, not counted'] } as unknown as GateDecision;

  it('names the judge behind a judge check, so a page can link it, and says a judge scored it', () => {
    const run = suite([{ name: 'quality', type: 'judge', judge: 'helpful' }, { name: 'format', type: 'contains' }]);
    expect(decidedBy(run, 'quality')).toEqual({ verb: 'scored by', name: 'quality', judge: 'helpful', note: undefined });
    expect(decidedText(run, 'quality')).toBe('scored by quality');
  });

  it('says any other check decided it, with no judge to link', () => {
    const run = suite([{ name: 'format', type: 'contains' }]);
    expect(decidedBy(run, 'format')).toEqual({ verb: 'decided by', name: 'format' });
    expect(decidedBy({ specs: {} }, 'format')).toEqual({ verb: 'decided by', name: 'format' });
    expect(decidedText(run, 'format')).toBe('decided by format');
  });

  it('notes a judge the gate leaves out, as the gate words it', () => {
    const run = suite([{ name: 'helpful', type: 'judge', judge: 'helpful' }]);
    expect(decidedBy(run, 'helpful', gate).note).toBe('advisory, not in the gate');
    expect(decidedText(run, 'helpful', gate)).toBe('scored by helpful (advisory, not in the gate)');
  });
});
