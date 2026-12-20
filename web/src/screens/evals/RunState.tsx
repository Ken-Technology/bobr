// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's address and its status, which the runs list and a run's page both show.
import { href } from '../../shell/route';
import { count } from '../../lib/format';
import { Pill, Status } from '../../ui/kit';
import { type EvalRun, runStatus } from './evals';

// runHref is a run's page; with caseId, its case panel open.
export function runHref(id: string, caseId?: string): string {
  return href('evals', 'runs', id) + (caseId ? `?case=${encodeURIComponent(caseId)}` : '');
}

// RunState is a run's status: a pill, or a fail status for a failed run. progress, for a run that has not ended,
// adds how many of its cases have a result: "running · 9 of 34". Its text ends in an ellipsis when the status has
// less room than it needs.
export function RunState({ run, progress }: { run: Pick<EvalRun, 'status' | 'stop_reason'>; progress?: { done: number; total: number } }) {
  const s = runStatus(run);
  const text = <span className="ev-ell">{progress ? `${s.text} · ${count(progress.done)} of ${count(progress.total)}` : s.text}</span>;
  return s.tone === 'fail' ? <Status tone="fail">{text}</Status> : <Pill tone={s.tone}>{text}</Pill>;
}

export const GATE_TONE = { pass: 'ok', regression: 'fail', undecided: 'warn' } as const;
