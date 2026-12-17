// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for `pnpm demo` and the page's tests: three experiments on invented operations.
// draft-concise ran three phases, was stopped by bobr when concise broke its guardrail, and was concluded a day
// later; reply-thinking runs its first phase; classify-small is a draft. The list and the history fixtures are
// built from these, so every screen tells the same story. reply-thinking and draft-concise's last phase carry the
// result sentence and what each arm sent; draft-concise's first two phases stand for an older server's reports,
// with neither.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { datasets, fromCalls } from '../datasets/fixtures';
import { startRun } from '../evals/fixtures.actions';
import { suiteObjects } from '../evals/fixtures.data';
import type { Replay } from './Page';

type S = components['schemas'];
// The schema leaves a replay's summary and gate as free objects; Page reads them as Replay says.
type ReportBody = Omit<S['Report'], 'replay'> & { replay?: Replay };

const notFound = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `experiment ${name} does not exist` } } });
const notStarted = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `experiment ${name} has not started` } } });

// Phase boundaries of draft-concise. STOPPED is bobr's guardrail stop, which drained concise in the same write and
// ended the experiment; CONCLUDED is the person's conclude after it, which keeps the stop's end and reason.
const T1 = '2026-11-10T09:00:00Z';
const T2 = '2026-11-13T09:00:00Z';
const T3 = '2026-11-18T09:00:00Z';
const STOPPED = '2026-11-20T14:00:00Z';
const CONCLUDED = '2026-11-21T15:00:00Z';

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
    ended_at: STOPPED,
    end_reason: 'guardrail error_rate',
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
      number: 3, start: T3, end: STOPPED, change_id: 103, weights: { default: 50, concise: 50 }, arms: ['default', 'concise'],
      variants: [{ name: 'default', weight: 50 }, { name: 'concise', weight: 50, settings: { ...concise, model: 'mid-1' } }],
    },
  ],
  // As the server words them (internal/ab/phase): it writes no event for a phase start, and the stop's drain names
  // the arm and the guardrail.
  events: [
    { at: STOPPED, type: 'drain', phase: 3, change_id: 104, kind: 'operation', name: 'support.draft', detail: 'arm=concise guardrail=error_rate' },
    { at: STOPPED, type: 'stop', phase: 3, change_id: 105, kind: 'experiment', name: 'draft-concise' },
    { at: CONCLUDED, type: 'conclude', phase: 3, change_id: 106, kind: 'experiment', name: 'draft-concise' },
  ],
} satisfies S['ExperimentDetail'];

// arm is one arm's summary line.
const arm = (variant: string, weight: number, units: number, calls: number, spend: number, control = false): S['ArmSummary'] => ({
  variant, weight, units, calls, spend_usd: spend, crossovers: 0, no_unit_calls: 0, ...(control ? { control: true } : {}),
});

// withSent is an arm with its calls grouped by what they sent, as the server groups them by each call's last attempt.
const withSent = (a: S['ArmSummary'], sent: S['ArmSent'][]): S['ArmSummary'] => ({ ...a, sent });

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
      comparisons: [{
        variant: 'concise', change: -177, low: -341, high: -13, relative: -0.0966, relative_low: -0.1861, relative_high: -0.0071,
        verdict: 'better', alpha: 0.05,
      }],
    },
    {
      metric: 'error_rate', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.0028, n: 1791 }, { variant: 'concise', value: 0.0048, n: 209 }],
      comparisons: [{
        variant: 'concise', change: 0.002, low: -0.0074, high: 0.0114, relative: 0.71, relative_low: -2.643, relative_high: 4.071,
        verdict: 'undecided', alpha: 0.05, units_needed: 9400, units_needed_over_10x: true,
      }],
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
      comparisons: [{
        variant: 'concise', change: -0.038, low: -0.21, high: 0.134, relative: -0.0097, relative_low: -0.0537, relative_high: 0.0343,
        verdict: 'undecided', alpha: 0.05, units_needed: 2400,
      }],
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
  phase: 3, start: T3, end: STOPPED, computed_at: '2026-11-20T14:05:00Z',
  split_check: {
    status: 'ok', evidence: 0.31, units: { default: 610, concise: 598 }, expected: { default: 0.5, concise: 0.5 },
    crossovers: 0, leak_units: 0, no_unit_calls: 1,
  },
  // concise's calls that fell back from mid-1 ended on small-1. Neither model has a thinking control, so no level was
  // sent.
  arms: [
    withSent(arm('default', 50, 610, 1402, 5.93, true), [
      { model: 'small-1', prompt: 'support/draft-system', prompt_version: 3, calls: 1402 },
    ]),
    withSent(arm('concise', 50, 598, 1371, 0.56), [
      { model: 'mid-1', prompt: 'support/draft-system', prompt_version: 3, calls: 1027 },
      { model: 'small-1', prompt: 'support/draft-system', prompt_version: 3, calls: 344 },
    ]),
  ],
  metrics: [
    {
      metric: 'cost_per_call', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.0042301, n: 610 }, { variant: 'concise', value: 0.0004102, n: 598 }],
      comparisons: [{
        variant: 'concise', change: -0.0038199, low: -0.0039870, high: -0.0036530, relative: -0.903, relative_low: -0.9425,
        relative_high: -0.8636, verdict: 'better', alpha: 0.05,
      }],
    },
    {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 1851, n: 610 }, { variant: 'concise', value: 2290, n: 598 }],
      comparisons: [{
        variant: 'concise', change: 439, low: 301, high: 577, relative: 0.2372, relative_low: 0.1626, relative_high: 0.3117,
        verdict: 'worse', alpha: 0.05,
      }],
    },
    {
      metric: 'error_rate', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0, n: 610 }, { variant: 'concise', value: 0.25, n: 598 }],
      comparisons: [{ variant: 'concise', change: 0.25, low: 0.13, high: 0.37, verdict: 'worse', alpha: 0.05 }],
    },
    {
      metric: 'outcome:reply', better: 'higher', role: 'decides',
      arms: [{ variant: 'default', value: 0.2011, n: 352 }, { variant: 'concise', value: 0.1893, n: 338 }],
      comparisons: [{
        variant: 'concise', change: -0.0118, low: -0.0891, high: 0.0655, relative: -0.0587, relative_low: -0.4431, relative_high: 0.3257,
        verdict: 'undecided', alpha: 0.05, units_needed: 52000, units_needed_over_10x: true,
      }],
    },
  ],
  guardrails: [{ metric: 'error_rate', max_worse: 0.02, variant: 'concise', change: 0.25, low: 0.13, high: 0.37, bound: 0.13, broken: true }],
  verdict: { status: 'guardrail', decided: true, arms: { concise: 'better' } },
  result: {
    status: 'guardrail', control: 'default', arm: 'concise', metric: 'error_rate', change: 0.25, low: 0.13, high: 0.37,
    sentence: 'Guardrail broken: concise made error_rate worse than control default by more than its guardrail allows: +25.0%, limit +2.0%.',
  },
  events: draftDetail.events,
  alerts: [{ type: 'ab.guardrail', at: STOPPED, channels: [{ channel: 'ops-hook', sent: true }] }],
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
  // The control's prompt was promoted from v2 to v3 during the phase. Both arms run support.reply's model, large-1, at
  // their own thinking level.
  arms: [
    withSent(arm('default', 80, 1612, 3390, 21.04, true), [
      { model: 'large-1', thinking: 'medium', prompt: 'support/reply-system', prompt_version: 3, calls: 2780 },
      { model: 'large-1', thinking: 'medium', prompt: 'support/reply-system', prompt_version: 2, calls: 610 },
    ]),
    withSent(arm('low-thinking', 20, 398, 842, 3.9), [
      { model: 'large-1', thinking: 'low', prompt: 'support/reply-system', prompt_version: 3, calls: 842 },
    ]),
  ],
  metrics: [
    {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 2210, n: 1612 }, { variant: 'low-thinking', value: 2150, n: 398 }],
      comparisons: [{ variant: 'low-thinking', change: -60, low: -180, high: 60, relative: -0.0271, relative_low: -0.0814, relative_high: 0.0271, verdict: 'undecided', alpha: 0.05, units_needed: 3100 }],
    },
    {
      metric: 'cost_per_call', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 0.006207, n: 1612 }, { variant: 'low-thinking', value: 0.004632, n: 398 }],
      comparisons: [{
        variant: 'low-thinking', change: -0.001575, low: -0.001902, high: -0.001248, relative: -0.2537, relative_low: -0.3064,
        relative_high: -0.2011, verdict: 'better', alpha: 0.05,
      }],
    },
    {
      metric: 'output_tokens', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 612.4, n: 1612 }, { variant: 'low-thinking', value: 431.8, n: 398 }],
      comparisons: [{
        variant: 'low-thinking', change: -180.6, low: -214.2, high: -147, relative: -0.2949, relative_low: -0.3498, relative_high: -0.24,
        verdict: 'better', alpha: 0.05,
      }],
    },
    {
      metric: 'calls_per_unit', better: 'none', role: 'descriptive',
      arms: [{ variant: 'default', value: 2.103, n: 1612 }, { variant: 'low-thinking', value: 2.116, n: 398 }],
    },
  ],
  guardrails: [{ metric: 'error_rate', max_worse: 0.25, relative: true, variant: 'low-thinking', change: 0.04, low: -0.3, high: 0.38, bound: 0.38, broken: false }],
  verdict: { status: 'undecided', decided: false, arms: { 'low-thinking': 'undecided' } },
  result: {
    status: 'undecided', control: 'default', arm: 'low-thinking', metric: 'latency_ms',
    change: -60, low: -180, high: 60, relative: -0.0271, relative_low: -0.0814, relative_high: 0.0271, units_needed: 3100,
    sentence: 'Undecided: low-thinking against control default on latency_ms is -2.7% (95% interval -8.1% to +2.7%); it needs about 3,100 units per arm to settle.',
  },
} satisfies ReportBody;

// A draft: the server keeps its spec as written, with no state, and it has no phases and no reports.
const classifyDetail = {
  name: 'classify-small',
  version: 1,
  spec: { operation: 'support.classify', control: 'default', primary: { metric: 'error_rate' }, metrics: ['latency_ms'] },
  phases: [],
  events: [],
} satisfies S['ExperimentDetail'];

// experiments is every experiment of the demo by name, with its stored reports, one per phase, oldest first.
export const experiments: Record<string, { detail: S['ExperimentDetail']; reports: ReportBody[] }> = {
  'draft-concise': { detail: draftDetail, reports: [draftPhase1, draftPhase2, draftPhase3] },
  'reply-thinking': { detail: replyDetail, reports: [replyPhase1] },
  'classify-small': { detail: classifyDetail, reports: [] },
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
      if (!e.detail.phases.length) return notStarted(name(m));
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
  {
    method: 'POST',
    path: /^\/admin\/v1\/experiments\/([^/]+)\/replay$/,
    // A dry run answers each arm's share of the sample. A replay does what the server's replay.Start does: it fills a
    // dataset named for the phase and the second with each arm's share of the calls, then starts its run: the suite on
    // that dataset, the control as the baseline and each other arm a candidate, on split all, under the replay's cap.
    // The run and the dataset are the evals demo's, so the links the pages show open them. As the server, it checks the
    // suite before it makes the dataset, and a dataset of that name is another replay of the phase in the same second.
    // The report keeps its newest replay.
    reply: async (req, m) => {
      const e = experiments[name(m)];
      if (!e) return notFound(name(m));
      const body = JSON.parse(req.body ?? '{}') as S['ReplayRequest'];
      const n = body.phase ?? Math.max(...e.detail.phases.map((p) => p.number));
      const phase = e.detail.phases.find((p) => p.number === n);
      if (!phase) return { status: 400, body: { error: { code: 'invalid', message: `experiment ${name(m)} has no phase ${n}` } } };
      const share = Math.ceil((body.sample ?? 50) / phase.arms.length); // as the server rounds it
      const dataset = `ab.${name(m)}.p${n}-${Math.floor(Date.now() / 1000)}`;
      const baseline = `variant:${e.detail.spec.control ?? 'default'}`;
      const candidates = phase.arms.map((a) => `variant:${a}`);
      let runId = '';
      if (req.query.get('dry_run') !== 'true') {
        if (!suiteObjects.some((o) => o.name === body.suite)) {
          return { status: 400, body: { error: { code: 'invalid', message: `suite ${body.suite ?? ''} does not exist` } } };
        }
        if (datasets.some((d) => d.name === dataset)) {
          return { status: 409, body: { error: { code: 'conflict', message: `dataset ${dataset} already exists; try again in a second` } } };
        }
        const counts = await fromCalls(dataset, e.detail.spec.operation, phase.arms.map(() => share));
        const run = startRun({ suite: body.suite, dataset, baseline, candidates: candidates.filter((c) => c !== baseline), split: 'all', cap_usd: 2 }, counts);
        if (run.status !== 201) return run;
        runId = (run.body as { id: string }).id;
      }
      return {
        body: {
          run_id: runId, dataset, phase: n, cases: Object.fromEntries(phase.arms.map((a) => [a, share])), baseline, candidates,
          changed: [], cap_usd: 2,
        } satisfies S['ReplayResponse'],
      };
    },
  },
];
