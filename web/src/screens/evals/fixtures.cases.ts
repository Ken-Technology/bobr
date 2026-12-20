// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's cases as GET /admin/v1/eval/runs/{id}/cases answers them, built from the results explains holds, by
// the route's rules: each side's first line, failed checks, checks that could not grade and judge reasons from
// repeat 0, its score the mean of its repeats on the run's measure (measureOf), passed at item_pass; while the code
// score counts, a judge's checks are in neither list. Cases by case id, a page after the cursor (here the page's
// last case id; the server's is opaque). The demo signs in as a person, who sees every held-out case, so hidden is
// 0 unless a test asks for more. It also answers POST /admin/v1/eval/labels/enqueue for a run's ticked cases.
import type { FixtureRoute } from '../../fixtures/transport';
import { enqueue } from '../labels/fixtures';
import type { CaseAnswer, EvalResult, RunCasePage, RunCaseRow } from './evals';
import { explains, notFound, runs } from './fixtures.data';
import { runVerdicts } from './fixtures.verdicts';

type Show = 'all' | 'changed' | 'failed' | 'errors';
const SHOWS: readonly string[] = ['all', 'changed', 'failed', 'errors'];

const firstLine = (s: string) => s.split('\n').map((l) => l.trim()).find(Boolean) ?? '';
const textOf = (parts?: { type: string; text?: string }[] | null) =>
  (parts ?? []).filter((p) => p.type === 'text').map((p) => p.text ?? '').join('\n');

// answerLine is an answer's first line as the server cuts it: its text, else its first tool call; none for a
// failed generation.
function answerLine(r: EvalResult): string {
  if (r.status === 'error' || !r.output) return '';
  const call = r.output.tool_calls?.[0];
  return firstLine(textOf(r.output.content)) || (call ? `calls ${call.name}` : '');
}

// measureOf is the score a run's cases pass or fail on, as its verdicts read it (internal/api/eval_cases.go
// caseMeasure): the code score while no judge counts, else the full score.
const measureOf = (runId: string): RunCasePage['measure'] => (runVerdicts[runId]?.[0]?.measure === 'code_score' ? 'code_score' : 'score');

// answerOf is one side's answer to a case. Its score is the server's (internal/store/eval_cases.go): on the code
// score, the mean of the repeats that answered and have one, whatever their state; else the mean of the scored
// repeats.
function answerOf(candidate: string, rs: EvalResult[], itemPass: number, measure: RunCasePage['measure']): CaseAnswer {
  const r0 = rs.find((r) => r.repeat === 0) ?? rs[0];
  const scoreOf = (r: EvalResult) => (measure === 'code_score' ? r.code_score : r.score);
  const scored = rs.filter((r) => r.status !== 'error' && r.status !== 'skipped' && typeof scoreOf(r) === 'number' &&
    (measure === 'code_score' || r.state === 'scored'));
  const score = scored.length ? scored.reduce((n, r) => n + (scoreOf(r) as number), 0) / scored.length : null;
  // While the code score counts, a judge's check is shown, not counted: it is in neither list, as on the server.
  const checks = (r0.scores ?? []).filter((s) => s.source === 'code' || (s.source === 'judge' && measure !== 'code_score'));
  const named = (s: (typeof checks)[number]) => (s.criterion ? `${s.name}/${s.criterion}` : s.name);
  const failed = [...new Set(checks.filter((s) => s.state === 'scored' && typeof s.value === 'number' && s.value < itemPass).map(named))];
  const graderErrors = [...new Set(checks.filter((s) => s.state === 'grader_error').map(named))];
  const reasons = (r0.scores ?? [])
    .filter((s) => s.source === 'judge' && s.reason)
    .map((s) => ({ judge: s.judge ?? s.name, criterion: s.criterion, choice: s.choice, reason: s.reason as string }));
  return {
    candidate,
    result: r0.id,
    status: rs.some((r) => r.status === 'error') ? 'error' : r0.status,
    first_line: answerLine(r0),
    score,
    passed: score === null ? null : score >= itemPass,
    ...(failed.length ? { failed } : {}),
    ...(graderErrors.length ? { grader_errors: graderErrors } : {}),
    ...(r0.error_kind ? { error: r0.error_kind } : {}),
    ...(reasons.length ? { reasons } : {}),
  };
}

interface Kept { row: RunCaseRow; changed: boolean; failed: boolean; errors: boolean }

// casesOf is every case of a run, by case id, with what each filter keeps: changed when a side's pass differs
// from the baseline's (both scored), failed when a side did not pass, errors when a generation or a check
// failed to run.
function casesOf(runId: string, measure: RunCasePage['measure']): Kept[] {
  const run = runs[runId];
  const itemPass = run.specs.suite?.item_pass || 0.5;
  const order = run.candidates.map((c) => c.raw);
  const baseline = run.baseline || order[0];
  return Object.values(explains[runId] ?? {})
    .map((e): Kept => {
      const rs = e.results;
      const answers = order.filter((c) => rs.some((r) => r.candidate === c))
        .map((c) => answerOf(c, rs.filter((r) => r.candidate === c), itemPass, measure));
      const base = answers.find((a) => a.candidate === baseline);
      const changed = !!base && base.passed !== null && answers.some((a) => a !== base && a.passed !== null && a.passed !== base.passed);
      const user = run.dataset ? [...(e.case?.input?.messages ?? [])].reverse().find((m) => m.role === 'user') : undefined;
      const expected = run.dataset && typeof e.case?.expected === 'string' ? firstLine(e.case.expected) : '';
      const row: RunCaseRow = {
        case: rs[0].case_id, split: rs[0].split, input: firstLine(textOf(user?.content)),
        ...(expected ? { expected } : {}), changed, answers,
      };
      return {
        row, changed,
        failed: answers.some((a) => a.passed === false),
        // While the code score counts, only a code check that could not grade is an error, as the server counts it.
        errors: rs.some((r) => r.status === 'error' || (measure === 'code_score'
          ? (r.scores ?? []).some((s) => s.source === 'code' && s.state === 'grader_error')
          : r.state === 'grader_error' || (r.scores ?? []).some((s) => s.state === 'grader_error'))),
      };
    })
    .sort((a, b) => (a.row.case < b.row.case ? -1 : a.row.case > b.row.case ? 1 : 0));
}

// casePage is one page of a run's cases for a filter: up to limit cases after the cursor, the counts over every
// case whatever the filter, and hidden as the count of held-out cases left out. measure is the run's own unless a
// test asks for the other.
export function casePage(runId: string, q: { show?: string; cursor?: string; limit?: number } = {}, hidden = 0,
  measure: RunCasePage['measure'] = measureOf(runId)): RunCasePage {
  const all = casesOf(runId, measure);
  const show = (q.show ?? 'all') as Show;
  const keep = show === 'all' ? all : all.filter((k) => k[show]);
  const after = q.cursor ? keep.filter((k) => k.row.case > q.cursor!) : keep;
  const limit = q.limit ?? 50;
  const page = after.slice(0, limit);
  const n = (f: (k: Kept) => boolean) => all.filter(f).length;
  return {
    measure,
    counts: { all: all.length, changed: n((k) => k.changed), failed: n((k) => k.failed), errors: n((k) => k.errors), hidden },
    cases: page.map((k) => k.row),
    ...(after.length > limit ? { next_cursor: page[page.length - 1].row.case } : {}),
  };
}

export const caseFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/runs\/([^/]+)\/cases$/,
    reply: (req, m) => {
      const id = decodeURIComponent(m![1]);
      if (!runs[id]) return notFound(`run ${id}`);
      const show = req.query.get('show') ?? 'all';
      if (!SHOWS.includes(show)) return { status: 400, body: { error: { code: 'invalid', message: 'show must be one of all, changed, failed or errors' } } };
      return { body: casePage(id, { show, cursor: req.query.get('cursor') ?? undefined, limit: Number(req.query.get('limit') || 50) }) };
    },
  },
  // POST /admin/v1/eval/labels/enqueue for a run: every answer to the cases asked (every case when none) that has
  // an output is added; an errored one or one with no output is skipped. For traces, each trace id adds one: the
  // traces page lists traces whose calls were captured. Each goes on the rubric's label queue, and one queued already
  // is a duplicate, as the server answers.
  {
    method: 'POST',
    path: '/admin/v1/eval/labels/enqueue',
    reply: (req) => {
      const body = JSON.parse(req.body ?? '{}') as { rubric?: string; run?: string; cases?: string[]; traces?: { trace_ids?: string[] } };
      if (!body.rubric) return { status: 400, body: { error: { code: 'invalid', message: 'rubric is required' } } };
      if (body.traces) return { body: { ...enqueue(body.rubric, body.traces.trace_ids ?? []), skipped: 0 } };
      const run = body.run ? runs[body.run] : undefined;
      if (!run) return notFound(`run ${body.run ?? ''}`);
      const want = body.cases?.length ? new Set(body.cases) : undefined;
      const asked = Object.entries(explains[run.id] ?? {}).filter(([id]) => !want || want.has(id)).flatMap(([, e]) => e.results);
      const skipped = asked.filter((r) => r.status === 'error' || !r.output).length;
      const kept = asked.filter((r) => r.status !== 'error' && r.output).map((r) => r.id);
      return { body: { ...enqueue(body.rubric, kept), skipped } };
    },
  },
];
