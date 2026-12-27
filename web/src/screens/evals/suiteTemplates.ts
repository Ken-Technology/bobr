// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The templates New suite starts from; SuiteEditor.tsx offers them as cards. A template is a filled form: its checks,
// where a case passes and its gate. What it tests (the operation, the dataset) and a judge stay for the person to
// pick, so the form's Review and create waits for them. name is the name the form suggests, which stays editable;
// no name is one the demo uses.
import type { IconName } from '../../ui/kit';
import type { SuiteSpec } from './evals';

export interface SuiteTemplate {
  key: string;
  title: string;
  hint: string;
  icon: IconName;
  name: string;
  initial: SuiteSpec;
}

export const SUITE_TEMPLATES: SuiteTemplate[] = [
  {
    key: 'exact', title: 'Exact answers', hint: 'Each answer must equal the expected one, for labels and short facts.',
    icon: 'check-circle', name: 'classify-exact',
    initial: { scorers: [{ name: 'equals', type: 'exact', required: true }], item_pass: 1 },
  },
  {
    key: 'structured', title: 'Structured output', hint: 'The answer is valid JSON, fits a schema you write and holds the expected fields.',
    icon: 'table', name: 'extract-structure',
    initial: {
      scorers: [
        { name: 'valid-json', type: 'json_valid', required: true },
        { name: 'schema', type: 'json_schema', schema: { type: 'object' } },
        { name: 'fields', type: 'json_fields' },
      ],
    },
  },
  {
    key: 'judged', title: 'Judged quality with a gate', hint: 'A judge grades each answer, and the gate holds a change that drops the score.',
    icon: 'scale', name: 'answer-quality',
    initial: {
      scorers: [{ name: 'length', type: 'length', min: 1, max: 4000 }, { name: 'judged', type: 'judge' }],
      gate: { split: 'holdout', max_drop: 0.02, min_n: 20 },
    },
  },
  {
    key: 'trace', title: 'Agent trace limits', hint: 'An agent run stays under limits on steps, errors, cost and time, and does not loop.',
    icon: 'gauge', name: 'agent-limits',
    initial: {
      subject: 'trace',
      scorers: [
        { name: 'no-loops', type: 'trace_loops', limits: { max_in_a_row: 3 } },
        { name: 'limits', type: 'trace_limits', limits: { max_steps: 40, max_errors: 0, max_cost_usd: 0.5, max_duration_ms: 120000 } },
      ],
    },
  },
];
