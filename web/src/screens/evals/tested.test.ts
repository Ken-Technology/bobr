// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { dateShort, duration } from '../../lib/format';
import { priceUsd } from '../../lib/objects';
import type { RunCheck, RunSide } from './evals';
import type { RunTested } from './evals';
import { calibrationPassWords, casesWords, checkWords, passWords, runTotal, sideNote, sideRows, splitWords } from './tested';

type Ran = NonNullable<RunSide['ran']>;
const side = (candidate: string, role: RunSide['role'], ran?: Ran): RunSide => ({ candidate, role, kind: 'variant', ran });
const gw = (over: Partial<Ran>): Ran => ({ source: 'gateway', operation: 'support.reply', ...over });

describe('splitWords and casesWords', () => {
  it('names a split', () => {
    expect([splitWords('dev'), splitWords('holdout'), splitWords('all')]).toEqual(['the dev split', 'the held-out split', 'every split']);
  });

  it('names the cases of the dataset, the split and the date', () => {
    const at = '2026-12-10T12:00:00Z';
    expect(casesWords({ cases: 33, dataset_cases: 120, split: 'dev', dataset_as_of: at, repeats: 1 }))
      .toBe(`33 of 120 cases, the dev split, as of ${dateShort(at)}`);
  });

  it('drops what is missing and adds a sample and repeats', () => {
    expect(casesWords({ cases: 1, split: 'all', repeats: 1 })).toBe('1 case, every split');
    expect(casesWords({ cases: 20, dataset_cases: 1200, sample_n: 20, split: 'holdout', repeats: 3 }))
      .toBe('20 of 1,200 cases, a sample of 20, the held-out split, each run 3 times');
  });

  it('counts the cases so far while the run has not ended', () => {
    expect(casesWords({ cases: 9, dataset_cases: 40, split: 'dev', repeats: 1 }, true)).toBe('9 of 40 cases so far, the dev split');
    expect(casesWords({ cases: 3, split: 'all', repeats: 1 }, true)).toBe('3 cases so far, every split');
  });
});

describe('sideRows and sideNote', () => {
  const a = side('variant:default', 'baseline', gw({
    variant: 'default', model: 'small-1', model_version: 3, vendors: ['fake-a', 'fake-b'], thinking: 'low', thinking_sent: 'low',
    max_tokens: 400, prompt: 'support/reply-system', prompt_version: 4, prompt_label: 'production',
  }));
  const b = side('variant:concise', 'candidate', gw({
    variant: 'concise', model: 'large-1', model_version: 1, vendors: ['fake-a', 'fake-b'], thinking: 'max', thinking_sent: 'high',
    max_tokens: 400, prompt: 'support/reply-system', prompt_version: 5,
  }));

  it('lists each fact a side set, in order, and marks the rows that differ', () => {
    const rows = sideRows([a, b]);
    expect(rows.map((r) => [r.label, r.differs])).toEqual([
      ['Model', true], ['Thinking', true], ['Prompt', true], ['Max output tokens', false], ['Vendors', false], ['Variant', true],
    ]);
    expect(rows[0].cells[0]).toEqual({ value: 'small-1', mono: true, link: 'model', version: 'v3' });
    expect(rows[1].cells).toEqual([{ value: 'Low' }, { value: 'Max', note: 'sent as High' }]);
    expect(rows[2].cells[0]).toEqual({ value: 'support/reply-system', mono: true, link: 'prompt', version: 'v4', note: 'the production label' });
    expect(rows[3].cells[0]).toEqual({ value: '400' });
    expect(rows[4].cells[0]).toEqual({ value: 'fake-a, then fake-b', mono: true, vendors: ['fake-a', 'fake-b'] });
  });

  it('says a level that was not sent: the model has no thinking control', () => {
    const none = side('model:small-2', 'candidate', gw({ variant: 'default', model: 'small-2', thinking: 'low' }));
    expect(sideRows([a, none]).find((r) => r.label === 'Thinking')?.cells[1]).toEqual({ value: 'Low', note: 'not sent' });
  });

  it('says nothing more for none asked of a model with no thinking control: its calls get that anyway', () => {
    const off = side('model:small-2', 'candidate', gw({ variant: 'default', model: 'small-2', thinking: 'none' }));
    expect(sideRows([a, off]).find((r) => r.label === 'Thinking')?.cells[1]).toEqual({ value: 'None' });
    // A level sent as it is, and a side that only recorded what was sent, are as they were.
    const sent = side('model:small-1', 'candidate', gw({ variant: 'default', model: 'small-1', thinking_sent: 'low' }));
    expect(sideRows([a, sent]).find((r) => r.label === 'Thinking')?.cells).toEqual([{ value: 'Low' }, { value: 'Sent as Low' }]);
  });

  it('counts an unset value against a set one as a difference, and keeps a temperature of 0', () => {
    const warm = side('variant:warm', 'candidate', gw({ ...a.ran, temperature: 0 }));
    expect(sideRows([a, warm]).find((r) => r.key === 'temperature'))
      .toEqual({ key: 'temperature', label: 'Temperature', cells: [undefined, { value: '0' }], differs: true });
  });

  it('leaves a side with no record, an error, recorded answers or a runner out of the rows', () => {
    const old = side('variant:default', 'baseline');
    const rows = sideRows([old, b]);
    expect(rows.length).toBeGreaterThan(0);
    expect(rows.every((r) => r.cells[0] === undefined && !r.differs)).toBe(true);
    expect(sideRows([old, old])).toEqual([]);
    expect(sideNote(old)).toEqual({ kind: 'not_recorded' });
    expect(sideNote(side('variant:nope', 'candidate', { source: 'gateway', error: 'operation support.reply has no variant nope' })))
      .toEqual({ kind: 'error', error: 'operation support.reply has no variant nope' });
    expect(sideNote(side('recorded', 'candidate', { source: 'recorded', recorded_run: 'run-q1' }))).toEqual({ kind: 'recorded', run: 'run-q1' });
    expect(sideNote(side('recorded', 'candidate', { source: 'recorded' }))).toEqual({ kind: 'recorded', run: undefined });
    // An imported run's sides carry no ran: their answers are still the ones recorded on each case.
    expect(sideNote({ candidate: 'bobr:small-1', role: 'baseline', kind: 'recorded' })).toEqual({ kind: 'recorded' });
    expect(sideNote(side('runner:local/small-1', 'candidate', { source: 'runner', runner: 'local', model: 'small-1' })))
      .toEqual({ kind: 'runner', runner: 'local', model: 'small-1' });
    expect(sideNote(b)).toBeUndefined();
  });
});

describe('checkWords', () => {
  const code: RunCheck = { name: 'format', type: 'regex', kind: 'code', says: 'the answer matches "^GOOD"', required: true, sufficient: false, counts: true };
  const judge: RunCheck = {
    name: 'helpful', type: 'judge', kind: 'judge', says: 'judge helpful asks: Does the reply answer the question?',
    required: false, sufficient: false, judge: 'helpful', judge_version: 2, judge_status: 'advisory', judge_models: ['judge-1'], counts: false,
    criteria: [{ name: 'answers', question: 'Does the reply answer the question?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }],
  };

  it('says a code check in a sentence, with its kind and what it does to a case', () => {
    expect(checkWords(code)).toEqual({ says: 'The answer matches "^GOOD"', kind: 'Code', notes: ['required'], questions: [] });
    expect(checkWords({ ...code, required: false, sufficient: true, weight: 2 }).notes).toEqual(['enough on its own', 'weight 2']);
    expect(checkWords({ ...code, says: '' }).says).toBe('format (regex)');
  });

  it('says whether a judge is trusted, and lists its questions when it asks more than one', () => {
    const w = checkWords(judge);
    expect(w.kind).toBe('Judge');
    expect(w.judge).toEqual({ name: 'helpful', version: 2, models: ['judge-1'], status: 'not trusted yet: its scores do not count' });
    expect(w.questions).toEqual([]);
    expect(checkWords({ ...judge, judge_status: 'gate', counts: true }).judge!.status).toBe('trusted');
    expect(checkWords({ ...judge, judge_status: 'gate', counts: false }).judge!.status)
      .toBe('trusted, but not counted while another judge of this suite is not trusted yet');
    expect(checkWords({ ...judge, type: 'pairwise' }).judge!.status).toBe('compares two answers: shown, never counted');
    const two = { ...judge, criteria: [...judge.criteria!, { name: 'tone', question: 'Is the reply polite?', choices: [] }] };
    expect(checkWords(two).questions).toEqual(['Does the reply answer the question?', 'Is the reply polite?']);
  });
});

describe('passWords', () => {
  const gate = { split: 'dev' as const, max_drop: 0.02, min_n: 20, max_grader_errors: 0.1, max_errors: 0.1 };
  const two = [side('variant:default', 'baseline'), side('variant:concise', 'candidate')];
  const one = [side('variant:default', 'baseline')];
  const needs = 'The gate reads the dev split and needs at least 20 cases scored by both sides, with at most 10% grader errors and 10% generation errors.';

  it('holds a candidate to the baseline, then says what the gate needs and what a case needs', () => {
    expect(passWords({ gate, item_pass: 0.5, sides: two })).toEqual([
      "A candidate's score may drop at most 0.02 below the baseline's.",
      needs,
      'A case passes at a score of 0.5 or more.',
    ]);
  });

  it('allows no drop at 0, and adds the minimum and the limits when set', () => {
    expect(passWords({ gate: { ...gate, max_drop: 0, min: 0.8, max_cost_usd: 0.01, max_latency_ms: 1400 }, item_pass: 0.5, sides: two })).toEqual([
      "A candidate's score may not drop below the baseline's.",
      'It must also score at least 0.8.',
      needs,
      `A candidate fails when it costs more than ${priceUsd(0.01)} a case or its p95 latency is over ${duration(1400)}.`,
      'A case passes at a score of 0.5 or more.',
    ]);
  });

  it('says a cost limit per case as it was set, not rounded to the cent', () => {
    expect(passWords({ gate: { ...gate, max_cost_usd: 0.015 }, item_pass: 0.5, sides: two })).toContain('A candidate fails when it costs more than $0.015 a case.');
  });

  it('holds a lone candidate to the minimum, or says there is nothing to pass', () => {
    expect(passWords({ gate: { ...gate, min: 0.8 }, item_pass: 0.7, sides: one })[0]).toBe('The candidate must score at least 0.8.');
    const none = passWords({ gate, item_pass: 0.5, sides: one });
    expect(none[0]).toBe('Nothing to pass: there is no baseline to compare with, and the suite sets no minimum score.');
    expect(none[1]).toContain('needs at least 20 scored cases');
  });

  it('says no gate reads a run with no suite', () => {
    expect(passWords({ item_pass: 0.5, sides: two })).toEqual(['A case passes at a score of 0.5 or more.', 'No gate reads this run: it has no suite.']);
  });
});

describe('runTotal', () => {
  it('counts the cases of the split a run reads, at most its sample', () => {
    const t = { dataset_cases: 40, split: 'dev', sample_n: 0 } as RunTested;
    expect(runTotal(t, { dev: 34, holdout: 6 })).toBe(34);
    expect(runTotal({ ...t, split: 'holdout' }, { dev: 34, holdout: 6 })).toBe(6);
    expect(runTotal({ ...t, split: 'all' })).toBe(40);
    expect(runTotal({ ...t, sample_n: 10 }, { dev: 34, holdout: 6 })).toBe(10);
    expect(runTotal(t)).toBeUndefined();
  });

  it('says a calibration bar the rubric sets', () => {
    expect(calibrationPassWords({ min_labels: 50, min_kappa: 0.7 })).toEqual([
      "The judge's scores count once every criterion has at least 50 held-out labels and a lowest likely agreement with people of 0.70 or more.",
      'Only held-out labels count toward the bar.',
    ]);
  });
});
