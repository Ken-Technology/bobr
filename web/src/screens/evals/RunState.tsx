// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's address, its status and what it cost, which the runs list and a run's page both show.
import { count, money, oneCost } from '../../lib/format';
import { href } from '../../shell/route';
import { Chip, CostChip } from '../../ui/Chip';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import type { EvalRun } from './evals';
import { spendStopped } from './runs';
import './runs.css';

// runHref is a run's page; with caseId, its case panel open.
export function runHref(id: string, caseId?: string): string {
  return href('evals', 'runs', id) + (caseId ? `?case=${encodeURIComponent(caseId)}` : '');
}

// RunState is a run's status as the kit's status mark: ui/status.ts reads its word and its tone. In a list it is
// the mark alone, named by the word and, when the run stopped for a reason, the reason: "Failed: spend cap
// reached"; the row says the same in words (RunWhy). With words, for a run's header, the word follows the mark,
// with how far a run that has not ended is ("Running · 9 of 34"). Why a run stopped is not in the header's bar,
// which has no room for a sentence: the page says it whole in the line under the bar (RunWhy, whole).
export function RunState({ run, progress, words }: {
  run: Pick<EvalRun, 'status' | 'stop_reason'>; progress?: { done: number; total: number }; words?: boolean;
}) {
  const word = statusOf(run.status).word;
  if (!words) return <StatusMark value={run.status} label={run.stop_reason ? `${word}: ${run.stop_reason}` : undefined} />;
  return <StatusMark value={run.status} word label={progress ? `${word} · ${count(progress.done)} of ${count(progress.total)}` : undefined} />;
}

// RunWhy is a run's status in words a person reads without hovering: the kit's word, and after it why the run
// stopped, "Failed: spend cap reached". It is plain text in the secondary tone: the status mark beside it holds
// the state's color (red for a failed run, amber for a stopped one, the ring that spins for a running one), so the
// row says the state once. A done run has nothing to add to its mark and draws nothing. whole lets a long reason
// wrap, for a place with the room (a phone row's second line, the line under a run's header); in a table's cell
// (the runs list's Result) it is one line, cut with an ellipsis, with the rest in its tooltip and on the run's page.
export function RunWhy({ run, whole }: { run: Pick<EvalRun, 'status' | 'stop_reason'>; whole?: boolean }) {
  if (run.status === 'done' && !run.stop_reason) return null;
  const word = statusOf(run.status).word;
  const said = run.stop_reason ? `${word}: ${run.stop_reason}` : word;
  return <span className={whole ? 'rl-why whole' : 'rl-why'} title={whole ? undefined : said}>{said}</span>;
}

// RunCost is what a run cost as the kit's measure chip. It is neutral, and takes a tone only when the run's own state
// is about its spend: a run that failed on its spend cap is red, one that stopped or waits on it amber. size sm is
// the chip of a line of facts. digits is for a column of costs, which share one precision (costDecimals in
// lib/format.ts over the column's amounts), as CostChip's is: a tinted chip has it as a neutral one does.
export function RunCost({ run, usd = run.spent_usd, size, digits }: {
  run: Pick<EvalRun, 'status' | 'stop_reason' | 'spent_usd'>; usd?: number; size?: 'md' | 'sm'; digits?: number;
}) {
  if (!spendStopped(run)) return <CostChip usd={usd} size={size} digits={digits} />;
  return (
    <Chip tone={run.status === 'failed' ? 'fail' : 'warn'} size={size} title="The run stopped on its spend cap" className={digits === undefined ? undefined : 'nums'}>
      {digits === undefined ? oneCost(usd) : money(usd, digits)}
    </Chip>
  );
}

export const GATE_TONE = { pass: 'ok', regression: 'fail', undecided: 'warn' } as const;
