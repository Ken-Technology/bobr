// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The runs list's words and filter: a run's kind as the list says it, and the facets the filter takes. Each
// facet's key is both the hash query key and the API's query name: #/evals?operation=support.reply asks
// GET /admin/v1/eval/runs?operation=support.reply.
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { NAME } from '../../lib/objects';
import type { Sort } from '../../ui/DataTable';
import type { Facet } from '../../ui/filter';
import { statusOf } from '../../ui/status';
import { type EvalRun, headline, importOf } from './evals';

type S = components['schemas'];
export type RunListItem = S['RunListItem'];
type RunKind = S['RunKind'];
type RunStatus = S['RunStatus'];

export const RUN_KINDS: RunKind[] = ['run', 'calibration', 'backfill', 'online', 'rescore', 'import', 'trace_backfill', 'trace_online'];
export const RUN_STATUSES: RunStatus[] = ['running', 'paused', 'done', 'stopped', 'failed'];

export const KIND_WORDS: Record<RunKind, string> = {
  run: 'Eval',
  calibration: 'Calibration',
  backfill: 'Backfill',
  online: 'Online',
  rescore: 'Rescore',
  import: 'Imported',
  trace_backfill: 'Trace backfill',
  trace_online: 'Trace online',
};

// kindWords is a run's kind as the list says it: "Eval", "Rescore", "Imported from promptfoo". RunKind has no
// pairwise kind: an eval of a suite that compares with a pairwise judge is "Pairwise".
export function kindWords(run: Pick<EvalRun, 'kind' | 'context' | 'specs'>): string {
  const imp = importOf(run);
  if (imp) return imp.format ? `Imported from ${imp.format}` : KIND_WORDS.import;
  if (run.kind === 'run' && run.specs?.suite?.scorers?.some((s) => s.type === 'pairwise')) return 'Pairwise';
  return KIND_WORDS[run.kind] ?? run.kind;
}

// failedCases is how many cases of a run failed, where the run counts them: the cases of the side its result
// stands for (the candidate, else the baseline) that were scored and did not pass. undefined when none failed,
// when the run has no summary yet, and when its verdict read the code checks alone: the summary counts the cases
// that passed on the full score, which is then not the score the run's result is about. The summary counts one
// per answer (internal/eval/summary.go), so for a run with repeats this is its answers, not its cases: failedWords
// names what was counted.
export function failedCases(run: Pick<RunListItem, 'baseline' | 'summary' | 'verdict'>): number | undefined {
  const side = headline(run);
  if (!side || run.verdict?.measure === 'code_score') return undefined;
  const failed = side.scored - side.passed;
  return failed > 0 ? failed : undefined;
}

// failedWords is failedCases in words: "2 cases failed", and "3 answers failed" for a run that sends each case
// more than once. Such a run has one answer per case and repeat, and its summary counts the answers: a suite of 10
// cases at 3 repeats where one case fails every time has 3 failed answers. undefined where failedCases is.
export function failedWords(run: Pick<RunListItem, 'baseline' | 'summary' | 'verdict' | 'repeats'>): string | undefined {
  const failed = failedCases(run);
  if (failed === undefined) return undefined;
  const what = run.repeats > 1 ? 'answer' : 'case';
  return `${count(failed)} ${failed === 1 ? what : `${what}s`} failed`;
}

// runMs is how long a run took, from its start to its end, in milliseconds. undefined for a run that has not
// ended, and for an imported one: its two times are when it was imported, not how long its answers took.
export function runMs(run: Pick<EvalRun, 'kind' | 'created_at' | 'finished_at'>): number | undefined {
  if (run.kind === 'import' || !run.finished_at) return undefined;
  const ms = Date.parse(run.finished_at) - Date.parse(run.created_at);
  return Number.isFinite(ms) && ms >= 0 ? ms : undefined;
}

// SPEND_STOPS are the reasons the server gives a run that stopped on money: its own cap, and the project's cap on
// a day of test spend.
const SPEND_STOPS = ['budget', 'daily_cap'];

// spendStopped says a run's state is about what it cost: it is not done, and the reason is its spend.
export function spendStopped(run: Pick<EvalRun, 'status' | 'stop_reason'>): boolean {
  return run.status !== 'done' && !!run.stop_reason && SPEND_STOPS.includes(run.stop_reason);
}

const named = (what: string) => (v: string) => (NAME.test(v) ? undefined : `"${v}" is not ${what}.`);

export const RUN_FACETS: Facet[] = [
  { key: 'suite', label: 'suite', check: named('a suite name') },
  { key: 'operation', label: 'operation', check: named('an operation name') },
  // The kinds by the words the Kind column shows. A pairwise run is kind run: the server filters no other way.
  { key: 'kind', label: 'kind', values: RUN_KINDS, words: { ...KIND_WORDS, run: 'Eval or Pairwise' } },
  { key: 'status', label: 'status', values: RUN_STATUSES },
];

// RUN_RANGES are the ranges the toolbar's chip offers, by the run's start. The first is the list as it always was:
// every run. hours is how far back a range reaches.
export const RUN_RANGES: { value: string; label: string; hours?: number }[] = [
  { value: 'all', label: 'All time' },
  { value: '24h', label: 'Last 24 hours', hours: 24 },
  { value: '7d', label: 'Last 7 days', hours: 7 * 24 },
  { value: '30d', label: 'Last 30 days', hours: 30 * 24 },
];

// sinceOf is the start of a range ending now, in milliseconds; undefined for every run, and for a range it does
// not know.
export function sinceOf(range: string, now: Date): number | undefined {
  const hours = RUN_RANGES.find((r) => r.value === range)?.hours;
  return hours === undefined ? undefined : now.getTime() - hours * 3_600_000;
}

// NEWEST is the order the server lists the runs in, and the one the address leaves out.
const NEWEST: Sort = { key: 'started', dir: 'desc' };
const SORT_KEYS = ['started', 'cost'];

// sortOf is the sort ?order= asks for, "cost.desc" or "started.asc"; newest first for none or one it cannot read.
export function sortOf(order: string | null | undefined): Sort {
  const [key, dir] = (order ?? '').split('.');
  return SORT_KEYS.includes(key) && (dir === 'asc' || dir === 'desc') ? { key, dir } : NEWEST;
}

// orderOf is a sort as the address writes it; undefined for newest first, the default.
export function orderOf(s: Sort): string | undefined {
  return s.key === NEWEST.key && s.dir === NEWEST.dir ? undefined : `${s.key}.${s.dir}`;
}

// runText is what the list's search looks in: a run's id, its suite and operation, its kind as the list says it,
// what an imported run came from, its status and result in words and why it stopped.
export function runText(run: RunListItem): (string | undefined)[] {
  return [run.id, run.suite, run.operation, kindWords(run), importOf(run)?.source, statusOf(run.status).word, run.stop_reason ?? undefined, run.verdict?.result];
}
