// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screen's invented suites, runs, results, cases, diffs and gates for `pnpm demo` and the
// tests. Nothing here comes from a real product. Times are relative to when the page loads.
// fixtures.ts answers the routes from them.
import type {
  CalibrationAnswer,
  CandidateSummary,
  CaseExplain,
  EvalResult,
  EvalRun,
  GateDecision,
  PairedDiff,
  RegistryObject,
  RunDiff,
  Score,
  SuiteSpec,
} from './evals';

export const hoursAgo = (h: number) => new Date(Date.now() - h * 3600_000).toISOString();
export const notFound = (what: string) => ({ status: 404, body: { error: { code: 'not_found', message: `no ${what}` } } });

// The suites.

const FORMAT = { name: 'format', type: 'regex', pattern: '^GOOD' } as const;

export const suiteSpecs: Record<string, SuiteSpec> = {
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

// CalCase is one labelled example a judge's fixtures link: its split, question, recorded answer, and the judge's
// choice and reason on it.
type CalCase = { split: 'dev' | 'holdout'; question: string; answer: string; choice: string; reason: string };

// TONE and HELPFUL are the cases of run-cal-t4 and run-cal-h3 that judges/fixtures.verdicts.ts and
// judges/fixtures.disagreements.ts link, in their words.
const TONE: Record<string, CalCase> = {
  'x-t01': { split: 'dev', question: 'Where is my new card?', answer: 'Happy to help! Your new card ships today.', choice: 'warm', reason: 'Friendly and personal.' },
  'x-t02': { split: 'dev', question: 'Can I pay by bank transfer?', answer: 'Bank transfer is not offered.', choice: 'neutral', reason: 'Short and factual, with nothing unkind in it.' },
  'x-t03': { split: 'holdout', question: 'My parcel arrived broken. What now?', answer: 'Sorry to hear that! Send us a photo and a new one ships today.', choice: 'neutral', reason: 'Helpful, but the apology reads as a formula.' },
  'x-t04': { split: 'dev', question: 'How do I set this up?', answer: 'Read the manual.', choice: 'cold', reason: 'Curt, and it sends the customer away.' },
  'x-t05': { split: 'holdout', question: 'Why was I charged twice?', answer: 'Charges are listed under Billing.', choice: 'neutral', reason: 'It points to the right page, plainly.' },
  'x-t06': { split: 'holdout', question: 'My order is late again.', answer: 'Thanks for your patience - we are on it and will write back today.', choice: 'warm', reason: 'Warm and reassuring.' },
  'x-t08': { split: 'dev', question: 'Thanks for the quick fix!', answer: 'Glad it works now. Have a good day!', choice: 'neutral', reason: 'Friendly, but very brief.' },
  'x-t11': { split: 'holdout', question: 'Where do I change my password?', answer: 'Happy to help! Open Settings, then Security.', choice: 'warm', reason: 'It opens with an offer to help.' },
  'x-t14': { split: 'dev', question: 'Is there a student discount?', answer: 'There is no student discount at this time.', choice: 'cold', reason: 'It turns the customer down with no kind word.' },
};
const HELPFUL: Record<string, CalCase> = {
  'x-c14': { split: 'dev', question: 'Can I change my billing address?', answer: 'Billing details can be changed.', choice: 'yes', reason: 'It says the address can be changed.' },
};
const CHOICE_VALUE: Record<string, number> = { cold: 0, neutral: 0.5, warm: 1, no: 0, yes: 1 };

// CAL_COST is what the judge cost on one example.
const CAL_COST = 0.0011;

// calRun is a calibration run of one judge as the server starts it (internal/eval/calibrate.go): its dataset the
// labelled examples of the judge's rubric, its one candidate the recorded answers, its split all, and its suite one
// scorer, the judge. Its summary is that candidate's numbers over the examples below, as summarize writes them; a
// recorded answer was not generated, so it has no generation cost or latency.
function calRun(id: string, judge: string, cases: Record<string, CalCase>, created: string, finished: string, spent: number): EvalRun {
  const dataset = `labels.${judge}`;
  const values = Object.values(cases).map((c) => CHOICE_VALUE[c.choice]);
  const recorded = cand('recorded', {
    n: values.length, scored: values.length, passed: values.filter((v) => v >= 0.5).length,
    score: values.reduce((n, v) => n + v, 0) / values.length, cost_usd: values.length * CAL_COST,
    generated: 0, gen_cost_per_item_usd: 0, latency_p50_ms: 0, latency_p95_ms: 0,
  });
  return run(id, {
    kind: 'calibration', suite: undefined, dataset, dataset_as_of: created, split: 'all',
    candidates: [{ kind: 'recorded', raw: 'recorded' }],
    specs: { suite: { dataset, item_pass: 0.5, scorers: [{ name: judge, type: 'judge', judge }] } },
    created_at: created, finished_at: finished, spent_usd: spent, summary: { candidates: [recorded] },
  });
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
  // The judges' newest calibrations (src/screens/judges/fixtures.data.ts, Nov 24): the judges' pages link these runs
  // and their cases. A calibration judges the recorded answers of the labelled examples, with no suite of its own.
  calRun('run-cal-t4', 'tone', TONE, '2026-11-24T08:58:00Z', '2026-11-24T09:00:00Z', 0.0264),
  calRun('run-cal-h3', 'helpful', HELPFUL, '2026-11-24T08:50:00Z', '2026-11-24T08:52:00Z', 0.0412),
];

// runs is every run by id; RUN_ORDER is newest first.
export const runs: Record<string, EvalRun> = Object.fromEntries(allRuns.map((r) => [r.id, r]));
export const RUN_ORDER = allRuns.map((r) => r.id);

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
      reason: 'Both replies answer the question in the same way.', judge: 'helpful-pair', judge_version: 1, judge_model_version: 1, criterion: 'helpful',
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
  // The judge scores its rubric's one criterion, helpful, as the judges fixtures hold the rubric.
  const judge = { judge: 'helpful', judge_version: 2, judge_model_version: 1, criterion: 'helpful' };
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
  // A failed reply still starts with GOOD, so the format check passes it truthfully and the judge fails it.
  const text = v === 'bad' || v === 'imported_fail' ? 'GOOD question. I cannot help with that.' : 'GOOD reply';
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

// calResult is a calibration run's result on one example: the recorded answer, and the one judge's score of it.
function calResult(runId: string, caseId: string, c: CalCase, judge: string, judgeVersion: number, criterion: string): EvalResult {
  const id = `${runId}-${caseId}-recorded-0`;
  const at = runs[runId].finished_at ?? runs[runId].created_at;
  const value = CHOICE_VALUE[c.choice];
  return {
    id, run_id: runId, case_id: caseId, candidate: 'recorded', repeat: 0, split: c.split, status: 'ok',
    score: value, code_score: null, state: 'scored', decided_by: judge, cost_usd: CAL_COST, gen_cost_usd: 0, latency_ms: 0,
    output: { id: `${id}-out`, vendor_model: 'recorded', content: [{ type: 'text', text: c.answer }], finish_reason: 'stop', usage: { input_tokens: 0, output_tokens: 0 } },
    scores: [{
      id: `${id}-${judge}`, result_id: id, run_id: runId, created_at: at, name: judge, source: 'judge', state: 'scored',
      judge, judge_version: judgeVersion, judge_model_version: 1, criterion, choice: c.choice, value, reason: c.reason,
    }],
    created_at: at,
  };
}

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
  'run-cal-t4': Object.entries(TONE).map(([id, c]) => calResult('run-cal-t4', id, c, 'tone', 1, 'warmth')),
  'run-cal-h3': Object.entries(HELPFUL).map(([id, c]) => calResult('run-cal-h3', id, c, 'helpful', 2, 'helpful')),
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

// calCase is a labelled example of a calibration run as explainResult answers it: its split and its question. The
// server sends its labels too, as expected; the demo leaves them out, since the case panel would print them raw.
function calCase(id: string): CaseExplain['case'] {
  const c = TONE[id] ?? HELPFUL[id];
  return { id, split: c.split, input: { messages: [{ role: 'user', content: [{ type: 'text', text: c.question }] }] } };
}

// caseOf is a run's case as explainResult answers it: a calibration's labelled example, a case of support-gold, or an
// empty one for an import.
function caseOf(runId: string, caseId: string): CaseExplain['case'] {
  if (runs[runId].kind === 'calibration') return calCase(caseId);
  return runs[runId].dataset ? goldCase(caseId) : { id: caseId, input: { messages: [] } };
}

export const explains: Record<string, Record<string, CaseExplain>> = Object.fromEntries(
  Object.entries(full).map(([runId, rs]) => {
    const byCase: Record<string, CaseExplain> = {};
    for (const r of rs) {
      const e = (byCase[r.case_id] ??= { case: caseOf(runId, r.case_id), results: [] });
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
