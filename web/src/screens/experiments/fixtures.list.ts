// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for `pnpm demo`: three experiments, one per state the list colors differently,
// with the summary of each one's newest stored report.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';

type S = components['schemas'];

const concluded = {
  name: 'draft-concise',
  version: 4,
  spec: {
    operation: 'support.draft',
    control: 'default',
    unit: 'unit',
    primary: { metric: 'cost_per_call' },
    guardrails: [{ metric: 'latency_ms', max_worse: 0.2, relative: true }],
    state: 'concluded',
    started_at: '2026-11-20T10:00:00Z',
    ended_at: '2026-11-23T16:00:00Z',
    end_reason: 'concluded',
    shipped: 'default',
  },
  phase: {
    number: 3,
    start: '2026-11-22T09:00:00Z',
    end: '2026-11-23T16:00:00Z',
    change_id: 412,
    weights: { default: 50, concise: 50 },
    arms: ['default', 'concise'],
    variants: [{ name: 'default', weight: 50 }, { name: 'concise', weight: 50, settings: { max_tokens: 256 } }],
  },
  report_phase: 3,
  computed_at: '2026-11-23T16:00:00Z',
  split: 'ok',
  verdict: { status: 'guardrail', decided: true, arms: { concise: 'better' } },
  primary: {
    metric: 'cost_per_call',
    better: 'lower',
    role: 'decides',
    arms: [
      { variant: 'default', value: 0.0042, n: 1840, low: 0.0041, high: 0.0043 },
      { variant: 'concise', value: 0.0004, n: 1822, low: 0.0003, high: 0.0005 },
    ],
    comparisons: [{
      variant: 'concise', change: -0.0038, low: -0.0039, high: -0.0037,
      relative: -0.905, relative_low: -0.93, relative_high: -0.88, verdict: 'better', alpha: 0.05,
    }],
  },
} satisfies S['ExperimentSummary'];

const running = {
  name: 'reply-thinking',
  version: 2,
  spec: {
    operation: 'support.reply',
    control: 'default',
    primary: { metric: 'latency_ms' },
    state: 'running',
    started_at: '2026-11-23T08:00:00Z',
  },
  phase: {
    number: 1,
    start: '2026-11-23T08:00:00Z',
    change_id: 431,
    weights: { default: 80, 'low-thinking': 20 },
    arms: ['default', 'low-thinking'],
    variants: [{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }],
  },
  report_phase: 1,
  computed_at: '2026-11-24T09:55:00Z',
  split: 'ok',
  verdict: { status: 'undecided', decided: false, arms: { 'low-thinking': 'undecided' } },
  primary: {
    metric: 'latency_ms',
    better: 'lower',
    role: 'decides',
    arms: [{ variant: 'default', value: 2400, n: 912 }, { variant: 'low-thinking', value: 2112, n: 230 }],
    comparisons: [{
      variant: 'low-thinking', change: -288, low: -720, high: 144,
      relative: -0.12, relative_low: -0.3, relative_high: 0.06, verdict: 'undecided', alpha: 0.05,
    }],
  },
} satisfies S['ExperimentSummary'];

const draft = {
  name: 'classify-small',
  version: 1,
  spec: { operation: 'support.classify', primary: { metric: 'error_rate' }, state: 'draft' },
} satisfies S['ExperimentSummary'];

const EXPERIMENTS: S['ExperimentSummary'][] = [concluded, running, draft];

export const listFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/experiments',
    reply: (req) => {
      const operation = req.query.get('operation');
      const state = req.query.get('state');
      const experiments = EXPERIMENTS.filter(
        (e) => (!operation || e.spec.operation === operation) && (!state || (e.spec.state ?? 'draft') === state),
      );
      return { body: { experiments } satisfies S['ExperimentList'] };
    },
  },
];
