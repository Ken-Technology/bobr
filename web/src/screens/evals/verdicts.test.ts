// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { RunVerdict, VerdictReason } from './evals';
import { headlineVerdict, reasonWords, RESULT_TONE, RESULT_WORDS, resultTone, sentenceReason, soFarWords, undecidedWhy, whyLines } from './verdicts';

// ALL is every reason code the API names. It is typed by the API's enum, so typecheck fails here when
// the API adds a code or drops one.
const ALL: Record<VerdictReason['code'], true> = {
  run_running: true, run_paused_daily_cap: true, run_paused: true, run_cap_reached: true, run_stopped: true,
  run_failed: true, run_status: true, imported_run: true, baseline_imported: true, wrong_split: true, no_suite: true,
  judge_not_counted: true, no_score_counts: true, no_candidate: true, no_summary: true, grader_errors: true,
  generation_errors: true, too_few_cases: true, code_checks: true, diff: true, score_vs_min: true,
  limits_not_measured: true, cost_over: true, latency_over: true, no_bar: true, is_baseline: true,
};

// full is a line of code with every field set.
const full = (code: VerdictReason['code'], over: Partial<VerdictReason> = {}): VerdictReason => ({
  code, text: `the gate's line for ${code}`, effect: 'blocks', candidate: 'model:small-2', judge: 'helpful', judge_version: 2,
  judge_status: 'advisory', why: 'too few held-out labels', count: 4, of: 34, value: 0.12, limit: 0.1,
  split: 'dev', want_split: 'holdout', until: '2026-11-27T00:00:00Z', ...over,
});

const verdict = (candidate: string, role: RunVerdict['role'], over: Partial<RunVerdict> = {}): RunVerdict => ({
  candidate, role, result: 'passed', against: role === 'baseline' ? 'none' : 'baseline', n: 33, score: 1, low: 0.9, high: 1,
  min_n: 20, sentence: '', reasons: [], ...over,
});

describe('reasonWords', () => {
  it('words every code the API names, never as the gate text', () => {
    const seen = new Set<string>();
    for (const code of Object.keys(ALL) as VerdictReason['code'][]) {
      const s = reasonWords(full(code));
      expect(s, code).not.toBe(full(code).text);
      expect(s, code).toMatch(/^[A-Z`].*\.$/);
      expect(s, code).not.toMatch(/\u2014/);
      seen.add(s);
    }
    // Each code has a sentence of its own.
    expect(seen.size).toBe(Object.keys(ALL).length);
  });

  it('words a line from its fields', () => {
    expect(reasonWords(full('judge_not_counted', { effect: 'info' })))
      .toBe('`helpful` v2 is not trusted yet, so its scores do not count: too few held-out labels.');
    expect(reasonWords(full('judge_not_counted', { effect: 'info', judge_status: 'uncalibrated', why: undefined })))
      .toBe("`helpful` v2 has not been checked against people's labels yet, so its scores do not count.");
    expect(reasonWords(full('grader_errors', { count: 2, of: 10, limit: 0.1 })))
      .toBe('The checks could not score 2 of 10 answers from `model:small-2`, more than the 10% allowed.');
    expect(reasonWords(full('generation_errors', { count: 3, of: 10, limit: 0.1 })))
      .toBe('`model:small-2` returned an error for 3 of 10 answers, more than the 10% allowed.');
    expect(reasonWords(full('too_few_cases', { count: 12, limit: 20, text: '12 cases scored by both sides, fewer than min_n 20' })))
      .toBe('Only 12 cases were scored on both sides; a result needs at least 20.');
    expect(reasonWords(full('too_few_cases', { count: 1, limit: 20, text: '1 cases scored, fewer than min_n 20' })))
      .toBe('Only 1 case was scored; a result needs at least 20.');
    expect(reasonWords(full('too_few_cases', { count: 0, limit: 20, text: '0 cases scored by both sides, fewer than min_n 20' })))
      .toBe('No case was scored on both sides; a result needs at least 20.');
    expect(reasonWords(full('wrong_split'))).toBe('The run used the dev split, and the result reads the holdout split.');
    expect(reasonWords(full('diff', { effect: 'fails', value: -0.06, limit: 0.02 })))
      .toBe("The score is 0.060 below the baseline's, more than the drop of 0.020 allowed.");
    expect(reasonWords(full('diff', { effect: 'info', value: 0.031, limit: 0.02 })))
      .toBe("The score is 0.031 above the baseline's; a drop of at most 0.020 is allowed.");
    expect(reasonWords(full('diff', { effect: 'info', value: -0.012, limit: 0.02 })))
      .toBe("The score is 0.012 below the baseline's; a drop of at most 0.020 is allowed.");
    expect(reasonWords(full('diff', { effect: 'info', value: 0, limit: 0.02 })))
      .toBe("The score is the same as the baseline's; a drop of at most 0.020 is allowed.");
    expect(reasonWords(full('diff', { effect: 'fails', value: -0.06, limit: 0 })))
      .toBe("The score is 0.060 below the baseline's, and this suite's gate allows no drop.");
    expect(reasonWords(full('diff', { effect: 'info', value: 0.031, limit: 0 })))
      .toBe("The score is 0.031 above the baseline's; this suite's gate allows no drop.");
    expect(reasonWords(full('diff', { effect: 'info', value: 0, limit: 0 })))
      .toBe("The score is the same as the baseline's; this suite's gate allows no drop.");
    expect(reasonWords(full('score_vs_min', { effect: 'fails', value: 0.71, limit: 0.8 })))
      .toBe("The score 0.710 is below the suite's minimum of 0.800.");
    expect(reasonWords(full('score_vs_min', { effect: 'info', value: 0.85, limit: 0.8 })))
      .toBe("The score is 0.850; the suite's minimum is 0.800.");
    expect(reasonWords(full('cost_over', { effect: 'fails', value: 0.0031, limit: 0.0025 })))
      .toBe('`model:small-2` costs $0.0031 per answer, above the $0.0025 limit.');
    // A cost per answer and its limit keep their decimals: to the cent this would read "$0.01 ... above the $0.01 limit".
    expect(reasonWords(full('cost_over', { effect: 'fails', value: 0.0123, limit: 0.01 })))
      .toBe('`model:small-2` costs $0.0123 per answer, above the $0.01 limit.');
    expect(reasonWords(full('latency_over', { effect: 'fails', value: 2400, limit: 2000 })))
      .toBe('`model:small-2` takes 2.4\u00a0s at p95, above the 2.0\u00a0s limit.');
    expect(reasonWords(full('run_paused_daily_cap'))).toBe('The run is paused by the daily test cap until Nov 27, 00:00 UTC.');
    expect(reasonWords(full('run_stopped', { why: 'stopped by ana@example.com.' })))
      .toBe('The run was stopped before it finished: stopped by ana@example.com.');
    expect(reasonWords(full('baseline_imported', { candidate: 'variant:default' })))
      .toBe('The baseline `variant:default` is an imported run, and an imported run never decides a result.');
  });

  it('words the stop reasons the server sets', () => {
    expect(reasonWords(full('run_stopped', { why: 'requested' }))).toBe('Someone stopped the run before it finished.');
    expect(reasonWords(full('run_stopped', { why: 'client_gone' })))
      .toBe('The run stopped before it finished: the client running it stopped answering.');
    expect(reasonWords(full('run_stopped', { why: undefined }))).toBe('The run was stopped before it finished.');
  });

  it("shows the gate's own text for a code it does not know, or a line without the fields it needs", () => {
    const newer = { ...full('run_running'), code: 'a_newer_rule', text: 'a line from a newer server' } as unknown as VerdictReason;
    expect(reasonWords(newer)).toBe('a line from a newer server');
    const bare: VerdictReason = { code: 'grader_errors', effect: 'blocks', text: 'grader errors on model:small-2: 2 of 10, above max_grader_errors 0.100' };
    expect(reasonWords(bare)).toBe(bare.text);
    const noSplit: VerdictReason = { code: 'wrong_split', effect: 'blocks', text: 'the run is on split dev; the gate reads holdout' };
    expect(reasonWords(noSplit)).toBe(noSplit.text);
    const proto = { ...full('run_running'), code: 'constructor', text: 'a line named like a built-in' } as unknown as VerdictReason;
    expect(reasonWords(proto)).toBe(proto.text);
  });
});

describe('soFarWords', () => {
  it('says how many cases have a result so far', () => {
    expect(soFarWords(0)).toBe('No case has a result yet.');
    expect(soFarWords(1)).toBe('So far 1 case has a result.');
    expect(soFarWords(1200)).toBe('So far 1,200 cases have a result.');
  });
});

describe('headlineVerdict', () => {
  it('leads with the first candidate, else the first verdict', () => {
    const base = verdict('variant:default', 'baseline');
    expect(headlineVerdict([base, verdict('model:small-2', 'candidate'), verdict('model:large-1', 'candidate')])?.candidate).toBe('model:small-2');
    expect(headlineVerdict([base])).toBe(base);
    expect(headlineVerdict([])).toBeUndefined();
    expect(headlineVerdict(undefined)).toBeUndefined();
  });
});

describe('whyLines', () => {
  it('lists the blocking and failing lines in order, as sentences, and leaves out the ones that explain', () => {
    const v = verdict('model:small-2', 'candidate', {
      result: 'failed',
      reasons: [
        full('code_checks', { effect: 'info' }),
        full('diff', { effect: 'fails', value: -0.06, limit: 0.02 }),
        full('judge_not_counted', { effect: 'info' }),
        full('cost_over', { effect: 'fails', value: 0.0031, limit: 0.0025 }),
      ],
    });
    expect(whyLines(v)).toEqual([
      "The score is 0.060 below the baseline's, more than the drop of 0.020 allowed.",
      '`model:small-2` costs $0.0031 per answer, above the $0.0025 limit.',
    ]);
    expect(whyLines(verdict('model:small-2', 'candidate'))).toEqual([]);
  });
});

describe('sentenceReason', () => {
  it("is the line the server's sentence says", () => {
    const split = full('wrong_split');
    const noBar = full('no_bar');
    const running = full('run_running');
    const drop = full('diff', { effect: 'fails', value: -0.06, limit: 0.02 });
    const cost = full('cost_over', { effect: 'fails', value: 0.0031, limit: 0.0025 });
    const info = full('code_checks', { effect: 'info' });
    // A verdict with no bar says it has none, whatever else blocks it.
    expect(sentenceReason(verdict('variant:default', 'baseline', { result: 'undecided', reasons: [info, split, noBar] }))).toBe(noBar);
    const isBase = full('is_baseline', { effect: 'info' });
    expect(sentenceReason(verdict('variant:default', 'baseline', { result: 'undecided', reasons: [split, isBase] }))).toBe(isBase);
    // Else the first line that blocks or fails.
    expect(sentenceReason(verdict('model:small-2', 'candidate', { result: 'undecided', reasons: [info, running, split] }))).toBe(running);
    expect(sentenceReason(verdict('model:small-2', 'candidate', { result: 'failed', reasons: [info, drop, cost] }))).toBe(drop);
    // A pass says none.
    expect(sentenceReason(verdict('model:small-2', 'candidate', { reasons: [info] }))).toBeUndefined();
  });
});

describe('the result words', () => {
  it('names and tones each result', () => {
    expect(RESULT_WORDS).toEqual({ passed: 'Passed', failed: 'Failed', undecided: 'Undecided' });
    expect(RESULT_TONE).toEqual({ passed: 'ok', failed: 'fail', undecided: 'warn' });
  });

  it('draws an undecided result plain: amber is for a warning or something stale, and it is neither', () => {
    expect(resultTone('passed')).toBe('ok');
    expect(resultTone('failed')).toBe('fail');
    expect(resultTone('undecided')).toBe('neutral');
  });
});

describe('undecidedWhy', () => {
  const open = (over: Partial<RunVerdict> = {}) => verdict('model:small-2', 'candidate', { result: 'undecided', ...over });

  it('says in a few words the line that keeps a verdict open, the one its sentence gives', () => {
    const info = full('code_checks', { effect: 'info' });
    expect(undecidedWhy(open({ against: 'none', reasons: [info, full('wrong_split'), full('no_bar')] }))).toBe('no baseline');
    expect(undecidedWhy(open({ reasons: [info, full('wrong_split'), full('too_few_cases')] }))).toBe('dev split');
    expect(undecidedWhy(open({ reasons: [full('too_few_cases')] }))).toBe('too few cases');
    expect(undecidedWhy(open({ reasons: [full('imported_run'), full('no_suite')] }))).toBe('imported');
    expect(undecidedWhy(open({ reasons: [full('no_score_counts')] }))).toBe('no score counts');
    expect(undecidedWhy(open({ reasons: [full('grader_errors')] }))).toBe('too many unscored answers');
    expect(undecidedWhy(open({ reasons: [full('run_cap_reached')] }))).toBe('spend cap reached');
  });

  it('has words for every line that can block a verdict', () => {
    for (const code of Object.keys(ALL) as VerdictReason['code'][]) {
      const said = undecidedWhy(open({ reasons: [full(code)] }));
      expect(said, code).not.toBe('');
      // A line it has no words of its own for is the gate's text: never nothing.
      if (said.startsWith("the gate's line")) expect(['no_candidate', 'code_checks', 'diff', 'score_vs_min', 'judge_not_counted', 'limits_not_measured', 'cost_over', 'latency_over', 'run_status']).toContain(code);
    }
  });

  it('says what is true where no line blocks: only the interval, no bar, or no score', () => {
    // Nothing blocks and the verdict is open: the interval reaches past the bar on both sides.
    expect(undecidedWhy(open({ diff: 0, diff_low: -0.04, diff_high: 0.04, max_drop: 0.02 }))).toBe('inside the noise');
    expect(undecidedWhy(open({ against: 'min', min: 0.9, score: 0.9, low: 0.8, high: 0.97 }))).toBe('inside the noise');
    // A server that sends no line for a verdict with no bar.
    expect(undecidedWhy(open({ against: 'none' }))).toBe('no baseline');
    expect(undecidedWhy(open({ score: null, low: null, high: null }))).toBe('no score to read');
  });
});
