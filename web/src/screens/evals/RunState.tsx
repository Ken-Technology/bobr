// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's address and its status, which the runs list and a run's page both show.
import { count } from '../../lib/format';
import { href } from '../../shell/route';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import type { EvalRun } from './evals';
import './runs.css';

// runHref is a run's page; with caseId, its case panel open.
export function runHref(id: string, caseId?: string): string {
  return href('evals', 'runs', id) + (caseId ? `?case=${encodeURIComponent(caseId)}` : '');
}

// RunState is a run's status as the kit's status mark: ui/status.ts reads its word and its tone. In a list it is
// the mark alone, named by the word and, when the run stopped for a reason, the reason: "Failed: spend cap
// reached". With words, for a run's header, the word follows the mark, with how far a run that has not ended is
// ("Running · 9 of 34"), and the stop reason follows in muted text, cut when the header has no room for it.
export function RunState({ run, progress, words }: {
  run: Pick<EvalRun, 'status' | 'stop_reason'>; progress?: { done: number; total: number }; words?: boolean;
}) {
  const word = statusOf(run.status).word;
  if (!words) return <StatusMark value={run.status} label={run.stop_reason ? `${word}: ${run.stop_reason}` : undefined} />;
  return (
    <span className="rl-hs">
      <StatusMark value={run.status} word label={progress ? `${word} · ${count(progress.done)} of ${count(progress.total)}` : undefined} />
      {run.stop_reason && <span className="rl-hw" title={run.stop_reason}>{run.stop_reason}</span>}
    </span>
  );
}

export const GATE_TONE = { pass: 'ok', regression: 'fail', undecided: 'warn' } as const;
