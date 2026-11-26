// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented drift rows for `pnpm demo`: operation lead.fit, the questions b2b (boolean) and seniority
// (score), and the vendors fake-w1 and fake-w2. Values are fixed per day back from today (UTC);
// fake-w1's b2b drops on the last three days, so it is flagged shift there. Flags follow the report's
// rules with the asked min and threshold. Only fixtures mode imports this file.
import type { FixtureRoute } from '../../fixtures/transport';
import type { DriftAnswerRow } from './drift';

const DAY = 86_400_000;
const BASELINE_DAYS = 14;
const VENDORS = ['fake-w1', 'fake-w2'];
const QUESTIONS = [{ id: 'b2b', kind: 'boolean' }, { id: 'seniority', kind: 'score' }];

const round = (v: number) => Math.round(v * 1e6) / 1e6;
const dayOf = (back: number) => {
  const now = new Date();
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()) - back * DAY).toISOString().slice(0, 10);
};

// valueOf is vendor v's value of question q, back days before today: steady with a small fixed wobble.
function valueOf(q: number, v: number, back: number): number {
  const wobble = (((back * 7 + v * 3 + q) % 5) - 2) * 0.01;
  if (QUESTIONS[q].kind === 'score') return round(2.1 + v * 0.04 + wobble * 2);
  if (v === 0 && back < 3) return round(0.42 + wobble);
  return round(0.9 - v * 0.03 + wobble);
}

const answersOf = (v: number, back: number) => 120 + ((back * 13 + v * 5) % 40);
const abstainedOf = (v: number, back: number) => (back + v) % 4;

function rows(days: number, min: number, threshold: number, question: string): DriftAnswerRow[] {
  const out: DriftAnswerRow[] = [];
  QUESTIONS.forEach((q, qi) => {
    if (question && question !== q.id) return;
    VENDORS.forEach((vendor, v) => {
      for (let back = days - 1; back >= 0; back--) {
        const n = answersOf(v, back);
        const abstained = abstainedOf(v, back);
        const value = valueOf(qi, v, back);
        let baseN = 0, baseAbstained = 0, baseSum = 0;
        for (let b = back + 1; b <= back + BASELINE_DAYS; b++) {
          const bn = answersOf(v, b), ba = abstainedOf(v, b);
          baseN += bn;
          baseAbstained += ba;
          baseSum += valueOf(qi, v, b) * (bn - ba);
        }
        const baseline = round(baseSum / (baseN - baseAbstained));
        const others = VENDORS.flatMap((w, wi) => (wi !== v && Math.abs(valueOf(qi, wi, back) - value) >= threshold && answersOf(wi, back) >= min ? [w] : []));
        const enough = n >= min && baseN >= min;
        const flags: DriftAnswerRow['flags'] = [];
        if (enough && Math.abs(value - baseline) >= threshold) flags.push('shift');
        if (n >= min && others.length) flags.push('disagree');
        out.push({
          operation: 'lead.fit', question: q.id, kind: q.kind, vendor, day: dayOf(back), n, abstained, value,
          baseline_n: baseN, baseline, abstain_rate: round(abstained / n), baseline_abstain_rate: round(baseAbstained / baseN),
          flags, disagree_with: others,
        });
      }
    });
  });
  return out;
}

const numberOf = (q: URLSearchParams, key: string, fallback: number) => {
  const n = Number(q.get(key) ?? '');
  return q.get(key) && Number.isFinite(n) ? n : fallback;
};

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/verdicts/drift',
    reply: (req) => {
      const q = req.query;
      if (q.get('operation') !== 'lead.fit') return { body: { rows: [] } };
      const days = Math.min(90, Math.max(1, Math.trunc(numberOf(q, 'days', 14))));
      return { body: { rows: rows(days, numberOf(q, 'min', 50), numberOf(q, 'threshold', 0.15), q.get('question') ?? '') } };
    },
  },
];
