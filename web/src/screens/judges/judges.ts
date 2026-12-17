// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges screen's types and pure helpers. Every number comes from the API as it is: these
// helpers only pick the lowest of numbers the API gave, compare counts and bounds with the
// rubric's bar to explain a status the API already gave, and word whether a judge's scores count.
import { count } from '../../lib/format';
import type { components, operations } from '../../api/schema';

type S = components['schemas'];

export type CalibrationAnswer = operations['getCalibration']['responses'][200]['content']['application/json'];
export type Calibration = S['Calibration'];
export type CriterionMetrics = S['CriterionMetrics'];
export type JudgeSpec = S['JudgeSpec'];
export type RubricSpec = S['RubricSpec'];
export type JudgeStatus = S['JudgeStatus'];
export type JudgeOverview = S['JudgeOverview'];
export type JudgeTrust = S['JudgeTrust'];
export type JudgeWhat = S['JudgeWhat'];
export type Criterion = S['Criterion'];

// A registry object with its spec typed: the generated Object leaves spec open.
export type ObjectOf<T> = Omit<S['Object'], 'spec'> & { spec: T };
export type JudgeObject = ObjectOf<JudgeSpec>;
export type RubricObject = ObjectOf<RubricSpec>;

// Bar is a rubric's calibration bar with its defaults filled in.
export interface Bar { min_labels: number; min_kappa: number; double_label_share: number }

// barOf answers the rubric's bar: min_labels absent or 0 is 30, min_kappa absent is 0.6.
export function barOf(rubric?: RubricSpec | null): Bar {
  const c = rubric?.calibration;
  return {
    min_labels: c?.min_labels && c.min_labels > 0 ? c.min_labels : 30,
    min_kappa: c?.min_kappa ?? 0.6,
    double_label_share: c?.double_label_share ?? 0,
  };
}

// statusTone is the pill tone of a status: gate green, advisory amber, uncalibrated outline.
export function statusTone(status: JudgeStatus): 'green' | 'amber' | 'outline' {
  if (status === 'gate') return 'green';
  if (status === 'advisory') return 'amber';
  return 'outline';
}

// fmtKappa writes a kappa, an alpha or a difference with 2 decimals; null is "-".
export function fmtKappa(n: number | null | undefined): string {
  return n === null || n === undefined ? '-' : n.toFixed(2);
}

// heldOutWords says held-out labels against the bar: "19 of 30 held-out labels" while short, and "34 held-out labels
// (30 needed)" once at or past it, never "34 of 30". With no bar given, "19 held-out labels".
export function heldOutWords(n: number, min?: number): string {
  const labels = `${count(n)} held-out ${n === 1 ? 'label' : 'labels'}`;
  if (min === undefined) return labels;
  return n < min ? `${count(n)} of ${count(min)} held-out labels` : `${labels} (${count(min)} needed)`;
}

// kappaWords says a judge's agreement with people against the bar, each number with 2 decimals: the agreement
// (Cohen's kappa), its lowest likely value (the low end of its interval, which the bar checks), then the bar:
// "Agreement 0.93, lowest likely 0.76, needs 0.60". With no point estimate, "Agreement: lowest likely 0.76, needs
// 0.60"; with no low end, "No agreement measured yet, needs 0.60".
export function kappaWords(estimate: number | null | undefined, lower: number | null | undefined, bar: number): string {
  if (lower === null || lower === undefined) return `No agreement measured yet, needs ${fmtKappa(bar)}`;
  const low = `lowest likely ${fmtKappa(lower)}, needs ${fmtKappa(bar)}`;
  return estimate === null || estimate === undefined ? `Agreement: ${low}` : `Agreement ${fmtKappa(estimate)}, ${low}`;
}

// rangeWords is an agreement's interval in words: "likely between 0.42 and 0.88", or "likely 1.00" when both ends
// read the same.
export function rangeWords(lo: number, hi: number): string {
  const [a, b] = [fmtKappa(lo), fmtKappa(hi)];
  return a === b ? `likely ${a}` : `likely between ${a} and ${b}`;
}

// VERSION_WORDS is a version's status as the trust card above it says it. The judges list keeps the status names,
// which its filter types.
export const VERSION_WORDS: Record<JudgeStatus, string> = { gate: 'trusted', advisory: 'not trusted yet', uncalibrated: 'not calibrated' };

// TrustWords is what a judge's page leads with: a title whose part up to its first colon carries the tone,
// one sentence under it, and the tone (ok green, warn amber, none grey).
export interface TrustWords { title: string; detail: string; tone: 'ok' | 'warn' | 'none' }

// heldOut is "19 held-out answers": the trust card counts held-out labels only.
const heldOut = (n: number) => `${count(n)} held-out ${n === 1 ? 'answer' : 'answers'}`;

// firstUpper starts a server reason as a sentence: "model small-2 changed" is "Model small-2 changed".
const firstUpper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// trustWords says whether a judge's scores count and why, from the overview's trust and what. The first
// check that holds answers, in this order:
//  1. a runner judge: bobr runs none, so a run or calibration that uses it is refused;
//  2. a pairwise judge: the server does not calibrate one yet;
//  3. status gate: its scores count;
//  4. no calibration of this version yet: label answers, or calibrate once to_go is 0;
//  5. status uncalibrated with a calibration: its model or its rubric's choices changed since;
//  6. too few held-out labels (to_go > 0), the status rule's first check;
//  7. a kappa lower bound missing or under the bar, the rule's second check;
//  8. advisory with numbers that meet the bar: demoted after a change, which the reason names.
export function trustWords(t: JudgeTrust, what: JudgeWhat): TrustWords {
  const agrees = `it agrees with people on ${count(t.agreed)} of ${heldOut(t.labels)}`;
  const bar = fmtKappa(t.min_kappa);
  if (what.runner) {
    return {
      title: 'Not run: bobr runs no runner judge',
      detail: 'A run or calibration that uses it is refused. Give it a model or a panel to use it.',
      tone: 'none',
    };
  }
  if (what.kind === 'pairwise') {
    return {
      title: 'Not trusted: a judge that compares two answers is not calibrated yet',
      detail: 'Runs show its verdicts and never count them.',
      tone: 'none',
    };
  }
  if (t.counts) {
    return {
      title: 'Trusted: its scores count',
      detail: `It agrees with people on ${count(t.agreed)} of ${heldOut(t.labels)}. ${kappaWords(t.kappa_estimate, t.kappa, t.min_kappa)}.`,
      tone: 'ok',
    };
  }
  if (!t.calibrated_at) {
    // to_go counts the held-out labels people already gave: at 0, they are enough to calibrate on.
    const detail = t.to_go === 0 && t.labels_now > 0
      ? 'It has the held-out labels it needs. Calibrate it against them.'
      : 'Label answers, then calibrate it against them.';
    return { title: 'Not trusted yet: it has not been calibrated', detail, tone: 'warn' };
  }
  if (t.status === 'uncalibrated') {
    return {
      title: 'Not trusted: it changed since its last calibration',
      detail: t.reason
        ? `${firstUpper(t.reason)}. Calibrate it again.`
        : "Its model or its rubric's choices changed after it was calibrated. Calibrate it again.",
      tone: 'warn',
    };
  }
  if (t.to_go > 0) {
    return {
      title: `Not trusted yet: ${agrees}, but ${count(t.min_labels)} are needed before its scores count`,
      detail: 'Only held-out answers count, about half of what people label. Label more, then calibrate it again.',
      tone: 'warn',
    };
  }
  if (t.kappa === null || t.kappa < t.min_kappa) {
    return {
      title: 'Not trusted: it agrees with people too seldom',
      detail: t.kappa === null
        ? `Its agreement could not be measured on these answers. It needs ${bar}.`
        : `${firstUpper(agrees)}. ${kappaWords(t.kappa_estimate, t.kappa, t.min_kappa)}.`,
      tone: 'warn',
    };
  }
  return {
    title: 'Not trusted: it changed since its last calibration',
    detail: t.reason ? `${firstUpper(t.reason)}. Calibrate it again.` : 'Calibrate it again.',
    tone: 'warn',
  };
}

// allCalibrations is the answer's newest calibration and its history, each once.
function allCalibrations(answer: CalibrationAnswer): Calibration[] {
  const seen = new Set<string>();
  const out: Calibration[] = [];
  for (const c of [...(answer.calibration ? [answer.calibration] : []), ...(answer.history ?? [])]) {
    if (seen.has(c.id)) continue;
    seen.add(c.id);
    out.push(c);
  }
  return out;
}

// madeAt is when a calibration was made. Times compare as instants, not as text: Go drops trailing
// zeros (".5Z" is after "00Z"), and an offset changes the text but not the time.
const madeAt = (c: Calibration) => Date.parse(c.created_at);
const newestFirst = (a: Calibration, b: Calibration) => madeAt(b) - madeAt(a);

// measuredAt is when the calibration c measured the judge. A copy carried forward to a new rubric or model version
// keeps its run and is written later, so it is the oldest time among the calibrations with c's run, as the server's
// runCalibration answers it. A calibration with no run, a demotion's copy, keeps its own time.
function measuredAt(c: Calibration, all: Calibration[]): string {
  if (!c.run_id) return c.created_at;
  return all.filter((o) => o.run_id === c.run_id).reduce((a, o) => (madeAt(o) < madeAt(a) ? o : a), c).created_at;
}

export interface VersionStatus {
  version: number;
  status: JudgeStatus;
  reason?: string;
  calibrated?: string; // when the version's newest calibration measured the judge
}

// versionStatuses is one line per version, newest down to 1. The newest version takes the answer's
// own status and reason; an older one the status of its newest calibration; else uncalibrated.
export function versionStatuses(answer: CalibrationAnswer): VersionStatus[] {
  const all = allCalibrations(answer).sort(newestFirst);
  const out: VersionStatus[] = [];
  for (let v = answer.version; v >= 1; v--) {
    const newest = all.find((c) => c.judge_version === v);
    if (v === answer.version) {
      out.push({ version: v, status: answer.status, reason: answer.reason || undefined, calibrated: newest && measuredAt(newest, all) });
    } else if (newest) {
      out.push({ version: v, status: newest.status, reason: newest.reason || undefined, calibrated: measuredAt(newest, all) });
    } else {
      out.push({ version: v, status: 'uncalibrated' });
    }
  }
  return out;
}

// belowBar names why a criterion is under the bar: too few held-out labels, a lowest likely agreement (the kappa's
// lower bound) under min_kappa or missing, or both. Empty when it meets the bar.
export function belowBar(c: CriterionMetrics, bar: Bar): string[] {
  const out: string[] = [];
  if (c.held_out < bar.min_labels) out.push('too few labels');
  if (c.kappa_lower === null || c.kappa_lower === undefined || c.kappa_lower < bar.min_kappa) {
    out.push(`lowest likely agreement under ${fmtKappa(bar.min_kappa)}`);
  }
  return out;
}

// lowestBound is the lowest kappa lower bound over the calibration's criteria, null when none has one.
export function lowestBound(c: Calibration): number | null {
  const bounds = c.metrics.criteria.map((m) => m.kappa_lower).filter((n): n is number => typeof n === 'number');
  return bounds.length ? Math.min(...bounds) : null;
}

// fewestLabels is the held-out count of the criterion with the fewest, null with no criteria.
export function fewestLabels(c: Calibration): number | null {
  const counts = c.metrics.criteria.map((m) => m.held_out);
  return counts.length ? Math.min(...counts) : null;
}

// weakestCriterion is the criterion the bar's kappa check reads: the one with the lowest kappa lower bound (the first
// on a tie), null when none has one. Its kappa is the point estimate shown beside that bound.
export function weakestCriterion(c: Calibration): CriterionMetrics | null {
  let out: CriterionMetrics | null = null;
  for (const m of c.metrics.criteria) {
    if (typeof m.kappa_lower !== 'number') continue;
    if (out === null || m.kappa_lower < (out.kappa_lower as number)) out = m;
  }
  return out;
}

export interface DriftPoint { at: string; lower: number }

// driftPoints is the lowest kappa lower bound of each calibration of the newest version, oldest
// first. A calibration with no lower bound is left out.
export function driftPoints(answer: CalibrationAnswer): DriftPoint[] {
  return allCalibrations(answer)
    .filter((c) => c.judge_version === answer.version)
    .sort((a, b) => madeAt(a) - madeAt(b))
    .flatMap((c) => {
      const lower = lowestBound(c);
      return lower === null ? [] : [{ at: c.created_at, lower }];
    });
}

// choiceOrder is the order of a confusion matrix's rows and columns: the rubric's choice order,
// then any choice the calibration has that the rubric no longer does. Each entry is the index into
// the calibration's matrix.
export function choiceOrder(c: CriterionMetrics, rubricChoices?: string[]): { key: string; at: number }[] {
  const keys = [...(rubricChoices ?? []).filter((k) => c.choices.includes(k)), ...c.choices.filter((k) => !rubricChoices?.includes(k))];
  return keys.map((key) => ({ key, at: c.choices.indexOf(key) }));
}
