// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The routes of a run's results by check, answered before the screen's other routes. Each run's rows are summed
// from its scores in explains as the server sums and lays them out (internal/store/eval_checks.go and
// internal/api/eval_checks.go): the suite's checks in suite order, a judge's criteria in its rubric's order, then
// every other check the scores carry. A calibration run answers none, and an unknown run 404s.
import type { FixtureRoute } from '../../fixtures/transport';
import { judgeObjects, rubricObjects } from '../judges/fixtures.data';
import type { RunCheckResults, RunCheckRow, RunCheckSide } from './checks';
import { explains, notFound, runs, suiteSpecs } from './fixtures.data';

type Key = { name: string; criterion: string; source: string };
type Total = { cases: number; passed: number; errors: number; sum: number };

const keyOf = (k: Key) => `${k.name}\u0000${k.criterion}\u0000${k.source}`;
// byBytes orders two strings as Go's cmp.Compare does.
const byBytes = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const kindOf = (source: string): RunCheckRow['kind'] =>
  source === 'human' ? 'people' : source === 'judge' || source === 'feedback' || source === 'imported' ? source : 'code';

// criteriaOf is the criteria of the rubric a judge reads, in the rubric's order.
function criteriaOf(judge: string): string[] {
  const rubric = judgeObjects.find((j) => j.name === judge)?.spec.rubric;
  const spec = rubricObjects.find((r) => r.name === rubric)?.spec as { criteria?: { name: string }[] } | undefined;
  return (spec?.criteria ?? []).map((c) => c.name);
}

// PEOPLE is run-q2's people row: people labelled five of variant:default's answers on the rubric helpful. The
// demo's results hold no people's scores, so this row stays as written.
const side = (candidate: string, cases: number, passed: number): RunCheckSide =>
  ({ candidate, cases, passed, errors: 0, mean: cases ? passed / cases : null });
const PEOPLE: Record<string, RunCheckRow[]> = {
  'run-q2': [{ name: 'helpful', criterion: 'helpful', kind: 'people', sides: [side('variant:default', 5, 4), side('variant:concise', 0, 0)] }],
};

// checkRows sums a run's scores per candidate, case and check: a case's value is the mean of its scored values over
// its repeats, it passes at itemPass or more, and a grader error in any repeat counts once.
export function checkRows(id: string, itemPass = 0.5): RunCheckRow[] {
  const run = runs[id];
  if (!run || run.kind === 'calibration') return [];
  const perCase = new Map<string, { key: Key; candidate: string; values: number[]; error: boolean }>();
  for (const [caseId, e] of Object.entries(explains[id] ?? {})) {
    for (const r of e.results) {
      for (const s of r.scores ?? []) {
        const key = { name: s.name, criterion: s.criterion ?? '', source: s.source };
        const at = `${keyOf(key)}\u0000${r.candidate}\u0000${caseId}`;
        const c = perCase.get(at) ?? { key, candidate: r.candidate, values: [], error: false };
        if (s.state === 'scored' && s.value != null) c.values.push(s.value);
        if (s.state === 'grader_error') c.error = true;
        perCase.set(at, c);
      }
    }
  }
  const totals = new Map<string, { key: Key; by: Map<string, Total> }>();
  for (const c of perCase.values()) {
    const t = totals.get(keyOf(c.key)) ?? { key: c.key, by: new Map<string, Total>() };
    totals.set(keyOf(c.key), t);
    const n = t.by.get(c.candidate) ?? { cases: 0, passed: 0, errors: 0, sum: 0 };
    t.by.set(c.candidate, n);
    if (c.values.length) {
      const value = c.values.reduce((a, b) => a + b, 0) / c.values.length;
      n.cases++;
      n.sum += value;
      if (value >= itemPass) n.passed++;
    }
    if (c.error) n.errors++;
  }
  const keys: Key[] = [];
  for (const sc of (run.suite ? suiteSpecs[run.suite]?.scorers : undefined) ?? []) {
    if (sc.type !== 'judge' && sc.type !== 'pairwise') keys.push({ name: sc.name, criterion: '', source: 'code' });
    else for (const criterion of criteriaOf(sc.judge ?? '')) keys.push({ name: sc.name, criterion, source: 'judge' });
  }
  const listed = new Set(keys.map(keyOf));
  const rest = [...totals.values()].map((t) => t.key).filter((k) => !listed.has(keyOf(k)))
    .sort((a, b) => byBytes(a.name, b.name) || byBytes(a.criterion, b.criterion) || byBytes(a.source, b.source));
  const rows = [...keys, ...rest].map((k): RunCheckRow => ({
    name: k.name, ...(k.criterion && { criterion: k.criterion }), kind: kindOf(k.source),
    sides: run.candidates.map((c) => {
      const t = totals.get(keyOf(k))?.by.get(c.raw);
      return { candidate: c.raw, cases: t?.cases ?? 0, passed: t?.passed ?? 0, errors: t?.errors ?? 0, mean: t?.cases ? t.sum / t.cases : null };
    }),
  }));
  return [...rows, ...(PEOPLE[id] ?? [])];
}

export const checkFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/runs\/([^/]+)\/checks$/,
    reply: (_req, m) => {
      const id = decodeURIComponent(m![1]);
      if (!runs[id]) return notFound(`run ${id}`);
      const body: RunCheckResults = { run: id, item_pass: 0.5, checks: checkRows(id) };
      return { body };
    },
  },
];
