// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's results by check, the answer of GET /admin/v1/eval/runs/{id}/checks, and how its cells read.
// The server counts every case; the page only words the counts.
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { MINUS, plural, type RunCheck } from './evals';

type S = components['schemas'];
export type RunCheckResults = S['RunCheckResults'];
export type RunCheckRow = S['RunCheckRow'];
export type RunCheckSide = S['RunCheckSide'];

export const KIND_WORDS: Record<RunCheckRow['kind'], string> = {
  code: 'Code',
  judge: 'Judge',
  people: 'People',
  feedback: 'App feedback',
  imported: 'Imported',
};

// checkName is a check's name, with its criterion after a slash when the criterion says something the
// name does not ("tone/warmth"; a rubric whose one criterion shares its name reads "helpful").
export function checkName(row: RunCheckRow): string {
  return row.criterion && row.criterion !== row.name ? `${row.name}/${row.criterion}` : row.name;
}

// passedText is "31 of 33": the cases that passed, of the cases the check scored. Undefined when it
// scored none.
export function passedText(s: RunCheckSide): string | undefined {
  return s.cases > 0 ? `${count(s.passed)} of ${count(s.cases)}` : undefined;
}

// differenceWords is how many more or fewer cases the other side passed than the baseline: "+1 case",
// "\u22122 cases" with a real minus sign, "Same". Undefined when either side scored no case.
export function differenceWords(base: RunCheckSide | undefined, other: RunCheckSide | undefined): string | undefined {
  if (!base || !other || base.cases === 0 || other.cases === 0) return undefined;
  const d = other.passed - base.passed;
  if (d === 0) return 'Same';
  return `${d > 0 ? '+' : MINUS}${plural(Math.abs(d), 'case')}`;
}

// saysOf is a suite check's one sentence from what the run tested. Only a code or judge row is a suite
// check; people's labels, feedback and imported scores have none.
export function saysOf(row: RunCheckRow, checks: RunCheck[] | undefined): string | undefined {
  if (row.kind !== 'code' && row.kind !== 'judge') return undefined;
  return checks?.find((c) => c.name === row.name)?.says || undefined;
}

// notCounted is the judge whose scores a judge row's result does not count, from what the run tested: a judge not
// trusted yet, a trusted one held back by another, or a pairwise one. undefined for a row that counts, and for
// any row that is not a judge's.
export function notCounted(row: RunCheckRow, checks: RunCheck[] | undefined): string | undefined {
  if (row.kind !== 'judge') return undefined;
  const c = checks?.find((x) => x.name === row.name);
  return c && c.kind === 'judge' && !c.counts ? (c.judge ?? c.name) : undefined;
}
