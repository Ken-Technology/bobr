// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A suite's bar in sentences, one list for each section of the suite form after its checks: where a case
// passes and what stops a run (Passing), when the gate passes, fails or answers undecided (Gate), where bobr
// uses the suite by itself (What it guards) and what live scoring does (Scoring live traffic). Each sentence
// says what the server does: the cascade and the pass mark (internal/eval/cascade.go), the run cap
// (internal/eval/eval.go), the gate and its defaults (internal/eval/evalgate), the catalog move, promotion,
// the quality floor, live scoring and the label feed (internal/eval/move.go, promote.go, floor.go, online.go,
// label_feed.go) and the A/B gate (internal/ab/gate). Names are in backticks, which ChangeLine draws in mono.
import { andList, code } from '../../lib/describeChange';
import { count, decimal, duration, money } from '../../lib/format';
import { priceUsd } from '../../lib/objects';
import type { SuiteSpec } from './evals';
import { everyLabel, SUBJECTS, subjectOf, toPercent } from './suite';

// The server's values for an empty or 0 field: the pass mark, and the gate's fewest cases and error shares.
const ITEM_PASS = 0.5;
const MIN_N = 20;
const MAX_ERRORS = 0.1;

const isNum = (v: unknown): v is number => typeof v === 'number';
const pct = (share: number) => `${decimal(toPercent(share))}%`;
const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);
const operationOf = (spec: SuiteSpec) => (spec.operation ? code(spec.operation) : 'the operation');
// hasJudge says the suite has a check of type judge: only those count in the gate's judge rule and get labels.
const hasJudge = (spec: SuiteSpec) => (spec.scorers ?? []).some((s) => s.type === 'judge');
// hasCode says the suite has a code check, any type but judge and pairwise: while the judges do not count, the
// gate reads the code checks, and a suite with none has no score that counts (evalgate.HasCodeScorer).
const hasCode = (spec: SuiteSpec) => (spec.scorers ?? []).some((s) => s.type !== 'judge' && s.type !== 'pairwise');

// passingWords is the Passing section's bar. projectCap is the project's run cap, undefined until it is read.
export function passingWords(spec: SuiteSpec, projectCap?: number): string[] {
  const mark = isNum(spec.item_pass) && spec.item_pass > 0 ? spec.item_pass : ITEM_PASS;
  let cap = "the project's cap";
  if (isNum(spec.cap_usd) && spec.cap_usd > 0) cap = money(spec.cap_usd);
  else if (projectCap !== undefined) cap = `the project's cap, ${money(projectCap)}`;
  return [
    `A case passes when its score is at least ${decimal(mark)}.`,
    'Each check passes at the same mark: a required check that fails ends the case at 0, and one that is enough by itself ends it at 1 when it passes.',
    `A run stops once it has spent ${cap}, unless it is started with a cap of its own.`,
  ];
}

// gateWords is the Gate section's bar: when a candidate passes and fails against its baseline, and when the
// gate answers undecided; a gate with no drop says a tie passes only when every case ties.
export function gateWords(spec: SuiteSpec): string[] {
  const g = spec.gate ?? {};
  const drop = isNum(g.max_drop) && g.max_drop > 0 ? g.max_drop : 0;
  const out = [drop > 0
    ? `A candidate passes when bobr is sure its score is at most ${decimal(drop)} below the baseline's, and fails when bobr is sure it is more than ${decimal(drop)} below.`
    : "A candidate passes when bobr is sure its score is not below the baseline's, and fails when bobr is sure it is below. "
      + 'With no drop allowed, a candidate that scores the same as its baseline passes only when it scores the same on every case: set Largest drop allowed to a small number, such as 0.02, to let it pass.'];
  if (isNum(g.min)) {
    out.push(`It also needs its own score: it fails when bobr is sure that is below ${decimal(g.min)}, and passes only when bobr is sure it is at least ${decimal(g.min)}.`);
  }
  const limits: string[] = [];
  if (isNum(g.max_cost_usd) && g.max_cost_usd > 0) limits.push(`one answer of the candidate costs more than ${priceUsd(g.max_cost_usd)} to make (judges not counted)`);
  if (isNum(g.max_latency_ms) && g.max_latency_ms > 0) limits.push(`the candidate's slowest 5% of answers take longer than ${duration(g.max_latency_ms)}`);
  if (limits.length) out.push(`It fails when ${limits.join(', or when ')}.`);
  const minN = isNum(g.min_n) && g.min_n > 0 ? g.min_n : MIN_N;
  const errors = pct(isNum(g.max_errors) ? g.max_errors : MAX_ERRORS);
  const graders = pct(isNum(g.max_grader_errors) ? g.max_grader_errors : MAX_ERRORS);
  out.push(`When bobr is not sure either way, the answer is undecided, and so it is when fewer than ${count(minN)} cases are scored on both sides or more than ${errors} of either side's calls fail.`);
  out.push(hasJudge(spec)
    ? `While each judge check's judge counts in the gate, more than ${graders} of either side's cases that a check could not score also makes it undecided. ${hasCode(spec)
      ? 'Until then the gate decides on the code checks alone.'
      : 'Until then the gate answers undecided: this suite has no code check to decide on.'}`
    : `More than ${graders} of either side's cases that a check could not score also makes it undecided.`);
  return out;
}

// guardWords is What it guards' bar: each place bobr uses the suite by itself, or none.
export function guardWords(spec: SuiteSpec): string[] {
  const op = operationOf(spec);
  const out: string[] = [];
  if (spec.default) {
    out.push(`After the catalog moves ${op} to a newer model of its family, bobr runs this suite on the old and the new model and reports what it found. It never blocks the move.`);
    out.push(`Before a variant of ${op} gets more traffic, this suite's gate must pass when the operation's eval gate is required; when it is advisory, the answer only shows.`);
  }
  const prompts = spec.promotes ?? [];
  if (prompts.length) {
    out.push(`A protected label of ${andList(prompts.map(code))}, such as production, moves to a new version only when this suite's newest run on that version passed its gate. The eval gate of the operations that use ${prompts.length === 1 ? 'it' : 'them'} says whether a failure blocks the move or only shows.`);
  }
  if (isNum(spec.floor) && spec.floor > 0) {
    out.push(`A budget moves calls of ${op} to a cheaper model only when that model's newest run of this suite, on the gate's cases, is sure to score at least ${decimal(spec.floor)}.`);
  }
  if (out.length) return out;
  // Live scoring starts runs of its own, so with it on the suite is not only in the runs a person starts.
  return [spec.online ? 'Besides scoring live traffic, bobr uses this suite only in the runs you start.' : 'bobr uses this suite only in the runs you start.'];
}

// liveWords is Scoring live traffic's bar: off, or how much it scores, how often, and where its labels go.
export function liveWords(spec: SuiteSpec): string[] {
  const o = spec.online;
  if (!o) return ['Off: only the runs you start score this suite.'];
  const what = SUBJECTS.find((s) => s.value === subjectOf(spec))?.words ?? 'calls';
  const every = o.every ? ` ${lower(everyLabel(o.every))}` : '';
  const out = [`Scores ${isNum(o.share) ? pct(o.share) : 'a share'} of live ${what}${every}.`];
  if (isNum(o.label_per_day) && o.label_per_day > 0) {
    out.push(hasJudge(spec)
      ? `Sends up to ${count(o.label_per_day)} of them a day to people to label, for the rubric of each judge check.`
      : 'Sends none to people to label: labels go to the rubric of a judge check, and this suite has no judge check.');
  }
  return out;
}
