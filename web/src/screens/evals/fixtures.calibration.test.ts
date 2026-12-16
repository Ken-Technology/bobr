// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { disagreements } from '../judges/fixtures.disagreements';
import { verdicts } from '../judges/fixtures.verdicts';
import { explains, results, runs } from './fixtures.data';

type Parts = { content?: { text?: string }[] }[] | { text?: string }[] | undefined;

// words is the text of an output's or a message's parts.
const words = (parts: Parts) => (parts ?? []).map((p) => ('text' in p ? p.text ?? '' : '')).join('');

// recorded is a calibration case's one result as the case panel reads it: the recorded answer, the judge's score.
function recorded(run: string, caseId: string) {
  const e = explains[run]?.[caseId];
  const r = e?.results.find((x) => x.candidate === 'recorded');
  const s = r?.scores?.[0];
  return {
    question: words(e?.case.input?.messages?.[0]?.content as Parts),
    split: e?.case.split,
    answer: words(r?.output?.content as Parts),
    choice: s?.choice,
    reason: s?.reason,
    listed: (results[run] ?? []).some((x) => x.case_id === caseId),
  };
}

describe("the judges' links into the evals demo", () => {
  it('opens every case a judge verdict links, and a calibration case says what the verdict says', () => {
    for (const [judge, { verdicts: vs }] of Object.entries(verdicts)) {
      for (const v of vs) {
        const where = `${judge}: ${v.run} ${v.case}`;
        expect(explains[v.run!]?.[v.case!], where).toBeDefined();
        if (runs[v.run!].kind !== 'calibration') continue;
        expect(recorded(v.run!, v.case!), where).toMatchObject({
          answer: v.answer, choice: v.choice, reason: v.reason, split: v.held_out ? 'holdout' : 'dev', listed: true,
        });
      }
    }
  });

  it("opens every disagreement's case on its calibration run, with its question, answer, split and the judge's choice", () => {
    for (const d of Object.values(disagreements)) {
      for (const x of d.examples) {
        expect(runs[d.run!]?.kind, `${d.judge}: ${d.run}`).toBe('calibration');
        expect(recorded(d.run!, x.case), `${d.judge}: ${x.case}`).toEqual({
          question: x.input, split: x.split, answer: x.answer, choice: x.judge_choice, reason: x.reason, listed: true,
        });
      }
    }
  });
});
