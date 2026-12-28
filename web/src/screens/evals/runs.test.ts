// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseFilter } from '../../ui/filter';
import { importOf } from './evals';
import { runs } from './fixtures';
import { failedCases, failedWords, kindWords, orderOf, RUN_FACETS, RUN_RANGES, runMs, runText, sinceOf, sortOf, spendStopped } from './runs';

describe('kindWords', () => {
  it('says each kind in words', () => {
    expect(kindWords(runs['run-q2'])).toBe('Eval');
    expect(kindWords(runs['run-q0'])).toBe('Rescore');
    expect(kindWords({ ...runs['run-q2'], kind: 'calibration' })).toBe('Calibration');
    expect(kindWords({ ...runs['run-q2'], kind: 'trace_online' })).toBe('Trace online');
  });

  it('calls a run of a suite that compares with a pairwise judge Pairwise', () => {
    expect(kindWords(runs['run-pair-1'])).toBe('Pairwise');
    expect(kindWords({ ...runs['run-pair-1'], kind: 'rescore' })).toBe('Rescore');
  });

  it('says where an imported run came from', () => {
    expect(kindWords(runs['run-imp-1'])).toBe('Imported from promptfoo');
    expect(kindWords({ ...runs['run-imp-1'], context: {} })).toBe('Imported');
  });
});

describe('RUN_FACETS', () => {
  it('takes a suite, an operation, a kind and a status', () => {
    expect(parseFilter('suite:support-smoke operation:support.reply kind:rescore status:done', RUN_FACETS)).toEqual({
      filters: { suite: 'support-smoke', operation: 'support.reply', kind: 'rescore', status: 'done' },
      free: '',
      errors: [],
    });
  });

  it('refuses a kind or a status it does not know, and a name that is not one', () => {
    const p = parseFilter('kind:weekly status:late operation:Support.Reply', RUN_FACETS);
    expect(p.filters).toEqual({});
    expect(p.errors).toEqual([
      '"weekly" is not a kind. Try: Eval or Pairwise, Calibration, Backfill, Online, Rescore, Imported, Trace backfill, Trace online.',
      '"late" is not a status. Try: running, paused, done, stopped, failed.',
      '"Support.Reply" is not an operation name.',
    ]);
  });

  it('takes a kind by the word its column shows: a pairwise run is kind run', () => {
    expect(parseFilter('kind:pairwise', RUN_FACETS).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:Eval', RUN_FACETS).filters).toEqual({ kind: 'run' });
    expect(parseFilter('kind:"Trace backfill"', RUN_FACETS).filters).toEqual({ kind: 'trace_backfill' });
    expect(parseFilter('kind:imported', RUN_FACETS).filters).toEqual({ kind: 'import' });
  });
});

describe('the range of the runs list', () => {
  const now = new Date('2026-12-27T12:00:00Z');

  it('offers every run first, then the last day, week and month', () => {
    expect(RUN_RANGES.map((r) => r.label)).toEqual(['All time', 'Last 24 hours', 'Last 7 days', 'Last 30 days']);
  });

  it('starts a range that many hours before now, and nowhere for every run or a range it does not know', () => {
    expect(new Date(sinceOf('24h', now)!).toISOString()).toBe('2026-12-26T12:00:00.000Z');
    expect(new Date(sinceOf('7d', now)!).toISOString()).toBe('2026-12-20T12:00:00.000Z');
    expect(new Date(sinceOf('30d', now)!).toISOString()).toBe('2026-11-27T12:00:00.000Z');
    expect(sinceOf('all', now)).toBeUndefined();
    expect(sinceOf('90d', now)).toBeUndefined();
  });
});

describe('the order of the runs list', () => {
  it('reads the order the address asks for, and newest first for none or one it cannot read', () => {
    expect(sortOf('cost.desc')).toEqual({ key: 'cost', dir: 'desc' });
    expect(sortOf('started.asc')).toEqual({ key: 'started', dir: 'asc' });
    for (const none of [null, undefined, '', 'cost', 'cost.up', 'suite.asc']) expect(sortOf(none)).toEqual({ key: 'started', dir: 'desc' });
  });

  it('writes an order in the address, and leaves newest first out of it', () => {
    expect(orderOf({ key: 'cost', dir: 'asc' })).toBe('cost.asc');
    expect(orderOf({ key: 'started', dir: 'asc' })).toBe('started.asc');
    expect(orderOf({ key: 'started', dir: 'desc' })).toBeUndefined();
    expect(sortOf(orderOf({ key: 'cost', dir: 'desc' }))).toEqual({ key: 'cost', dir: 'desc' });
  });
});

describe('runText', () => {
  it('gives the search what the row says: the id, the suite, the operation, the kind, the status and why it stopped', () => {
    const text = runText({ ...runs['run-q2'], operation: 'support.reply', status: 'stopped', stop_reason: 'budget reached' });
    expect(text).toEqual(expect.arrayContaining(['run-q2', runs['run-q2'].suite, 'support.reply', 'Eval', 'Stopped', 'budget reached']));
    // An imported run is found by what it came from: the tool, and the file the import named.
    expect(runText(runs['run-imp-1'])).toEqual(expect.arrayContaining(['Imported from promptfoo', importOf(runs['run-imp-1'])!.source]));
    expect(importOf(runs['run-imp-1'])!.source).not.toBe('');
  });
});

describe('failedCases', () => {
  const side = runs['run-q1'].summary!.candidates[0];
  const run = (scored: number, passed: number, measure: 'score' | 'code_score' = 'score') => ({
    baseline: undefined, summary: { candidates: [{ ...side, scored, passed }] }, verdict: { measure } as never,
  });

  it("counts the cases of the result's side that were scored and did not pass", () => {
    expect(failedCases(run(33, 31))).toBe(2);
    expect(failedCases(run(5, 4))).toBe(1);
  });

  it('answers nothing when none failed, and for a run with no summary yet', () => {
    expect(failedCases(run(34, 34))).toBeUndefined();
    expect(failedCases({ baseline: undefined, summary: null, verdict: undefined })).toBeUndefined();
  });

  it('answers nothing when the verdict read the code checks alone: the summary counts passes on the full score', () => {
    expect(failedCases(run(33, 31, 'code_score'))).toBeUndefined();
  });

  it('reads the candidate, not the baseline, of a run with both', () => {
    const two = { baseline: 'a', summary: { candidates: [{ ...side, candidate: 'a', scored: 10, passed: 4 }, { ...side, candidate: 'b', scored: 10, passed: 9 }] }, verdict: undefined };
    expect(failedCases(two)).toBe(1);
  });
});

describe('failedWords', () => {
  const side = runs['run-q1'].summary!.candidates[0];
  const run = (repeats: number, scored: number, passed: number) => ({
    baseline: undefined, repeats, summary: { candidates: [{ ...side, scored, passed }] }, verdict: { measure: 'score' } as never,
  });

  it('counts cases for a run that sends each case once', () => {
    expect(failedWords(run(1, 10, 7))).toBe('3 cases failed');
    expect(failedWords(run(1, 10, 9))).toBe('1 case failed');
  });

  it('counts answers for a run with repeats: the summary has one count per answer, not per case', () => {
    // A suite of 10 cases at 3 repeats is 30 answers. One case that fails every repeat is 3 of them, and is one case.
    expect(failedWords(run(3, 30, 27))).toBe('3 answers failed');
    // A case that passes on the mean of its repeats while one of them fails: one answer, and no case.
    expect(failedWords(run(3, 30, 29))).toBe('1 answer failed');
  });

  it('says nothing where no count is said', () => {
    expect(failedWords(run(3, 30, 30))).toBeUndefined();
    expect(failedWords({ baseline: undefined, repeats: 3, summary: null, verdict: undefined })).toBeUndefined();
    expect(failedWords({ ...run(3, 30, 27), verdict: { measure: 'code_score' } as never })).toBeUndefined();
  });
});

describe('runMs', () => {
  it('is the time from a run\'s start to its end', () => {
    expect(runMs({ kind: 'run', created_at: '2026-11-01T10:00:00Z', finished_at: '2026-11-01T10:06:30Z' })).toBe(390_000);
  });

  it('is nothing for a run that has not ended, and for an imported one', () => {
    expect(runMs({ kind: 'run', created_at: '2026-11-01T10:00:00Z', finished_at: null })).toBeUndefined();
    expect(runMs({ kind: 'import', created_at: '2026-11-01T10:00:00Z', finished_at: '2026-11-01T10:00:00Z' })).toBeUndefined();
  });
});

describe('spendStopped', () => {
  it('says a run that is not done stopped on its spend', () => {
    expect(spendStopped({ status: 'failed', stop_reason: 'budget' })).toBe(true);
    expect(spendStopped({ status: 'paused', stop_reason: 'daily_cap' })).toBe(true);
    expect(spendStopped({ status: 'stopped', stop_reason: 'requested' })).toBe(false);
    expect(spendStopped({ status: 'done', stop_reason: 'budget' })).toBe(false);
    expect(spendStopped({ status: 'running' })).toBe(false);
  });
});
