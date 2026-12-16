// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What each fixture run tested, by run id, which the run route answers as its `tested`. A run with no
// entry answers none. run-q3 ran two variants on different models, thinking levels and prompt versions;
// run-q2 started before runs kept what each side ran; run-pair-1 compares two answers with a pairwise
// judge; run-imp-1 was imported, with no suite and, as every import, no `ran` on its sides (an import
// never starts). run-q1, run-q0 and run-smoke-1 each ran variant:default alone, before runs kept what each side
// ran. Every run has an entry, as the server always answers `tested`.
import type { RunCheck, RunSide, RunTested } from './evals';
import { runs } from './fixtures.data';

type Ran = NonNullable<RunSide['ran']>;
type Gate = NonNullable<RunTested['gate']>;

const FORMAT: RunCheck = {
  name: 'format', type: 'regex', kind: 'code', says: 'the answer matches "^GOOD"', required: false, sufficient: false, counts: true,
};
const HELPFUL: RunCheck = {
  name: 'helpful', type: 'judge', kind: 'judge', says: 'judge helpful asks: Does the reply answer what the customer asked?',
  required: false, sufficient: false, judge: 'helpful', judge_version: 2, judge_status: 'advisory', judge_models: ['small-2'], counts: false,
  criteria: [{ name: 'helpful', question: 'Does the reply answer what the customer asked?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }],
};
const PREFER: RunCheck = {
  name: 'prefer', type: 'pairwise', kind: 'judge',
  says: "judge helpful-pair compares the answer with the baseline's, asking: Does the reply answer what the customer asked?",
  required: false, sufficient: false, judge: 'helpful-pair', judge_version: 1, judge_status: 'uncalibrated', judge_models: ['small-2'], counts: false,
};

// support-quality's gate (split dev, max_drop 0.02) and support-pairwise's and support-smoke's (none set), their
// defaults filled.
const QUALITY_GATE: Gate = { split: 'dev', max_drop: 0.02, min_n: 20, max_grader_errors: 0.1, max_errors: 0.1 };
const DEFAULT_GATE: Gate = { split: 'holdout', min_n: 20, max_grader_errors: 0.1, max_errors: 0.1 };

// The prompt versions and the judge's question are the ones the prompts and judges fixtures hold, so a link from
// the card opens a page that agrees with it: support/reply-system's production label is on v1, and v3 is its newest.
// support.reply's default ran what the registry sets it to: large-1, thinking medium, 1024 tokens, at large-1's
// version 4. run-pair-1 finished 30 hours ago, before the models' version 4 (5 hours ago), so it ran version 3.
const DEFAULT_RAN: Ran = {
  source: 'gateway', operation: 'support.reply', variant: 'default', model: 'large-1', model_version: 4, vendors: ['fake-a', 'fake-b'],
  thinking: 'medium', thinking_sent: 'medium', max_tokens: 1024, prompt: 'support/reply-system', prompt_version: 1, prompt_label: 'production',
  config_hash: '3f9a1c2e',
};
// concise runs the same large-1 at max thinking, sent high, on the newest prompt.
const CONCISE_RAN: Ran = {
  source: 'gateway', operation: 'support.reply', variant: 'concise', model: 'large-1', model_version: 4, vendors: ['fake-a', 'fake-b'],
  thinking: 'max', thinking_sent: 'high', max_tokens: 1024, prompt: 'support/reply-system', prompt_version: 3, config_hash: '8b04d7e1',
};

const gold = (id: string) => ({ dataset: 'support-gold', dataset_as_of: runs[id].dataset_as_of ?? undefined, dataset_cases: 40 });

export const runTested: Record<string, RunTested> = {
  'run-q3': {
    operation: 'support.reply', ...gold('run-q3'), split: 'dev', cases: 9, repeats: 1, item_pass: 0.5, suite_version: 1,
    gate: QUALITY_GATE, checks: [FORMAT, HELPFUL],
    sides: [
      { candidate: 'variant:default', role: 'baseline', kind: 'variant', ran: DEFAULT_RAN },
      { candidate: 'variant:concise', role: 'candidate', kind: 'variant', ran: CONCISE_RAN },
    ],
  },
  'run-q2': {
    operation: 'support.reply', ...gold('run-q2'), split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, suite_version: 1,
    gate: QUALITY_GATE, checks: [FORMAT, HELPFUL],
    sides: [
      { candidate: 'variant:default', role: 'baseline', kind: 'variant' },
      { candidate: 'variant:concise', role: 'candidate', kind: 'variant' },
    ],
  },
  'run-pair-1': {
    operation: 'support.reply', ...gold('run-pair-1'), split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, suite_version: 1,
    gate: DEFAULT_GATE, checks: [PREFER],
    sides: [
      { candidate: 'variant:default', role: 'baseline', kind: 'variant', ran: { ...DEFAULT_RAN, model_version: 3 } },
      // small-2 has thinking none and low: the operation's medium is sent low.
      { candidate: 'model:small-2', role: 'candidate', kind: 'settings',
        ran: { ...DEFAULT_RAN, model: 'small-2', model_version: 3, thinking: 'medium', thinking_sent: 'low', config_hash: '5c71e0aa' } },
    ],
  },
  'run-q1': {
    operation: 'support.reply', ...gold('run-q1'), split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, suite_version: 1,
    gate: QUALITY_GATE, checks: [FORMAT, HELPFUL],
    sides: [{ candidate: 'variant:default', role: 'candidate', kind: 'variant' }],
  },
  'run-q0': {
    operation: 'support.reply', ...gold('run-q0'), split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, suite_version: 1,
    gate: QUALITY_GATE, checks: [FORMAT, HELPFUL],
    sides: [{ candidate: 'variant:default', role: 'candidate', kind: 'variant' }],
  },
  'run-smoke-1': {
    operation: 'support.reply', ...gold('run-smoke-1'), split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, suite_version: 1,
    gate: DEFAULT_GATE, checks: [FORMAT],
    sides: [{ candidate: 'variant:default', role: 'candidate', kind: 'variant' }],
  },
  'run-imp-1': {
    split: 'dev', cases: 5, repeats: 1, item_pass: 0.5, checks: [],
    sides: [
      { candidate: 'bobr:small-1', role: 'baseline', kind: 'recorded' },
      { candidate: 'bobr:small-2', role: 'candidate', kind: 'recorded' },
    ],
  },
};
