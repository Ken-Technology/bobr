// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges screen's types and pure helpers. Every number comes from the API as it is: these
// helpers only pick the lowest of numbers the API gave, and compare counts and bounds with the
// rubric's bar to explain a status the API already gave.
import type { components, operations } from '../../api/schema';

type S = components['schemas'];

export type CalibrationAnswer = operations['getCalibration']['responses'][200]['content']['application/json'];
export type Calibration = S['Calibration'];
export type CriterionMetrics = S['CriterionMetrics'];
export type JudgeSpec = S['JudgeSpec'];
export type RubricSpec = S['RubricSpec'];
export type JudgeStatus = S['JudgeStatus'];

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

export interface VersionStatus {
  version: number;
  status: JudgeStatus;
  reason?: string;
  calibrated?: string; // the created_at of the version's newest calibration
}

// versionStatuses is one line per version, newest down to 1. The newest version takes the answer's
// own status and reason; an older one the status of its newest calibration; else uncalibrated.
export function versionStatuses(answer: CalibrationAnswer): VersionStatus[] {
  const all = allCalibrations(answer).sort(newestFirst);
  const out: VersionStatus[] = [];
  for (let v = answer.version; v >= 1; v--) {
    const newest = all.find((c) => c.judge_version === v);
    if (v === answer.version) {
      out.push({ version: v, status: answer.status, reason: answer.reason || undefined, calibrated: newest?.created_at });
    } else if (newest) {
      out.push({ version: v, status: newest.status, reason: newest.reason || undefined, calibrated: newest.created_at });
    } else {
      out.push({ version: v, status: 'uncalibrated' });
    }
  }
  return out;
}

// belowBar names why a criterion is under the bar: too few held-out labels, a kappa lower bound
// under min_kappa or missing, or both. Empty when it meets the bar.
export function belowBar(c: CriterionMetrics, bar: Bar): string[] {
  const out: string[] = [];
  if (c.held_out < bar.min_labels) out.push('too few labels');
  if (c.kappa_lower === null || c.kappa_lower === undefined || c.kappa_lower < bar.min_kappa) {
    out.push(`kappa lower bound under ${bar.min_kappa}`);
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
