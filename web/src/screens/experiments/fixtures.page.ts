// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for `pnpm demo` and the page's tests: two experiments on invented operations.
// draft-concise ran three phases and was concluded; reply-thinking runs its first phase.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import type { Replay } from './Page';

type S = components['schemas'];
// The schema leaves a replay's summary and gate as free objects; Page reads them as Replay says.
type ReportBody = Omit<S['Report'], 'replay'> & { replay?: Replay };

const notFound = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `experiment ${name} does not exist` } } });

// Phase boundaries of draft-concise.
const T1 = '2026-11-10T09:00:00Z';
const T2 = '2026-11-13T09:00:00Z';
const T3 = '2026-11-18T09:00:00Z';
const DRAIN = '2026-11-20T14:00:00Z';
const ENDED = '2026-11-21T15:00:00Z';

const concise = { max_tokens: 256 } satisfies S['Settings'];

const draftDetail = {
  name: 'draft-concise',
  version: 7,
  spec: {
    operation: 'support.draft',
    control: 'default',
    unit: 'unit',
    primary: { metric: 'cost_per_call' },
    guardrails: [{ metric: 'error_rate', max_worse: 0.02 }],
    metrics: ['latency_ms', 'outcome:reply', 'score:helpful'],
    mde: 0.05,
    mode: 'sequential',
    state: 'concluded',
    started_at: T1,
    ended_at: ENDED,
    end_reason: 'concluded',
    shipped: 'default',
  },
  phases: [
    {
      number: 1, start: T1, end: T2, change_id: 101, weights: { default: 90, concise: 10 }, arms: ['default', 'concise'],
      variants: [{ name: 'default', weight: 90 }, { name: 'concise', weight: 10, settings: concise }],
    },
    {
      number: 2, start: T2, end: T3, change_id: 102, weights: { default: 50, concise: 50 }, arms: ['default', 'concise'],
      variants: [{ name: 'default', weight: 50 }, { name: 'concise', weight: 50, settings: concise }],
    },
    {
      number: 3, start: T3, end: DRAIN, change_id: 103, weights: { default: 50, concise: 50 }, arms: ['default', 'concise'],
      variants: [{ name: 'default', weight: 50 }, { name: 'concise', weight: 50, settings: { ...concise, model: 'ab-flaky' } }],
    },
  ],
  events: [
    { at: T2, type: 'phase', phase: 2, change_id: 102, kind: 'operation', name: 'support.draft', detail: 'concise 10 to 50' },
    { at: T3, type: 'phase', phase: 3, change_id: 103, kind: 'operation', name: 'support.draft', detail: 'concise model ab-flaky' },
    { at: DRAIN, type: 'drain', phase: 3, change_id: 104, kind: 'operation', name: 'support.draft', detail: 'guardrail error_rate: concise to 0' },
    { at: ENDED, type: 'conclude', phase: 3, change_id: 105, kind: 'experiment', name: 'draft-concise', detail: 'ship default' },
  ],
} satisfies S['ExperimentDetail'];

// arm is one arm's summary line.
const arm = (variant: string, weight: number, units: number, calls: number, spend: number, control = false): S['ArmSummary'] => ({
  variant, weight, units, calls, spend_usd: spend, crossovers: 0, no_unit_calls: 0, ...(control ? { control: true } : {}),
});

const base = {
  project: 'demo', experiment: 'draft-concise', operation: 'support.draft', phases: 3, state: 'concluded', control: 'default',
  unit: 'unit', mode: 'sequential', alpha: 0.05,
} satisfies Partial<S['Report']>;

const draftPhase1 = {
  ...base,
  phase: 1, start: T1, end: T2, computed_at: '2026-11-13T09:05:00Z',
  split_check: {
    status: 'ok', evidence: 0.42, units: { default: 1791, concise: 209 }, expected: { default: 0.9, concise: 0.1 },
    crossovers: 0, leak_units: 0, no_unit_calls: 3,
  },
  arms: [arm('default', 90, 1791, 4120, 17.41, true), arm('concise', 10, 209, 470, 0.17)],
  metrics: [
    {
      metric: 'cost_per_call', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.0042248, n: 1791 }, { variant: 'concise', value: 0.00035946, n: 209 }],
      comparisons: [{
        variant: 'concise', change: -0.0038653, low: -0.0040120, high: -0.0037190, relative: -0.9149, relative_low: -0.9496,
        relative_high: -0.8803, verdict: 'better', alpha: 0.05,
      }],
    },
    {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 1832, n: 1791 }, { variant: 'concise', value: 1655, n: 209 }],
      comparisons: [{ variant: 'concise', change: -177, low: -341, high: -13, relative: -0.0966, verdict: 'better', alpha: 0.05 }],
    },
    {
      metric: 'error_rate', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.0028, n: 1791 }, { variant: 'concise', value: 0.0048, n: 209 }],
      comparisons: [{ variant: 'concise', change: 0.002, low: -0.0074, high: 0.0114, relative: 0.71, verdict: 'undecided', alpha: 0.05, units_needed: 9400, units_needed_over_10x: true }],
    },
  ],
  guardrails: [{ metric: 'error_rate', max_worse: 0.02, variant: 'concise', change: 0.002, low: -0.0074, high: 0.0114, bound: 0.0114, broken: false }],
  verdict: { status: 'better', winner: 'concise', decided: true, arms: { concise: 'better' } },
} satisfies ReportBody;

const draftPhase2 = {
  ...base,
  phase: 2, start: T2, end: T3, computed_at: '2026-11-18T09:05:00Z',
  split_check: {
    status: 'mismatch', evidence: 1920, units: { default: 1194, concise: 990 }, expected: { default: 0.5, concise: 0.5 },
    crossovers: 0, leak_units: 0, no_unit_calls: 4,
  },
  arms: [arm('default', 50, 1194, 2766, 11.67, true), arm('concise', 50, 990, 2241, 0.8)],
  metrics: [
    {
      metric: 'cost_per_call', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.0042177, n: 1194 }, { variant: 'concise', value: 0.00035871, n: 990 }],
      comparisons: [{
        variant: 'concise', change: -0.003859, low: -0.003961, high: -0.003757, relative: -0.915, relative_low: -0.9391,
        relative_high: -0.8908, verdict: 'better', alpha: 0.05,
      }],
    },
    {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 1840, n: 1194 }, { variant: 'concise', value: 1640, n: 990 }],
      comparisons: [{ variant: 'concise', change: -200, low: -262, high: -138, relative: -0.1087, relative_low: -0.1424, relative_high: -0.075, verdict: 'better', alpha: 0.05 }],
    },
    {
      // No error in either arm: the server gives no interval rather than a zero-width one.
      metric: 'error_rate', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0, n: 1194 }, { variant: 'concise', value: 0, n: 990 }],
      comparisons: [{ variant: 'concise', change: 0, verdict: 'undecided', alpha: 0.05 }],
    },
    {
      // 205 of 1,010 matured units replied on default, 337 of 990 on concise.
      metric: 'outcome:reply', better: 'higher', role: 'decides',
      arms: [{ variant: 'default', value: 0.203, n: 1010 }, { variant: 'concise', value: 0.3404, n: 990 }],
      comparisons: [{ variant: 'concise', change: 0.1374, low: 0.076, high: 0.199, relative: 0.6768, relative_low: 0.3744, relative_high: 0.9803, verdict: 'better', alpha: 0.05 }],
    },
    {
      metric: 'score:helpful', better: 'higher', role: 'advisory', note: 'judge helpful below gate',
      arms: [{ variant: 'default', value: 3.912, n: 150 }, { variant: 'concise', value: 3.874, n: 140 }],
      comparisons: [{ variant: 'concise', change: -0.038, low: -0.21, high: 0.134, relative: -0.0097, verdict: 'undecided', alpha: 0.05, units_needed: 2400 }],
    },
    {
      metric: 'latency_p95', better: 'none', role: 'descriptive',
      arms: [{ variant: 'default', value: 4120, n: 1194 }, { variant: 'concise', value: 3610, n: 990 }],
      comparisons: [{ variant: 'concise', change: -510, relative: -0.1238, verdict: 'undecided', alpha: 0.05 }],
    },
  ],
  guardrails: [{ metric: 'error_rate', max_worse: 0.02, variant: 'concise', change: 0, broken: false }],
  verdict: { status: 'untrustworthy', decided: false, arms: { concise: 'better' } },
  alerts: [{ type: 'ab.srm', at: '2026-11-15T11:00:00Z', channels: [{ channel: 'ops-hook', sent: true }] }],
  replay: {
    run_id: 'run_7f3k2m9q', dataset: 'support-draft-phase-2', started_at: '2026-11-19T10:00:00Z', phase: 2,
    summary: { status: 'done', diffs: [{ variant: 'concise', diff: -1.0, low: -1.4, high: -0.6, n: 120 }] },
    gate: { answer: 'regression', reasons: ['helpful: concise -1.0 [-1.4, -0.6] below default'] },
    changed: ['concise'],
  },
} satisfies ReportBody;

const draftPhase3 = {
  ...base,
  phase: 3, start: T3, end: DRAIN, computed_at: '2026-11-20T14:05:00Z',
  split_check: {
    status: 'ok', evidence: 0.31, units: { default: 610, concise: 598 }, expected: { default: 0.5, concise: 0.5 },
    crossovers: 0, leak_units: 0, no_unit_calls: 1,
  },
  arms: [arm('default', 50, 610, 1402, 5.93, true), arm('concise', 50, 598, 1371, 0.56)],
  metrics: [
    {
      metric: 'cost_per_call', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.0042301, n: 610 }, { variant: 'concise', value: 0.0004102, n: 598 }],
      comparisons: [{ variant: 'concise', change: -0.0038199, low: -0.0039870, high: -0.0036530, relative: -0.903, verdict: 'better', alpha: 0.05 }],
    },
    {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 1851, n: 610 }, { variant: 'concise', value: 2290, n: 598 }],
      comparisons: [{ variant: 'concise', change: 439, low: 301, high: 577, relative: 0.2372, verdict: 'worse', alpha: 0.05 }],
    },
    {
      metric: 'error_rate', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0, n: 610 }, { variant: 'concise', value: 0.25, n: 598 }],
      comparisons: [{ variant: 'concise', change: 0.25, low: 0.13, high: 0.37, verdict: 'worse', alpha: 0.05 }],
    },
    {
      metric: 'outcome:reply', better: 'higher', role: 'decides',
      arms: [{ variant: 'default', value: 0.2011, n: 352 }, { variant: 'concise', value: 0.1893, n: 338 }],
      comparisons: [{ variant: 'concise', change: -0.0118, low: -0.0891, high: 0.0655, relative: -0.0587, verdict: 'undecided', alpha: 0.05, units_needed: 52000, units_needed_over_10x: true }],
    },
  ],
  guardrails: [{ metric: 'error_rate', max_worse: 0.02, variant: 'concise', change: 0.25, low: 0.13, high: 0.37, bound: 0.13, broken: true }],
  verdict: { status: 'guardrail', decided: true, arms: { concise: 'better' } },
  events: [draftDetail.events[2]],
  alerts: [{ type: 'ab.guardrail', at: DRAIN, channels: [{ channel: 'ops-hook', sent: true }] }],
} satisfies ReportBody;

const R1 = '2026-11-22T10:00:00Z';

const replyDetail = {
  name: 'reply-thinking',
  version: 2,
  spec: {
    operation: 'support.reply',
    control: 'default',
    unit: 'unit',
    primary: { metric: 'latency_ms' },
    guardrails: [{ metric: 'error_rate', max_worse: 0.25, relative: true }],
    mde: 0.1,
    mode: 'sequential',
    state: 'running',
    started_at: R1,
  },
  phases: [{
    number: 1, start: R1, change_id: 201, weights: { default: 80, 'low-thinking': 20 }, arms: ['default', 'low-thinking'],
    variants: [{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }],
  }],
  events: [],
} satisfies S['ExperimentDetail'];

const replyPhase1 = {
  project: 'demo', experiment: 'reply-thinking', operation: 'support.reply', phase: 1, phases: 1, state: 'running',
  control: 'default', unit: 'unit', mode: 'sequential', alpha: 0.05, start: R1, computed_at: '2026-11-25T08:00:00Z',
  split_check: {
    status: 'ok', evidence: 0.27, units: { default: 1612, 'low-thinking': 398 }, expected: { default: 0.8, 'low-thinking': 0.2 },
    crossovers: 2, leak_units: 0, no_unit_calls: 0,
  },
  arms: [arm('default', 80, 1612, 3390, 21.04, true), arm('low-thinking', 20, 398, 842, 3.9)],
  metrics: [
    {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 2210, n: 1612 }, { variant: 'low-thinking', value: 2150, n: 398 }],
      comparisons: [{ variant: 'low-thinking', change: -60, low: -180, high: 60, relative: -0.0271, relative_low: -0.0814, relative_high: 0.0271, verdict: 'undecided', alpha: 0.05, units_needed: 3100 }],
    },
    {
      metric: 'cost_per_call', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.006207, n: 1612 }, { variant: 'low-thinking', value: 0.004632, n: 398 }],
      comparisons: [{ variant: 'low-thinking', change: -0.001575, low: -0.001902, high: -0.001248, relative: -0.2537, verdict: 'better', alpha: 0.05 }],
    },
    {
      metric: 'output_tokens', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 612.4, n: 1612 }, { variant: 'low-thinking', value: 431.8, n: 398 }],
      comparisons: [{ variant: 'low-thinking', change: -180.6, low: -214.2, high: -147, relative: -0.2949, verdict: 'better', alpha: 0.05 }],
    },
    {
      metric: 'calls_per_unit', better: 'none', role: 'descriptive',
      arms: [{ variant: 'default', value: 2.103, n: 1612 }, { variant: 'low-thinking', value: 2.116, n: 398 }],
    },
  ],
  guardrails: [{ metric: 'error_rate', max_worse: 0.25, relative: true, variant: 'low-thinking', change: 0.04, low: -0.3, high: 0.38, bound: 0.38, broken: false }],
  verdict: { status: 'undecided', decided: false, arms: { 'low-thinking': 'undecided' } },
} satisfies ReportBody;

const experiments: Record<string, { detail: S['ExperimentDetail']; reports: ReportBody[] }> = {
  'draft-concise': { detail: draftDetail, reports: [draftPhase1, draftPhase2, draftPhase3] },
  'reply-thinking': { detail: replyDetail, reports: [replyPhase1] },
};

// name decodes a path segment the way the server would read it.
const name = (m: RegExpMatchArray | null) => decodeURIComponent(m![1]);

export const pageFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/experiments\/([^/]+)$/,
    reply: (_req, m) => {
      const e = experiments[name(m)];
      return e ? { body: e.detail } : notFound(name(m));
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/experiments\/([^/]+)\/report$/,
    reply: (req, m) => {
      const e = experiments[name(m)];
      if (!e) return notFound(name(m));
      const asked = req.query.get('phase');
      const report = asked === null ? e.reports.at(-1) : e.reports.find((r) => String(r.phase) === asked);
      return report ? { body: report } : { status: 404, body: { error: { code: 'not_found', message: `phase ${asked} does not exist` } } };
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/experiments\/([^/]+)\/(ramp|stop|conclude)$/,
    // The demo writes nothing: it answers the write's shape with no objects and no changes.
    reply: (_req, m) => (experiments[name(m)] ? { body: { objects: [], changes: [] } satisfies S['ABWriteResult'] } : notFound(name(m))),
  },
];
