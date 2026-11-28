// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented suites, runs and results for `pnpm demo` and the tests. Nothing here comes from a real
// product. Times are relative to when the page loads.
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type {
  CalibrationAnswer,
  CandidateSummary,
  CaseExplain,
  EvalResult,
  EvalRun,
  GateDecision,
  PairedDiff,
  RegistryObject,
  ResultList,
  RunDiff,
  RunList,
  Score,
  SuiteSpec,
} from './evals';

const hoursAgo = (h: number) => new Date(Date.now() - h * 3600_000).toISOString();
const notFound = (what: string) => ({ status: 404, body: { error: { code: 'not_found', message: `no ${what}` } } });

// The suites.

const FORMAT = { name: 'format', type: 'regex', pattern: '^GOOD' } as const;

const suiteSpecs: Record<string, SuiteSpec> = {
  'support-smoke': { operation: 'support.reply', dataset: 'support-gold', scorers: [FORMAT] },
  'support-quality': {
    operation: 'support.reply',
    dataset: 'support-gold',
    scorers: [FORMAT, { name: 'helpful', type: 'judge', judge: 'helpful' }],
    gate: { split: 'dev', max_drop: 0.02 },
  },
  'support-pairwise': {
    operation: 'support.reply',
    dataset: 'support-gold',
    scorers: [{ name: 'prefer', type: 'pairwise', judge: 'helpful-pair' }],
  },
};

// suiteObjects is GET /admin/v1/objects/suite's answer, by name as the registry sorts it.
export const suiteObjects: RegistryObject[] = Object.entries(suiteSpecs)
  .sort(([a], [b]) => (a < b ? -1 : 1))
  .map(([name, spec], i) => ({
    project: 'demo',
    kind: 'suite',
    name,
    version: i + 1,
    spec: spec as unknown as RegistryObject['spec'],
    updated_at: hoursAgo(120),
    updated_by: 'ana@example.com',
  }));

// calibrations is each judge's status. Nobody labels yet, so no judge is at gate.
export const calibrations: Record<string, CalibrationAnswer> = {
  helpful: { judge: 'helpful', version: 2, status: 'advisory', reason: 'too few held-out labels', calibration: null, history: [] },
  'helpful-pair': {
    judge: 'helpful-pair', version: 1, status: 'uncalibrated', reason: 'no calibration yet', calibration: null, history: [],
  } satisfies CalibrationAnswer,
};

// The runs. A run with a baseline lists it first, in candidates and in its summary, as the server does.

function cand(candidate: string, over: Partial<CandidateSummary>): CandidateSummary {
  return {
    candidate, n: 34, scored: 34, passed: 34, grader_errors: 0, unscored: 0, errors: 0, skipped: 0, reused: 0,
    score: null, low: null, high: null, interval: 'wilson', noise: null,
    code_scored: 0, code_score: null, code_low: null, code_high: null,
    cost_usd: 0, generated: 34, gen_cost_per_item_usd: 0.0012, latency_p50_ms: 820, latency_p95_ms: 1400,
    ...over,
  };
}

function run(id: string, over: Partial<EvalRun>): EvalRun {
  const suite = over.suite;
  return {
    id, project: 'demo', kind: 'run', suite, suite_version: suite ? 1 : undefined,
    specs: { suite: suite ? suiteSpecs[suite] : null },
    dataset: suite ? 'support-gold' : undefined, dataset_as_of: suite ? hoursAgo(130) : null,
    split: 'dev', repeats: 1, candidates: [{ kind: 'variant', raw: 'variant:default' }], executor: 'server',
    status: 'done', cap_usd: 1, spent_usd: 0, summary: null,
    created_by: 'ana@example.com', created_by_kind: 'user', created_at: hoursAgo(1), finished_at: null,
    ...over,
  };
}

const CONCISE_VS_DEFAULT: PairedDiff = {
  candidate: 'variant:concise', baseline: 'variant:default', n: 33, diff: 0.03, low: -0.061, high: 0.121,
  flips: [
    { case_id: 'c12', split: 'dev', passes: 'variant:concise' },
    { case_id: 'c18', split: 'dev', passes: 'variant:concise' },
    { case_id: 'c14', split: 'dev', passes: 'variant:default' },
  ],
};
const CODE_CONCISE_VS_DEFAULT: PairedDiff = {
  candidate: 'variant:concise', baseline: 'variant:default', n: 33, diff: 0, low: 0, high: 0, flips: [],
};
const PAIRWISE = {
  judge: 'helpful-pair', candidate: 'model:small-2', baseline: 'variant:default',
  pairs: 34, wins: 0, losses: 0, ties: 34, flips: 34, flip_rate: 1, grader_errors: 0,
} satisfies RunDiff['pairwise'][number];

const allRuns: EvalRun[] = [
  run('run-q3', {
    suite: 'support-quality', status: 'running', created_at: hoursAgo(0.2), spent_usd: 0.0231,
    candidates: [{ kind: 'variant', raw: 'variant:default' }, { kind: 'variant', raw: 'variant:concise' }], baseline: 'variant:default',
  }),
  run('run-q2', {
    suite: 'support-quality', created_at: hoursAgo(5), finished_at: hoursAgo(4.9), spent_usd: 0.1364,
    candidates: [{ kind: 'variant', raw: 'variant:default' }, { kind: 'variant', raw: 'variant:concise' }], baseline: 'variant:default',
    summary: {
      candidates: [
        cand('variant:default', { scored: 33, passed: 31, grader_errors: 1, score: 0.939, low: 0.804, high: 0.983, code_scored: 34, code_score: 1, code_low: 0.898, code_high: 1, cost_usd: 0.0709 }),
        cand('variant:concise', { scored: 33, passed: 32, grader_errors: 1, score: 0.97, low: 0.847, high: 0.995, code_scored: 34, code_score: 1, code_low: 0.898, code_high: 1, cost_usd: 0.0655, latency_p50_ms: 640, latency_p95_ms: 1180 }),
      ],
      // The stored summary lists dev flips only.
      diffs: [CONCISE_VS_DEFAULT],
      code_diffs: [CODE_CONCISE_VS_DEFAULT],
    },
  }),
  run('run-imp-1', {
    kind: 'import', suite: undefined, executor: 'client', created_at: hoursAgo(26), finished_at: hoursAgo(26), cap_usd: 0,
    candidates: [{ kind: 'recorded', raw: 'bobr:small-1' }, { kind: 'recorded', raw: 'bobr:small-2' }],
    context: { format: 'promptfoo', source: 'eval-demo-0001', cases: 5 },
    created_by: 'ci', created_by_kind: 'key',
    summary: {
      candidates: [
        cand('bobr:small-1', { n: 5, scored: 5, passed: 4, score: 0.8, low: 0.376, high: 0.964, generated: 0, gen_cost_per_item_usd: 0, latency_p50_ms: 0, latency_p95_ms: 0 }),
        cand('bobr:small-2', { n: 5, scored: 5, passed: 3, score: 0.6, low: 0.231, high: 0.882, generated: 0, gen_cost_per_item_usd: 0, latency_p50_ms: 0, latency_p95_ms: 0 }),
      ],
    },
  }),
  run('run-pair-1', {
    suite: 'support-pairwise', created_at: hoursAgo(30), finished_at: hoursAgo(29.8), spent_usd: 0.0934,
    candidates: [{ kind: 'variant', raw: 'variant:default' }, { kind: 'settings', raw: 'model:small-2' }], baseline: 'variant:default',
    summary: {
      candidates: [
        cand('variant:default', { score: 0.5, low: 0.5, high: 0.5, interval: 'bootstrap', cost_usd: 0.0422 }),
        cand('model:small-2', { score: 0.5, low: 0.5, high: 0.5, interval: 'bootstrap', cost_usd: 0.0512, latency_p50_ms: 540, latency_p95_ms: 910 }),
      ],
      pairwise: [PAIRWISE],
    },
  }),
  run('run-q1', {
    suite: 'support-quality', created_at: hoursAgo(50), finished_at: hoursAgo(49.9), spent_usd: 0.0712,
    summary: {
      candidates: [
        cand('variant:default', { scored: 33, passed: 31, grader_errors: 1, score: 0.939, low: 0.804, high: 0.983, code_scored: 34, code_score: 1, code_low: 0.898, code_high: 1, cost_usd: 0.0712 }),
      ],
    },
  }),
  run('run-smoke-1', {
    suite: 'support-smoke', created_at: hoursAgo(72), finished_at: hoursAgo(71.9), spent_usd: 0.0498,
    summary: {
      candidates: [
        cand('variant:default', { score: 1, low: 0.898, high: 1, code_scored: 34, code_score: 1, code_low: 0.898, code_high: 1, cost_usd: 0.0498, latency_p50_ms: 640, latency_p95_ms: 1100 }),
      ],
    },
  }),
  run('run-q0', {
    kind: 'rescore', suite: 'support-quality', created_at: hoursAgo(96), finished_at: hoursAgo(95.9), spent_usd: 0.0388,
    summary: {
      candidates: [
        cand('variant:default', { scored: 33, passed: 30, grader_errors: 1, score: 0.909, low: 0.764, high: 0.969, code_scored: 34, code_score: 1, code_low: 0.898, code_high: 1, cost_usd: 0.0388, reused: 34 }),
      ],
    },
  }),
];

// runs is every run by id; RUN_ORDER is newest first.
export const runs: Record<string, EvalRun> = Object.fromEntries(allRuns.map((r) => [r.id, r]));
const RUN_ORDER = allRuns.map((r) => r.id);

// The results.

// DEV_CASES are the 34 dev cases of support-gold: c01 to c40 without the held-out six.
const HELD_OUT = new Set(['c09', 'c25', 'c27', 'c28', 'c32', 'c40']);
export const DEV_CASES = Array.from({ length: 40 }, (_, i) => `c${String(i + 1).padStart(2, '0')}`).filter((c) => !HELD_OUT.has(c));

type Verdict = 'good' | 'bad' | 'grader_error' | 'tie' | 'imported_pass' | 'imported_fail';

function scoresOf(v: Verdict, resultId: string, runId: string): Score[] {
  const at = hoursAgo(1);
  const base = { result_id: resultId, run_id: runId, created_at: at };
  if (v === 'tie') {
    return [{
      ...base, id: `${resultId}-prefer`, name: 'prefer', source: 'judge', state: 'scored', choice: 'tie', value: 0.5,
      reason: 'Both replies answer the question in the same way.', judge: 'helpful-pair', judge_version: 1, judge_model_version: 1,
    }];
  }
  if (v === 'imported_pass' || v === 'imported_fail') {
    const pass = v === 'imported_pass';
    return [{
      ...base, id: `${resultId}-assert`, name: 'contains', source: 'imported', state: 'scored', value: pass ? 1 : 0,
      reason: pass ? 'Expected text found.' : 'Expected text not found.',
    }];
  }
  const format: Score = { ...base, id: `${resultId}-format`, name: 'format', source: 'code', state: 'scored', value: 1 };
  const judge = { judge: 'helpful', judge_version: 2, judge_model_version: 1, criterion: 'answers' };
  if (v === 'grader_error') {
    return [format, { ...base, ...judge, id: `${resultId}-helpful`, name: 'helpful', source: 'judge', state: 'grader_error', reason: 'the judge answered text that is not JSON' }];
  }
  const good = v === 'good';
  return [format, {
    ...base, ...judge, id: `${resultId}-helpful`, name: 'helpful', source: 'judge', state: 'scored',
    choice: good ? 'yes' : 'no', value: good ? 1 : 0,
    reason: good ? 'The reply answers the question.' : 'The reply does not answer the question.',
  }];
}

function result(runId: string, caseId: string, candidate: string, v: Verdict, opts: { judged?: boolean } = {}): EvalResult {
  const id = `${runId}-${caseId}-${candidate.replace(/[^a-z0-9]+/gi, '-')}-0`;
  const judged = opts.judged ?? true;
  const imported = v === 'imported_pass' || v === 'imported_fail';
  const score = v === 'good' || v === 'imported_pass' ? 1 : v === 'bad' || v === 'imported_fail' ? 0 : v === 'tie' ? 0.5 : null;
  const text = v === 'bad' || v === 'imported_fail' ? 'BAD reply' : 'GOOD reply';
  let scores = scoresOf(v, id, runId);
  if (!judged) scores = scores.filter((s) => s.source === 'code');
  return {
    id, run_id: runId, case_id: caseId, candidate, repeat: 0, split: 'dev', status: 'ok',
    score, code_score: v === 'tie' || imported ? null : 1,
    state: v === 'grader_error' ? 'grader_error' : 'scored',
    decided_by: v === 'grader_error' || v === 'bad' ? 'helpful' : v === 'tie' ? 'prefer' : imported ? 'contains' : judged ? 'helpful' : 'format',
    cost_usd: imported ? 0 : 0.0021, gen_cost_usd: imported ? 0 : 0.0012, latency_ms: imported ? 0 : 820,
    output: { id: `${id}-out`, vendor_model: 'fake-small', content: [{ type: 'text', text }], finish_reason: 'stop', usage: { input_tokens: 40, output_tokens: 6 } },
    scores,
    created_at: hoursAgo(1),
  };
}

// verdict is a support-quality case's result: c12 and c18 fail on the default variant and pass on
// the concise one, c14 the other way round, and the judge fails on c05 for both.
function verdict(caseId: string, candidate: string, extraBad: string[] = []): Verdict {
  if (caseId === 'c05') return 'grader_error';
  const bad = candidate === 'variant:concise' ? ['c14'] : ['c12', 'c18'];
  return [...bad, ...extraBad].includes(caseId) ? 'bad' : 'good';
}

const IMPORT_CASES = ['pf-01', 'pf-02', 'pf-03', 'pf-04', 'pf-05'];

// full is every result with its output and scores, as explainResult answers them.
const full: Record<string, EvalResult[]> = {
  'run-q0': DEV_CASES.map((c) => result('run-q0', c, 'variant:default', verdict(c, 'variant:default', ['c14']))),
  'run-q1': DEV_CASES.map((c) => result('run-q1', c, 'variant:default', verdict(c, 'variant:default'))),
  'run-q2': DEV_CASES.flatMap((c) => ['variant:concise', 'variant:default'].map((k) => result('run-q2', c, k, verdict(c, k)))),
  'run-q3': DEV_CASES.slice(0, 9).flatMap((c) => ['variant:concise', 'variant:default'].map((k) => result('run-q3', c, k, verdict(c, k)))),
  'run-smoke-1': DEV_CASES.map((c) => result('run-smoke-1', c, 'variant:default', 'good', { judged: false })),
  'run-pair-1': DEV_CASES.flatMap((c) => ['model:small-2', 'variant:default'].map((k) => result('run-pair-1', c, k, 'tie'))),
  'run-imp-1': IMPORT_CASES.flatMap((c, i) => [
    result('run-imp-1', c, 'bobr:small-1', i === 4 ? 'imported_fail' : 'imported_pass'),
    result('run-imp-1', c, 'bobr:small-2', i >= 3 ? 'imported_fail' : 'imported_pass'),
  ]),
};

// results is each run's results as listResults answers them: by case id, without outputs or scores.
export const results: Record<string, EvalResult[]> = Object.fromEntries(
  Object.entries(full).map(([id, rs]) => [
    id,
    rs.map(({ output: _o, scores: _s, ...r }) => r).sort((a, b) => (a.case_id < b.case_id ? -1 : a.case_id > b.case_id ? 1 : 0)),
  ]),
);

// explains is each case of each run as explainResult answers it, by run id and case id.
// goldCase is case c<n> of support-gold as the datasets screen's fixtures hold it: the question it
// asks, and an expected answer on every fifth case only.
const QUESTIONS = ['How do I reset my password?', 'Where is my order?', 'Can I change my billing address?', 'How do I cancel my plan?'];
function goldCase(id: string): CaseExplain['case'] {
  const n = Number(id.slice(1));
  return {
    id, split: 'dev', input: { messages: [{ role: 'user', content: [{ type: 'text', text: `[q${id.slice(1)}] ${QUESTIONS[(n - 1) % QUESTIONS.length]}` }] }] },
    ...((n - 1) % 5 === 0 && { expected: `Answer ${id.slice(1)}: point to the help page.` }),
  };
}

export const explains: Record<string, Record<string, CaseExplain>> = Object.fromEntries(
  Object.entries(full).map(([runId, rs]) => {
    const byCase: Record<string, CaseExplain> = {};
    for (const r of rs) {
      const e = (byCase[r.case_id] ??= {
        case: runs[runId].dataset ? goldCase(r.case_id) : { id: r.case_id, input: { messages: [] } },
        results: [],
      });
      e.results.push(r);
    }
    return [runId, byCase];
  }),
);

// diffs is diffRun's answer by run id.
export const diffs: Record<string, RunDiff> = {
  'run-q2': { diffs: [CONCISE_VS_DEFAULT], code_diffs: [CODE_CONCISE_VS_DEFAULT], pairwise: [] },
  'run-pair-1': { diffs: [], code_diffs: [], pairwise: [PAIRWISE] },
};

// gates is gateRun's answer by run id, for the runs with a baseline, in the server's words: helpful
// is advisory, so support-quality's gate reads the code score; support-pairwise's suite sets no gate,
// so its gate reads the holdout split, and its pairwise scorer gives no item score to diff.
const HELPFUL_ADVISORY = 'judge helpful v2 is advisory (too few held-out labels): its scores are shown, not counted';
export const gates: Record<string, GateDecision> = {
  'run-q2': {
    answer: 'pass',
    reasons: ['decided on the code checks', HELPFUL_ADVISORY, 'diff 0.000 [0.000, 0.000] on 33 cases, max_drop 0.020'],
  },
  'run-q3': {
    answer: 'undecided',
    reasons: ['decided on the code checks', 'the run is still running', HELPFUL_ADVISORY, 'the run has no summary yet'],
  },
  'run-pair-1': {
    answer: 'undecided',
    reasons: ['the run is on split dev; the gate reads holdout', '0 cases scored by both sides, fewer than min_n 20'],
  },
};

// listRuns answers GET /admin/v1/eval/runs: newest first, filtered by suite, kind and status,
// paged by cursor (the runs older than the cursor's run) and limit.
export function listRuns(req: ApiRequest): { status?: number; body?: unknown } {
  const q = req.query;
  let ids = RUN_ORDER;
  const cursor = q.get('cursor');
  if (cursor) ids = ids.slice(ids.indexOf(cursor) + 1);
  const list = ids.map((id) => runs[id]).filter((r) =>
    (!q.get('suite') || r.suite === q.get('suite')) && (!q.get('kind') || r.kind === q.get('kind')) && (!q.get('status') || r.status === q.get('status')));
  const limit = Number(q.get('limit') || 50);
  const page = list.slice(0, limit);
  const body: RunList = { runs: page, next_cursor: list.length > limit ? page[page.length - 1].id : undefined };
  return { body };
}

// listResults answers GET /admin/v1/eval/runs/{id}/results, paged by cursor (the results after
// the cursor's result) and limit.
function listResults(req: ApiRequest, runId: string): { status?: number; body?: unknown } {
  const q = req.query;
  let list = (results[runId] ?? []).filter((r) =>
    (!q.get('candidate') || r.candidate === q.get('candidate')) && (!q.get('split') || r.split === q.get('split')) && (!q.get('status') || r.status === q.get('status')));
  const cursor = q.get('cursor');
  if (cursor) list = list.slice(list.findIndex((r) => r.id === cursor) + 1);
  const limit = Number(q.get('limit') || list.length);
  const page = list.slice(0, limit);
  const body: ResultList = { results: page, next_cursor: list.length > limit ? page[page.length - 1].id : undefined };
  return { body };
}

const RUN = '^/admin/v1/eval/runs/([^/]+)';
const known = (m: RegExpMatchArray | null) => runs[decodeURIComponent(m![1])];

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/objects/suite', reply: () => ({ body: suiteObjects }) },
  { method: 'GET', path: '/admin/v1/eval/runs', reply: listRuns },
  { method: 'GET', path: new RegExp(`${RUN}$`), reply: (_r, m) => (known(m) ? { body: known(m) } : notFound(`run ${m![1]}`)) },
  {
    method: 'GET',
    path: new RegExp(`${RUN}/results$`),
    reply: (req, m) => (known(m) ? listResults(req, known(m).id) : notFound(`run ${m![1]}`)),
  },
  {
    method: 'GET',
    path: new RegExp(`${RUN}/results/([^/]+)$`),
    reply: (_r, m) => {
      if (!known(m)) return notFound(`run ${m![1]}`);
      const e = explains[known(m).id]?.[decodeURIComponent(m![2])];
      return e ? { body: e } : notFound(`result for case ${m![2]}`);
    },
  },
  {
    method: 'GET',
    path: new RegExp(`${RUN}/diff$`),
    reply: (_r, m) => (known(m) ? { body: diffs[known(m).id] ?? ({ diffs: [], code_diffs: [], pairwise: [] } satisfies RunDiff) } : notFound(`run ${m![1]}`)),
  },
  {
    method: 'GET',
    path: new RegExp(`${RUN}/gate$`),
    reply: (_r, m) => {
      const r = known(m);
      if (!r) return notFound(`run ${m![1]}`);
      const g = gates[r.id];
      return g ? { body: g } : { status: 400, body: { error: { code: 'invalid', message: `run ${r.id} has no baseline` } } };
    },
  },
];

// calibrationRoute answers the judges' calibrations for this screen's tests only. The demo leaves it
// out: the judges screen's fixtures answer the same route with the full calibrations, and fixture
// folders load in name order, so a route here would answer first and hide theirs.
export const calibrationRoute: FixtureRoute = {
  method: 'GET',
  path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/calibration$/,
  reply: (_r, m) => {
    const c = calibrations[decodeURIComponent(m![1])];
    return c ? { body: c } : notFound(`judge ${m![1]}`);
  },
};
