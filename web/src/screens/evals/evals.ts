// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screen's types and pure helpers. Every number comes from the API: the browser picks,
// orders and formats them, and computes no score, interval or gate.
import type { components, operations } from '../../api/schema';
import type { Principal } from '../../api/types';
import { count, NONE } from '../../lib/format';

type S = components['schemas'];
export type EvalRun = S['EvalRun'];
export type EvalResult = S['EvalResult'];
export type RunSummary = S['RunSummary'];
export type CandidateSummary = S['CandidateSummary'];
export type PairedDiff = S['PairedDiff'];
export type PairwiseSummary = S['PairwiseSummary'];
export type Flip = S['Flip'];
export type Score = S['Score'];
export type SuiteSpec = S['SuiteSpec'];
export type JudgeStatus = S['JudgeStatus'];
export type RegistryObject = S['Object'];
export type RunList = operations['listRuns']['responses'][200]['content']['application/json'];
export type ResultList = operations['listResults']['responses'][200]['content']['application/json'];
export type CaseExplain = operations['explainResult']['responses'][200]['content']['application/json'];
export type RunDiff = operations['diffRun']['responses'][200]['content']['application/json'];
export type GateDecision = S['GateDecision'];
export type CalibrationAnswer = operations['getCalibration']['responses'][200]['content']['application/json'];
// A run as GET /admin/v1/eval/runs/{id} answers it: every field of the run, what it tested and a
// result for each candidate (each left out by a server from before it).
export type EvalRunDetail = S['EvalRunDetail'];
export type RunVerdict = S['RunVerdict'];
export type VerdictReason = S['VerdictReason'];
export type RunTested = S['RunTested'];
export type RunCheck = S['RunCheck'];
export type RunSide = S['RunSide'];
export type CandidateRan = S['CandidateRan'];
// A run's cases as GET /admin/v1/eval/runs/{id}/cases answers them: a page of rows, each with every
// candidate's answer on one line, and the counts of every case the filter could show.
export type RunCasePage = S['RunCasePage'];
export type RunCaseRow = S['RunCaseRow'];
export type RunCaseCounts = S['RunCaseCounts'];
export type CaseAnswer = S['CaseAnswer'];
export type JudgeReason = S['JudgeReason'];

// MINUS is the minus sign lib/format writes a number under zero with (its delta); it keeps the sign to itself, so
// the score formats below, which it has no format for yet, name the same sign here. Never the hyphen a keyboard
// types: that one reads as a dash, and an empty cell's dash as a minus.
export const MINUS = '\u2212';

// signed is a number to 3 decimals without its sign, and whether it is under zero once rounded.
function signed(n: number): { body: string; under: boolean } {
  const body = Math.abs(n).toFixed(3);
  return { body, under: n < 0 && Number(body) !== 0 };
}

// fmtScore is a score to 3 decimals, under zero with a real minus sign; the table's dash when there is none.
export function fmtScore(n: number | null | undefined): string {
  if (n === null || n === undefined) return NONE;
  const { body, under } = signed(n);
  return (under ? MINUS : '') + body;
}

// fmtInterval is "[0.804, 0.983]"; the table's dash when either end is missing.
export function fmtInterval(low: number | null | undefined, high: number | null | undefined): string {
  if (low === null || low === undefined || high === null || high === undefined) return NONE;
  return `[${fmtScore(low)}, ${fmtScore(high)}]`;
}

// fmtBetween is an interval as a person reads a range, "between 0.804 and 0.983": what the pages draw. The bracket
// form above is a report's own notation, kept for a tooltip. The table's dash when either end is missing.
export function fmtBetween(low: number | null | undefined, high: number | null | undefined): string {
  if (low === null || low === undefined || high === null || high === undefined) return NONE;
  return `between ${fmtScore(low)} and ${fmtScore(high)}`;
}

// fmtDiff is a diff signed to 3 decimals, "+0.030" and "\u22120.012", as lib/format's delta signs a change: one
// that rounds to nothing has no sign, "0.000". The table's dash when there is none.
export function fmtDiff(n: number | null | undefined): string {
  if (n === null || n === undefined) return NONE;
  const { body, under } = signed(n);
  return (under ? MINUS : Number(body) === 0 ? '' : '+') + body;
}

// plural is a count and its noun: "1 repeat", "34 cases", "2 losses" with many.
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${count(n)} ${n === 1 ? one : many}`;
}

// seesHoldout says whether principal may see held-out detail: a person signed in, or an admin
// key, as the server's core.SeesHoldout.
export function seesHoldout(principal: Principal | undefined): boolean {
  return !!principal && (principal.kind === 'user' || principal.role === 'admin');
}

// operationOf is the operation a run's actions act on: its name now when it was renamed since the run
// (tested.operation_now), else the name the run ran under.
export function operationOf(run: Pick<EvalRunDetail, 'specs' | 'tested'>): string | undefined {
  return run.tested?.operation_now || run.specs?.suite?.operation || undefined;
}

// codeDiffOf is the code-score diff of a summary or a diff answer for the same candidate and baseline as diff.
export function codeDiffOf(summary: RunSummary | RunDiff | null | undefined, diff: PairedDiff): PairedDiff | undefined {
  return summary?.code_diffs?.find((d) => d.candidate === diff.candidate && d.baseline === diff.baseline);
}

export type RunTone = 'green' | 'neutral' | 'amber' | 'fail';

// runStatus is how a run's status shows: done green, running grey, paused and stopped amber,
// failed a fail status; the stop reason follows the status when set.
export function runStatus(run: Pick<EvalRun, 'status' | 'stop_reason'>): { tone: RunTone; text: string } {
  const text = run.stop_reason ? `${run.status}: ${run.stop_reason}` : run.status;
  switch (run.status) {
    case 'done':
      return { tone: 'green', text };
    case 'running':
      return { tone: 'neutral', text };
    case 'failed':
      return { tone: 'fail', text };
    default:
      return { tone: 'amber', text };
  }
}

// diffTone reads a diff's interval: worse when it is all below 0, better when all above, else no
// clear difference.
export function diffTone(diff: Pick<PairedDiff, 'low' | 'high'>): { tone: 'ok' | 'fail' | 'none'; text: string } {
  if (diff.high !== null && diff.high < 0) return { tone: 'fail', text: 'worse' };
  if (diff.low !== null && diff.low > 0) return { tone: 'ok', text: 'better' };
  return { tone: 'none', text: 'no clear difference' };
}

// judgesOf is every judge a suite's judge and pairwise scorers name, once each, in scorer order.
export function judgesOf(spec: Partial<SuiteSpec> | undefined): string[] {
  const out: string[] = [];
  for (const s of spec?.scorers ?? []) {
    if ((s.type === 'judge' || s.type === 'pairwise') && s.judge && !out.includes(s.judge)) out.push(s.judge);
  }
  return out;
}

// recorded says whether a cost or a latency was recorded: an imported run's results carry only what
// the tool they came from wrote, so a 0 there means none was.
export function recorded(n: number | null | undefined, imported: boolean): n is number {
  return n !== null && n !== undefined && !(imported && n === 0);
}

// codeChecksWords says which of a trend's scores read the code checks alone: "" when none does, ", on the code
// checks" when all do, else ", 2 of them on the code checks".
export function codeChecksWords(points: Pick<TrendPoint, 'codeChecks'>[]): string {
  const code = points.filter((p) => p.codeChecks).length;
  if (code === 0) return '';
  return code === points.length ? ', on the code checks' : `, ${count(code)} of them on the code checks`;
}

// trendText is a trend's latest score, then the range of its scores over its runs, then which of them read the code
// checks alone: "0.970, 0.909-0.970 over 3 runs", "1.000, 1.000-1.000 over 3 runs, on the code checks", "1.000,
// 0.900-1.000 over 3 runs, 2 of them on the code checks"; just the score with one run, and ", on the code checks"
// when it does.
export function trendText(points: Pick<TrendPoint, 'score' | 'codeChecks'>[]): string {
  const latest = fmtScore(points[points.length - 1]?.score);
  const which = codeChecksWords(points);
  if (points.length < 2) return latest + which;
  const scores = points.map((p) => p.score);
  return `${latest}, ${fmtScore(Math.min(...scores))}-${fmtScore(Math.max(...scores))} over ${points.length} runs${which}`;
}

// judgesBelowGate is each judge the gate leaves out, by name, with its status, read from the gate's
// reasons as the server writes them: "judge helpful v2 is advisory (...): its scores are shown, not counted".
export function judgesBelowGate(gate: GateDecision | undefined): Map<string, string> {
  const out = new Map<string, string>();
  for (const r of gate?.reasons ?? []) {
    const m = /^judge (\S+) v\d+ is (advisory|uncalibrated)\b.*: its scores are shown, not counted$/.exec(r);
    if (m) out.set(m[1], m[2]);
  }
  return out;
}

// Decided is who settled a result's score, in parts a page draws: the words before the name ("scored by" for a
// judge check, "decided by" for any other), the check's name, the judge behind a judge check (the record the
// name links to), and what the gate says of that judge when it leaves it out ("advisory, not in the gate").
export interface Decided { verb: string; name: string; judge?: string; note?: string }

// decidedBy reads who settled a result's score. A judge scorer scored it; when the gate leaves that judge out,
// the note says so, as the gate's own reason does.
export function decidedBy(run: Pick<EvalRun, 'specs'>, name: string, gate?: GateDecision): Decided {
  const sc = run.specs?.suite?.scorers.find((s) => s.name === name);
  if (sc?.type !== 'judge' || !sc.judge) return { verb: 'decided by', name };
  const below = judgesBelowGate(gate).get(sc.judge);
  return { verb: 'scored by', name, judge: sc.judge, note: below ? `${below}, not in the gate` : undefined };
}

// decidedText is the same line as plain text: "scored by helpful (advisory, not in the gate)".
export function decidedText(run: Pick<EvalRun, 'specs'>, name: string, gate?: GateDecision): string {
  const d = decidedBy(run, name, gate);
  return `${d.verb} ${d.name}${d.note ? ` (${d.note})` : ''}`;
}

// lastDone is the newest done run with a summary; runs are newest first.
export function lastDone(runs: EvalRun[]): EvalRun | undefined {
  return runs.find((r) => r.status === 'done' && !!r.summary?.candidates.length);
}

// headline is the candidate a run's score stands for: the first one that is not the baseline (the
// server lists the baseline first), else the first one.
export function headline(run: Pick<EvalRun, 'baseline' | 'summary'>): CandidateSummary | undefined {
  const cs = run.summary?.candidates ?? [];
  return cs.find((c) => c.candidate !== run.baseline) ?? cs[0];
}

// gateCandidate is the newest done run with a baseline, the one the last gate answers for. An
// imported run never decides a gate, so it is never one.
export function gateCandidate(runs: EvalRun[]): EvalRun | undefined {
  return runs.find((r) => r.status === 'done' && !!r.baseline && r.kind !== 'import');
}

// TrendPoint is one run's score on the trend; codeChecks says it is the code checks' score, read while no judge counted.
export interface TrendPoint { id: string; at: string; score: number; low: number | null; high: number | null; codeChecks: boolean }

const TREND = 20;

// trendPoints is up to the newest 20 done runs of kind run or rescore that have a score, oldest first. Each reads the
// score its result reads: the listed verdict's, which is the code checks' while no judge counts, else (a run an older
// server lists with no verdict, or a verdict with no score) its headline candidate's score and interval.
export function trendPoints(runs: (EvalRun & { verdict?: Pick<RunVerdict, 'score' | 'low' | 'high' | 'measure'> })[]): TrendPoint[] {
  const out: TrendPoint[] = [];
  for (const r of runs) {
    if (out.length === TREND) break;
    if (r.status !== 'done' || (r.kind !== 'run' && r.kind !== 'rescore')) continue;
    const v = r.verdict;
    if (v && v.score !== null) {
      out.push({ id: r.id, at: r.created_at, score: v.score, low: v.low, high: v.high, codeChecks: v.measure === 'code_score' });
      continue;
    }
    const c = headline(r);
    if (!c || c.score === null) continue;
    out.push({ id: r.id, at: r.created_at, score: c.score, low: c.low, high: c.high, codeChecks: false });
  }
  return out.reverse();
}

// ImportContext is what an imported run keeps: where its results came from.
export interface ImportContext { format: string; source: string; cases?: number }

// importOf reads an imported run's context; undefined for any other run.
export function importOf(run: Pick<EvalRun, 'kind' | 'context'>): ImportContext | undefined {
  if (run.kind !== 'import') return undefined;
  const c = (typeof run.context === 'object' && run.context !== null ? run.context : {}) as Record<string, unknown>;
  const str = (v: unknown) => (typeof v === 'string' ? v : '');
  return { format: str(c.format), source: str(c.source), cases: typeof c.cases === 'number' ? c.cases : undefined };
}

// candidatesOf is a run's candidates in summary order, then any the summary does not name.
export function candidatesOf(run: Pick<EvalRun, 'candidates' | 'summary'>): string[] {
  const out = (run.summary?.candidates ?? []).map((c) => c.candidate);
  for (const c of run.candidates) if (!out.includes(c.raw)) out.push(c.raw);
  return out;
}
