// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The templates New suite starts from: what each fills in, what it leaves for the person to pick, and that the name
// it suggests is free on the demo.
import { describe, expect, it } from 'vitest';
import { NAME } from '../../lib/objects';
import { suiteObjects } from './fixtures';
import { suiteProblems } from './suite';
import { SUITE_TEMPLATES } from './suiteTemplates';

const TAKEN = ['support.reply', 'fake-a', 'fake-j', 'large-1', 'small-2', 'support-quality', 'fake-a-monthly', 'tone', 'helpful',
  'classify-small', 'support-gold', 'search-gold'];

describe('suite templates', () => {
  it('holds the four cards in the order of the grid, each with its own key', () => {
    expect(SUITE_TEMPLATES.map((t) => t.title)).toEqual(['Exact answers', 'Structured output', 'Judged quality with a gate', 'Agent trace limits']);
    expect(new Set(SUITE_TEMPLATES.map((t) => t.key)).size).toBe(4);
  });

  it('draws the first card with the suite icon: a check in a circle is how a passed status looks', () => {
    expect(SUITE_TEMPLATES.map((t) => t.icon)).toEqual(['suite', 'table', 'scale', 'gauge']);
  });

  it('fills in the checks, where a case passes and the gate', () => {
    expect(Object.fromEntries(SUITE_TEMPLATES.map((t) => [t.name, t.initial]))).toEqual({
      'classify-exact': { scorers: [{ name: 'equals', type: 'exact', required: true }], item_pass: 1 },
      'extract-structure': {
        scorers: [
          { name: 'valid-json', type: 'json_valid', required: true },
          { name: 'schema', type: 'json_schema', schema: { type: 'object' } },
          { name: 'fields', type: 'json_fields' },
        ],
      },
      'answer-quality': {
        scorers: [{ name: 'length', type: 'length', min: 1, max: 4000 }, { name: 'judged', type: 'judge' }],
        gate: { split: 'holdout', max_drop: 0.02, min_n: 20 },
      },
      'agent-limits': {
        subject: 'trace',
        scorers: [
          { name: 'no-loops', type: 'trace_loops', limits: { max_in_a_row: 3 } },
          { name: 'limits', type: 'trace_limits', limits: { max_steps: 40, max_errors: 0, max_cost_usd: 0.5, max_duration_ms: 120000 } },
        ],
      },
    });
  });

  it('leaves only what a person must pick: the operation, the dataset and a judge', () => {
    expect(Object.fromEntries(SUITE_TEMPLATES.map((t) => [t.key, suiteProblems(t.initial).map((p) => p.field)]))).toEqual({
      exact: ['operation', 'dataset'],
      structured: ['operation', 'dataset'],
      judged: ['operation', 'dataset', 'scorers.1.judge'],
      trace: [],
    });
  });

  it('suggests a valid name that the demo does not use', () => {
    const stored = suiteObjects.map((o) => o.name);
    expect(stored).toContain('support-quality');
    for (const t of SUITE_TEMPLATES) {
      expect(t.name, t.title).toMatch(NAME);
      expect([...stored, ...TAKEN], t.title).not.toContain(t.name);
    }
  });

  it('says one short sentence on each card', () => {
    for (const t of SUITE_TEMPLATES) {
      expect(t.hint.endsWith('.'), t.title).toBe(true);
      expect(t.hint.length, t.title).toBeLessThanOrEqual(90);
    }
  });
});
