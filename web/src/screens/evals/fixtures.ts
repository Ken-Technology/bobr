// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screen's routes for `pnpm demo` and the tests. The invented data is in fixtures.data.ts,
// re-exported here. Each fixtures.<part>.ts belongs to one section of the run page: its routes come
// first, so they answer before the older, wider ones below, and the run route adds its verdicts and
// what it tested. A part imports only from fixtures.data.ts (and types from ./evals).
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type { EvalRun, EvalRunDetail, ResultList, RunDiff, RunList, RunTested } from './evals';
import { actionFixtures } from './fixtures.actions';
import { suiteBulkFixtures } from './fixtures.bulk';
import { caseFixtures } from './fixtures.cases';
import { checkFixtures } from './fixtures.checks';
import { calibrations, diffs, explains, gates, notFound, results, RUN_ORDER, runs, suiteObjects } from './fixtures.data';
import { suiteFixtures } from './fixtures.suites';
import { runTested } from './fixtures.tested';
import { runVerdicts } from './fixtures.verdicts';
import type { RunListItem } from './runs';
import { headlineVerdict } from './verdicts';

export * from './fixtures.data';

// listItem is a run as the list answers it: the operation its suite tests and its headline verdict (none on a
// calibration run), as GET /admin/v1/eval/runs does.
function listItem(r: EvalRun): RunListItem {
  const operation = r.specs?.suite?.operation || undefined;
  const verdict = r.kind === 'calibration' ? undefined : headlineVerdict(runVerdicts[r.id]);
  return { ...r, ...(operation && { operation }), ...(verdict && { verdict }) };
}

// listRuns answers GET /admin/v1/eval/runs: newest first, each run as a list item, filtered by suite, operation,
// kind and status, paged by cursor (the runs older than the cursor's run) and limit.
export function listRuns(req: ApiRequest): { status?: number; body?: unknown } {
  const q = req.query;
  let ids = RUN_ORDER;
  const cursor = q.get('cursor');
  if (cursor) ids = ids.slice(ids.indexOf(cursor) + 1);
  const list = ids.map((id) => listItem(runs[id])).filter((r) =>
    (!q.get('suite') || r.suite === q.get('suite')) && (!q.get('operation') || r.operation === q.get('operation')) &&
    (!q.get('kind') || r.kind === q.get('kind')) && (!q.get('status') || r.status === q.get('status')));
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

// testedOf is what the server answers for a run with no entry: its data, no operation, no checks, a side per
// candidate (internal/api/eval_tested.go).
function testedOf(r: EvalRun): RunTested {
  return {
    ...(r.dataset ? { dataset: r.dataset, dataset_as_of: r.dataset_as_of ?? undefined } : {}), split: r.split, repeats: r.repeats,
    cases: new Set((results[r.id] ?? []).map((x) => x.case_id)).size, item_pass: 0.5, checks: [],
    sides: r.candidates.map((c) => ({ candidate: c.raw, role: c.raw === r.baseline ? 'baseline' : 'candidate', kind: c.kind })),
  };
}

// runDetail is GET /admin/v1/eval/runs/{id}'s answer: the run, its verdicts and what it tested. A run with no
// verdicts leaves them out; a run with no entry in runTested answers what the server builds for it (testedOf).
function runDetail(id: string): EvalRunDetail {
  return { ...runs[id], verdicts: runVerdicts[id], tested: runTested[id] ?? testedOf(runs[id]) };
}

const RUN = '^/admin/v1/eval/runs/([^/]+)';
const known = (m: RegExpMatchArray | null) => runs[decodeURIComponent(m![1])];

export const fixtures: FixtureRoute[] = [
  ...suiteBulkFixtures(suiteObjects, runs),
  ...checkFixtures,
  ...caseFixtures,
  ...actionFixtures,
  ...suiteFixtures,
  { method: 'GET', path: '/admin/v1/objects/suite', reply: () => ({ body: suiteObjects }) },
  { method: 'GET', path: '/admin/v1/eval/runs', reply: listRuns },
  { method: 'GET', path: new RegExp(`${RUN}$`), reply: (_r, m) => (known(m) ? { body: runDetail(known(m).id) } : notFound(`run ${m![1]}`)) },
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
