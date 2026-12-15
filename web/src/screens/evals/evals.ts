// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screen's types and pure helpers. Every number comes from the API: the browser picks,
// orders and formats them, and computes no score, interval or gate, except the mean of one case's
// scored repeats in the cases table.
import type { components, operations } from '../../api/schema';
import type { Principal } from '../../api/types';
import { count } from '../../lib/format';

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

// fmtScore is a score to 3 decimals, "-" when there is none.
export function fmtScore(n: number | null | undefined): string {
  return n === null || n === undefined ? '-' : n.toFixed(3);
}

// fmtInterval is "[0.804, 0.983]", "-" when either end is missing.
export function fmtInterval(low: number | null | undefined, high: number | null | undefined): string {
  if (low === null || low === undefined || high === null || high === undefined) return '-';
  return `[${fmtScore(low)}, ${fmtScore(high)}]`;
}

// fmtDiff is a diff signed to 3 decimals: "+0.030", "-0.012", "+0.000"; "-" when there is none.
export function fmtDiff(n: number | null | undefined): string {
  if (n === null || n === undefined) return '-';
  const body = Math.abs(n).toFixed(3);
  return (n < 0 && Number(body) !== 0 ? '-' : '+') + body;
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

// codeDiffOf is the code-score diff of a summary or a diff answer for the same candidate and baseline as diff.
export function codeDiffOf(summary: RunSummary | RunDiff | null | undefined, diff: PairedDiff): PairedDiff | undefined {
  return summary?.code_diffs?.find((d) => d.candidate === diff.candidate && d.baseline === diff.baseline);
}

export type RunTone = 'green' | 'violet' | 'amber' | 'fail';

// runStatus is how a run's status shows: done green, running violet, paused and stopped amber,
// failed a fail status; the stop reason follows the status when set.
export function runStatus(run: Pick<EvalRun, 'status' | 'stop_reason'>): { tone: RunTone; text: string } {
  const text = run.stop_reason ? `${run.status}: ${run.stop_reason}` : run.status;
  switch (run.status) {
    case 'done':
      return { tone: 'green', text };
    case 'running':
      return { tone: 'violet', text };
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

// trendText is a trend's latest score, then the range of its scores over its runs: "0.970, 0.909-0.970
// over 3 runs"; just the score with one run.
export function trendText(points: Pick<TrendPoint, 'score'>[]): string {
  const latest = fmtScore(points[points.length - 1]?.score);
  if (points.length < 2) return latest;
  const scores = points.map((p) => p.score);
  return `${latest}, ${fmtScore(Math.min(...scores))}-${fmtScore(Math.max(...scores))} over ${points.length} runs`;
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

// decidedText is the line that names the scorer that settled a result's score. A judge scorer
// scored it; when the gate leaves that judge out, the line says so, as the gate's own reason does.
export function decidedText(run: Pick<EvalRun, 'specs'>, decidedBy: string, gate?: GateDecision): string {
  const sc = run.specs?.suite?.scorers.find((s) => s.name === decidedBy);
  if (sc?.type !== 'judge' || !sc.judge) return `decided by ${decidedBy}`;
  const below = judgesBelowGate(gate).get(sc.judge);
  return `scored by ${decidedBy}${below ? ` (${below}, not in the gate)` : ''}`;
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

export interface TrendPoint { id: string; at: string; score: number; low: number | null; high: number | null }

const TREND = 20;

// trendPoints is up to the newest 20 done runs of kind run or rescore that have a score, oldest
// first, each with its headline candidate's score and interval.
export function trendPoints(runs: EvalRun[]): TrendPoint[] {
  const out: TrendPoint[] = [];
  for (const r of runs) {
    if (out.length === TREND) break;
    if (r.status !== 'done' || (r.kind !== 'run' && r.kind !== 'rescore')) continue;
    const c = headline(r);
    if (!c || c.score === null) continue;
    out.push({ id: r.id, at: r.created_at, score: c.score, low: c.low, high: c.high });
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

// A Cell is one candidate's item score on one case: the mean of its scored repeats, or why it has none.
export type Cell = { kind: 'score'; value: number } | { kind: 'grader_error' } | { kind: 'error' } | { kind: 'unscored' };

export interface CaseRow {
  id: string;
  holdout: boolean;
  flip?: Flip; // the first diff's flip of this case
  graderError: boolean; // a result of the case is a grader error
  error: boolean; // a result of the case failed
  cells: Record<string, Cell>; // by candidate
}

function cellOf(rs: EvalResult[]): Cell {
  const scored = rs.filter((r) => r.state === 'scored' && r.score !== null);
  if (scored.length) return { kind: 'score', value: scored.reduce((sum, r) => sum + (r.score ?? 0), 0) / scored.length };
  if (rs.some((r) => r.state === 'grader_error')) return { kind: 'grader_error' };
  if (rs.some((r) => r.status === 'error')) return { kind: 'error' };
  return { kind: 'unscored' };
}

// caseRows groups a run's results by case: the flipped cases first, in the diffs' flip order, then
// the cases with a grader error or an error, then the rest, each group by case id.
export function caseRows(results: EvalResult[], diffs: PairedDiff[] = []): CaseRow[] {
  const byCase = new Map<string, EvalResult[]>();
  for (const r of results) {
    const list = byCase.get(r.case_id);
    if (list) list.push(r);
    else byCase.set(r.case_id, [r]);
  }
  const flipOrder = new Map<string, Flip>();
  for (const d of diffs) {
    for (const f of d.flips ?? []) if (!flipOrder.has(f.case_id)) flipOrder.set(f.case_id, f);
  }
  const flipRank = [...flipOrder.keys()];

  const rows: CaseRow[] = [...byCase].map(([id, rs]) => {
    const byCand = new Map<string, EvalResult[]>();
    for (const r of rs) byCand.set(r.candidate, [...(byCand.get(r.candidate) ?? []), r]);
    const cells: Record<string, Cell> = {};
    for (const [cand, list] of byCand) cells[cand] = cellOf(list);
    return {
      id,
      holdout: rs.some((r) => r.split === 'holdout'),
      flip: flipOrder.get(id),
      graderError: rs.some((r) => r.state === 'grader_error'),
      error: rs.some((r) => r.status === 'error'),
      cells,
    };
  });

  const group = (r: CaseRow) => (r.flip ? 0 : r.graderError || r.error ? 1 : 2);
  return rows.sort((a, b) => {
    const ga = group(a);
    const gb = group(b);
    if (ga !== gb) return ga - gb;
    if (ga === 0) return flipRank.indexOf(a.id) - flipRank.indexOf(b.id);
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  });
}

// cellText is a cell as the cases table shows it.
export function cellText(c: Cell | undefined): string {
  if (!c) return '-';
  switch (c.kind) {
    case 'score':
      return c.value.toFixed(2);
    case 'grader_error':
      return 'grader error';
    default:
      return c.kind;
  }
}

// candidatesOf is a run's candidates in summary order, then any the summary does not name.
export function candidatesOf(run: Pick<EvalRun, 'candidates' | 'summary'>): string[] {
  const out = (run.summary?.candidates ?? []).map((c) => c.candidate);
  for (const c of run.candidates) if (!out.includes(c.raw)) out.push(c.raw);
  return out;
}
