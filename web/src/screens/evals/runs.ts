// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The runs list's words and filter: a run's kind as the list says it, and the facets the filter takes. Each
// facet's key is both the hash query key and the API's query name: #/evals?operation=support.reply asks
// GET /admin/v1/eval/runs?operation=support.reply.
import type { components } from '../../api/schema';
import { NAME } from '../../lib/objects';
import type { Facet } from '../../ui/filter';
import { type EvalRun, importOf } from './evals';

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

const named = (what: string) => (v: string) => (NAME.test(v) ? undefined : `"${v}" is not ${what}.`);

export const RUN_FACETS: Facet[] = [
  { key: 'suite', label: 'suite', check: named('a suite name') },
  { key: 'operation', label: 'operation', check: named('an operation name') },
  // The kinds by the words the Kind column shows. A pairwise run is kind run: the server filters no other way.
  { key: 'kind', label: 'kind', values: RUN_KINDS, words: { ...KIND_WORDS, run: 'Eval or Pairwise' } },
  { key: 'status', label: 'status', values: RUN_STATUSES },
];
